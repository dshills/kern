// kern hosted runtime: what the units share with each other.
// Included by kern_rt.c after kern_rt.h; compiled kern code uses none of it.
//
// On a cold release build the self-hosted compiler cuts the preprocessed
// runtime at its unit boundaries and compiles three parts at once
// (selfhost/resolve/object_cache.kern). Each part starts with the two
// headers. This file may therefore hold only pure helpers and declarations:
// a static variable here would become a separate copy in every part.
#ifndef KERN_RT_LOCAL_H
#define KERN_RT_LOCAL_H

// kern_copy is memcpy for bytes that come from compiled kern code: a
// sequence of length 0 may carry a null pointer, which memcpy must not be
// given even with a length of 0 (found by the sanitized fixture run,
// specs/runtime RA5).
static inline void kern_copy(void *dst, const void *src, size_t n) {
    if (n != 0) memcpy(dst, src, n);
}

// kern_io_chunk caps a single read/write/send/recv count to 2 GiB - 4 KiB:
// macOS rejects transfer counts > INT_MAX with EINVAL, while Linux already
// caps to 0x7ffff000 and returns a short count.
static size_t kern_io_chunk(size_t n) { return n > 0x7ffff000u ? 0x7ffff000u : n; }

// kern_write_errno returns errno after a failed write to fd, once any
// SIGPIPE that write raised at its default disposition has ended the
// program. Linux sends the signal to the writing thread, which never
// returns from write. macOS sends it to the process and may pick another
// thread, so the writer could go on to report an EPIPE before the program
// died. Raise it here too, on this thread, but only where the write did:
// not when it is ignored, caught or blocked, or when the descriptor asks
// for none (F_GETNOSIGPIPE also answers for SO_NOSIGPIPE). Every call here
// may be made in signal context.
static inline int kern_write_errno(int fd) {
    int e = errno;
#if defined(__APPLE__)
    struct sigaction sa;
    sigset_t mask;
    if (e == EPIPE && sigaction(SIGPIPE, NULL, &sa) == 0 && sa.sa_handler == SIG_DFL &&
        pthread_sigmask(SIG_BLOCK, NULL, &mask) == 0 && sigismember(&mask, SIGPIPE) == 0 &&
        fcntl(fd, F_GETNOSIGPIPE) == 0) {
        pthread_kill(pthread_self(), SIGPIPE);
        // Another thread may already be ending the program, and then this
        // signal is dropped. Wait for the end, but not forever: a debugger
        // can discard the signal.
        for (int i = 0; i < 1000; i++) (void)poll(NULL, 0, 1);
    }
#else
    (void)fd;
#endif
    return e;
}

// The result of a timed operation that was not ready in time: -2^32, which
// is outside every errno (specs/std-timeouts).
#define KERN_TIMED_OUT (-((int64_t)1 << 32))

// Definitions one part uses from another. They are hidden, so the linked
// program does not export them.
#define KERN_LOCAL __attribute__((visibility("hidden")))
KERN_LOCAL void kern_flush(void);                    // rt_base.c
KERN_LOCAL void kern_out(const char *p, size_t n);   // rt_base.c
KERN_LOCAL extern int kern_std_closed[3];            // rt_io.c
KERN_LOCAL void kern_std_init(void);                 // rt_io.c
KERN_LOCAL int kern_open_above2(const char *path, int flags, mode_t mode); // rt_io.c
KERN_LOCAL void kern_env_init(void);                 // rt_proc.c
KERN_LOCAL void kern_sig_init(void);                 // rt_proc.c
KERN_LOCAL extern int kern_null;                     // rt_proc.c

#endif
