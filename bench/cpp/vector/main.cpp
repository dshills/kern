// vector: 4 rounds of 5,000,000 u64 pushes into a cleared std::vector
// (retaining capacity), then a sum pass over a std::span view.
#include "../bench.hpp"

#include <span>
#include <vector>

namespace {

constexpr uint64_t kRounds = 4;
constexpr uint64_t kPer = 5000000;
constexpr uint64_t kOps = kRounds * kPer;

uint64_t sum_view(std::span<const uint64_t> items) noexcept {
    uint64_t total = 0;
    for (uint64_t x : items) total += x;
    return total;
}

}  // namespace

int main() {
    std::vector<uint64_t> v;
    bench::Sampler s(kOps);
    uint64_t checksum = 0;

    const uint64_t start = bench::now_ns();
    for (uint64_t r = 0; r < kRounds; ++r) {
        v.clear();
        for (uint64_t k = 0; k < kPer; ++k) {
            const uint64_t g = r * kPer + k;
            const bool w = s.want(g);
            if (w) s.begin();
            v.push_back(g * 3);
            if (w) s.end();
        }
        checksum += sum_view(v);
    }
    const uint64_t ns = bench::now_ns() - start;

    if (v.at(0) != (kRounds - 1) * kPer * 3) std::abort();
    s.report(kOps, ns, checksum);
    return 0;
}
