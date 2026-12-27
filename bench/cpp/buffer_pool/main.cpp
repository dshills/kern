// buffer_pool: 256 4 KiB frames with LRU eviction over a 1024-page backing store.
#include "../bench.hpp"

#include <array>
#include <limits>
#include <memory>
#include <optional>
#include <vector>

namespace {

constexpr uint64_t kN = 5000000;
constexpr std::size_t kPages = 1024;
constexpr std::size_t kFrames = 256;
constexpr std::size_t kPageSize = 4096;
constexpr uint32_t kNone = 0xFFFFFFFFu;
constexpr uint64_t kEmptyPage = std::numeric_limits<uint64_t>::max();

uint64_t get_u64(const uint8_t *p) noexcept {
    uint64_t v = 0;
    for (int i = 7; i >= 0; --i) v = (v << 8) | p[i];
    return v;
}

void put_u64(uint8_t *p, uint64_t v) noexcept {
    for (int i = 0; i < 8; ++i) p[i] = static_cast<uint8_t>(v >> (8 * i));
}

struct Frame {
    std::array<uint8_t, kPageSize> data{};
    uint64_t page = kEmptyPage;
    uint64_t last = 0;
    uint32_t pins = 0;
    bool dirty = false;
};

class BufferPool {
public:
    BufferPool() : store_(kPages) {
        table_.fill(kNone);
        for (uint64_t p = 0; p < kPages; ++p) put_u64(store_[p].data(), p);
    }

    std::optional<int> pin(uint64_t p) noexcept {
        const uint32_t f = table_[p];
        if (f != kNone) {
            ++frames_[f].pins;
            return static_cast<int>(f);
        }
        int victim = -1;
        uint64_t best = std::numeric_limits<uint64_t>::max();
        for (std::size_t i = 0; i < kFrames; ++i) {
            const Frame &fr = frames_[i];
            if (fr.pins == 0 && fr.last < best) {
                best = fr.last;
                victim = static_cast<int>(i);
            }
        }
        if (victim < 0) return std::nullopt;
        Frame &fr = frames_[victim];
        if (fr.page != kEmptyPage) {
            table_[fr.page] = kNone;
            if (fr.dirty) std::memcpy(store_[fr.page].data(), fr.data.data(), kPageSize);
            fr.dirty = false;
            ++evictions_;
        }
        std::memcpy(fr.data.data(), store_[p].data(), kPageSize);
        fr.page = p;
        fr.pins = 1;
        table_[p] = static_cast<uint32_t>(victim);
        return victim;
    }

    void unpin(int f) noexcept {
        --frames_[f].pins;
        frames_[f].last = ++tick_;
    }

    Frame &frame(int f) noexcept { return frames_[f]; }

    void flush_all() noexcept {
        for (Frame &fr : frames_) {
            if (fr.page != kEmptyPage && fr.dirty) {
                std::memcpy(store_[fr.page].data(), fr.data.data(), kPageSize);
            }
        }
    }

    uint64_t final_checksum_tail() const noexcept {
        uint64_t sum = 0;
        for (uint64_t p = 0; p < kPages; ++p) sum += get_u64(store_[p].data() + 8) * (p + 1);
        return sum + evictions_;
    }

private:
    std::array<Frame, kFrames> frames_{};
    std::array<uint32_t, kPages> table_{};
    uint64_t tick_ = 0;
    uint64_t evictions_ = 0;
    std::vector<std::array<uint8_t, kPageSize>> store_;
};

}  // namespace

int main() {
    const bool fail = bench::fail_mode();
    auto bp = std::make_unique<BufferPool>();
    if (fail) {
        for (uint64_t p = 0; p < kFrames; ++p) {
            const auto f = bp->pin(p);
            if (!f || *f != static_cast<int>(p)) std::abort();
        }
    }

    bench::Sampler s(kN);
    uint64_t checksum = 0, failures = 0;
    bench::Lcg lcg;

    const uint64_t start = bench::now_ns();
    for (uint64_t i = 0; i < kN; ++i) {
        const uint64_t x = lcg.next();
        const uint64_t p = (x >> 56) < 224 ? ((x >> 32) & 127) : ((x >> 32) & 1023);
        const bool w = s.want(i);
        if (w) s.begin();
        const auto f = bp->pin(p);
        if (f) {
            Frame &fr = bp->frame(*f);
            uint8_t *d = fr.data.data();
            if (get_u64(d) != p) std::abort();
            put_u64(d + 8, get_u64(d + 8) + 1);
            fr.dirty = true;
            bp->unpin(*f);
        }
        if (w) s.end();
        if (f) {
            checksum += p | (static_cast<uint64_t>(*f) << 16);
        } else {
            ++failures;
        }
    }
    const uint64_t ns = bench::now_ns() - start;

    bp->flush_all();
    checksum += bp->final_checksum_tail();
    if (!fail && failures != 0) std::abort();

    if (fail) {
        s.report_failures(kN, ns, checksum, failures);
    } else {
        s.report(kN, ns, checksum);
    }
    return 0;
}
