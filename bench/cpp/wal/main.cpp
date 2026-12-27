// wal: append 2,000,000 64-byte records with 16-byte LE headers and IEEE CRC-32
// to an in-memory log, then replay and verify every CRC.
#include "../bench.hpp"

#include <array>
#include <span>
#include <vector>

namespace {

constexpr uint64_t kN = 2000000;
constexpr std::size_t kPayload = 64;
constexpr std::size_t kHdr = 16;

constexpr std::array<uint32_t, 256> make_crc_table() noexcept {
    std::array<uint32_t, 256> t{};
    for (uint32_t i = 0; i < 256; ++i) {
        uint32_t c = i;
        for (int k = 0; k < 8; ++k) c = (c & 1u) ? (0xEDB88320u ^ (c >> 1)) : (c >> 1);
        t[i] = c;
    }
    return t;
}

constexpr auto kCrcTable = make_crc_table();

uint32_t crc32(std::span<const uint8_t> data) noexcept {
    uint32_t c = 0xFFFFFFFFu;
    for (uint8_t b : data) c = kCrcTable[(c ^ b) & 0xFFu] ^ (c >> 8);
    return c ^ 0xFFFFFFFFu;
}

void put_u64(uint8_t *p, uint64_t v) noexcept {
    for (int i = 0; i < 8; ++i) p[i] = static_cast<uint8_t>(v >> (8 * i));
}
void put_u32(uint8_t *p, uint32_t v) noexcept {
    for (int i = 0; i < 4; ++i) p[i] = static_cast<uint8_t>(v >> (8 * i));
}
uint64_t get_u64(const uint8_t *p) noexcept {
    uint64_t v = 0;
    for (int i = 0; i < 8; ++i) v |= static_cast<uint64_t>(p[i]) << (8 * i);
    return v;
}
uint32_t get_u32(const uint8_t *p) noexcept {
    uint32_t v = 0;
    for (int i = 0; i < 4; ++i) v |= static_cast<uint32_t>(p[i]) << (8 * i);
    return v;
}

class Wal {
public:
    uint64_t append(std::span<const uint8_t> payload) {
        std::array<uint8_t, kHdr> hdr{};
        const uint64_t lsn = next_lsn_;
        put_u64(hdr.data(), lsn);
        put_u32(hdr.data() + 8, static_cast<uint32_t>(payload.size()));
        put_u32(hdr.data() + 12, crc32(payload));
        extend(hdr);
        extend(payload);
        next_lsn_ = lsn + 1;
        return lsn;
    }

    std::span<const uint8_t> bytes() const noexcept { return buf_; }

private:
    void extend(std::span<const uint8_t> data) {
        const std::size_t old_size = buf_.size();
        buf_.resize(old_size + data.size());
        std::memcpy(buf_.data() + old_size, data.data(), data.size());
    }

    std::vector<uint8_t> buf_;
    uint64_t next_lsn_ = 0;
};

uint64_t replay(std::span<const uint8_t> data, uint64_t &count) {
    uint64_t cs = 0;
    std::size_t off = 0;
    while (off + kHdr <= data.size()) {
        const uint64_t lsn = get_u64(data.data() + off);
        const uint32_t n = get_u32(data.data() + off + 8);
        const uint32_t crc = get_u32(data.data() + off + 12);
        const std::size_t end = off + kHdr + n;
        if (end > data.size()) std::abort();
        if (crc32(data.subspan(off + kHdr, n)) != crc) std::abort();
        cs = (cs ^ ((lsn << 32) | crc)) * 0x100000001b3ull;
        ++count;
        off = end;
    }
    return cs;
}

}  // namespace

int main() {
    Wal w;
    bench::Sampler s(kN);
    std::array<uint8_t, kPayload> payload{};
    uint64_t count = 0;

    const uint64_t start = bench::now_ns();
    for (uint64_t i = 0; i < kN; ++i) {
        for (uint64_t j = 0; j < kPayload / 8; ++j) {
            put_u64(payload.data() + 8 * j, (i + 1) * 0x9E3779B97F4A7C15ull + j);
        }
        const bool ws = s.want(i);
        if (ws) s.begin();
        const uint64_t lsn = w.append(payload);
        if (ws) s.end();
        if (lsn != i) std::abort();
    }
    const uint64_t checksum = replay(w.bytes(), count);
    const uint64_t ns = bench::now_ns() - start;

    if (count != kN) std::abort();
    s.report(kN, ns, checksum);
    return 0;
}
