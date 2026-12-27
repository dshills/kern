// hash_table: N=5,000,000 open-addressing inserts (linear probing, Fibonacci
// hash, SoA states/keys/vals, grow at 3/4 load) followed by lookups.
#include "../bench.hpp"

#include <optional>
#include <vector>

namespace {

constexpr uint64_t kN = 5000000;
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
        std::size_t i = static_cast<std::size_t>((key * 0x9E3779B97F4A7C15ull) >> (64 - bits_));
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

}  // namespace

int main() {
    HashMap m(4);
    bench::Sampler s(kN);
    uint64_t checksum = 0;

    const uint64_t start = bench::now_ns();
    bench::Lcg lcg;
    for (uint64_t i = 0; i < kN; ++i) {
        const uint64_t key = lcg.next();
        const bool w = s.want(i);
        if (w) s.begin();
        m.insert(key, i);
        if (w) s.end();
    }
    lcg = bench::Lcg{};
    for (uint64_t i = 0; i < kN; ++i) {
        const uint64_t key = lcg.next();
        const auto val = m.find(key);
        if (!val) std::abort();
        checksum += *val ^ key;
    }
    checksum += static_cast<uint64_t>(m.count());
    const uint64_t ns = bench::now_ns() - start;

    s.report(kN, ns, checksum);
    return 0;
}
