// kern-jit-runner: an optional macOS arm64 process that links one Kern
// debug program in memory and becomes that program.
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
// A test worker (KJS1 below) links once and forks a process for each test.
// Every other process runs one program and exits with it. Linked memory is
// never released, since detached threads and atexit handlers may use it.
//
// It links the objects itself. They hold a handful of section and
// relocation kinds, and a general JIT linker spent several times the cost
// of a native launch on every test. Each step checks what it reads.
// Whatever this file does not know is an error, never a guess.
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <libkern/OSCacheControl.h>
#include <mach-o/arm64/reloc.h>
#include <mach-o/dyld.h>
#include <mach-o/loader.h>
#include <mach-o/nlist.h>
#include <mach-o/reloc.h>
#include <pthread.h>
#include <signal.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/event.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>
#include <initializer_list>
#include <new>

#if !defined(__APPLE__) || !defined(__aarch64__)
#error "kern-jit-runner supports macOS on arm64"
#endif

// Only the benchmark build records timestamps. Use the same clock
// across processes so the harness can measure overlap within a request.
#ifdef KERN_JIT_PROFILE
#include <time.h>
enum Phase { Map, Parse, Symbols, Slots, Place, Resolve, Fill, Protect, Monitor, Ready };
static uint64_t times_ns[Ready + 1];
static void mark_phase(Phase p) { times_ns[p] = clock_gettime_nsec_np(CLOCK_UPTIME_RAW); }

static void report_phases(bool standby) {
    const char *path = getenv("KERN_JIT_PROFILE_LOG");
    if (!path) return;
    int fd = open(path, O_WRONLY | O_APPEND | O_NOFOLLOW | O_CLOEXEC);
    if (fd < 0) return;
    // One append per ordinary test. Missing or partial rows fail the benchmark.
    char line[32 * (Ready + 2)];
    int n = snprintf(line, sizeof line, "%d", standby);
    for (auto t : times_ns)
        n += snprintf(line + n, sizeof line - n, " %llu", (unsigned long long)t);
    line[n++] = '\n';
    (void)write(fd, line, n);
    close(fd);
}
#else
#define mark_phase(p) ((void)0)
#define report_phases(standby) ((void)0)
#endif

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

// The program's TLS template. Written once before the application starts.
static const char *thread_source;
static size_t thread_filled, thread_size, thread_align = 16;
static pthread_key_t thread_key;
static char *self;

[[noreturn]] __attribute__((format(printf, 1, 2))) static void fail(const char *format, ...) {
    char text[2048] = "kern-jit-runner: ";
    size_t n = strlen(text);
    va_list args;
    va_start(args, format);
    int more = vsnprintf(text + n, sizeof text - n - 1, format, args);
    va_end(args);
    if (more > 0) n += (size_t)more < sizeof text - n - 1 ? (size_t)more : sizeof text - n - 2;
    text[n++] = '\n';
    (void)!write(STDERR_FILENO, text, n);
    if (self) {
        char path[4096];
        if (snprintf(path, sizeof path, "%s.failed", self) < (int)sizeof path) {
            int fd = open(path, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0600);
            if (fd >= 0) (void)!write(fd, text, n);
        }
    }
    _exit(125);
}

template <typename T> static T *allocate(size_t n) {
    T *p = static_cast<T *>(calloc(n ? n : 1, sizeof(T)));
    if (!p) fail("out of memory");
    return p;
}

// ---- Input ----

// Objects follow each other without padding, so nothing in them is aligned.
struct Bytes {
    const char *data;
    size_t size;

    const char *at(uint64_t offset, uint64_t n) const {
        if (offset > size || n > size - offset) fail("truncated object");
        return data + offset;
    }
    template <typename T> T get(uint64_t offset) const {
        T value;
        memcpy(&value, at(offset, sizeof(T)), sizeof(T));
        return value;
    }
};

// The directory is private to one request. Refuse anything that is not the
// plain file Kern wrote there.
static Bytes read_bundle(const char *path) {
    int fd = open(path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    struct stat st;
    if (fd < 0) fail("cannot open %s: %s", path, strerror(errno));
    if (fstat(fd, &st) != 0 || !S_ISREG(st.st_mode) || st.st_uid != geteuid() || (st.st_mode & 022) != 0)
        fail("not a private file: %s", path);
    if (st.st_size <= 0) fail("empty file: %s", path);
    void *p = mmap(nullptr, (size_t)st.st_size, PROT_READ, MAP_PRIVATE, fd, 0);
    if (p == MAP_FAILED) fail("cannot map %s: %s", path, strerror(errno));
    close(fd);
    return {static_cast<const char *>(p), (size_t)st.st_size};
}

// ---- Layout ----

// Output sections in address order. The runtime finds a fault's function
// by scanning one contiguous __kern_text, so sections of one name from all
// objects are adjacent, exactly as ld lays them out. ld maps constants
// read-only, where a stray write in unsafe code faults. So do we.
enum Region { Code, Fixed, Data, Regions };
enum Kind { Plain, Variables, Template };
struct Output {
    const char *segment, *name;
    Region region;
    Kind kind;
    uint64_t start, end; // Offsets in the image.
    bool used;
};
static Output outputs[] = {
    {"__TEXT", "__text", Code, Plain, 0, 0, false},
    {"__TEXT", "__kern_text", Code, Plain, 0, 0, false},
    {"__TEXT", "__const", Fixed, Plain, 0, 0, false},
    {"__TEXT", "__cstring", Fixed, Plain, 0, 0, false},
    {"__TEXT", "__literal4", Fixed, Plain, 0, 0, false},
    {"__TEXT", "__literal8", Fixed, Plain, 0, 0, false},
    {"__TEXT", "__literal16", Fixed, Plain, 0, 0, false},
    {"__DATA", "__const", Fixed, Plain, 0, 0, false},
    // The two halves of the template are adjacent, filled bytes first.
    {"__DATA", "__thread_data", Fixed, Template, 0, 0, false},
    {"__DATA", "__thread_bss", Fixed, Template, 0, 0, false},
    {"__DATA", "__thread_vars", Data, Variables, 0, 0, false},
    {"__DATA", "__data", Data, Plain, 0, 0, false},
    {"__DATA", "__bss", Data, Plain, 0, 0, false},
    {"__DATA", "__common", Data, Plain, 0, 0, false},
};
constexpr int output_count = sizeof outputs / sizeof *outputs;
constexpr int thread_data_output = 8, thread_bss_output = 9, common_output = 13;
constexpr uint64_t page = 16384, image_limit = 1ull << 31;

struct Section {
    section_64 head;
    int output; // -1 for unwind tables and debug information.
    uint64_t offset;
    bool zero() const { return (head.flags & SECTION_TYPE) == S_ZEROFILL || (head.flags & SECTION_TYPE) == S_THREAD_LOCAL_ZEROFILL; }
};

struct Object {
    Bytes bytes;
    symtab_command symtab;
    uint32_t section_base;
    unsigned section_count;
    uint32_t *symbols; // Index into the program's symbols.
};

enum State : uint8_t { Undefined, Defined, Ignored, Common };
struct Symbol {
    const char *name;
    uint64_t value; // An offset in the image, or an address once resolved.
    uint64_t size;  // Common storage only, then stub address once resolved.
    uint32_t next;  // Hash chain.
    uint32_t slot;  // One past its place in the pointer table.
    uint32_t section; // Index into Program::all_sections for Defined symbols.
    uint8_t align;
    State state;
    bool weak, stub, external;
};

static uint64_t round_up(uint64_t n, uint64_t align) { return (n + align - 1) & ~(align - 1); }

class Program {
public:
    void read(Bytes bundle) {
        uint64_t at = 0;
        while (at < bundle.size) {
            if (bundle.size - at < 8) fail("truncated bundle");
            uint64_t n = bundle.get<uint64_t>(at);
            at += 8;
            if (n == 0 || n > bundle.size - at) fail("truncated bundle");
            if (count == capacity) {
                capacity = capacity ? capacity * 2 : 32;
                objects = static_cast<Object *>(realloc(objects, capacity * sizeof *objects));
                if (!objects) fail("out of memory");
            }
            objects[count] = {};
            objects[count].bytes = {bundle.data + at, (size_t)n};
            header(objects[count]);
            count++;
            at += n;
        }
        if (!count) fail("empty bundle");
    }

    int (*link())(int, char **) {
        // Reserve every table at once. A pointer to a symbol stays valid.
        size_t names = 1;
        for (unsigned i = 0; i < count; i++) names += objects[i].symtab.nsyms;
        symbols = static_cast<Symbol *>(malloc(names * sizeof(Symbol)));
        if (!symbols) fail("out of memory");
        symbols[0] = {};
        uint32_t *sym_slab = allocate<uint32_t>(names);
        size_t sym_pos = 0;
        symbol_count = 1; // Zero ends a hash chain.
        while (buckets < names) buckets *= 2;
        table = allocate<uint32_t>(buckets);
        for (unsigned i = 0; i < count; i++) {
            objects[i].symbols = sym_slab + sym_pos;
            sym_pos += objects[i].symtab.nsyms;
            read_symbols(objects[i]);
        }
        mark_phase(Slots);
        for (unsigned i = 0; i < count; i++) reserve_slots(objects[i]);
        mark_phase(Place);
        place();
        mark_phase(Resolve);
        resolve();
        mark_phase(Fill);
        for (unsigned i = 0; i < count; i++) fill(objects[i]);
        mark_phase(Protect);
        protect();
        for (uint32_t i = table[hash("_main") & (buckets - 1)]; i; i = symbols[i].next)
            if (strcmp(symbols[i].name, "_main") == 0 && symbols[i].state == Defined && !symbols[i].external)
                return reinterpret_cast<int (*)(int, char **)>(symbols[i].value);
        fail("cannot link: no definition of _main");
    }

private:
    Object *objects = nullptr;
    unsigned count = 0, capacity = 0;
    Section *all_sections = nullptr;
    uint32_t section_total = 0, section_cap = 0;
    Symbol *symbols = nullptr;
    uint32_t symbol_count = 0, *table = nullptr;
    size_t buckets = 64;
    uint32_t slots = 0, stubs = 0;
    uint64_t stub_start = 0, slot_start = 0, region_start[Regions + 1] = {};
    char *image = nullptr;

    static uint32_t hash(const char *s) {
        uint32_t h = 2166136261u;
        for (; *s; s++) h = (h ^ (unsigned char)*s) * 16777619u;
        return h ^ (h >> 15);
    }

    // Anything with a meaning that only a real image has must not be mapped
    // as plain data: an initializer that never runs would be a silent
    // difference. Unwind tables and debug information have no reader here.
    // Kern traps end the process, and its backtrace follows frame pointers.
    static int choose(const section_64 &h) {
        if (!strncmp(h.segname, "__DWARF", 16) ||
            (!strncmp(h.segname, "__TEXT", 16) && !strncmp(h.sectname, "__eh_frame", 16)) ||
            (!strncmp(h.segname, "__LD", 16) && !strncmp(h.sectname, "__compact_unwind", 16))) return -1;
        for (int i = 0; i < output_count; i++) {
            if (strncmp(h.segname, outputs[i].segment, 16) || strncmp(h.sectname, outputs[i].name, 16)) continue;
            uint32_t type = h.flags & SECTION_TYPE;
            bool fits = type == S_REGULAR || type == S_ZEROFILL || type == S_CSTRING_LITERALS ||
                type == S_4BYTE_LITERALS || type == S_8BYTE_LITERALS || type == S_16BYTE_LITERALS;
            if (i == thread_data_output) fits = type == S_THREAD_LOCAL_REGULAR;
            if (i == thread_bss_output) fits = type == S_THREAD_LOCAL_ZEROFILL;
            if (outputs[i].kind == Variables) fits = type == S_THREAD_LOCAL_VARIABLES;
            if (outputs[i].region == Code) fits = type == S_REGULAR;
            if (fits) return i;
        }
        char segment[17] = {}, name[17] = {};
        memcpy(segment, h.segname, 16);
        memcpy(name, h.sectname, 16);
        fail("unsupported section %s,%s", segment, name);
    }

    void header(Object &o) {
        if (o.bytes.size < sizeof(mach_header_64)) fail("unit%u is not an arm64 Mach-O object", count);
        auto h = o.bytes.get<mach_header_64>(0);
        if (h.magic != MH_MAGIC_64 || h.cputype != CPU_TYPE_ARM64 || h.filetype != MH_OBJECT)
            fail("unit%u is not an arm64 Mach-O object", count);
        uint64_t at = sizeof h;
        bool has_segment = false;
        for (uint32_t i = 0; i < h.ncmds; i++) {
            auto c = o.bytes.get<load_command>(at);
            if (c.cmdsize < sizeof c) fail("malformed load command");
            o.bytes.at(at, c.cmdsize);
            switch (c.cmd) {
            case LC_SEGMENT_64: {
                auto s = o.bytes.get<segment_command_64>(at);
                if (has_segment || s.nsects > 255 || sizeof s + s.nsects * sizeof(section_64) > c.cmdsize) fail("malformed segment");
                has_segment = true;
                if (section_total + s.nsects > section_cap) {
                    section_cap = section_cap ? section_cap * 2 : 256;
                    while (section_cap < section_total + s.nsects) section_cap *= 2;
                    all_sections = static_cast<Section *>(realloc(all_sections, section_cap * sizeof(Section)));
                    if (!all_sections) fail("out of memory");
                }
                o.section_base = section_total;
                o.section_count = s.nsects;
                section_total += s.nsects;
                const char *sp = o.bytes.data + at + sizeof s;
                for (uint32_t k = 0; k < s.nsects; k++) {
                    Section &d = all_sections[o.section_base + k];
                    d.offset = 0;
                    memcpy(&d.head, sp + k * sizeof(section_64), sizeof(section_64));
                    if (d.head.size == 0) { d.output = choose_empty(d.head); continue; }
                    d.output = choose(d.head);
                    if (d.output < 0) continue;
                    if (d.head.align > 14) fail("section alignment exceeds 16 KiB");
                    if (d.head.size > image_limit) fail("section too large");
                    if (!d.zero()) o.bytes.at(d.head.offset, d.head.size);
                    if (d.head.nreloc) o.bytes.at(d.head.reloff, (uint64_t)d.head.nreloc * sizeof(relocation_info));
                    if (d.zero() && d.head.nreloc) fail("relocation in zero-filled storage");
                }
                break;
            }
            case LC_SYMTAB:
                if (o.symtab.cmd) fail("two symbol tables");
                o.symtab = o.bytes.get<symtab_command>(at);
                o.bytes.at(o.symtab.symoff, (uint64_t)o.symtab.nsyms * sizeof(nlist_64));
                o.bytes.at(o.symtab.stroff, o.symtab.strsize);
                if (!o.symtab.strsize || o.bytes.data[o.symtab.stroff + (uint64_t)o.symtab.strsize - 1]) fail("malformed string table");
                break;
            // Hints, versions and a second view of the symbol table.
            case LC_DYSYMTAB: case LC_BUILD_VERSION: case LC_VERSION_MIN_MACOSX: case LC_DATA_IN_CODE:
            case LC_LINKER_OPTIMIZATION_HINT: case LC_LINKER_OPTION: break;
            default: fail("unsupported load command 0x%x", c.cmd);
            }
            at += c.cmdsize;
        }
    }

    // A label can mark an empty section. It then has no bytes to check.
    static int choose_empty(const section_64 &h) {
        for (int i = 0; i < output_count; i++)
            if (!strncmp(h.segname, outputs[i].segment, 16) && !strncmp(h.sectname, outputs[i].name, 16)) return i;
        return -1;
    }

    void read_symbols(Object &o) {
        const char *strings = o.bytes.data + o.symtab.stroff;
        const char *sym_base = o.bytes.data + o.symtab.symoff;
        Section *osects = all_sections + o.section_base;
        for (uint32_t i = 0; i < o.symtab.nsyms; i++) {
            nlist_64 n;
            memcpy(&n, sym_base + (uint64_t)i * sizeof(nlist_64), sizeof n);
            if (n.n_type & N_STAB) continue;
            if (n.n_un.n_strx >= o.symtab.strsize) fail("malformed symbol name");
            Symbol y = {};
            y.name = strings + n.n_un.n_strx;
            unsigned type = n.n_type & N_TYPE;
            if (type == N_SECT) {
                if (n.n_sect == 0 || n.n_sect > o.section_count) fail("malformed symbol %s", y.name);
                Section &s = osects[n.n_sect - 1];
                if (n.n_value < s.head.addr || n.n_value - s.head.addr > s.head.size) fail("malformed symbol %s", y.name);
                y.state = s.output < 0 ? Ignored : Defined;
                // Resolved in place(), when the section has an address.
                y.value = n.n_value - s.head.addr;
                y.section = o.section_base + (uint32_t)(n.n_sect - 1);
            } else if (type == N_UNDF && (n.n_type & N_EXT)) {
                y.weak = (n.n_desc & N_WEAK_REF) != 0;
                if (n.n_value) {
                    y.state = Common;
                    y.size = n.n_value;
                    y.align = GET_COMM_ALIGN(n.n_desc);
                    if (y.align > 14) fail("common alignment exceeds 16 KiB for %s", y.name);
                    if (y.size > image_limit) fail("common storage too large for %s", y.name);
                }
            } else fail("unsupported absolute symbol %s", y.name);
            if (!(n.n_type & N_EXT)) {
                symbols[symbol_count] = y;
                o.symbols[i] = symbol_count++;
                continue;
            }
            uint32_t *slot = &table[hash(y.name) & (buckets - 1)], found = *slot;
            while (found && strcmp(symbols[found].name, y.name)) found = symbols[found].next;
            if (!found) {
                y.next = *slot;
                symbols[symbol_count] = y;
                *slot = found = symbol_count++;
            } else if (y.state != Undefined) {
                // Kern and its C runtime define every name once.
                Symbol &old = symbols[found];
                if (old.state != Undefined) fail("duplicate symbol %s", y.name);
                y.next = old.next;
                old = y;
            } else if (symbols[found].state == Undefined && !y.weak) symbols[found].weak = false;
            o.symbols[i] = found;
        }
    }

    // A target outside the image is reached through a pointer. Count those
    // before the layout is fixed.
    void reserve_slots(Object &o) {
        Section *osects = all_sections + o.section_base;
        for (unsigned k = 0; k < o.section_count; k++) {
            Section &s = osects[k];
            if (s.output < 0 || !s.head.size || !s.head.nreloc) continue;
            const char *rbase = o.bytes.data + s.head.reloff;
            for (uint32_t i = 0; i < s.head.nreloc; i++) {
                relocation_info r;
                memcpy(&r, rbase + (uint64_t)i * sizeof(relocation_info), sizeof r);
                if (!r.r_extern) continue;
                bool branch = r.r_type == ARM64_RELOC_BRANCH26;
                bool got = r.r_type == ARM64_RELOC_GOT_LOAD_PAGE21 || r.r_type == ARM64_RELOC_TLVP_LOAD_PAGE21;
                if (!branch && !got) continue;
                Symbol &y = target(o, r);
                if (branch && y.state != Undefined) continue;
                if (!y.slot) y.slot = ++slots;
                if (branch && !y.stub) { y.stub = true; stubs++; }
            }
        }
    }

    Symbol &target(Object &o, const relocation_info &r) {
        if (r.r_symbolnum >= o.symtab.nsyms || !o.symbols[r.r_symbolnum]) fail("relocation without a symbol");
        return symbols[o.symbols[r.r_symbolnum]];
    }

    void place() {
        uint64_t at = 0;
        int region = Code;
        for (int k = 0; k < output_count; k++) {
            Output &out = outputs[k];
            while (region != out.region) { at = finish_region(region, at); region++; }
            uint64_t align = 1;
            if (out.kind == Template) align = k == thread_data_output ? template_align() : 1;
            for (uint32_t j = 0; j < section_total; j++) {
                Section &s = all_sections[j];
                if (s.output != k) continue;
                at = round_up(round_up(at, align), 1ull << s.head.align);
                align = 1;
                s.offset = at;
                if (!s.head.size) continue;
                if (!out.used) { out.start = at; out.used = true; }
                at += s.head.size;
                out.end = at;
                if (at > image_limit) fail("program too large");
            }
            if (k == common_output) {
                for (uint32_t i = 1; i < symbol_count; i++) {
                    Symbol &y = symbols[i];
                    if (y.state != Common) continue;
                    y.value = at = round_up(at, 1ull << y.align);
                    if (!out.used) { out.start = at; out.used = true; }
                    out.end = at += y.size;
                    if (at > image_limit) fail("program too large");
                }
            }
        }
        while (region != Regions) { at = finish_region(region, at); region++; }
        if (at > image_limit) fail("program too large");
        void *p = mmap(nullptr, at ? at : page, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON, -1, 0);
        if (p == MAP_FAILED) fail("cannot map the program: %s", strerror(errno));
        image = static_cast<char *>(p);
        Output &filled = outputs[thread_data_output], &zero = outputs[thread_bss_output];
        if (filled.used || zero.used) {
            uint64_t start = filled.used ? filled.start : zero.start;
            // Offsets within the template must keep each variable's alignment.
            start &= ~(uint64_t)(thread_align - 1);
            thread_source = image + start;
            thread_filled = filled.used ? filled.end - start : 0;
            thread_size = (zero.used ? zero.end : filled.end) - start;
        }
        // Give each local definition its final address.
        const uint64_t base = (uint64_t)image;
        for (uint32_t i = 1; i < symbol_count; i++) {
            Symbol &y = symbols[i];
            if (y.state == Defined) y.value += base + all_sections[y.section].offset;
        }
    }

    // Pointers and stubs share the protection of their region.
    uint64_t finish_region(int region, uint64_t at) {
        if (region == Code) { stub_start = at = round_up(at, 4); at += stubs * 12ull; }
        if (region == Fixed) { slot_start = at = round_up(at, 8); at += slots * 8ull; }
        return region_start[region + 1] = round_up(at, page);
    }

    uint64_t template_align() {
        for (uint32_t j = 0; j < section_total; j++) {
            Section &s = all_sections[j];
            if (s.output >= 0 && outputs[s.output].kind == Template && 1u << s.head.align > thread_align) thread_align = 1u << s.head.align;
        }
        return thread_align;
    }

    // ld defines section$start$SEG$SECT and section$end$SEG$SECT.
    uint64_t section_bound(const char *name) {
        bool start = !strncmp(name, "section$start$", 14);
        if (!start && strncmp(name, "section$end$", 12)) fail("malformed section bound %s", name);
        const char *segment = name + (start ? 14 : 12), *split = strchr(segment, '$');
        if (!split) fail("malformed section bound %s", name);
        for (Output &out : outputs)
            if (out.used && strlen(out.segment) == (size_t)(split - segment) && !strncmp(segment, out.segment, split - segment) &&
                !strcmp(split + 1, out.name)) return (uint64_t)image + (start ? out.start : out.end);
        fail("cannot link: no section for %s", name);
    }

    // The program sees libSystem, which holds everything -lm and -lpthread
    // name, and nothing of this process.
    void resolve() {
        void *library = dlopen("/usr/lib/libSystem.B.dylib", RTLD_LAZY | RTLD_LOCAL);
        if (!library) fail("cannot open libSystem");
        char missing[896] = {};
        uint32_t stub = 0;
        for (uint32_t i = 1; i < symbol_count; i++) {
            Symbol &y = symbols[i];
            if (y.state == Common) { y.value += (uint64_t)image; y.state = Defined; }
            if (y.state == Undefined) {
                y.external = true;
                if (!strncmp(y.name, "section$", 8)) y.value = section_bound(y.name);
                else if (!strcmp(y.name, "__tlv_bootstrap")) y.value = (uint64_t)&kern_jit_tlv;
                else {
                    void *p = y.name[0] == '_' ? dlsym(library, y.name + 1) : nullptr;
                    if (!p && !y.weak) {
                        size_t used = strlen(missing);
                        snprintf(missing + used, sizeof missing - used, "%s%s", used ? ", " : "", y.name);
                        continue;
                    }
                    y.value = (uint64_t)p;
                }
                y.state = Defined;
            }
            if (!y.slot) continue;
            if (y.state != Defined) fail("relocation into an ignored section for %s", y.name);
            uint64_t place = slot_address(y);
            memcpy((void *)place, &y.value, 8);
            if (!y.stub) continue;
            uint32_t code[3] = {0x90000010, 0xf9400210, 0xd61f0200}; // adrp x16; ldr x16, [x16]; br x16
            uint64_t from = (uint64_t)image + stub_start + 12ull * stub++;
            code[0] = page_immediate(code[0], place, from);
            code[1] |= (uint32_t)((place & 4095) >> 3) << 10;
            memcpy((void *)from, code, sizeof code);
            // Branches go to the stub. The pointer keeps the real address.
            y.size = from;
        }
        if (missing[0]) fail("cannot link: undefined symbols: %s", missing);
    }

    uint64_t slot_address(const Symbol &y) const { return (uint64_t)image + slot_start + 8ull * (y.slot - 1); }

    static uint32_t page_immediate(uint32_t code, uint64_t to, uint64_t from) {
        int64_t pages = ((int64_t)(to & ~4095ull) - (int64_t)(from & ~4095ull)) >> 12;
        if (pages < -(1 << 20) || pages >= 1 << 20) fail("page out of range");
        return code | ((uint32_t)pages & 3) << 29 | ((uint32_t)(pages >> 2) & 0x7ffff) << 5;
    }

    void fill(Object &o) {
        Section *osects = all_sections + o.section_base;
        for (unsigned k = 0; k < o.section_count; k++) {
            Section &s = osects[k];
            if (s.output < 0 || !s.head.size || s.zero()) continue;
            char *to = image + s.offset;
            memcpy(to, o.bytes.data + s.head.offset, s.head.size);
            Kind kind = outputs[s.output].kind;
            if (kind == Variables && (s.head.size % 24 || s.head.nreloc != s.head.size / 24 * 2)) fail("malformed thread-local descriptor");
            int64_t addend = 0;
            uint64_t minus = 0;
            bool paired = false, subtract = false;
            const char *rbase = o.bytes.data + s.head.reloff;
            for (uint32_t i = 0; i < s.head.nreloc; i++) {
                relocation_info r;
                memcpy(&r, rbase + (uint64_t)i * sizeof(relocation_info), sizeof r);
                if (r.r_address < 0) fail("unsupported scattered relocation");
                if (r.r_type == ARM64_RELOC_ADDEND) {
                    if (paired || subtract || i + 1 == s.head.nreloc) fail("malformed relocation pair");
                    addend = (int64_t)((uint64_t)r.r_symbolnum << 40) >> 40;
                    paired = true;
                    continue;
                }
                uint64_t width = 1ull << r.r_length;
                if (s.head.size < width || (uint64_t)r.r_address > s.head.size - width) fail("relocation outside its section");
                char *at = to + r.r_address;
                uint64_t from = (uint64_t)at, value;
                if (r.r_extern) {
                    Symbol &y = target(o, r);
                    if (y.state != Defined) fail("relocation into an ignored section from %s,%s", outputs[s.output].segment, outputs[s.output].name);
                    value = y.value;
                    if (r.r_type == ARM64_RELOC_BRANCH26 && y.stub) {
                        if (paired) fail("unsupported relocation pair");
                        value = y.size;
                    }
                    bool got = r.r_type == ARM64_RELOC_GOT_LOAD_PAGE21 || r.r_type == ARM64_RELOC_GOT_LOAD_PAGEOFF12 ||
                        r.r_type == ARM64_RELOC_TLVP_LOAD_PAGE21 || r.r_type == ARM64_RELOC_TLVP_LOAD_PAGEOFF12;
                    if (got) {
                        if (!y.slot || paired) fail("unsupported relocation pair");
                        value = slot_address(y);
                    }
                } else {
                    if (r.r_type != ARM64_RELOC_UNSIGNED || r.r_symbolnum == 0 || r.r_symbolnum > o.section_count) fail("unsupported section relocation");
                    Section &t = osects[r.r_symbolnum - 1];
                    if (t.output < 0) fail("relocation into an ignored section from %s,%s", outputs[s.output].segment, outputs[s.output].name);
                    // The bytes hold an address in the object. Rebase it.
                    value = (uint64_t)image + t.offset - t.head.addr;
                }
                if (r.r_type == ARM64_RELOC_SUBTRACTOR) {
                    if (paired || subtract || !r.r_extern || r.r_pcrel || r.r_length < 2 || i + 1 == s.head.nreloc) fail("malformed relocation pair");
                    relocation_info next;
                    memcpy(&next, rbase + (uint64_t)(i + 1) * sizeof(relocation_info), sizeof next);
                    if (next.r_type != ARM64_RELOC_UNSIGNED || next.r_address != r.r_address ||
                        next.r_length != r.r_length) fail("mismatched subtractor pair");
                    minus = value;
                    subtract = true;
                    continue;
                }
                if (r.r_type == ARM64_RELOC_UNSIGNED) {
                    if (r.r_pcrel || paired || r.r_length < 2 || (kind == Variables && (subtract || r.r_length != 3))) fail("unsupported pointer relocation");
                    if (r.r_length == 3) {
                        uint64_t old;
                        memcpy(&old, at, 8);
                        value = kind == Variables ? descriptor(o, s, r, old, value) : value + old - minus;
                        memcpy(at, &value, 8);
                    } else {
                        int32_t old;
                        memcpy(&old, at, 4);
                        int64_t difference = (int64_t)(value - minus) + old;
                        if (!subtract || difference != (int32_t)difference) fail("unsupported pointer relocation");
                        int32_t narrow = (int32_t)difference;
                        memcpy(at, &narrow, 4);
                    }
                    subtract = false;
                    minus = 0;
                    continue;
                }
                if (kind != Plain || r.r_length != 2 || r.r_address % 4) fail("malformed instruction relocation");
                uint32_t code;
                memcpy(&code, at, 4);
                value += (uint64_t)addend;
                addend = 0;
                paired = false;
                switch (r.r_type) {
                case ARM64_RELOC_BRANCH26: {
                    int64_t distance = (int64_t)(value - from);
                    if (!r.r_pcrel || (code & 0x7fffffff) != 0x14000000) fail("malformed branch");
                    if (distance % 4 || distance < -(1 << 27) || distance >= 1 << 27) fail("branch out of range");
                    code |= (uint32_t)(distance >> 2) & 0x3ffffff;
                    break;
                }
                case ARM64_RELOC_PAGE21: case ARM64_RELOC_GOT_LOAD_PAGE21: case ARM64_RELOC_TLVP_LOAD_PAGE21:
                    if (!r.r_pcrel || (code & 0xffffffe0) != 0x90000000) fail("malformed page address");
                    code = page_immediate(code, value, from);
                    break;
                case ARM64_RELOC_PAGEOFF12: case ARM64_RELOC_GOT_LOAD_PAGEOFF12: case ARM64_RELOC_TLVP_LOAD_PAGEOFF12: {
                    unsigned shift = 0;
                    if ((code & 0x3b000000) == 0x39000000) { // Load or store with a scaled offset.
                        shift = code >> 30;
                        if (shift == 0 && (code & 0x04800000) == 0x04800000) shift = 4;
                    } else if ((code & 0x7fc00000) != 0x11000000) fail("malformed page offset");
                    if (r.r_type != ARM64_RELOC_PAGEOFF12 && (code & 0xffc00000) != 0xf9400000) fail("malformed pointer load");
                    uint32_t low = value & 4095;
                    if (r.r_pcrel || (code & 0x3ffc00) || low & ((1u << shift) - 1)) fail("malformed page offset");
                    code |= low >> shift << 10;
                    break;
                }
                default: fail("unsupported relocation type %u", (unsigned)r.r_type);
                }
                memcpy(at, &code, 4);
            }
        }
    }

    // A descriptor is an entry, a key and the variable's address in the
    // template. Ours holds the offset instead. With two relocations per
    // descriptor and each word used once, none can keep dyld's entry.
    uint64_t descriptor(Object &o, Section &s, const relocation_info &r, uint64_t old, uint64_t value) {
        uint64_t key;
        unsigned word = r.r_address % 24;
        memcpy(&key, image + s.offset + r.r_address - word + 8, 8);
        // The key marks the words already seen. The entry never reads it.
        uint64_t mark = word == 0 ? 1 : 2;
        if ((word != 0 && word != 16) || key & mark) fail("malformed thread-local descriptor");
        key |= mark;
        memcpy(image + s.offset + r.r_address - word + 8, &key, 8);
        if (word == 0) {
            if (!r.r_extern || old || strcmp(target(o, r).name, "__tlv_bootstrap")) fail("malformed thread-local descriptor");
            return value;
        }
        uint64_t offset = value + old - (uint64_t)thread_source;
        if (!thread_source || offset > thread_size) fail("malformed thread-local descriptor");
        return offset;
    }

    void protect() {
        static const int access[Regions] = {PROT_READ | PROT_EXEC, PROT_READ, PROT_READ | PROT_WRITE};
        for (int i = 0; i < Data; i++) {
            uint64_t start = region_start[i], size = region_start[i + 1] - start;
            if (!size) continue;
            if (i == Code) sys_icache_invalidate(image + start, size);
            if (mprotect(image + start, size, access[i]) != 0) fail("cannot protect the program: %s", strerror(errno));
        }
    }
};

// The driver normally enforces the deadline. If it dies, an isolated
// test group cannot be left running forever. A kqueue would expose an
// extra descriptor to the guest. Most tests finish before the first wake.
static void watch_driver(pid_t parent) {
    if (parent <= 1 || getppid() != parent) fail("test driver exited");
    pthread_t watcher;
    int err = pthread_create(&watcher, nullptr, [](void *driver) -> void * {
        while (getppid() == (pid_t)(intptr_t)driver) usleep(100000);
        // setpgid succeeded before we started. Signal only our own group.
        kill(-getpid(), SIGKILL);
        _exit(125);
    }, (void *)(intptr_t)parent);
    if (err) fail("cannot start driver monitor: %s", strerror(err));
    pthread_detach(watcher);
}

// The first access on each thread. pthread frees the copy when it ends.
extern "C" char *kern_jit_tls_init(void) {
    char *p = static_cast<char *>(aligned_alloc(thread_align, round_up(thread_size ? thread_size : 1, thread_align)));
    if (!p || pthread_setspecific(thread_key, p) != 0) abort();
    memcpy(p, thread_source, thread_filled);
    memset(p + thread_filled, 0, thread_size - thread_filled);
    return kern_jit_tls = p;
}

static char *beside(const char *base, const char *suffix) {
    char *path = allocate<char>(strlen(base) + strlen(suffix) + 1);
    strcat(strcpy(path, base), suffix);
    return path;
}

// Read through EOF or the frame boundary, including on short pipe reads.
static size_t receive_frame(char *frame, size_t size) {
    size_t used = 0;
    while (used < size) {
        ssize_t n = read(STDIN_FILENO, frame + used, size - used);
        if (n < 0 && errno == EINTR) continue;
        if (n < 0) fail("cannot receive test request");
        if (!n) break;
        used += (size_t)n;
    }
    return used;
}

// ---- Linked test worker (KJS1) ----
//
// Link the bundle once, then fork one process per test or property case.
// The worker itself has one thread and never runs application code, so
// each fork starts from the state a fresh process has after linking: its
// own copy of the data, no thread-locals, no threads and no libSystem
// service already in use. It also gets its own process group, an empty
// stdin and no descriptors beyond the standard three.
//
// The driver writes commands to stdin. Integers are little-endian.
//
//   R ordinal:8 timeout:8 path:4 0:1 0:4 bytes   Run one test.
//   P ordinal:8 path:4 bytes      Fork a case that waits for its tape. Reply A.
//   G timeout:8 rearm:1 tape:4 bytes   Run it. Fork the next one if asked,
//                                 and reply A after the result.
//   C                             Discard the waiting case. Reply X.
//
// A result is the two output lengths, the supervisor's five status bytes,
// then the stdout head and the stderr tail. A process that never entered
// the test has no result. The worker then records the reason and ends.
// EOF ends the worker, and with it any running test.
namespace {

constexpr size_t capture_limit = 65536, path_limit = 4080, tape_limit = 65536;

// A page shared with the current child. It sets the first byte and unmaps
// the page right before the test, so application code cannot reach it.
static unsigned char *entered;
static pid_t worker;

// False on EOF before the first byte. A partial frame is an error.
static bool read_frame(int fd, void *buf, size_t n) {
    for (size_t used = 0; used < n;) {
        ssize_t r = read(fd, static_cast<char *>(buf) + used, n - used);
        if (r < 0 && errno == EINTR) continue;
        if (r == 0 && used == 0) return false;
        if (r <= 0) fail("cannot receive test request");
        used += (size_t)r;
    }
    return true;
}

// The rest of a command that has started.
template <typename T> static T read_field() {
    T value;
    if (!read_frame(STDIN_FILENO, &value, sizeof value)) fail("cannot receive test request");
    return value;
}

static void read_text(char *to, uint32_t n) {
    if (n && !read_frame(STDIN_FILENO, to, n)) fail("cannot receive test request");
    to[n] = 0;
}

static bool write_all(int fd, const void *buf, size_t n) {
    for (size_t used = 0; used < n;) {
        ssize_t w = write(fd, static_cast<const char *>(buf) + used, n - used);
        if (w < 0 && errno == EINTR) continue;
        if (w <= 0) return false;
        used += (size_t)w;
    }
    return true;
}

// The driver is gone if it cannot take a reply. Nobody needs a reason.
static void reply(const void *buf, size_t n) {
    if (!write_all(STDOUT_FILENO, buf, n)) _exit(125);
}

static int64_t monotonic_ms() {
    return (int64_t)(clock_gettime_nsec_np(CLOCK_MONOTONIC) / 1000000);
}

struct Capture {
    char head[capture_limit], tail[capture_limit];
    size_t out, err;
    bool truncated;

    // Chunks never exceed the limit.
    void add(int stream, const char *buf, size_t n) {
        if (stream) {
            size_t at = err % capture_limit, first = capture_limit - at < n ? capture_limit - at : n;
            memcpy(tail + at, buf, first);
            memcpy(tail, buf + first, n - first);
            err += n;
            return;
        }
        size_t first = capture_limit - out < n ? capture_limit - out : n;
        memcpy(head + out, buf, first);
        out += first;
        if (first < n) truncated = true;
    }
};

struct Child {
    pid_t pid = 0;
    int go = -1, pipes[2] = {-1, -1}; // stdout and stderr.
};

// The group first: a test may have started processes of its own. A child
// that has not made its group yet has none. Only the child makes it, since
// two concurrent setpgid calls for one process can fail with EPERM on macOS.
static int stop_child(pid_t pid) {
    int status = 0;
    kill(-pid, SIGKILL);
    kill(pid, SIGKILL);
    while (waitpid(pid, &status, 0) < 0 && errno == EINTR) {}
    return status;
}

// Everything that can fail happens before the test is marked as entered.
[[noreturn]] static void enter_test(int (*program)(int, char **), uint64_t ordinal, char *path, int go) {
    signal(SIGPIPE, SIG_DFL);
    if (thread_source && pthread_key_create(&thread_key, free) != 0) fail("cannot create a thread key");
    // The worker enforces the deadline. If it dies, so must the test.
    watch_driver(worker);
    char index[32];
    snprintf(index, sizeof index, "%llu", (unsigned long long)ordinal);
    char *args[4] = {path, const_cast<char *>("--kern-observed"), index, nullptr};
    if (go >= 0) {
        uint32_t size;
        if (!read_frame(go, &size, sizeof size)) _exit(0); // Cancelled.
        char *tape = allocate<char>((size_t)size + 1);
        if (size && !read_frame(go, tape, size)) fail("cannot receive test input");
        if (setenv("KERN_PROP_TAPE", tape, 1) != 0) fail("cannot set test input");
        free(tape);
        close(go);
    }
    __atomic_store_n(entered, 1, __ATOMIC_RELEASE);
    munmap(entered, page);
    errno = 0;
    exit(program(3, args));
}

static Child fork_test(int (*program)(int, char **), uint64_t ordinal, char *path, bool gated) {
    int in[2], out[2], err[2], go[2] = {-1, -1};
    if (pipe(in) || pipe(out) || pipe(err) || (gated && pipe(go))) fail("cannot create a test pipe: %s", strerror(errno));
    close(in[1]);
    pid_t pid = fork();
    if (pid < 0) fail("cannot fork a test: %s", strerror(errno));
    if (!pid) {
        if (setpgid(0, 0) != 0) fail("cannot isolate test: %s", strerror(errno));
        if (dup2(in[0], 0) < 0 || dup2(out[1], 1) < 0 || dup2(err[1], 2) < 0) fail("cannot redirect a test: %s", strerror(errno));
        for (int fd : {in[0], out[0], out[1], err[0], err[1]}) close(fd);
        if (gated) close(go[1]);
        enter_test(program, ordinal, path, go[0]);
    }
    for (int fd : {in[0], out[1], err[1]}) close(fd);
    if (gated) close(go[0]);
    return {pid, go[1], {out[0], err[0]}};
}

static void discard(Child &c) {
    if (!c.pid) return;
    for (int fd : {c.go, c.pipes[0], c.pipes[1]}) close(fd);
    while (waitpid(c.pid, nullptr, 0) < 0 && errno == EINTR) {}
    c = {};
}

// Follow one test to its exit or deadline, and send the result.
static void observe(Child &c, uint64_t seconds, Capture &log) {
    const int64_t end = monotonic_ms() + (int64_t)seconds * 1000;
    log.out = log.err = 0;
    log.truncated = false;
    auto broken = [&](const char *what) {
        int err = errno;
        stop_child(c.pid);
        fail("%s: %s", what, strerror(err));
    };
    // A new queue cannot deliver an event about an earlier child.
    int queue = kqueue();
    struct kevent change[3];
    for (int i = 0; i < 2; i++) EV_SET(&change[i], c.pipes[i], EVFILT_READ, EV_ADD, 0, 0, nullptr);
    // Edge-triggered, so unread input cannot hide or repeat itself.
    EV_SET(&change[2], STDIN_FILENO, EVFILT_READ, EV_ADD | EV_CLEAR, 0, 0, nullptr);
    if (queue < 0 || kevent(queue, change, 3, nullptr, 0, nullptr) != 0) broken("cannot watch a test");
    // This fails if the child has already exited. Then poll for it.
    EV_SET(&change[0], c.pid, EVFILT_PROC, EV_ADD | EV_ONESHOT, NOTE_EXIT, 0, nullptr);
    bool notified = kevent(queue, change, 1, nullptr, 0, nullptr) == 0, timed_out = false;
    static char buf[capture_limit];
    int status = 0;
    for (;;) {
        pid_t done = waitpid(c.pid, &status, WNOHANG);
        if (done == c.pid) break;
        if (done < 0 && errno != EINTR) broken("cannot wait for a test");
        int64_t left = end - monotonic_ms();
        if (left <= 0) {
            timed_out = true;
            status = stop_child(c.pid);
            break;
        }
        // The exit event can precede a waitable exit.
        if (!notified) left = 1;
        struct timespec wait = {left / 1000, left % 1000 * 1000000};
        struct kevent events[4];
        int n = kevent(queue, nullptr, 0, events, 4, &wait);
        if (n < 0 && errno != EINTR) broken("cannot watch a test");
        // One read per event. Endless output cannot postpone the deadline.
        for (int i = 0; i < n; i++) {
            if (events[i].filter == EVFILT_PROC) { notified = false; continue; }
            int fd = (int)events[i].ident;
            if (fd == STDIN_FILENO) {
                if (!(events[i].flags & EV_EOF)) continue;
                stop_child(c.pid); // The driver is gone.
                _exit(125);
            }
            ssize_t got = read(fd, buf, sizeof buf);
            if (got < 0 && errno != EINTR) broken("cannot read test output");
            if (got > 0) log.add(fd == c.pipes[1], buf, (size_t)got);
            if (got == 0) {
                EV_SET(&change[0], fd, EVFILT_READ, EV_DELETE, 0, 0, nullptr);
                if (kevent(queue, change, 1, nullptr, 0, nullptr) != 0) broken("cannot watch a test");
            }
        }
    }
    close(queue);
    // A descendant can keep writing. Take only what is in each pipe now.
    for (int i = 0; i < 2; i++) {
        int pending = 0;
        if (ioctl(c.pipes[i], FIONREAD, &pending) != 0) fail("cannot read test output: %s", strerror(errno));
        while (pending > 0) {
            ssize_t got = read(c.pipes[i], buf, (size_t)pending < sizeof buf ? (size_t)pending : sizeof buf);
            if (got < 0 && errno == EINTR) continue;
            if (got <= 0) fail("cannot read test output: %s", strerror(errno));
            log.add(i, buf, (size_t)got);
            pending -= (int)got;
        }
        close(c.pipes[i]);
    }
    c = {};
    if (!__atomic_load_n(entered, __ATOMIC_ACQUIRE))
        fail(timed_out ? "the --timeout deadline expired before the test started" : "a process ended before its test started");
    uint32_t tail = (uint32_t)(log.err < capture_limit ? log.err : capture_limit);
    uint32_t lengths[2] = {(uint32_t)log.out, tail};
    unsigned char header[13] = {};
    memcpy(header, lengths, sizeof lengths);
    header[8] = WIFEXITED(status) ? WEXITSTATUS(status) : 0;
    header[9] = WIFSIGNALED(status) ? WTERMSIG(status) : 0;
    header[10] = timed_out;
    header[11] = log.truncated;
    reply(header, sizeof header);
    reply(log.head, log.out);
    size_t split = log.err % capture_limit;
    if (log.err >= capture_limit) reply(log.tail + split, capture_limit - split);
    reply(log.tail, split);
}

[[noreturn]] static void serve(int (*program)(int, char **)) {
    signal(SIGPIPE, SIG_IGN);
    worker = getpid();
    void *shared = mmap(nullptr, page, PROT_READ | PROT_WRITE, MAP_SHARED | MAP_ANON, -1, 0);
    if (shared == MAP_FAILED) fail("out of memory");
    entered = static_cast<unsigned char *>(shared);
    Capture &log = *allocate<Capture>(1);
    char *path = allocate<char>(path_limit + 1), *tape = allocate<char>(tape_limit + 1);
    uint64_t ordinal = 0;
    Child waiting;
    // A failure belongs to the request's own path, which changes when an
    // unchanged program runs again. Nothing is recorded between requests.
    self = nullptr;
    auto read_path = [&] {
        uint32_t size = read_field<uint32_t>();
        if (!size || size > path_limit) fail("invalid test request");
        return size;
    };
    auto read_timeout = [] {
        uint64_t seconds = read_field<uint64_t>();
        if (seconds < 1 || seconds > 3600) fail("invalid test request");
        return seconds;
    };
    reply("KJS1", 4);
    char command;
    while (read_frame(STDIN_FILENO, &command, 1)) {
        switch (command) {
        case 'R': {
            discard(waiting);
            ordinal = read_field<uint64_t>();
            uint64_t seconds = read_timeout();
            uint32_t size = read_path();
            if (read_field<uint8_t>() || read_field<uint32_t>()) fail("invalid test request");
            read_text(path, size);
            self = path;
            *entered = 0;
            Child c = fork_test(program, ordinal, path, false);
            observe(c, seconds, log);
            break;
        }
        case 'P': {
            discard(waiting);
            ordinal = read_field<uint64_t>();
            read_text(path, read_path());
            self = path;
            waiting = fork_test(program, ordinal, path, true);
            reply("A", 1);
            break;
        }
        case 'G': {
            uint64_t seconds = read_timeout();
            bool rearm = read_field<uint8_t>() != 0;
            uint32_t size = read_field<uint32_t>();
            if (!waiting.pid || size > tape_limit) fail("invalid test request");
            read_text(tape, size);
            *entered = 0;
            if (!write_all(waiting.go, &size, sizeof size) || !write_all(waiting.go, tape, size))
                fail("a process ended before its test started");
            close(waiting.go);
            observe(waiting, seconds, log);
            if (rearm) {
                waiting = fork_test(program, ordinal, path, true);
                reply("A", 1);
            }
            break;
        }
        case 'C':
            discard(waiting);
            reply("X", 1);
            break;
        default: fail("invalid test request");
        }
    }
    // EOF reaches a waiting case too. It exits without running.
    _exit(0);
}

} // namespace

int main(int argc, char **argv) {
    const pid_t parent = getppid();
    uint32_t size = 0;
    _NSGetExecutablePath(nullptr, &size);
    char *path = allocate<char>(size + 1);
    if (_NSGetExecutablePath(path, &size) != 0) fail("cannot find the executable path");
    if (path[0] != '/') fail("Kern starts this helper by its absolute path");
    const char *runner = getenv("KERN_DEV_JIT");
    const char *warm = getenv("KERN_DEV_JIT_PREWARM");
    bool standby = argc == 2 && !strcmp(argv[1], "--kern-standby") && warm && !strcmp(warm, "1") &&
                   runner && !strcmp(runner, argv[0]) && !strcmp(runner, path);
    bool supervisor = argc == 2 && !strcmp(argv[1], "--kern-jit-supervisor");
    bool prepare = false;
    char *args[4] = {};
    char index[32];
    if (standby) {
        // Ordinary requests end with EOF. A high-bit length instead asks
        // for a speculative link, followed by a separate dispatch byte.
        // Bit 62 upgrades a standby into a linked-fork test worker.
        // No guest executes until its complete request and EOF arrive.
        if (write(STDOUT_FILENO, "1", 1) != 1) return 125;
        char frame[4097];
        size_t used = receive_frame(frame, 16);
        if (!used) return 0;
        if (used != 16) fail("invalid test request");
        uint64_t length;
        memcpy(&length, frame + 8, 8);
        // An old runner rejects these flags, including on cancellation.
        constexpr uint64_t speculative = UINT64_C(1) << 63;
        constexpr uint64_t supervisor_flag = UINT64_C(1) << 62;
        prepare = (length & speculative) != 0;
        supervisor = (length & supervisor_flag) != 0;
        if (prepare && supervisor) fail("invalid test request");
        length &= ~(speculative | supervisor_flag);
        bool keep_open = prepare || supervisor;
        if (!length || length > 4080 ||
            receive_frame(frame + 16, length + (keep_open ? 0 : 1)) != length ||
            frame[16] != '/' || memchr(frame + 16, 0, length))
            fail("invalid test request");
        used += length;
        uint64_t ordinal;
        memcpy(&ordinal, frame, 8);
        snprintf(index, sizeof index, "%llu", (unsigned long long)ordinal);
        frame[used] = 0;
        path = strdup(frame + 16);
        if (!path) fail("out of memory");
        args[0] = path;
        args[1] = const_cast<char *>("--kern-observed");
        args[2] = index;
        argv = args;
        argc = 3;
    }
#ifdef KERN_JIT_PROFILE
    // Phases are measured per test process. Decline like an older helper.
    if (supervisor) return 2;
#endif
    // Only committed cases can publish a failure for this suite.
    // Confirm protocol support before potentially expensive linking.
    if (prepare && write(STDOUT_FILENO, "P", 1) != 1) return 125;
    if (!prepare) self = path;
    mark_phase(Map);
    Bytes bundle = read_bundle(beside(path, ".objects"));
    mark_phase(Parse);
    bool testing = bundle.size >= 9 && !memcmp(bundle.data, "KERNTST1\n", 9);
    if ((standby || supervisor) && !testing) fail("expected a test bundle");
    if (!testing && (bundle.size < 9 || memcmp(bundle.data, "KERNJIT1\n", 9))) fail("not a Kern object bundle");
    Program &linker = *new (allocate<Program>(1)) Program;
    linker.read({bundle.data + 9, bundle.size - 9});
    mark_phase(Symbols);
    int (*program)(int, char **) = linker.link();
    mark_phase(Monitor);
    if (supervisor) serve(program);
    if (thread_source && pthread_key_create(&thread_key, free) != 0) fail("cannot create a thread key");
    if (prepare) {
        if (write(STDOUT_FILENO, "2", 1) != 1) return 125;
        char commit[2];
        size_t n = receive_frame(commit, sizeof commit);
        if (!n) return 0;
        if (n != 1 || commit[0] != 'G') fail("invalid test dispatch");
        self = path;
    }
    if (testing) {
        static const char ready[] = "kern-test-ready\n";
        if (argc == 3 && strcmp(argv[1], "--kern-observed") == 0) {
            if (setpgid(0, 0) != 0) fail("cannot isolate test: %s", strerror(errno));
            watch_driver(parent);
            mark_phase(Ready);
            if (write(STDERR_FILENO, ready, sizeof ready - 1) != (ssize_t)(sizeof ready - 1))
                fail("cannot start a test: %s", strerror(errno));
            if (!prepare) report_phases(standby);
        }
    } else {
        int fd = open(beside(path, ".entered"), O_WRONLY | O_CREAT | O_NOFOLLOW | O_CLOEXEC, 0600);
        if (fd < 0) fail("cannot record the start: %s", strerror(errno));
        close(fd);
    }
    errno = 0;
    exit(program(argc, argv));
}
