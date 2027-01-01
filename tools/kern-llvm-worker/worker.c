// kern-llvm-worker: an optional process that turns Kern's debug LLVM IR
// into object files without starting Clang for each one.
//
// Usage: kern-llvm-worker <target-triple>
// Or: kern-llvm-worker --batch <target-triple> <input> <output> ...
// Batch mode accepts 2..16 independent jobs, replies KERNBATCH1 on
// success and exits. Only the persistent mode reads the stdin protocol.
//
// stdin:  "KERNLLVM2\n" once, then per request the input .ll path and the
//         output .o path, each as "<decimal byte length>\n<path bytes>".
// stdout: one byte per request, '1' for a written object or '0' for a
//         failed compile. There is no banner and no reply to the header.
// stderr: human-readable reasons for failures.
//
// EOF between requests exits 0. Malformed input exits 2, since the stream
// cannot be resynchronized. LLVM aborts the process on some internal
// errors, so a caller must treat EOF in place of a reply as a failure and
// fall back to Clang.
#include <errno.h>
#include <fcntl.h>
#include <pthread.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#ifdef __APPLE__
#include <sys/sysctl.h>
#endif

#include <llvm-c/Analysis.h>
#include <llvm-c/Core.h>
#include <llvm-c/Support.h>
#include <llvm-c/Error.h>
#include <llvm-c/Transforms/PassBuilder.h>
#include <llvm-c/IRReader.h>
#include <llvm-c/Target.h>
#include <llvm-c/TargetMachine.h>
#include <llvm/Config/llvm-config.h>

#if LLVM_VERSION_MAJOR < 18
#error "kern-llvm-worker needs LLVM 18 or newer"
#endif

#define HEADER "KERNLLVM2\n"
#define MAX_PATH_BYTES 65536u

typedef struct {
    LLVMTargetRef target;
    char *triple;       // what LLVM compiles for, with a macOS version
    char *module_triple; // comparable form, see comparable_triple
    const char *cpu;
    // Kept between requests, because each new machine rebuilds its subtarget
    // tables. A failed request drops it. May be NULL.
    LLVMTargetMachineRef machine;
} Config;

// What one request leaves to free. The caller frees it after replying, so
// nobody waits for the teardown.
typedef struct {
    LLVMContextRef ctx;
    LLVMModuleRef module;
    LLVMMemoryBufferRef object;
    bool failed; // an error diagnostic was reported
} Unit;

static void complain(const char *what, const char *detail) {
    fprintf(stderr, "kern-llvm-worker: %s%s%s\n", what, detail ? ": " : "", detail ? detail : "");
}

// Takes ownership of an LLVM message.
static void complain_llvm(const char *what, char *message) {
    complain(what, message);
    if (message) LLVMDisposeMessage(message);
}

static _Noreturn void protocol_error(const char *what) {
    complain("protocol error", what);
    exit(2);
}

static void *must(void *p) {
    if (!p) { complain("out of memory", NULL); exit(2); }
    return p;
}

// ---- Target ----

// Normalized, with arm64 spelled aarch64 and no OS version: Kern writes
// aarch64-apple-macosx where Clang would write arm64-apple-macosx27.2.0.
static char *comparable_triple(const char *triple) {
    char *norm = LLVMNormalizeTargetTriple(triple);
    const char *arch = "", *rest = norm;
    if (strncmp(norm, "arm64-", 6) == 0) { arch = "aarch64-"; rest = norm + 6; }
    size_t size = strlen(arch) + strlen(rest) + 1;
    char *out = must(malloc(size));
    snprintf(out, size, "%s%s", arch, rest);
    LLVMDisposeMessage(norm);
    size_t n = strlen(out);
    while (n > 0 && strchr("0123456789.", out[n - 1])) out[--n] = 0;
    return out;
}

#ifdef __APPLE__
static bool ends_with(const char *s, const char *suffix) {
    size_t n = strlen(s), m = strlen(suffix);
    return n >= m && strcmp(s + n - m, suffix) == 0;
}
#endif

// An unversioned macOS triple yields an object without a platform load
// command. Clang fills in the version; so must we.
static char *versioned_triple(const char *triple) {
    char version[64] = "";
#ifdef __APPLE__
    if (ends_with(triple, "-apple-macosx") || ends_with(triple, "-apple-macos")) {
        const char *env = getenv("MACOSX_DEPLOYMENT_TARGET");
        if (env && *env) {
            if (strlen(env) >= sizeof version || strspn(env, "0123456789.") != strlen(env)) {
                complain("invalid MACOSX_DEPLOYMENT_TARGET", env);
                exit(2);
            }
            strcpy(version, env);
        } else {
            size_t size = sizeof version;
            if (sysctlbyname("kern.osproductversion", version, &size, NULL, 0) != 0) {
                complain("cannot read the macOS version", strerror(errno));
                exit(2);
            }
            // Keep major.minor: SDK versions, which Clang uses, have no
            // patch level, and ld warns about objects newer than the link.
            char *dot = strchr(version, '.');
            if (dot && (dot = strchr(dot + 1, '.'))) *dot = 0;
        }
    }
#endif
    size_t size = strlen(triple) + strlen(version) + 1;
    char *out = must(malloc(size));
    snprintf(out, size, "%s%s", triple, version);
    return out;
}

static LLVMTargetMachineRef new_machine(const Config *cfg) {
    return LLVMCreateTargetMachine(cfg->target, cfg->triple, cfg->cpu, "", LLVMCodeGenLevelNone,
                                   LLVMRelocPIC, LLVMCodeModelDefault);
}

static void configure(Config *cfg, const char *triple) {
    if (LLVMInitializeNativeTarget() || LLVMInitializeNativeAsmPrinter() || LLVMInitializeNativeAsmParser()) {
        complain("this LLVM has no native target", NULL);
        exit(2);
    }
    // Match the Darwin arm64 debug driver even when a single function
    // would otherwise fall back from GlobalISel to SelectionDAG.
    if (strcmp(triple, "aarch64-apple-macosx") == 0) {
        const char *args[] = {"kern-llvm-worker", "-global-isel=0"};
        LLVMParseCommandLineOptions(2, args, NULL);
    }
    cfg->triple = versioned_triple(triple);
    cfg->module_triple = comparable_triple(triple);
    // Clang's baselines, not the host CPU, so objects match its output.
    if (strncmp(cfg->module_triple, "x86_64-", 7) == 0) cfg->cpu = "x86-64";
    else if (strstr(cfg->module_triple, "-apple-")) cfg->cpu = "apple-m1";
    else cfg->cpu = "generic";
    char *message = NULL;
    if (LLVMGetTargetFromTriple(cfg->triple, &cfg->target, &message)) {
        complain_llvm("unsupported target", message);
        exit(2);
    }
    cfg->machine = new_machine(cfg);
    if (!cfg->machine) { complain("cannot create a target machine for", triple); exit(2); }
}

// ---- Compilation ----

// Without a handler LLVM exits the process on an error diagnostic.
static void on_diagnostic(LLVMDiagnosticInfoRef info, void *failed) {
    LLVMDiagnosticSeverity severity = LLVMGetDiagInfoSeverity(info);
    if (severity == LLVMDSError) *(bool *)failed = true;
    else if (severity != LLVMDSWarning) return;
    complain_llvm(severity == LLVMDSError ? "error" : "warning", LLVMGetDiagInfoDescription(info));
}

static void keep_frame_pointers(LLVMContextRef ctx, LLVMModuleRef module) {
    static const char key[] = "frame-pointer";
    LLVMAttributeRef all = LLVMCreateStringAttribute(ctx, key, sizeof key - 1, "all", 3);
    for (LLVMValueRef f = LLVMGetFirstFunction(module); f; f = LLVMGetNextFunction(f)) {
        if (!LLVMIsDeclaration(f)) LLVMAddAttributeAtIndex(f, LLVMAttributeFunctionIndex, all);
    }
}

static bool triple_matches(const Config *cfg, LLVMModuleRef module) {
    char *actual = comparable_triple(LLVMGetTarget(module));
    bool same = strcmp(actual, cfg->module_triple) == 0;
    if (!same) complain("module is for another target", *actual ? actual : "(no triple)");
    free(actual);
    return same;
}

static bool write_object(const char *path, LLVMMemoryBufferRef object) {
    const char *data = LLVMGetBufferStart(object);
    size_t left = LLVMGetBufferSize(object);
    int fd = open(path, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0666);
    if (fd < 0) { complain(path, strerror(errno)); return false; }
    int err = 0;
    while (left > 0) {
        ssize_t n = write(fd, data, left);
        if (n < 0) {
            if (errno == EINTR) continue;
            err = errno;
            break;
        }
        data += n;
        left -= (size_t)n;
    }
    if (close(fd) != 0 && !err) err = errno;
    if (err) { complain(path, strerror(err)); unlink(path); }
    return !err;
}

static bool parse(LLVMContextRef ctx, const char *path, LLVMModuleRef *module) {
    char *message = NULL;
    LLVMMemoryBufferRef text = NULL;
    if (LLVMCreateMemoryBufferWithContentsOfFile(path, &text, &message)) {
        complain_llvm(path, message);
        return false;
    }
#if LLVM_VERSION_MAJOR >= 23
    LLVMBool bad = LLVMParseIRInContext2(ctx, text, module, &message);
    LLVMDisposeMemoryBuffer(text);
#else
    LLVMBool bad = LLVMParseIRInContext(ctx, text, module, &message); // consumes text
#endif
    if (bad) { complain_llvm("invalid IR", message); return false; }
    return true;
}

static bool emit(Config *cfg, Unit *unit, const char *output) {
    LLVMModuleRef module = unit->module;
    if (!triple_matches(cfg, module)) return false;
    if (!cfg->machine) cfg->machine = new_machine(cfg);
    LLVMTargetMachineRef machine = cfg->machine;
    if (!machine) { complain("cannot create a target machine", NULL); return false; }
    LLVMSetTarget(module, cfg->triple);
    LLVMTargetDataRef layout = LLVMCreateTargetDataLayout(machine);
    LLVMSetModuleDataLayout(module, layout);
    LLVMDisposeTargetData(layout);
    keep_frame_pointers(unit->ctx, module);

    bool ok = false;
    char *message = NULL;
    if (LLVMVerifyModule(module, LLVMReturnStatusAction, &message)) {
        complain("invalid module", message);
    } else {
        // The verifier may set an empty message on success.
        if (message) LLVMDisposeMessage(message);
        message = NULL;
        // Each debug unit includes internal aggregate helpers for the module.
        // Verify all bodies first, then skip codegen for unreachable helpers.
        LLVMPassBuilderOptionsRef options = LLVMCreatePassBuilderOptions();
        LLVMErrorRef error = LLVMRunPasses(module, "globaldce", machine, options);
        LLVMDisposePassBuilderOptions(options);
        if (error) {
            char *detail = LLVMGetErrorMessage(error);
            complain("cannot discard unused helpers", detail);
            LLVMDisposeErrorMessage(detail);
        } else if (LLVMTargetMachineEmitToMemoryBuffer(machine, module, LLVMObjectFile, &message, &unit->object)) {
            complain("cannot emit an object", message);
        } else {
            ok = !unit->failed && write_object(output, unit->object);
        }
    }
    if (message) LLVMDisposeMessage(message);
    return ok;
}

// The unit must outlive the call: its context reports diagnostics to it.
static bool compile(Config *cfg, Unit *unit, const char *input, const char *output) {
    if (input[0] != '/' || output[0] != '/') {
        complain("paths must be absolute", input[0] != '/' ? input : output);
        return false;
    }
    unit->ctx = LLVMContextCreate();
    LLVMContextSetDiagnosticHandler(unit->ctx, on_diagnostic, &unit->failed);
    return parse(unit->ctx, input, &unit->module) && emit(cfg, unit, output);
}

static void dispose_unit(Unit *unit) {
    if (unit->object) LLVMDisposeMemoryBuffer(unit->object);
    if (unit->module) LLVMDisposeModule(unit->module);
    if (unit->ctx) LLVMContextDispose(unit->ctx);
}

// ---- Protocol ----

// Returns NULL on EOF before the first byte, which only the first path of
// a request may see.
static char *read_path(bool eof_allowed) {
    size_t size = 0;
    int digits = 0, c;
    while ((c = getchar()) != '\n') {
        if (c == EOF && digits == 0 && eof_allowed && !ferror(stdin)) return NULL;
        if (c < '0' || c > '9') protocol_error(c == EOF ? "truncated length" : "expected a decimal length");
        size = size * 10 + (size_t)(c - '0');
        digits++;
        if (size > MAX_PATH_BYTES) protocol_error("path too long");
    }
    if (size == 0) protocol_error("empty path");
    char *path = must(malloc(size + 1));
    if (fread(path, 1, size, stdin) != size) protocol_error("truncated path");
    if (memchr(path, 0, size)) protocol_error("NUL in path");
    path[size] = 0;
    return path;
}

// One process shares the LLVM library and native target registration.
// Each thread owns its context, module, diagnostics and target machine.
typedef struct {
    Config cfg;
    const char *input, *output;
    bool ok;
} Job;

static void *compile_job(void *arg) {
    Job *job = arg;
    Unit unit = {0};
    job->ok = compile(&job->cfg, &unit, job->input, job->output);
    dispose_unit(&unit);
    if (job->cfg.machine) LLVMDisposeTargetMachine(job->cfg.machine);
    return NULL;
}

static int batch(int argc, char **argv) {
    if (argc < 7 || argc > 35 || argc % 2 == 0 || !LLVMIsMultithreaded()) return 2;
    // The driver blocks on pipe EOF just as it does for Clang. Bound the
    // one-shot helper itself without polling for exit in the driver.
    alarm(15);
    int count = (argc - 3) / 2;
    Config cfg = {0};
    configure(&cfg, argv[2]);
    Job jobs[16];
    pthread_t threads[16];
    for (int i = 0; i < count; ++i) {
        jobs[i] = (Job){cfg, argv[3 + 2*i], argv[4 + 2*i], false};
        if (i != 0) jobs[i].cfg.machine = NULL;
    }
    int started = 1;
    while (started < count) {
        if (pthread_create(&threads[started], NULL, compile_job, &jobs[started])) break;
        ++started;
    }
    compile_job(&jobs[0]);
    bool ok = started == count && jobs[0].ok;
    for (int i = 1; i < started; ++i) {
        if (pthread_join(threads[i], NULL)) _Exit(1);
        if (!jobs[i].ok) ok = false;
    }
    if (!ok) return 1;
    puts("KERNBATCH1");
    return 0;
}

int main(int argc, char **argv) {
    if (argc > 1 && strcmp(argv[1], "--batch") == 0) return batch(argc, argv);
    if (argc != 2) {
        fprintf(stderr, "usage: %s <target-triple>\n", argc > 0 ? argv[0] : "kern-llvm-worker");
        return 2;
    }
    // Keep replies on a private descriptor so nothing LLVM prints to
    // stdout can be read as one.
    int replies = dup(STDOUT_FILENO);
    if (replies < 0 || dup2(STDERR_FILENO, STDOUT_FILENO) < 0) {
        complain("cannot set up stdout", strerror(errno));
        return 2;
    }
    Config cfg = {0};
    configure(&cfg, argv[1]);

    char header[sizeof HEADER - 1];
    size_t got = fread(header, 1, sizeof header, stdin);
    if (got == 0 && feof(stdin)) return 0;
    if (got != sizeof header || memcmp(header, HEADER, sizeof header) != 0) protocol_error("bad header");

    char *input;
    while ((input = read_path(true))) {
        char *output = read_path(false);
        Unit unit = {0};
        char reply = compile(&cfg, &unit, input, output) ? '1' : '0';
        free(input);
        free(output);
        ssize_t n;
        do n = write(replies, &reply, 1); while (n < 0 && errno == EINTR);
        if (n != 1) { complain("cannot reply", strerror(errno)); return 2; }
        dispose_unit(&unit);
        if (reply == '0' && cfg.machine) {
            LLVMDisposeTargetMachine(cfg.machine);
            cfg.machine = NULL;
        }
    }
    return 0;
}
