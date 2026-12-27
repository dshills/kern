// thread_pool: 4 std::thread workers pulling 1,000,000 fixed-size jobs from a
// mutex+condvar FIFO ring fed in batches of 1024.
#include "../bench.hpp"

#include <array>
#include <condition_variable>
#include <mutex>
#include <thread>
#include <vector>

namespace {

constexpr uint64_t kN = 1000000;
constexpr int kWorkers = 4;
constexpr std::size_t kBatch = 1024;
constexpr std::size_t kQCap = 2048;
constexpr std::size_t kBlocks = 4096;
constexpr std::size_t kWords = 64;

struct Queue {
    std::mutex mu;
    std::condition_variable ready;
    std::condition_variable space;
    std::array<uint64_t, kQCap> ring{};
    std::size_t head = 0;
    std::size_t len = 0;
    uint64_t total = 0;
    uint64_t done_jobs = 0;
    bool done = false;
};

uint64_t run_job(const std::vector<uint64_t> &words, uint64_t b) noexcept {
    const uint64_t *blk = words.data() + (b & (kBlocks - 1)) * kWords;
    uint64_t sum = 0;
    for (std::size_t j = 0; j < kWords; ++j) sum += blk[j];
    return sum ^ b;
}

}  // namespace

int main() {
    std::vector<uint64_t> words(kBlocks * kWords);
    for (uint64_t k = 0; k < words.size(); ++k) words[k] = k * 0x9E3779B97F4A7C15ull;

    Queue q;
    bench::Sampler s0(kN);
    std::vector<std::thread> threads;
    threads.reserve(kWorkers);

    const uint64_t start = bench::now_ns();
    for (int t = 0; t < kWorkers; ++t) {
        const bool sample = (t == 0);
        threads.emplace_back([&, sample]() {
            uint64_t pending = 0, i = 0;
            bool have = false;
            for (;;) {
                const bool w = sample && s0.want(i);
                if (w) s0.begin();
                uint64_t b = 0;
                {
                    std::unique_lock<std::mutex> lk(q.mu);
                    if (have) {
                        q.total += pending;
                        ++q.done_jobs;
                        have = false;
                    }
                    q.ready.wait(lk, [&] { return q.len > 0 || q.done; });
                    if (q.len == 0) return;
                    b = q.ring[q.head];
                    q.head = (q.head + 1) & (kQCap - 1);
                    --q.len;
                    if (q.len == kBatch) q.space.notify_one();
                }
                pending = run_job(words, b);
                have = true;
                if (w) s0.end();
                ++i;
            }
        });
    }

    for (uint64_t b = 0; b < kN; b += kBatch) {
        const uint64_t n = (kN - b < kBatch) ? (kN - b) : kBatch;
        {
            std::unique_lock<std::mutex> lk(q.mu);
            q.space.wait(lk, [&] { return q.len <= kBatch; });
            for (uint64_t k = 0; k < n; ++k) {
                q.ring[(q.head + q.len) & (kQCap - 1)] = b + k;
                ++q.len;
            }
        }
        q.ready.notify_all();
    }
    {
        std::lock_guard<std::mutex> lk(q.mu);
        q.done = true;
    }
    q.ready.notify_all();
    for (auto &th : threads) th.join();
    const uint64_t ns = bench::now_ns() - start;

    if (q.done_jobs != kN) std::abort();
    const uint64_t checksum = q.total + kN;
    s0.report(kN, ns, checksum);
    return 0;
}
