// packet_parser: generate 4096 big-endian packets, then run 10,000,000
// header parses + folded ones'-complement 16-bit payload checksums.
#include "../bench.hpp"

#include <array>
#include <optional>
#include <span>
#include <vector>

namespace {

constexpr uint64_t kN = 10000000;
constexpr std::size_t kP = 4096;
constexpr std::size_t kHdr = 32;

struct Header {
    uint32_t magic, src, dst, seq, ts;
    uint16_t hdr_len, src_port, dst_port, payload_len, csum;
    uint8_t version, flags;
};

uint16_t rd16(const uint8_t *p) noexcept { return static_cast<uint16_t>((p[0] << 8) | p[1]); }
uint32_t rd32(const uint8_t *p) noexcept {
    return (static_cast<uint32_t>(p[0]) << 24) | (static_cast<uint32_t>(p[1]) << 16) |
           (static_cast<uint32_t>(p[2]) << 8) | p[3];
}
void wr16(uint8_t *p, uint16_t v) noexcept {
    p[0] = static_cast<uint8_t>(v >> 8);
    p[1] = static_cast<uint8_t>(v);
}
void wr32(uint8_t *p, uint32_t v) noexcept {
    wr16(p, static_cast<uint16_t>(v >> 16));
    wr16(p + 2, static_cast<uint16_t>(v));
}

uint16_t sum16(std::span<const uint8_t> data) noexcept {
    uint32_t s = 0;
    std::size_t i = 0;
    for (; i + 1 < data.size(); i += 2) s += rd16(data.data() + i);
    if (i < data.size()) s += static_cast<uint32_t>(data[i]) << 8;
    while (s >> 16) s = (s & 0xFFFFu) + (s >> 16);
    return static_cast<uint16_t>(s);
}

std::optional<Header> parse(std::span<const uint8_t> pkt) noexcept {
    if (pkt.size() < kHdr) return std::nullopt;
    const uint8_t *p = pkt.data();
    Header h{};
    h.magic = rd32(p);
    h.version = p[4];
    h.flags = p[5];
    h.hdr_len = rd16(p + 6);
    h.src = rd32(p + 8);
    h.dst = rd32(p + 12);
    h.src_port = rd16(p + 16);
    h.dst_port = rd16(p + 18);
    h.seq = rd32(p + 20);
    h.payload_len = rd16(p + 24);
    h.csum = rd16(p + 26);
    h.ts = rd32(p + 28);
    if (h.magic != 0xCAFEF00Du || h.hdr_len != kHdr) return std::nullopt;
    if (sum16(pkt.first(kHdr)) != 0xFFFFu) return std::nullopt;
    if (kHdr + h.payload_len > pkt.size()) return std::nullopt;
    return h;
}

std::size_t gen_packet(std::vector<uint8_t> &buf, std::size_t off, bench::Lcg &lcg) {
    const uint64_t x1 = lcg.next(), x2 = lcg.next(), x3 = lcg.next();
    uint8_t *p = buf.data() + off;
    const uint16_t plen = static_cast<uint16_t>(16 + (x3 >> 57));
    const uint32_t seq = static_cast<uint32_t>(x2);
    wr32(p, 0xCAFEF00Du);
    p[4] = 1;
    p[5] = static_cast<uint8_t>(x3 >> 32);
    wr16(p + 6, kHdr);
    wr32(p + 8, static_cast<uint32_t>(x1 >> 32));
    wr32(p + 12, static_cast<uint32_t>(x1));
    wr16(p + 16, static_cast<uint16_t>(x2 >> 48));
    wr16(p + 18, static_cast<uint16_t>(x2 >> 32));
    wr32(p + 20, seq);
    wr16(p + 24, plen);
    wr16(p + 26, 0);
    wr32(p + 28, static_cast<uint32_t>(x3));
    wr16(p + 26, static_cast<uint16_t>(~sum16(std::span<const uint8_t>(p, kHdr))));
    for (uint32_t j = 0; j < plen; ++j) p[kHdr + j] = static_cast<uint8_t>(seq + j);
    return off + kHdr + plen;
}

}  // namespace

int main() {
    std::array<std::size_t, kP> offsets{};
    std::vector<uint8_t> buf(kP * (kHdr + 144));
    bench::Lcg lcg;
    std::size_t len = 0;
    for (std::size_t i = 0; i < kP; ++i) {
        offsets[i] = len;
        len = gen_packet(buf, len, lcg);
    }
    const std::span<const uint8_t> all(buf.data(), len);
    bench::Sampler s(kN);
    uint64_t checksum = 0;

    const uint64_t start = bench::now_ns();
    for (uint64_t i = 0; i < kN; ++i) {
        const std::size_t off = offsets[i & (kP - 1)];
        const bool w = s.want(i);
        if (w) s.begin();
        const auto h = parse(all.subspan(off));
        if (!h) std::abort();
        const uint16_t psum = sum16(all.subspan(off + kHdr, h->payload_len));
        if (w) s.end();
        checksum += static_cast<uint64_t>(h->seq) ^ (static_cast<uint64_t>(psum) << 32);
    }
    const uint64_t ns = bench::now_ns() - start;

    s.report(kN, ns, checksum);
    return 0;
}
