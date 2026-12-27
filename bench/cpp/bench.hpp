// bench.hpp: timing, latency sampling, output and LCG helpers shared by the
// C++20 benchmark programs (bench/PROTOCOL.md). Every program prints exactly:
//   ops=<N> ns=<elapsed> p50=<ns/op> p99=<ns/op> checksum=<u64>
// Per-op latency is sampled every ops/4096 operations (at most 4096 samples);
// p50 = sorted[n/2], p99 = sorted[n*99/100].
#pragma once

#include <algorithm>
#include <array>
#include <cinttypes>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <ctime>

namespace bench {

inline constexpr std::size_t kMaxSamples = 4096;
inline constexpr uint64_t kLcgSeed = 42ull;

#ifdef __APPLE__
inline constexpr clockid_t kClock = CLOCK_MONOTONIC_RAW;
#else
inline constexpr clockid_t kClock = CLOCK_MONOTONIC;
#endif

inline uint64_t now_ns() noexcept {
    struct timespec ts {};
    clock_gettime(kClock, &ts);
    return static_cast<uint64_t>(ts.tv_sec) * 1000000000ull + static_cast<uint64_t>(ts.tv_nsec);
}

struct Lcg {
    uint64_t state = kLcgSeed;

    uint64_t next() noexcept {
        state = state * 6364136223846793005ull + 1442695040888963407ull;
        return state;
    }
};

class Sampler {
public:
    explicit Sampler(uint64_t ops) noexcept
        : stride_(ops / kMaxSamples == 0 ? 1 : ops / kMaxSamples) {}

    bool want(uint64_t i) const noexcept { return i % stride_ == 0 && n_ < kMaxSamples; }
    void begin() noexcept { t0_ = now_ns(); }
    void end() noexcept { samples_[n_++] = now_ns() - t0_; }

    void report(uint64_t ops, uint64_t ns, uint64_t checksum) {
        report_line(ops, ns, checksum);
        std::printf("\n");
    }

    void report_failures(uint64_t ops, uint64_t ns, uint64_t checksum, uint64_t failures) {
        report_line(ops, ns, checksum);
        std::printf(" failures=%" PRIu64 "\n", failures);
    }

private:
    void report_line(uint64_t ops, uint64_t ns, uint64_t checksum) {
        uint64_t p50 = 0, p99 = 0;
        if (n_ > 0) {
            std::sort(samples_.begin(), samples_.begin() + static_cast<std::ptrdiff_t>(n_));
            p50 = samples_[n_ / 2];
            p99 = samples_[n_ * 99 / 100];
        }
        std::printf("ops=%" PRIu64 " ns=%" PRIu64 " p50=%" PRIu64 " p99=%" PRIu64 " checksum=%" PRIu64,
                    ops, ns, p50, p99, checksum);
    }

    std::array<uint64_t, kMaxSamples> samples_{};
    std::size_t n_ = 0;
    uint64_t stride_ = 1;
    uint64_t t0_ = 0;
};

inline bool fail_mode() noexcept {
    const char *env = std::getenv("KERN_BENCH_FAIL");
    return env != nullptr && std::strcmp(env, "1") == 0;
}

inline void spin_loop() noexcept {
#if defined(__x86_64__)
    __builtin_ia32_pause();
#elif defined(__aarch64__)
    __asm__ volatile("isb sy" ::: "memory");
#endif
}

}  // namespace bench
