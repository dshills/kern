// lock_protected_map: 4 threads sharing an open-addressing hash map behind
// one std::mutex (1M ops each: 25% inserts, 75% lookups).
#include "../bench.hpp"

#include <array>
#include <mutex>
#include <optional>
#include <thread>
#include <vector>

namespace {

constexpr uint64_t kN = 4000000;
constexpr int kThreads = 4;
constexpr uint64_t kPerThread = kN / kThreads;
constexpr uint64_t kInitKeys = 262144;
constexpr uint64_t kGold = 0x9E3779B97F4A7C15ull;
constexpr uint8_t kEmpty = 0;
constexpr uint8_t kFull = 2;

class HashMap {
public:
    explicit HashMap(unsigned bits = 4) { init(bits); }

    void insert(uint64_t key, uint64_t val) {
        if (count_ * 4 >= cap_ * 3) grow();
        const std::size_t i = probe(key);
        if (states_[i] == kFull) {
            vals_[i] = val;
            return;
        }
        states_[i] = kFull;
        keys_[i] = key;
        vals_[i] = val;
        ++count_;
    }

    std::optional<uint64_t> find(uint64_t key) const noexcept {
        const std::size_t i = probe(key);
        if (states_[i] != kFull) return std::nullopt;
        return vals_[i];
    }

    std::size_t count() const noexcept { return count_; }

private:
    void init(unsigned bits) {
        bits_ = bits;
        cap_ = std::size_t{1} << bits;
        count_ = 0;
        states_.assign(cap_, kEmpty);
        keys_.resize(cap_);
        vals_.resize(cap_);
    }

    std::size_t probe(uint64_t key) const noexcept {
        const std::size_t mask = cap_ - 1;
        std::size_t i = static_cast<std::size_t>((key * kGold) >> (64 - bits_));
        while (states_[i] == kFull && keys_[i] != key) i = (i + 1) & mask;
        return i;
    }

    void grow() {
        HashMap next(bits_ + 1);
        for (std::size_t i = 0; i < cap_; ++i) {
            if (states_[i] == kFull) next.insert(keys_[i], vals_[i]);
        }
        *this = std::move(next);
    }

    std::vector<uint8_t> states_;
    std::vector<uint64_t> keys_;
    std::vector<uint64_t> vals_;
    std::size_t cap_ = 0;
    std::size_t count_ = 0;
    unsigned bits_ = 0;
};

struct LockedMap {
    std::mutex mu;
    HashMap map{4};
};

}  // namespace

int main() {
    LockedMap lm;
    for (uint64_t k = 0; k < kInitKeys; ++k) lm.map.insert(k, k * kGold);

    std::array<uint64_t, kThreads> per_cs{};
    bench::Sampler s0(kN);
    std::vector<std::thread> threads;
    threads.reserve(kThreads);

    const uint64_t start = bench::now_ns();
    for (int t = 0; t < kThreads; ++t) {
        threads.emplace_back([&, t]() {
            bench::Lcg lcg{bench::kLcgSeed + static_cast<uint64_t>(t)};
            uint64_t cs = 0;
            for (uint64_t i = 0; i < kPerThread; ++i) {
                const uint64_t x = lcg.next();
                const bool w = (t == 0) && s0.want(i);
                if (w) s0.begin();
                if ((x >> 62) == 0) {
                    const uint64_t key = kInitKeys + (x >> 46);
                    {
                        std::lock_guard<std::mutex> lk(lm.mu);
                        lm.map.insert(key, key * kGold);
                    }
                    cs += key;
                } else {
                    const uint64_t key = x >> 46;
                    std::optional<uint64_t> val;
                    {
                        std::lock_guard<std::mutex> lk(lm.mu);
                        val = lm.map.find(key);
                    }
                    if (!val) std::abort();
                    cs += *val ^ key;
                }
                if (w) s0.end();
            }
            per_cs[t] = cs;
        });
    }
    for (auto &th : threads) th.join();
    const uint64_t ns = bench::now_ns() - start;

    uint64_t checksum = 0;
    for (uint64_t c : per_cs) checksum += c;
    checksum += lm.map.count();
    s0.report(kN, ns, checksum);
    return 0;
}
