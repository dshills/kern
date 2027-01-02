// kern-llvm-worker: an optional process that turns Kern's debug LLVM IR
// into object files without starting Clang for each one.
//
// Usage: kern-llvm-worker <target-triple>
// Or: kern-llvm-worker --batch <target-triple> <input> <output> ...
// Batch mode accepts 2..16 independent jobs, replies KERNBATCH1 on
// success and exits. Only the persistent mode reads the stdin protocol.
// Or: kern-llvm-worker --batch-release <triple> <cpu> <features> <input> <output> ...
// Optimized code for Apple silicon and Linux x86-64, see the Release
// section. Same job limits, replies KERNRELEASE1 on success. Callers must
// also require an empty stderr, since LLVM prints some warnings itself.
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
#elif defined(KERN_LINUX_RELEASE)
#include <sys/single_threaded.h>
#endif
#if defined(__APPLE__) || defined(KERN_LINUX_RELEASE)
#include <signal.h>
#include <sys/time.h>
#include <sys/wait.h>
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

// Only opt in where we have compared object bytes against Clang.
#ifdef KERN_LINUX_RELEASE
#if !defined(__linux__) || !defined(__x86_64__) || LLVM_VERSION_MAJOR != 18 || LLVM_VERSION_MINOR != 1 || LLVM_VERSION_PATCH != 3
#error "Linux release batches require x86-64 Linux with LLVM 18.1.3"
#endif
extern void enable_addr(LLVMTargetMachineRef machine);
#define RELEASE_BATCH 1
#elif defined(__APPLE__) && defined(__aarch64__) && LLVM_VERSION_MAJOR == 23
#define RELEASE_BATCH 1
#else
#define RELEASE_BATCH 0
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
    bool optimize_dev;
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
        // Keep function boundaries and the ordinary debug pipeline for
        // modules carrying source-level debug info. Never enable fast math.
        const char *passes = "globaldce";
        if (cfg->optimize_dev && !LLVMGetNamedMetadataNumOperands(module, "llvm.dbg.cu")) {
            passes = "globaldce,function(sroa,early-cse,instcombine<no-verify-fixpoint>,simplifycfg)";
        }
        LLVMErrorRef error = LLVMRunPasses(module, passes, machine, options);
        LLVMDisposePassBuilderOptions(options);
        if (error) {
            char *detail = LLVMGetErrorMessage(error);
            complain("cannot run debug passes", detail);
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

// ---- Release ----

#if RELEASE_BATCH
// Load LLVM once, then fork a child per unit. Threads would share the
// load too, but contend for the allocator on large units. A child that
// crashes or exits inside LLVM cannot take the others with it.

#define RELEASE_REPLY "KERNRELEASE1\n"
#define RELEASE_SECONDS 120 // Only bounds a hang. Large units take seconds.

typedef struct {
    const char *triple, *features;
    char *module_triple;
    LLVMTargetMachineRef machine; // created once, each child has its copy
} Release;

#ifdef __APPLE__
// Exactly arm64-apple-macosx<major>.<minor>.<patch>.
static bool release_triple(const char *triple) {
    static const char prefix[] = "arm64-apple-macosx";
    if (strncmp(triple, prefix, sizeof prefix - 1) != 0) return false;
    const char *s = triple + sizeof prefix - 1;
    for (int part = 0; part < 3; ++part) {
        if (part > 0 && *s++ != '.') return false;
        size_t digits = strspn(s, "0123456789");
        if (digits == 0 || digits > 4) return false;
        s += digits;
    }
    return *s == 0;
}

// Only enabled features, as in "+aes,+neon". LLVM reports unknown names.
static bool release_features(const char *s) {
    while (*s == '+') {
        size_t n = strspn(++s, "abcdefghijklmnopqrstuvwxyz0123456789.-");
        if (n == 0) return false;
        s += n;
        if (*s == 0) return true;
        if (*s++ != ',') return false;
    }
    return false;
}

#endif

// Each output must be private to its job. The parent deletes them all
// when any job fails.
static bool release_paths(int count, char **paths) {
    for (int i = 0; i < 2 * count; ++i) {
        if (paths[i][0] != '/') { complain("paths must be absolute", paths[i]); return false; }
        for (int out = 1; out < 2 * count; out += 2) {
            if (out != i && strcmp(paths[i], paths[out]) == 0) {
                complain("output path is used twice", paths[i]);
                return false;
            }
        }
    }
    return true;
}

// The caller discards objects that came with a warning, so a warning fails.
static void on_release_diagnostic(LLVMDiagnosticInfoRef info, void *failed) {
    LLVMDiagnosticSeverity severity = LLVMGetDiagInfoSeverity(info);
    if (severity != LLVMDSError && severity != LLVMDSWarning) return;
    *(bool *)failed = true;
    on_diagnostic(info, failed);
}

// Same steps as clang -O2 on an IR file. Kern has validated the module and
// Clang skips LLVM's verifier, so this does too.
static bool compile_release(const Release *cfg, const char *input, const char *output) {
    // Nothing is freed: the process ends right after this.
    Unit unit = {0};
    unit.ctx = LLVMContextCreate();
    LLVMContextSetDiagnosticHandler(unit.ctx, on_release_diagnostic, &unit.failed);
    if (!parse(unit.ctx, input, &unit.module)) return false;
    // The text parser needs names. The passes do not.
    LLVMContextSetDiscardValueNames(unit.ctx, 1);

    Config target = {.module_triple = cfg->module_triple};
    if (!triple_matches(&target, unit.module)) return false;
    if (*LLVMGetDataLayoutStr(unit.module)) {
        complain("module sets its own data layout", input);
        return false;
    }
    LLVMSetTarget(unit.module, cfg->triple);
    LLVMSetModuleDataLayout(unit.module, LLVMCreateTargetDataLayout(cfg->machine));

    // Clang turns these on at -O2. The C API leaves the vectorizers off.
    LLVMPassBuilderOptionsRef options = LLVMCreatePassBuilderOptions();
    LLVMPassBuilderOptionsSetLoopInterleaving(options, 1);
    LLVMPassBuilderOptionsSetLoopVectorization(options, 1);
    LLVMPassBuilderOptionsSetSLPVectorization(options, 1);
    LLVMPassBuilderOptionsSetLoopUnrolling(options, 1);
    LLVMErrorRef error = LLVMRunPasses(unit.module, "default<O2>", cfg->machine, options);
    if (error) { complain("cannot optimize", LLVMGetErrorMessage(error)); return false; }
    if (unit.failed) return false;

    char *message = NULL;
    if (LLVMTargetMachineEmitToMemoryBuffer(cfg->machine, unit.module, LLVMObjectFile, &message, &unit.object)) {
        complain("cannot emit an object", message);
        return false;
    }
    return !unit.failed && write_object(output, unit.object);
}

// Darwin cannot signal a child when its parent dies. Without this check,
// killing the batch would leave up to 16 jobs compiling for nobody.
static pid_t release_parent;

static void on_release_tick(int sig) {
    (void)sig;
    if (getppid() != release_parent) _exit(1);
}

static _Noreturn void release_child(const Release *cfg, const char *input, const char *output) {
    struct sigaction action = {.sa_handler = on_release_tick, .sa_flags = SA_RESTART};
    sigemptyset(&action.sa_mask);
    struct itimerval tick = {{0, 100000}, {0, 100000}};
    if (sigaction(SIGALRM, &action, NULL) || setitimer(ITIMER_REAL, &tick, NULL)) {
        complain("cannot watch the parent", strerror(errno));
        _exit(1);
    }
    // Skip exit handlers and static destructors, which belong to the parent.
    _exit(compile_release(cfg, input, output) ? 0 : 1);
}

static void kill_jobs(const pid_t *jobs, int count) {
    for (int i = 0; i < count; ++i) {
        if (jobs[i] > 0) kill(jobs[i], SIGKILL);
    }
}

// Returns with every child reaped.
static bool run_release(const Release *cfg, int count, char **paths) {
    pid_t jobs[16];
    int started = 0, running = 0;
    bool ok = true;
    for (; started < count; ++started, ++running) {
        pid_t pid = fork();
        if (pid == 0) release_child(cfg, paths[2 * started], paths[2 * started + 1]);
        if (pid < 0) {
            complain("cannot fork", strerror(errno));
            ok = false;
            kill_jobs(jobs, started);
            break;
        }
        jobs[started] = pid;
    }
    while (running > 0) {
        int status;
        pid_t pid = waitpid(-1, &status, 0);
        if (pid < 0) {
            if (errno == EINTR) continue;
            complain("cannot wait for a job", strerror(errno));
            kill_jobs(jobs, started);
            ok = false;
            break;
        }
        int i = 0;
        while (i < started && jobs[i] != pid) ++i;
        if (i == started) continue; // a child from before this program's exec
        jobs[i] = 0; // the system may reuse the number now
        --running;
        if (WIFEXITED(status) && WEXITSTATUS(status) == 0) continue;
        if (ok) {
            if (WIFSIGNALED(status)) complain("job crashed", paths[2 * i]);
            kill_jobs(jobs, started); // the caller starts over with Clang
        }
        ok = false;
    }
    if (!ok) {
        // A killed job can leave part of an object.
        for (int i = 0; i < started; ++i) unlink(paths[2 * i + 1]);
    }
    return ok;
}

static int batch_release(int argc, char **argv) {
    int count = (argc - 5) / 2;
    if (argc < 9 || argc > 37 || argc % 2 == 0) { complain("expected 2 to 16 release jobs", NULL); return 2; }
    char **paths = argv + 5;
    unsigned major, minor, patch;
    LLVMGetVersion(&major, &minor, &patch);
#ifdef KERN_LINUX_RELEASE
    if (major != 18 || minor != 1 || patch != 3 ||
        strcmp(argv[2], "x86_64-unknown-linux-gnu") || strcmp(argv[3], "x86-64") || *argv[4]) {
        complain("unsupported Linux release configuration", NULL);
        return 2;
    }
#else
    if (major != 23 || minor != 1 || patch != 8) {
        complain("release batches need LLVM 23.1.8", NULL);
        return 2;
    }
    if (!release_triple(argv[2])) { complain("unsupported release target", argv[2]); return 2; }
    if (strcmp(argv[3], "apple-m1") != 0) { complain("unsupported release CPU", argv[3]); return 2; }
    if (!release_features(argv[4])) { complain("invalid release features", argv[4]); return 2; }
#endif
    if (!release_paths(count, paths)) return 2;

    // Exec keeps ignored and blocked signals. Ignoring SIGCHLD loses exit
    // statuses, and both the limit and the children need SIGALRM.
    sigset_t alarms;
    sigemptyset(&alarms);
    sigaddset(&alarms, SIGALRM);
    if (signal(SIGCHLD, SIG_DFL) == SIG_ERR || signal(SIGALRM, SIG_DFL) == SIG_ERR ||
        sigprocmask(SIG_UNBLOCK, &alarms, NULL)) {
        complain("cannot reset signals", strerror(errno));
        return 2;
    }
    alarm(RELEASE_SECONDS); // ends this process, then the children notice
    // Nothing LLVM prints to stdout may precede or resemble the reply.
    int replies = fcntl(STDOUT_FILENO, F_DUPFD_CLOEXEC, 3);
    if (replies < 0 || dup2(STDERR_FILENO, STDOUT_FILENO) < 0) {
        complain("cannot set up stdout", strerror(errno));
        return 2;
    }

#ifdef __APPLE__
    // The driver passes Clang the same search limit. An LLVM without this
    // option exits here with an error.
    const char *options[] = {"kern-llvm-worker", "-slp-phi-vectorization-budget=128"};
    LLVMParseCommandLineOptions(2, options, NULL);
#endif
    if (LLVMInitializeNativeTarget() || LLVMInitializeNativeAsmPrinter() || LLVMInitializeNativeAsmParser()) {
        complain("this LLVM has no native target", NULL);
        return 2;
    }
    Release cfg = {argv[2], argv[4], comparable_triple(argv[2]), NULL};
    LLVMTargetRef target;
    char *message = NULL;
    if (LLVMGetTargetFromTriple(cfg.triple, &target, &message)) {
        complain_llvm("unsupported target", message);
        return 2;
    }
    cfg.machine = LLVMCreateTargetMachine(target, cfg.triple, argv[3], cfg.features, LLVMCodeGenLevelDefault,
                                          LLVMRelocPIC, LLVMCodeModelDefault);
    if (!cfg.machine) { complain("cannot create a target machine for", cfg.triple); return 2; }
    // A lock held by another thread would stay locked in every child.
#ifdef KERN_LINUX_RELEASE
    enable_addr(cfg.machine);
    bool threaded = !__libc_single_threaded;
#else
    bool threaded = pthread_is_threaded_np();
#endif
    if (threaded) { complain("LLVM started a thread", NULL); return 2; }

    release_parent = getpid();
    if (!run_release(&cfg, count, paths)) return 1;
    size_t size = sizeof RELEASE_REPLY - 1;
    if (write(replies, RELEASE_REPLY, size) != (ssize_t)size) {
        complain("cannot reply", strerror(errno));
        return 1;
    }
    return 0;
}
#endif

int main(int argc, char **argv) {
    if (argc > 1 && strcmp(argv[1], "--batch") == 0) return batch(argc, argv);
    if (argc > 1 && strcmp(argv[1], "--batch-release") == 0) {
#if RELEASE_BATCH
        return batch_release(argc, argv);
#else
        complain("release batches need Apple silicon and LLVM 23", NULL);
        return 2;
#endif
    }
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
    const char *opt = getenv("KERN_LLVM_DEV_OPT");
    cfg.optimize_dev = opt && strcmp(opt, "1") == 0;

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
