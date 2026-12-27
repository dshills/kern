// ring_buffer: 50,000,000 push/pop operations through an inline 1024-slot ring.
#include "../bench.hpp"

#include <array>
#include <optional>

namespace {

constexpr uint64_t kN = 50000000;
constexpr std::size_t kCap = 1024;

class RingBuffer {
public:
    bool push(uint64_t v) noexcept {
        if (len_ == kCap) return false;
        if (tail_ >= kCap) std::abort();
        slots_[tail_] = v;
        tail_ = (tail_ + 1) & (kCap - 1);
        ++len_;
        return true;
    }

    std::optional<uint64_t> pop() noexcept {
        if (len_ == 0) return std::nullopt;
        if (head_ >= kCap) std::abort();
        const uint64_t v = slots_[head_];
        head_ = (head_ + 1) & (kCap - 1);
        --len_;
        return v;
    }

    std::size_t len() const noexcept { return len_; }

private:
    std::array<uint64_t, kCap> slots_{};
    std::size_t head_ = 0;
    std::size_t tail_ = 0;
    std::size_t len_ = 0;
};

}  // namespace

int main() {
    RingBuffer r;
    for (uint64_t i = 0; i < 512; ++i) {
        if (!r.push(i)) std::abort();
    }
    bench::Sampler s(kN);
    uint64_t checksum = 0;

    const uint64_t start = bench::now_ns();
    for (uint64_t i = 0; i < kN; ++i) {
        const bool w = s.want(i);
        if (w) s.begin();
        if (!r.push(512 + i)) std::abort();
        const auto p = r.pop();
        if (!p) std::abort();
        if (w) s.end();
        checksum = (checksum ^ *p) * 0x100000001b3ull;
    }
    const uint64_t ns = bench::now_ns() - start;

    if (r.len() != 512) std::abort();
    s.report(kN, ns, checksum);
    return 0;
}
