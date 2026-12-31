// kern-jit-runner: an optional macOS arm64 process that links one Kern
// debug program in memory with LLVM ORC and becomes that program.
//
// Kern starts it through a private symlink, so it finds its input next to
// the name it was started by rather than in its arguments:
//
//   PATH          symlink to this program. argv is the application's own.
//   PATH.objects  "KERNJIT1\n", then per Mach-O object its size as eight
//                 little-endian bytes followed by the object.
//   PATH.entered  created immediately before the application's main runs.
//   PATH.failed   the first reason a process could not reach main.
//
// Without PATH.entered no application code has run, and stderr holds the
// reason. Kern reports that as a build error. It must never retry a program
// that was entered. A program that starts itself again finds the same files.
//
// A bundle that starts with "KERNTST1\n" holds a test program. Kern starts
// one process per test, so a shared file cannot say which of them reached
// main. Each process that Kern watches (--kern-observed) leads a process
// group and writes a ready line to stderr instead. A test can relaunch
// itself through argv[0]. If that process cannot link, PATH.failed
// keeps the failure from being mistaken for a test result.
//
// Every process runs one program and exits with it. The linked memory is
// never released, since detached threads and atexit handlers may use it.
#include <llvm/ExecutionEngine/JITLink/JITLink.h>
#include <llvm/ExecutionEngine/JITLink/JITLinkMemoryManager.h>
#include <llvm/ExecutionEngine/JITLink/MachO_arm64.h>
#include <llvm/ExecutionEngine/JITLink/aarch64.h>
#include <llvm/ExecutionEngine/Orc/AbsoluteSymbols.h>
#include <llvm/ExecutionEngine/Orc/Core.h>
#include <llvm/ExecutionEngine/Orc/ObjectLinkingLayer.h>
#include <llvm/ExecutionEngine/Orc/SelfExecutorProcessControl.h>
#include <llvm/Support/Endian.h>
#include <llvm/Support/MemoryBuffer.h>
#include <dlfcn.h>
#include <fcntl.h>
#include <mach-o/dyld.h>
#include <pthread.h>
#include <signal.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>

#if !defined(__APPLE__) || !defined(__aarch64__)
#error "kern-jit-runner supports macOS on arm64"
#endif

using namespace llvm;
using namespace llvm::jitlink;

// ---- Thread-local storage ----
//
// Compiled code calls the first word of a variable's descriptor with the
// descriptor in x0 and expects the address back with every other register
// but x16, x17 and lr intact. The object's descriptors name the entry that
// dyld fills in for images it loads. Ours name kern_jit_tlv, which adds the
// variable's offset to the thread's copy of the program's TLS template.
// The copy's address is an ordinary thread-local of this executable, whose
// own access sequence keeps the same registers.
extern "C" {
__thread char *kern_jit_tls = nullptr;
void kern_jit_tlv(void);
char *kern_jit_tls_init(void);
}

__asm__(R"(
    .text
    .p2align 2
    .globl _kern_jit_tlv
    .private_extern _kern_jit_tlv
_kern_jit_tlv:
    stp x29, x30, [sp, #-32]!
    mov x29, sp
    str x1, [sp, #16]
    ldr x1, [x0, #16]
    adrp x0, _kern_jit_tls@TLVPPAGE
    ldr x0, [x0, _kern_jit_tls@TLVPPAGEOFF]
    ldr x16, [x0]
    blr x16
    ldr x0, [x0]
    cbz x0, 2f
1:  add x0, x0, x1
    ldr x1, [sp, #16]
    ldp x29, x30, [sp], #32
    ret
2:  sub sp, sp, #640
    stp x1, x2, [sp, #0]
    stp x3, x4, [sp, #16]
    stp x5, x6, [sp, #32]
    stp x7, x8, [sp, #48]
    stp x9, x10, [sp, #64]
    stp x11, x12, [sp, #80]
    stp x13, x14, [sp, #96]
    str x15, [sp, #112]
    stp q0, q1, [sp, #128]
    stp q2, q3, [sp, #160]
    stp q4, q5, [sp, #192]
    stp q6, q7, [sp, #224]
    stp q8, q9, [sp, #256]
    stp q10, q11, [sp, #288]
    stp q12, q13, [sp, #320]
    stp q14, q15, [sp, #352]
    stp q16, q17, [sp, #384]
    stp q18, q19, [sp, #416]
    stp q20, q21, [sp, #448]
    stp q22, q23, [sp, #480]
    stp q24, q25, [sp, #512]
    stp q26, q27, [sp, #544]
    stp q28, q29, [sp, #576]
    stp q30, q31, [sp, #608]
    bl _kern_jit_tls_init
    ldp x1, x2, [sp, #0]
    ldp x3, x4, [sp, #16]
    ldp x5, x6, [sp, #32]
    ldp x7, x8, [sp, #48]
    ldp x9, x10, [sp, #64]
    ldp x11, x12, [sp, #80]
    ldp x13, x14, [sp, #96]
    ldr x15, [sp, #112]
    ldp q0, q1, [sp, #128]
    ldp q2, q3, [sp, #160]
    ldp q4, q5, [sp, #192]
    ldp q6, q7, [sp, #224]
    ldp q8, q9, [sp, #256]
    ldp q10, q11, [sp, #288]
    ldp q12, q13, [sp, #320]
    ldp q14, q15, [sp, #352]
    ldp q16, q17, [sp, #384]
    ldp q18, q19, [sp, #416]
    ldp q20, q21, [sp, #448]
    ldp q22, q23, [sp, #480]
    ldp q24, q25, [sp, #512]
    ldp q26, q27, [sp, #544]
    ldp q28, q29, [sp, #576]
    ldp q30, q31, [sp, #608]
    add sp, sp, #640
    b 1b
)");

namespace {

struct ThreadData {
    Block *block;
    uint64_t offset;
    const char *source;
    size_t size;
};

// Written once before the application starts, then only read. Never
// destroyed: a detached thread can still start while exit runs.
std::vector<ThreadData> &thread_data = *new std::vector<ThreadData>;
uint64_t thread_size = 0, thread_align = 16;
pthread_key_t thread_key;

std::string &self = *new std::string;

[[noreturn]] void fail(const Twine &reason) {
    std::string text = ("kern-jit-runner: " + reason + "\n").str();
    (void)!write(STDERR_FILENO, text.data(), text.size());
    if (!self.empty()) {
        int fd = open((self + ".failed").c_str(), O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0600);
        if (fd >= 0) (void)!write(fd, text.data(), text.size());
    }
    _exit(125);
}

template <typename T> T must(Expected<T> value, const char *what) {
    if (!value) fail(Twine(what) + ": " + toString(value.takeError()));
    return std::move(*value);
}

void check(Error error, const char *what) {
    if (error) fail(Twine(what) + ": " + toString(std::move(error)));
}

// ---- Merging the objects ----

// Unwind tables and debug information have no reader here. Kern traps end
// the process, and the runtime's backtrace follows frame pointers.
bool ignored(StringRef name) {
    return name == "__TEXT,__eh_frame" || name == "__LD,__compact_unwind" || name.starts_with("__DWARF,");
}

// Anything with a meaning that only a real image has must not be mapped as
// plain data: an initializer that never runs would be a silent difference.
bool supported(StringRef name) {
    static const char *const known[] = {
        "__TEXT,__text", "__TEXT,__kern_text", "__TEXT,__const", "__TEXT,__cstring",
        "__TEXT,__literal4", "__TEXT,__literal8", "__TEXT,__literal16", "__DATA,__const",
        "__DATA,__data", "__DATA,__bss", "__DATA,__common", "__DATA,__thread_vars",
        "__DATA,__thread_data", "__DATA,__thread_bss"};
    for (const char *k : known) if (name == k) return true;
    return false;
}

// JITLink maps whatever is not code writable. ld maps constants read-only,
// where a stray write in unsafe code faults.
orc::MemProt protection(const Section &s) {
    if ((s.getMemProt() & orc::MemProt::Exec) != orc::MemProt::None) return s.getMemProt();
    if (s.getName().starts_with("__TEXT,") || s.getName() == "__DATA,__const") return orc::MemProt::Read;
    return s.getMemProt();
}

bool thread_section(StringRef name) { return name == "__DATA,__thread_data" || name == "__DATA,__thread_bss"; }

// One graph for the whole program. Each object alone would get its own
// text range, but the runtime finds a fault's function by scanning one
// contiguous __kern_text, exactly as ld lays it out.
class Program {
public:
    explicit Program(std::unique_ptr<LinkGraph> graph) : out(std::move(graph)) {}

    void add(LinkGraph &g) {
        for (Section &s : g.sections()) {
            if (s.blocks().empty() || ignored(s.getName())) continue;
            // Apple Clang can emit tentative definitions as common symbols.
            // JITLink gives them a synthetic section without a segment prefix.
            // Accept only writable zero-fill storage, never arbitrary content.
            if (s.getName() == "__common") {
                if (s.getMemProt() != (orc::MemProt::Read | orc::MemProt::Write))
                    fail("unexpected common permissions");
                for (Block *b : s.blocks())
                    if (!b->isZeroFill()) fail("unexpected initialized common storage");
            } else if (!supported(s.getName())) fail("unsupported section " + s.getName());
            Section *to = out->findSectionByName(s.getName());
            if (!to) {
                to = &out->createSection(s.getName(), protection(s));
                to->setMemLifetime(s.getMemLifetime());
            }
            for (Block *b : s.blocks()) {
                blocks[b] = b->isZeroFill()
                    ? &out->createZeroFillBlock(*to, b->getSize(), b->getAddress(), b->getAlignment(), b->getAlignmentOffset())
                    : &out->createContentBlock(*to, b->getContent(), b->getAddress(), b->getAlignment(), b->getAlignmentOffset());
            }
            for (Symbol *y : s.symbols()) {
                auto define = [&]() -> Symbol & {
                    Block &b = *blocks[&y->getBlock()];
                    if (!y->hasName()) return out->addAnonymousSymbol(b, y->getOffset(), y->getSize(), y->isCallable(), true);
                    return out->addDefinedSymbol(b, y->getOffset(), y->getName(), y->getSize(), y->getLinkage(),
                                                 y->getScope(), y->isCallable(), true);
                };
                if (!y->hasName() || y->getScope() == Scope::Local) { symbols[y] = &define(); continue; }
                auto [slot, fresh] = globals.try_emplace(*y->getName(), nullptr);
                if (!fresh) {
                    // Kern and its C runtime define every name once.
                    fail("duplicate symbol " + *y->getName());
                }
                symbols[y] = slot->second = &define();
            }
        }
        graphs.push_back(&g);
    }

    std::unique_ptr<LinkGraph> finish() {
        for (LinkGraph *g : graphs) {
            for (Symbol *y : g->external_symbols()) {
                auto [slot, fresh] = globals.try_emplace(*y->getName(), nullptr);
                if (fresh) slot->second = &out->addExternalSymbol(y->getName(), y->getSize(), y->isWeaklyReferenced());
                symbols[y] = slot->second;
            }
            for (Symbol *y : g->absolute_symbols()) fail("unsupported absolute symbol " + (y->hasName() ? *y->getName() : StringRef("")));
        }
        for (auto &[from, to] : blocks) {
            for (const Edge &e : from->edges()) {
                // Keep-alive edges only steer dead stripping.
                if (e.getKind() == Edge::KeepAlive) continue;
                auto target = symbols.find(&e.getTarget());
                if (target == symbols.end()) fail("relocation into an ignored section from " + from->getSection().getName());
                to->addEdge(e.getKind(), e.getOffset(), *target->second, e.getAddend());
            }
        }
        thread_locals();
        return std::move(out);
    }

private:
    // Give each variable its place in the template and point its descriptor
    // at our entry. The blocks stay in the graph so that a pointer in an
    // initial value is relocated like any other.
    void thread_locals() {
        DenseMap<Block *, uint64_t> offsets;
        for (Section &s : out->sections()) {
            if (!thread_section(s.getName())) continue;
            for (Block *b : s.blocks()) {
                thread_align = std::max(thread_align, b->getAlignment());
                thread_size = alignTo(thread_size, b->getAlignment(), b->getAlignmentOffset());
                offsets[b] = thread_size;
                thread_data.push_back({b, thread_size, nullptr, b->isZeroFill() ? 0 : b->getSize()});
                thread_size += b->getSize();
            }
        }
        Section *vars = out->findSectionByName("__DATA,__thread_vars");
        if (!vars) return;
        thread_size = std::max<uint64_t>(thread_size, 1);
        Symbol &entry = out->addAbsoluteSymbol("kern_jit_tlv", orc::ExecutorAddr::fromPtr(&kern_jit_tlv), 0,
                                               Linkage::Strong, Scope::Local, true);
        for (Block *b : vars->blocks()) {
            if (b->getSize() % 24 != 0) fail("malformed thread-local descriptor");
            MutableArrayRef<char> bytes = b->getMutableContent(*out);
            std::vector<bool> seen(b->getSize() / 8);
            for (auto i = b->edges().begin(); i != b->edges().end();) {
                Symbol &t = i->getTarget();
                size_t at = i->getOffset();
                if (at % 8 != 0 || at / 8 >= seen.size() || i->getKind() != aarch64::Pointer64) fail("malformed thread-local descriptor");
                seen[at / 8] = true;
                if (at % 24 == 0 && t.hasName() && *t.getName() == "__tlv_bootstrap" && i->getAddend() == 0) {
                    i->setTarget(entry);
                    ++i;
                } else if (at % 24 == 16 && t.isDefined() && offsets.count(&t.getBlock())) {
                    support::endian::write64le(bytes.data() + at, offsets[&t.getBlock()] + t.getOffset() + i->getAddend());
                    i = b->removeEdge(i);
                } else fail("malformed thread-local descriptor");
            }
            for (size_t i = 0; i < seen.size(); i++) if (seen[i] != (i % 3 != 1)) fail("malformed thread-local descriptor");
        }
    }

    std::unique_ptr<LinkGraph> out;
    std::vector<LinkGraph *> graphs;
    DenseMap<Block *, Block *> blocks;
    DenseMap<Symbol *, Symbol *> symbols;
    StringMap<Symbol *> globals;
};

// ld defines section$start$SEG$SECT and section$end$SEG$SECT. Do the same
// once the sections have addresses and before the remaining externals are
// looked up.
Error section_bounds(LinkGraph &g) {
    std::vector<Symbol *> wanted;
    for (Symbol *y : g.external_symbols()) if (y->getName() && (*y->getName()).starts_with("section$")) wanted.push_back(y);
    for (Symbol *y : wanted) {
        auto [head, rest] = (*y->getName()).drop_front(8).split('$');
        auto [segment, section] = rest.split('$');
        if ((head != "start" && head != "end") || segment.empty() || section.empty())
            return make_error<JITLinkError>("malformed section bound " + *y->getName());
        Section *s = g.findSectionByName((segment + "," + section).str());
        if (!s || s->blocks().empty()) return make_error<JITLinkError>("no section for " + *y->getName());
        SectionRange range(*s);
        bool start = head == "start";
        Block &b = start ? *range.getFirstBlock() : *range.getLastBlock();
        g.makeDefined(*y, b, start ? 0 : b.getSize(), 0, Linkage::Strong, Scope::Local, true);
    }
    return Error::success();
}

Error thread_sources(LinkGraph &) {
    for (ThreadData &d : thread_data) d.source = d.block->getAddress().toPtr<const char *>();
    return Error::success();
}

class Passes : public orc::LinkGraphLinkingLayer::Plugin {
public:
    void modifyPassConfig(orc::MaterializationResponsibility &, LinkGraph &, PassConfiguration &config) override {
        config.PostAllocationPasses.push_back(section_bounds);
        config.PostAllocationPasses.push_back(thread_sources);
    }
    Error notifyFailed(orc::MaterializationResponsibility &) override { return Error::success(); }
    Error notifyRemovingResources(orc::JITDylib &, orc::ResourceKey) override { return Error::success(); }
    void notifyTransferringResources(orc::JITDylib &, orc::ResourceKey, orc::ResourceKey) override {}
};

// The program sees libSystem, which holds everything -lm and -lpthread
// name, and nothing of this process: no LLVM, C++ or zlib symbol.
class SystemSymbols : public orc::DefinitionGenerator {
public:
    SystemSymbols() : library(dlopen("/usr/lib/libSystem.B.dylib", RTLD_LAZY | RTLD_LOCAL)) {
        if (!library) fail("cannot open libSystem");
    }
    Error tryToGenerate(orc::LookupState &, orc::LookupKind, orc::JITDylib &jd, orc::JITDylibLookupFlags,
                        const orc::SymbolLookupSet &names) override {
        orc::SymbolMap found;
        for (auto &[name, flags] : names) {
            if (!(*name).starts_with("_")) continue;
            if (void *p = dlsym(library, (*name).drop_front().str().c_str()))
                found[name] = {orc::ExecutorAddr::fromPtr(p), JITSymbolFlags::Exported};
        }
        return found.empty() ? Error::success() : jd.define(orc::absoluteSymbols(std::move(found)));
    }

private:
    void *library;
};

// ---- Input ----

// The directory is private to one request. Refuse anything that is not the
// plain file Kern wrote there.
StringRef read_bundle(const std::string &path) {
    int fd = open(path.c_str(), O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    struct stat st;
    if (fd < 0) fail("cannot open " + path + ": " + strerror(errno));
    if (fstat(fd, &st) != 0 || !S_ISREG(st.st_mode) || st.st_uid != geteuid() || (st.st_mode & 022) != 0)
        fail("not a private file: " + path);
    if (st.st_size <= 0) fail("empty file: " + path);
    // Private, so a later write to the file cannot change our copy's owner
    // to anything but this process.
    void *p = mmap(nullptr, (size_t)st.st_size, PROT_READ, MAP_PRIVATE, fd, 0);
    if (p == MAP_FAILED) fail("cannot map " + path + ": " + strerror(errno));
    close(fd);
    return StringRef(static_cast<const char *>(p), (size_t)st.st_size);
}

using Main = int (*)(int, char **);

Main link(bool &testing) {
    StringRef rest = read_bundle(self + ".objects");
    testing = rest.consume_front("KERNTST1\n");
    if (!testing && !rest.consume_front("KERNJIT1\n")) fail("not a Kern object bundle");
    auto pool = std::make_shared<orc::SymbolStringPool>();
    Triple triple("arm64-apple-macosx");
    Program program(std::make_unique<LinkGraph>("kern", pool, triple, SubtargetFeatures(), aarch64::getEdgeKindName));
    unsigned count = 0;
    while (!rest.empty()) {
        if (rest.size() < 8) fail("truncated bundle");
        uint64_t n = support::endian::read64le(rest.data());
        rest = rest.drop_front(8);
        if (n == 0 || n > rest.size()) fail("truncated bundle");
        // Objects must be aligned in memory for their load commands.
        char *copy = static_cast<char *>(aligned_alloc(16, alignTo(n, 16)));
        if (!copy) fail("out of memory");
        memcpy(copy, rest.data(), n);
        rest = rest.drop_front(n);
        std::string name = "unit" + std::to_string(count++);
        if (n < 32 || support::endian::read32le(copy) != 0xfeedfacfu || support::endian::read32le(copy + 4) != 0x0100000cu)
            fail(name + " is not an arm64 Mach-O object");
        // Blocks refer to the graph's and the object's bytes, so keep both.
        program.add(*must(createLinkGraphFromMachOObject_arm64(MemoryBufferRef(StringRef(copy, n), *new std::string(name)), pool),
                          "cannot read an object").release());
    }
    auto graph = program.finish();
    if (thread_size != 0 && pthread_key_create(&thread_key, free) != 0) fail("cannot create a thread key");

    auto control = must(orc::SelfExecutorProcessControl::Create(pool, std::make_unique<orc::InPlaceTaskDispatcher>()), "cannot start ORC");
    auto &session = *new orc::ExecutionSession(std::move(control));
    std::string reported;
    session.setErrorReporter([&](Error e) { reported += (reported.empty() ? "" : "; ") + toString(std::move(e)); });
    auto &layer = *new orc::ObjectLinkingLayer(session, must(InProcessMemoryManager::Create(), "cannot start the memory manager"));
    layer.addPlugin(std::make_shared<Passes>());
    auto &dylib = session.createBareJITDylib("kern");
    dylib.addGenerator(std::make_unique<SystemSymbols>());
    check(layer.add(dylib, std::move(graph)), "cannot add the program");
    auto entry = session.lookup({&dylib}, "_main");
    if (!entry) {
        std::string why = toString(entry.takeError());
        fail("cannot link: " + (reported.empty() ? why : reported));
    }
    session.setErrorReporter([](Error e) { consumeError(std::move(e)); });
    return entry->getAddress().toPtr<Main>();
}

// The driver normally enforces the deadline. If it dies, an isolated
// test group cannot be left running forever. A kqueue would expose an
// extra descriptor to the guest. Most tests finish before the first wake.
void watch_driver(pid_t parent) {
    if (parent <= 1 || getppid() != parent) fail("test driver exited");
    static const pid_t driver = parent;
    pthread_t watcher;
    int err = pthread_create(&watcher, nullptr, [](void *) -> void * {
        while (getppid() == driver) usleep(100000);
        // setpgid succeeded before we started. Signal only our own group.
        kill(-getpid(), SIGKILL);
        _exit(125);
    }, nullptr);
    if (err) fail(Twine("cannot start driver monitor: ") + strerror(err));
    pthread_detach(watcher);
}

} // namespace

// The first access on each thread. pthread frees the copy when it ends.
extern "C" char *kern_jit_tls_init(void) {
    char *p = static_cast<char *>(aligned_alloc(thread_align, alignTo(thread_size, thread_align)));
    if (!p || pthread_setspecific(thread_key, p) != 0) abort();
    memset(p, 0, thread_size);
    for (const ThreadData &d : thread_data) if (d.size != 0) memcpy(p + d.offset, d.source, d.size);
    return kern_jit_tls = p;
}

int main(int argc, char **argv) {
    const pid_t parent = getppid();
    static Main program;
    {
        uint32_t size = 0;
        _NSGetExecutablePath(nullptr, &size);
        std::string path(size, '\0');
        if (_NSGetExecutablePath(path.data(), &size) != 0) fail("cannot find the executable path");
        path.resize(strlen(path.c_str()));
        if (path.empty() || path[0] != '/') fail("Kern starts this helper by its absolute path");
        self = path;
        bool testing = false;
        program = link(testing);
        if (testing) {
            static const char ready[] = "kern-test-ready\n";
            if (argc == 3 && strcmp(argv[1], "--kern-observed") == 0) {
                if (setpgid(0, 0) != 0) fail(Twine("cannot isolate test: ") + strerror(errno));
                watch_driver(parent);
                if (write(STDERR_FILENO, ready, sizeof ready - 1) != (ssize_t)(sizeof ready - 1))
                    fail(Twine("cannot start a test: ") + strerror(errno));
            }
        } else {
            int fd = open((self + ".entered").c_str(), O_WRONLY | O_CREAT | O_NOFOLLOW | O_CLOEXEC, 0600);
            if (fd < 0) fail(Twine("cannot record the start: ") + strerror(errno));
            close(fd);
        }
        errno = 0;
    }
    exit(program(argc, argv));
}
