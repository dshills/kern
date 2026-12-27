// page_frame_allocator: 65,536-frame bitmap allocator using C++20 std::countr_zero.
#include "../bench.hpp"

#include <array>
#include <bit>
#include <optional>

namespace {

constexpr uint64_t kN = 10000000;
constexpr std::size_t kFrames = 65536;
constexpr std::size_t kWords = kFrames / 64;
constexpr std::size_t kMaxHeld = 4096;
constexpr uint64_t kFnv = 0x100000001b3ull;

class FrameAllocator {
public:
    explicit FrameAllocator(bool fail_mode) noexcept {
        bits_.fill(~uint64_t{0});
        free_count_ = kFrames;
        hint_ = 0;
        if (fail_mode) {
            for (std::size_t w = 1024 / 64; w < kWords; ++w) bits_[w] = 0;
            free_count_ = 1024;
        }
    }

    std::optional<uint32_t> alloc() noexcept {
        if (free_count_ == 0) return std::nullopt;
        std::size_t w = hint_;
        for (std::size_t step = 0; step < kWords; ++step) {
            const uint64_t word = bits_[w];
            if (word != 0) {
                const uint32_t bit = static_cast<uint32_t>(std::countr_zero(word));
                bits_[w] = word & (word - 1);
                --free_count_;
                hint_ = w;
                return static_cast<uint32_t>(w * 64) + bit;
            }
            w = (w + 1) & (kWords - 1);
        }
        std::abort();
    }

    bool free_frame(uint32_t f) noexcept {
        if (f >= kFrames) return false;
        const std::size_t w = f / 64;
        const uint64_t m = uint64_t{1} << (f % 64);
        if (bits_[w] & m) return false;
        bits_[w] |= m;
        ++free_count_;
        if (w < hint_) hint_ = w;
        return true;
    }

    std::size_t free_count() const noexcept { return free_count_; }

private:
    std::array<uint64_t, kWords> bits_{};
    std::size_t free_count_ = 0;
    std::size_t hint_ = 0;
};

}  // namespace

int main() {
    const bool fail = bench::fail_mode();
    FrameAllocator alloc(fail);
    std::array<uint32_t, kMaxHeld> held{};
    std::size_t hhead = 0, hlen = 0;

    bench::Sampler s(kN);
    uint64_t checksum = 0, failures = 0;
    bench::Lcg lcg;

    const uint64_t start = bench::now_ns();
    for (uint64_t i = 0; i < kN; ++i) {
        const uint64_t x = lcg.next();
        const bool do_alloc = hlen == 0 || ((x >> 63) == 0 && hlen < kMaxHeld);
        const bool w = s.want(i);
        if (w) s.begin();
        if (do_alloc) {
            if (const auto f = alloc.alloc()) {
                held[(hhead + hlen) & (kMaxHeld - 1)] = *f;
                ++hlen;
                checksum = (checksum ^ *f) * kFnv;
            } else {
                ++failures;
            }
        } else {
            const uint32_t f = held[hhead];
            hhead = (hhead + 1) & (kMaxHeld - 1);
            --hlen;
            if (!alloc.free_frame(f)) std::abort();
            checksum = (checksum ^ (f | (uint64_t{1} << 32))) * kFnv;
        }
        if (w) s.end();
    }
    const uint64_t ns = bench::now_ns() - start;

    checksum += alloc.free_count();
    if (!fail && failures != 0) std::abort();
    if (fail) {
        s.report_failures(kN, ns, checksum, failures);
    } else {
        s.report(kN, ns, checksum);
    }
    return 0;
}
