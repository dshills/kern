// lock_free_queue: bounded 4096-slot SPSC ring with cache-line-separated
// std::atomic indices and B-Queue batching (B = 64).
#include "../bench.hpp"

#include <array>
#include <atomic>
#include <optional>
#include <thread>

namespace {

constexpr uint64_t kN = 8000000;
constexpr std::size_t kCap = 4096;
constexpr uint64_t kBatch = 64;
constexpr uint64_t kFnv = 0x100000001b3ull;
constexpr uint64_t kFailPrefix = 5120;

struct Side {
    uint64_t pos = 0;
    uint64_t cache = 0;
};

struct Spsc {
    std::array<uint64_t, kCap> slots{};
    alignas(128) std::atomic<uint64_t> head{0};
    alignas(128) std::atomic<uint64_t> tail{0};
    alignas(128) std::atomic<bool> go{false};
    uint64_t expected = 0;

    bool push(Side &p, uint64_t v) noexcept {
        if (p.pos - p.cache == kCap) {
            p.cache = head.load(std::memory_order_acquire);
            if (p.pos - p.cache == kCap) return false;
        }
        slots[p.pos & (kCap - 1)] = v;
        ++p.pos;
        if ((p.pos & (kBatch - 1)) == 0) tail.store(p.pos, std::memory_order_release);
        return true;
    }

    void publish_tail(const Side &p) noexcept { tail.store(p.pos, std::memory_order_release); }

    std::optional<uint64_t> pop(Side &c) noexcept {
        if (c.pos == c.cache) {
            c.cache = tail.load(std::memory_order_acquire);
            if (c.pos == c.cache) return std::nullopt;
        }
        const uint64_t v = slots[c.pos & (kCap - 1)];
        ++c.pos;
        if ((c.pos & (kBatch - 1)) == 0) head.store(c.pos, std::memory_order_release);
        return v;
    }

    void publish_head(const Side &c) noexcept { head.store(c.pos, std::memory_order_release); }
};

}  // namespace

int main() {
    const bool fail = bench::fail_mode();
    Spsc q;
    bench::Sampler s(kN);
    uint64_t consumer_cs = 0, popped = 0;
    uint64_t failures = 0, first = 0;
    bench::Lcg lcg;
    Side p;

    const uint64_t start = bench::now_ns();
    std::thread consumer([&]() {
        while (!q.go.load(std::memory_order_acquire)) bench::spin_loop();
        uint64_t cs = 0;
        const uint64_t expected = q.expected;
        Side c;
        for (uint64_t i = 0; i < expected; ++i) {
            const bool w = s.want(i);
            if (w) s.begin();
            std::optional<uint64_t> v;
            while (!(v = q.pop(c))) {
                q.publish_head(c);
                bench::spin_loop();
            }
            if (w) s.end();
            cs = (cs ^ *v) * kFnv;
        }
        q.publish_head(c);
        consumer_cs = cs;
        popped = expected;
    });

    if (fail) {
        for (uint64_t i = 0; i < kFailPrefix; ++i) {
            if (!q.push(p, lcg.next())) ++failures;
        }
        q.publish_tail(p);
        first = kFailPrefix;
    }
    q.expected = kN - failures;
    q.go.store(true, std::memory_order_release);
    for (uint64_t i = first; i < kN; ++i) {
        const uint64_t v = lcg.next();
        while (!q.push(p, v)) {
            q.publish_tail(p);
            bench::spin_loop();
        }
    }
    q.publish_tail(p);
    consumer.join();
    const uint64_t ns = bench::now_ns() - start;

    if (popped != kN - failures || (fail && failures != kFailPrefix - kCap)) std::abort();
    const uint64_t checksum = consumer_cs + popped;
    if (fail) {
        s.report_failures(kN, ns, checksum, failures);
    } else {
        s.report(kN, ns, checksum);
    }
    return 0;
}
