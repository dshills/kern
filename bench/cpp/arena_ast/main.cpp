// arena_ast: build a balanced 1,000,000-node binary expression tree in a
// std::vector arena addressed by u32 index, then evaluate modulo 2^32 - 5.
#include "../bench.hpp"

#include <vector>

namespace {

constexpr uint64_t kN = 1000000;
constexpr uint64_t kMod = 4294967291ull;

enum class Kind : uint8_t { Num = 0, Add = 1, Mul = 2 };

struct Expr {
    uint64_t num = 0;
    uint32_t l = 0;
    uint32_t r = 0;
    Kind kind = Kind::Num;
};

class Arena {
public:
    explicit Arena(bench::Sampler &s) : samp_(s) {}

    uint32_t alloc(const Expr &e) {
        const bool w = samp_.want(nodes_.size());
        if (w) samp_.begin();
        const uint32_t id = static_cast<uint32_t>(nodes_.size());
        nodes_.push_back(e);
        if (w) samp_.end();
        return id;
    }

    const Expr &get(uint32_t id) const {
        if (id >= nodes_.size()) std::abort();
        return nodes_[id];
    }

    std::size_t size() const noexcept { return nodes_.size(); }

private:
    std::vector<Expr> nodes_;
    bench::Sampler &samp_;
};

uint32_t build(Arena &a, bench::Lcg &lcg, uint64_t n) {
    if (n == 1) {
        return a.alloc(Expr{lcg.next() >> 40, 0, 0, Kind::Num});
    }
    const uint64_t m = n - 1;
    uint64_t l = m / 2;
    if (l % 2 == 0) --l;
    const uint32_t left = build(a, lcg, l);
    const uint32_t right = build(a, lcg, m - l);
    const Kind kind = (lcg.next() >> 63) ? Kind::Add : Kind::Mul;
    return a.alloc(Expr{0, left, right, kind});
}

uint64_t eval(const Arena &a, uint32_t id) {
    const Expr &e = a.get(id);
    switch (e.kind) {
    case Kind::Num:
        return e.num;
    case Kind::Add:
        return (eval(a, e.l) + eval(a, e.r)) % kMod;
    case Kind::Mul:
        return (eval(a, e.l) * eval(a, e.r)) % kMod;
    }
    std::abort();
}

}  // namespace

int main() {
    bench::Sampler samp(kN);
    Arena a(samp);

    const uint64_t start = bench::now_ns();
    bench::Lcg lcg;
    a.alloc(Expr{0, 0, 0, Kind::Num});
    const uint32_t root = build(a, lcg, kN - 1);
    const uint64_t checksum = eval(a, root) + kN;
    const uint64_t ns = bench::now_ns() - start;

    if (a.size() != kN) std::abort();
    samp.report(kN, ns, checksum);
    return 0;
}
