// Linked only into native test binaries. Run each test in a fresh
// process, even if the parent has a configured main thread or live workers.
// The handler sends the TrapInfo kind over a separate pipe. Neither an exit
// code nor text written by the test can stand in for that notification.
#if defined(__linux__) && !defined(_GNU_SOURCE)
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <fcntl.h>
#include <inttypes.h>
#include <spawn.h>
#include <signal.h>
#include <time.h>
#include <poll.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <sys/ioctl.h>
#ifdef __APPLE__
#include <sys/event.h>
#endif
#include <unistd.h>
#ifdef __linux__
#include <sys/prctl.h>
#include <sys/syscall.h>
#endif

extern char **environ;
extern void kern_set_args(int32_t, char **);
extern int32_t kern_io_flush_stdout(void);
extern void *kern_set_handler(void *);
extern int32_t kern_run_main(int32_t (*)(void));
static char *executable;
static void (*selected)(void);
enum { report_fd = 3 };

// Only instrumented binaries supply a dense edge count. An observed
// property owns its bitmap until process exit, including worker threads.
__attribute__((weak)) const uint64_t kern_test_edge_count = 0;
static unsigned char *coverage;

static size_t coverage_bytes(void) {
    if (kern_test_edge_count > 8ULL * 1024 * 1024 * 8) return 0;
    return (size_t)((kern_test_edge_count + 7) / 8);
}

void kern_test_edge(uint64_t id) {
    if (coverage && id < kern_test_edge_count)
        __atomic_fetch_or(coverage + id / 8, (unsigned char)(1u << (id % 8)), __ATOMIC_RELAXED);
}

static int attach_coverage(void) {
    size_t bytes = coverage_bytes();
    struct stat st;
    if (!bytes || fstat(report_fd, &st) || !S_ISREG(st.st_mode) ||
        st.st_nlink || st.st_size != (off_t)(bytes + 1)) return -1;
    void *map = mmap(NULL, bytes + 1, PROT_READ | PROT_WRITE, MAP_SHARED, report_fd, 0);
    if (map == MAP_FAILED || close(report_fd)) return -1;
    coverage = map;
    // This byte is private to the protocol. A failed mapping must never
    // be reported as a property that ran and covered no edges.
    coverage[bytes] = 1;
    return 0;
}

static void report_trap(void *info) {
    // TrapInfo.kind is the first byte. The handler may run on a signal stack.
    ssize_t n;
    do n = write(report_fd, info, 1); while (n < 0 && errno == EINTR);
    _exit(n == 1 ? 0 : 1);
}

// The Kern driver supplies canonical lowercase hex. Read the same tape
// as std/prop, with implicit zero words after the last replay entry.
uint64_t kern_test_input(uint64_t index) {
    const char *p = getenv("KERN_PROP_TAPE");
    if (!p) abort();
    while (index) {
        p = strchr(p, ',');
        if (!p) return 0;
        ++p;
        --index;
    }
    return strtoull(p, NULL, 16);
}

static int32_t run_normal(void) {
    selected();
    return 0;
}

static int32_t run_child(void) {
    kern_set_handler(report_trap);
    selected();
    return 1; // A normal return never satisfies an expected trap.
}

// Each observation gets a fresh child, even in a property series. A test can
// spawn children that inherit its pipes. Give it a fresh process group
// and a monotonic deadline, independent of activity on either pipe.
enum { capture_limit = 65536 };
struct capture {
    unsigned char head[capture_limit], tail[capture_limit];
    size_t out, err;
    int truncated, different;
    FILE *spill;
    const char *path;
    char mode;
};

static int capture_bytes(struct capture *c, int stream, unsigned char *buf, size_t n) {
    if (stream) {
        size_t offset = c->err % capture_limit;
        size_t first = capture_limit - offset;
        if (first > n) first = n;
        memcpy(c->tail + offset, buf, first);
        memcpy(c->tail, buf + first, n - first);
        c->err += n;
        return 0;
    }
    size_t first = capture_limit - c->out;
    if (first > n) first = n;
    memcpy(c->head + c->out, buf, first);
    c->out += first;
    if (first == n) return 0;
    c->truncated = 1;
    // Only overflow from a two-configuration run needs disk space.
    // Keep it in the compiler's private scratch directory for an exact
    // comparison even when the first 64 KiB agree.
    if (c->mode == 'n' || c->mode == 'g' || c->different) return 0;
    if (!c->spill) {
        c->spill = fopen(c->path, c->mode == 'w' ? "wbx" : "rb");
        if (!c->spill) {
            if (c->mode != 'r' || errno != ENOENT) return -1;
            c->different = 1;
            return 0;
        }
    }
    buf += first;
    n -= first;
    if (c->mode == 'w') return fwrite(buf, 1, n, c->spill) == n ? 0 : -1;
    unsigned char other[8192];
    if (fread(other, 1, n, c->spill) != n || memcmp(buf, other, n)) c->different = 1;
    return ferror(c->spill) ? -1 : 0;
}

static int64_t monotonic_ms(void) {
    struct timespec now;
    if (clock_gettime(CLOCK_MONOTONIC, &now)) return -1;
    return (int64_t)now.tv_sec * 1000 + now.tv_nsec / 1000000;
}

static int observe(char **argv, int empty_input, char **envp) {
    char *end;
    long seconds = strtol(argv[2], &end, 10);
    if (*end || seconds < 1 || seconds > 3600 || strlen(argv[3]) != 1 ||
        !strchr("nwrg", argv[3][0])) return 2;
    // Only initialized bytes up to out and the last min(err, capture_limit)
    // bytes of the ring are sent. Avoid zeroing 128 KiB per silent trial.
    struct capture c;
    c.out = c.err = 0;
    c.truncated = c.different = 0;
    c.spill = NULL;
    c.mode = argv[3][0];
    c.path = argv[4];
    char *args[] = {executable, "--kern-observed", argv[5], NULL};
    FILE *backing = NULL;
    unsigned char *bitmap = MAP_FAILED;
    size_t bytes = 0;
    int fd[2][2] = {{-1, -1}, {-1, -1}};
    int result = 1, status = 0, timeout = 0, pending[2] = {-1, -1};
    pid_t child = -1;
    int exit_fd = -1;
#ifdef __APPLE__
    int tried_exit = 0;
#endif
    posix_spawnattr_t attr;
    posix_spawn_file_actions_t actions;
    if (posix_spawnattr_init(&attr)) return 1;
    if (posix_spawn_file_actions_init(&actions)) {
        posix_spawnattr_destroy(&attr);
        return 1;
    }
    if (posix_spawnattr_setflags(&attr, POSIX_SPAWN_SETPGROUP) ||
        posix_spawnattr_setpgroup(&attr, 0)) goto done;
    // A trial must see EOF, never the supervisor's request stream.
    if (empty_input >= 0 &&
        (posix_spawn_file_actions_adddup2(&actions, empty_input, STDIN_FILENO) ||
         posix_spawn_file_actions_addclose(&actions, empty_input))) goto done;
    struct pollfd p[3];
    for (int i = 0; i < 2; i++) {
        if (pipe(fd[i]) || fcntl(fd[i][0], F_SETFL, O_NONBLOCK) < 0 ||
            posix_spawn_file_actions_addclose(&actions, fd[i][0]) ||
            posix_spawn_file_actions_adddup2(&actions, fd[i][1], i + 1) ||
            posix_spawn_file_actions_addclose(&actions, fd[i][1])) goto done;
        p[i] = (struct pollfd){.fd = fd[i][0], .events = POLLIN};
    }
    if (c.mode == 'g') {
        // A fresh, unlinked backing file keeps concurrent trials separate.
        // Duplicate it after the pipe actions, which may use report_fd.
        bytes = coverage_bytes();
        if (!bytes || !(backing = tmpfile())) goto done;
        int src = fileno(backing);
        if (ftruncate(src, (off_t)(bytes + 1)) ||
            posix_spawn_file_actions_adddup2(&actions, src, report_fd) ||
            posix_spawn_file_actions_addclose(&actions, src)) goto done;
        bitmap = mmap(NULL, bytes + 1, PROT_READ, MAP_SHARED, src, 0);
        if (bitmap == MAP_FAILED) goto done;
        args[1] = "--kern-guided";
    }
    int64_t start = monotonic_ms();
    if (start < 0 || posix_spawnp(&child, executable, &actions, &attr, args, envp)) {
        child = -1;
        goto done;
    }
#if defined(__linux__) && defined(SYS_pidfd_open)
    // Pipe closure can precede a waitable exit. Wake on the child as
    // well, including when descendants still hold the pipes open.
    // Older kernels retain the bounded waitpid polling path.
    exit_fd = (int)syscall(SYS_pidfd_open, child, 0);
#endif
    p[2] = (struct pollfd){.fd = exit_fd, .events = POLLIN};
    for (int i = 0; i < 2; i++) { close(fd[i][1]); fd[i][1] = -1; }
    for (;;) {
        int64_t now = monotonic_ms();
        if (now < 0) goto done;
        int64_t left = start + seconds * 1000 - now;
        if (child > 0) {
            pid_t r = waitpid(child, &status, WNOHANG);
            if (r < 0 && errno != EINTR) goto done;
            if (r == child) child = -1;
            else if (r == 0 && left <= 0) {
                timeout = 1;
                if (kill(-child, SIGKILL) && errno != ESRCH) goto done;
                do r = waitpid(child, &status, 0); while (r < 0 && errno == EINTR);
                if (r != child) goto done;
                child = -1;
            }
        }
        // A descendant may keep writing after a normal exit. Drain only
        // bytes already in each pipe, even if it never reaches EOF.
        if (child < 0) {
            for (int i = 0; i < 2; i++) {
                if (p[i].fd < 0) continue;
                if (pending[i] < 0 && ioctl(p[i].fd, FIONREAD, &pending[i])) goto done;
                if (!pending[i]) p[i].fd = -1;
            }
            if (p[0].fd < 0 && p[1].fd < 0) break;
        }
        int wait = p[0].fd < 0 && p[1].fd < 0 ? 1 : 20;
        if (left < wait) wait = left > 0 ? (int)left : 0;
        if (child < 0) wait = 0;
#ifdef __APPLE__
        // Both pipes can close just before waitpid sees the exit. Wait for
        // the process event instead of sleeping through a full timer tick.
        // Keep a bounded fallback if registration races exit or fails.
        if (child > 0 && wait && p[0].fd < 0 && p[1].fd < 0 && !tried_exit) {
            tried_exit = 1;
            int queue = kqueue();
            if (queue >= 0) {
                struct kevent change, event;
                EV_SET(&change, child, EVFILT_PROC, EV_ADD | EV_ONESHOT, NOTE_EXIT, 0, NULL);
                struct timespec bound = {0, 1000000};
                // On error or EINTR the next waitpid still decides the result.
                (void)kevent(queue, &change, 1, &event, 1, &bound);
                close(queue);
                continue;
            }
        }
#endif
        int ready = poll(p, child > 0 && exit_fd >= 0 ? 3 : 2, wait);
        if (ready < 0 && errno == EINTR) continue;
        if (ready < 0) goto done;
        if (child < 0 && !ready) break;
        for (int i = 0; i < 2; i++) {
            if (!p[i].revents) continue;
            unsigned char buf[8192];
            size_t limit = sizeof buf;
            if (pending[i] >= 0 && (size_t)pending[i] < limit) limit = (size_t)pending[i];
            ssize_t n = read(p[i].fd, buf, limit);
            if (n < 0 && (errno == EAGAIN || errno == EINTR)) continue;
            if (n < 0 || capture_bytes(&c, i, buf, (size_t)n)) goto done;
            if (pending[i] >= 0) pending[i] -= (int)n;
            if (!n) p[i].fd = -1;
        }
    }
    if (c.spill && c.mode == 'r') {
        if (fgetc(c.spill) != EOF) c.different = 1;
        if (ferror(c.spill)) goto done;
    }
    // Guided trials insert an eight-byte little-endian bitmap length and
    // the bitmap between the ordinary status header and the stdout head.
    // Keep the status and signal distinct, including a deliberate exit(134).
    unsigned char header[] = {WIFEXITED(status) ? WEXITSTATUS(status) : 0,
        WIFSIGNALED(status) ? WTERMSIG(status) : 0, timeout, c.truncated, c.different};
    size_t endpos = c.err % capture_limit;
    if (bytes && !timeout && !bitmap[bytes]) goto done;
    FILE *errors = stderr;
    if (empty_input >= 0) {
        unsigned char lengths[8];
        size_t tail = c.err < capture_limit ? c.err : capture_limit;
        for (int i = 0; i < 4; i++) {
            lengths[i] = (unsigned char)(c.out >> (8 * i));
            lengths[i + 4] = (unsigned char)(tail >> (8 * i));
        }
        if (fwrite(lengths, 1, sizeof lengths, stdout) != sizeof lengths) goto done;
        errors = stdout;
    }
    if (fwrite(header, 1, sizeof header, stdout) != sizeof header) goto done;
    if (bytes) {
        unsigned char length[8];
        for (size_t i = 0; i < sizeof length; i++) length[i] = (unsigned char)(bytes >> (8 * i));
        if (fwrite(length, 1, sizeof length, stdout) != sizeof length ||
            fwrite(bitmap, 1, bytes, stdout) != bytes) goto done;
    }
    if (fwrite(c.head, 1, c.out, stdout) != c.out || fflush(stdout)) goto done;
    if (c.err >= capture_limit &&
        fwrite(c.tail + endpos, 1, capture_limit - endpos, errors) != capture_limit - endpos) goto done;
    if (fwrite(c.tail, 1, endpos, errors) != endpos || fflush(errors)) goto done;
    result = 0;
done:
    if (exit_fd >= 0) close(exit_fd);
    if (child > 0) {
        kill(-child, SIGKILL);
        while (waitpid(child, &status, 0) < 0 && errno == EINTR) {}
    }
    for (int i = 0; i < 2; i++) for (int j = 0; j < 2; j++)
        if (fd[i][j] >= 0) close(fd[i][j]);
    if (bitmap != MAP_FAILED && munmap(bitmap, bytes + 1)) result = 1;
    if (backing && fclose(backing)) result = 1;
    if (c.spill && fclose(c.spill)) result = 1;
    posix_spawn_file_actions_destroy(&actions);
    posix_spawnattr_destroy(&attr);
    return result;
}

// Only the supervisor is shared. Give every test its own EOF pipe and
// process group, without passing the command stream to the test.
static int series_case(char **argv, char **envp) {
    int fd[2];
    if (pipe(fd)) return 1;
    close(fd[1]);
    int failed = observe(argv, fd[0], envp);
    close(fd[0]);
    return failed;
}

static int observe_tests(char **argv) {
    if (fputs("KTS1", stdout) == EOF || fflush(stdout)) return 1;
    char index[32];
    while (fgets(index, sizeof index, stdin)) {
        size_t n = strspn(index, "0123456789");
        if (!n || index[n] != '\n') return 2;
        index[n] = 0;
        argv[5] = index;
        if (series_case(argv, environ)) return 1;
    }
    return ferror(stdin) ? 1 : 0;
}

// Only single-mode native properties use this protocol. Each line is one
// canonical tape. No trial is started until the compiler sends a full line.
static int observe_series(char **argv) {
    // Build a private child environment once. Repeated setenv calls can
    // retain every distinct tape for the lifetime of a long series.
    char entry[sizeof("KERN_PROP_TAPE=") + 4096] = "KERN_PROP_TAPE=";
    const size_t prefix = sizeof("KERN_PROP_TAPE=") - 1;
    char *tape = entry + prefix;
    size_t count = 0, used = 0;
    while (environ[count]) count++;
    char **envp = calloc(count + 2, sizeof(*envp));
    if (!envp) return 1;
    for (size_t i = 0; i < count; i++)
        if (strncmp(environ[i], entry, prefix)) envp[used++] = environ[i];
    envp[used] = entry;

    int result = 1;
    if (fputs("KPS1", stdout) == EOF || fflush(stdout)) goto done;
    while (fgets(tape, 4096, stdin)) {
        size_t n = strspn(tape, "0123456789abcdef,");
        if (tape[n] != '\n') { result = 2; goto done; }
        tape[n] = 0;
        if (series_case(argv, envp)) goto done;
    }
    result = ferror(stdin) ? 1 : 0;
done:
    free(envp);
    return result;
}

int32_t kern_test_main(int32_t argc, char **argv, int32_t (*driver)(void),
                       void (*const *cases)(void), uint64_t count) {
    if (argc < 1) return 1;
    executable = argv[0];
    if (argc == 6 && strcmp(argv[1], "--kern-observe") == 0) {
        if (!*argv[5] || argv[5][strspn(argv[5], "0123456789")]) return 2;
        return observe(argv, -1, environ);
    }
    if (argc == 6 && strcmp(argv[1], "--kern-test-series") == 0) {
        if (strcmp(argv[3], "n")) return 2;
        return observe_tests(argv);
    }
    if (argc == 6 && strcmp(argv[1], "--kern-property-series") == 0) {
        if (strcmp(argv[3], "n") || !*argv[5] || argv[5][strspn(argv[5], "0123456789")]) return 2;
        return observe_series(argv);
    }
    // Native standby children receive an ordinal and an empty bundle
    // path. EOF without a complete frame cancels the speculative launch.
    char index[32];
    char *observed_args[] = {argv[0], "--kern-observed", index, NULL};
    if (argc == 2 && !strcmp(argv[1], "--kern-standby") && getenv("KERN_PROP_TAPE")) {
        if (setpgid(0, 0) || write(1, "1", 1) != 1) return 1;
        unsigned char frame[17];
        size_t used = 0;
        while (used < sizeof frame) {
            ssize_t n = read(0, frame + used, sizeof frame - used);
            if (n < 0 && errno == EINTR) continue;
            if (n < 0) return 1;
            if (!n) break;
            used += (size_t)n;
        }
        if (!used) return 0;
        if (used != 16) return 2;
        uint64_t ordinal = 0;
        for (int j = 0; j < 8; j++) {
            if (frame[8 + j]) return 2;
            ordinal |= (uint64_t)frame[j] << (8 * j);
        }
        snprintf(index, sizeof index, "%" PRIu64, ordinal);
        argc = 3;
        argv = observed_args;
        static const char ready[] = "kern-test-ready\n";
        if (write(2, ready, sizeof ready - 1) != (ssize_t)(sizeof ready - 1)) return 1;
    }
    kern_set_args(1, argv);
    if (argc == 1) return kern_run_main(driver);
    // A decimal argument selects a single test in discovery order.
    // Internal runner calls address the validated instruction directly.
    int trap = argc == 3 && strcmp(argv[1], "--kern-trap-test") == 0;
    int ordinary = argc == 3 && strcmp(argv[1], "--kern-test") == 0;
    int guided = argc == 3 && strcmp(argv[1], "--kern-guided") == 0;
    int observed = guided || (argc == 3 && strcmp(argv[1], "--kern-observed") == 0);
    if (!trap && !ordinary && !observed && argc != 2) return 2;
    const char *number = argv[argc - 1];
    if (!*number || number[strspn(number, "0123456789")]) return 2;
    uint64_t i = strtoull(number, NULL, 10);
    if (argc == 2 || observed) {
        uint64_t ordinal = i;
        for (i = 0; i < count; i++) {
            if (!cases[i]) continue;
            if (!ordinal) break;
            ordinal--;
        }
    }
    if (i >= count || !cases[i]) return 2;
    if (guided && attach_coverage()) return 1;
    selected = cases[i];
#ifdef __linux__
    // Piped core handlers can serialize simultaneous expected traps, even
    // with RLIMIT_CORE set to zero. Only the supervised test opts out.
    // Running the executable by ordinal still allows normal debugging.
    if (observed) (void)prctl(PR_SET_DUMPABLE, 0L, 0L, 0L, 0L);
#endif
    if (!trap) return kern_run_main(run_normal);
    if (fcntl(report_fd, F_SETFD, FD_CLOEXEC) < 0) return 1;
    return kern_run_main(run_child);
}

static int wait_status(pid_t child) {
    int status;
    pid_t waited;
    do waited = waitpid(child, &status, 0); while (waited < 0 && errno == EINTR);
    if (waited != child) return -1;
    if (WIFSIGNALED(status)) return 128 + WTERMSIG(status);
    return WIFEXITED(status) ? WEXITSTATUS(status) : -1;
}

static int run_case(uint64_t index, int trap) {
    char id[24];
    snprintf(id, sizeof id, "%" PRIu64, index);
    char *args[] = {executable, trap ? "--kern-trap-test" : "--kern-test", id, NULL};
    pid_t child;
    if (kern_io_flush_stdout() != 0) return -1;
    if (!trap) {
        if (posix_spawnp(&child, executable, NULL, NULL, args, environ) != 0) return -1;
        return wait_status(child);
    }
    int fd[2];
    if (pipe(fd) != 0) return -1;
    // A child may start another process. Never wait for an inherited
    // descriptor to close after the test process has already terminated.
    if (fcntl(fd[0], F_SETFL, O_NONBLOCK) < 0) {
        close(fd[0]);
        close(fd[1]);
        return -1;
    }
    posix_spawn_file_actions_t actions;
    int err = posix_spawn_file_actions_init(&actions);
    if (!err) {
        err = posix_spawn_file_actions_addclose(&actions, fd[0]);
        if (!err) err = posix_spawn_file_actions_adddup2(&actions, fd[1], report_fd);
        if (!err && fd[1] != report_fd) err = posix_spawn_file_actions_addclose(&actions, fd[1]);
        if (!err) err = posix_spawnp(&child, executable, &actions, NULL, args, environ);
        posix_spawn_file_actions_destroy(&actions);
    }
    close(fd[1]);
    int result = -1;
    if (!err && wait_status(child) == 0) {
        unsigned char kind;
        ssize_t n;
        do n = read(fd[0], &kind, 1); while (n < 0 && errno == EINTR);
        if (n == 1) result = kind;
    }
    close(fd[0]);
    return result;
}

void kern_test_expect(uint64_t index, int32_t expected, const char *name, uint64_t length) {
    static const char *const kinds[] = {"bounds", "overflow", "div_zero", "shift",
        "conversion", "generation", "vacant", "identity", "disjoint", "oom",
        "stack", "explicit", "unreachable"};
    // NormalReturn follows the last trap kind in the compiler IR.
    if (expected == (int32_t)(sizeof kinds / sizeof *kinds)) {
        int code = run_case(index, 0);
        if (code < 0) {
            fprintf(stderr, "FAIL %.*s could not run test\n", (int)length, name);
            exit(1);
        }
        if (code) exit(code);
        return;
    }
    int actual = run_case(index, 1);
    if (actual == expected) return;
    const char *got = (unsigned)actual < sizeof kinds / sizeof *kinds ? kinds[actual] : "no trap report";
    fprintf(stderr, "FAIL %.*s expected trap %s, got %s\n", (int)length, name, kinds[expected], got);
    exit(1);
}
