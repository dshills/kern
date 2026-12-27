// kern hosted runtime: clocks and std/time.
// Included by kern_rt.c; see kern_rt.h for the entries.

// ---- clocks ----

#ifdef __APPLE__
#define KERN_CLOCK CLOCK_MONOTONIC_RAW // CLOCK_MONOTONIC has microsecond resolution on macOS
#else
#define KERN_CLOCK CLOCK_MONOTONIC
#endif
uint64_t kern_now_ns(void) { struct timespec ts; clock_gettime(KERN_CLOCK, &ts); return (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec; }

// ---- std/time (specs/std-time) ----

// kern_time_sleep_ns waits at least ns nanoseconds, resuming with the
// remainder when a signal interrupts nanosleep; any other failure (none is
// possible for a well-formed timespec) traps explicit at the call.
// Chunks to <= INT_MAX seconds because macOS truncates left.tv_sec mod 2^32.
void kern_time_sleep_ns(uint64_t ns, const kern_loc *at) {
    const uint64_t max_chunk = (uint64_t)INT_MAX * 1000000000ull;
    while (ns > 0) {
        uint64_t step = ns > max_chunk ? max_chunk : ns;
        ns -= step;
        struct timespec want = { .tv_sec = (time_t)(step / 1000000000ull), .tv_nsec = (long)(step % 1000000000ull) };
        struct timespec left;
        while (nanosleep(&want, &left) != 0) {
            if (errno != EINTR) kern_trap_loc(11, at);
            want = left;
        }
    }
}

// kern_time_wall_ns reads the wall clock (CLOCK_REALTIME) in nanoseconds
// since the Unix epoch; a failure, impossible for this clock, traps
// explicit at the call.
uint64_t kern_time_wall_ns(const kern_loc *at) {
    struct timespec ts;
    if (clock_gettime(CLOCK_REALTIME, &ts) != 0) kern_trap_loc(11, at);
    return (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec;
}
