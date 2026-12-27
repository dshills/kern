// kern hosted runtime: std/signal (specs/runtime RI1).
// Included by kern_rt.c; see kern_rt.h for the entries.
//
// A caught signal is recorded, not acted on: the handler sets the signal's
// bit and writes one byte to a pipe, both of which a handler may do. A
// wait looks at the bits and, finding none it wants, polls the pipe's
// read end, which the byte makes readable. Deliveries of one signal while
// its bit is set are one. The pipe exists from the first catch on; a
// program that catches nothing has no descriptor for it.
//
// The eight signals are numbered as std/signal's Signal declares them.

#define KERN_SIGNALS 8
static const int kern_signals[KERN_SIGNALS] = {SIGINT, SIGTERM, SIGHUP, SIGQUIT, SIGUSR1, SIGUSR2, SIGPIPE, SIGCHLD};
static _Atomic uint32_t kern_sig_pending; // a bit per signal recorded and not yet returned by a wait
static _Atomic uint32_t kern_sig_held;    // a bit per signal the live Signals has caught
static _Atomic int kern_sig_live;         // a Signals exists
static pthread_mutex_t kern_sig_mu = PTHREAD_MUTEX_INITIALIZER;
static struct sigaction kern_sig_saved[KERN_SIGNALS];
static _Atomic int kern_sig_pipe[2] = {-1, -1};

static void kern_sig_record(int sig) {
    int saved = errno;
    for (int i = 0; i < KERN_SIGNALS; i++) {
        if (kern_signals[i] == sig) atomic_fetch_or(&kern_sig_pending, 1u << i);
    }
    int wfd = atomic_load_explicit(&kern_sig_pipe[1], memory_order_acquire);
    if (wfd >= 0) {
        char b = 0;
        // a full pipe already says "look at the bits"
        while (write(wfd, &b, 1) < 0 && errno == EINTR) {}
    }
    errno = saved;
}

// kern_signal_open claims the one Signals a program may have at a time
// and makes the pipe on first use: 0, -EBUSY when one is live, or -errno.
int32_t kern_signal_open(void) {
    pthread_mutex_lock(&kern_sig_mu);
    int idle = 0;
    if (!atomic_compare_exchange_strong(&kern_sig_live, &idle, 1)) {
        pthread_mutex_unlock(&kern_sig_mu);
        return -EBUSY;
    }
    if (atomic_load_explicit(&kern_sig_pipe[0], memory_order_relaxed) < 0) {
        int p[2];
        if (pipe(p) != 0) {
            int e = errno;
            atomic_store(&kern_sig_live, 0);
            pthread_mutex_unlock(&kern_sig_mu);
            return -e;
        }
        for (int i = 0; i < 2; i++) {
            // above 2, close-on-exec and non-blocking: the handler must
            // never wait, and a wait drains without waiting
            int fd = p[i] < 3 ? fcntl(p[i], F_DUPFD_CLOEXEC, 3) : p[i];
            if (fd != p[i]) close(p[i]);
            if (fd < 0 || fcntl(fd, F_SETFD, FD_CLOEXEC) < 0 || fcntl(fd, F_SETFL, fcntl(fd, F_GETFL) | O_NONBLOCK) < 0) {
                int e = errno;
                if (fd >= 0) close(fd);
                if (i == 1) close(p[0]); else close(p[1]);
                atomic_store(&kern_sig_live, 0);
                pthread_mutex_unlock(&kern_sig_mu);
                return -e;
            }
            p[i] = fd;
        }
        atomic_store_explicit(&kern_sig_pipe[1], p[1], memory_order_release);
        atomic_store_explicit(&kern_sig_pipe[0], p[0], memory_order_release);
    }
    pthread_mutex_unlock(&kern_sig_mu);
    return 0;
}
// kern_signal_catch makes the runtime record deliveries of a signal,
// remembering the disposition it had: 0 (also when it is already held),
// or -errno with nothing changed.
int32_t kern_signal_catch(int32_t which) {
    if (which < 0 || which >= KERN_SIGNALS) return -EINVAL;
    uint32_t bit = 1u << which;
    pthread_mutex_lock(&kern_sig_mu);
    if (atomic_load(&kern_sig_held) & bit) {
        pthread_mutex_unlock(&kern_sig_mu);
        return 0;
    }
    atomic_fetch_and(&kern_sig_pending, ~bit);
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_handler = kern_sig_record;
    sigemptyset(&sa.sa_mask);
    sa.sa_flags = SA_RESTART | SA_ONSTACK; // a system call that can be restarted is; the rest are retried by their callers
    if (sigaction(kern_signals[which], &sa, &kern_sig_saved[which]) != 0) {
        int e = errno;
        pthread_mutex_unlock(&kern_sig_mu);
        return -e;
    }
    atomic_fetch_or(&kern_sig_held, bit);
    pthread_mutex_unlock(&kern_sig_mu);
    return 0;
}
// kern_signal_close gives every held signal the disposition it had when
// it was caught, discards what was recorded and frees the claim.
void kern_signal_close(void) {
    pthread_mutex_lock(&kern_sig_mu);
    uint32_t held = atomic_load(&kern_sig_held);
    for (int i = 0; i < KERN_SIGNALS; i++) {
        if (held & (1u << i)) (void)sigaction(kern_signals[i], &kern_sig_saved[i], NULL);
    }
    atomic_store(&kern_sig_held, 0);
    atomic_store(&kern_sig_pending, 0);
    int rfd = atomic_load_explicit(&kern_sig_pipe[0], memory_order_acquire);
    char drain[64];
    while (rfd >= 0 && read(rfd, drain, sizeof drain) > 0) {}
    atomic_store(&kern_sig_live, 0);
    pthread_mutex_unlock(&kern_sig_mu);
}
// kern_signal_set makes a signal ignored (how 1) or gives it the system's
// default (how 0): 0, -EBUSY for a signal the live Signals holds, or
// -errno with nothing changed.
int32_t kern_signal_set(int32_t which, int32_t how) {
    if (which < 0 || which >= KERN_SIGNALS || how < 0 || how > 1) return -EINVAL;
    pthread_mutex_lock(&kern_sig_mu);
    if (atomic_load(&kern_sig_held) & (1u << which)) {
        pthread_mutex_unlock(&kern_sig_mu);
        return -EBUSY;
    }
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_handler = how == 1 ? SIG_IGN : SIG_DFL;
    sigemptyset(&sa.sa_mask);
    int rc = sigaction(kern_signals[which], &sa, NULL) != 0 ? -errno : 0;
    pthread_mutex_unlock(&kern_sig_mu);
    return rc;
}
// kern_signal_fd is the pipe's read end, for a Poller to watch
// (specs/std-streams R9): -1 until a signal has been caught.
int32_t kern_signal_fd(void) { return atomic_load_explicit(&kern_sig_pipe[0], memory_order_acquire); }
// kern_signal_take returns the first signal of mask, in Signal's order,
// that has been recorded, and forgets that record: -1 when there is none.
static int kern_signal_take(uint32_t mask) {
    uint32_t pending = atomic_load(&kern_sig_pending) & mask;
    for (int i = 0; pending != 0 && i < KERN_SIGNALS; i++) {
        uint32_t bit = 1u << i;
        // taken only if still set: another thread cannot hold this
        // Signals, but the handler sets bits at any moment
        if ((pending & bit) && (atomic_fetch_and(&kern_sig_pending, ~bit) & bit)) return i;
    }
    return -1;
}
// kern_signal_wait returns the first signal of mask, in Signal's order,
// that has been recorded, and forgets that record. It waits until there
// is one, or for ns nanoseconds when timed: then -2^32.
//
// When nothing wanted is recorded, which is to say nothing is (one
// Signals exists at a time, and its mask is every signal held), it
// empties the pipe before it gives up or waits, so that the pipe is
// readable only for a record made from then on: a Poller that watches
// the pipe reports nothing more until another signal arrives. A record
// made before the pipe was emptied had its byte among those read, so the
// records are looked at once more.
int64_t kern_signal_wait(uint32_t mask, uint64_t ns, uint8_t timed) {
    uint64_t start = timed ? kern_now_ns() : 0;
    int rfd = atomic_load_explicit(&kern_sig_pipe[0], memory_order_acquire);
    for (;;) {
        int got = kern_signal_take(mask);
        if (got >= 0) return got;
        char drain[64];
        while (rfd >= 0 && read(rfd, drain, sizeof drain) > 0) {}
        got = kern_signal_take(mask);
        if (got >= 0) return got;
        int ms = -1;
        if (timed) {
            uint64_t spent = kern_now_ns() - start;
            if (spent >= ns) return KERN_TIMED_OUT;
            uint64_t left = ns - spent;
            uint64_t whole = left / 1000000u + (left % 1000000u != 0);
            ms = whole > (uint64_t)INT_MAX ? INT_MAX : (int)whole;
        }
        struct pollfd p = {rfd, POLLIN, 0};
        (void)poll(&p, 1, ms);
        // a signal, an interruption or the end of the wait: look again
    }
}
// kern_signal_raise sends a signal to the program's own process: 0 or
// -errno. Standard output is flushed first: what the program wrote is
// seen even when the signal's disposition ends it.
int32_t kern_signal_raise(int32_t which) {
    if (which < 0 || which >= KERN_SIGNALS) return -EINVAL;
    kern_flush();
    return kill(getpid(), kern_signals[which]) != 0 ? -errno : 0;
}
