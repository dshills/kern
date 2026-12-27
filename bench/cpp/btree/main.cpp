// btree: N=2,000,000 distinct u64 keys inserted into an order-16 B-tree
// stored in a std::vector pool (CLRS preemptive splitting), then in-order traversal.
#include "../bench.hpp"

#include <array>
#include <vector>

namespace {

constexpr uint64_t kN = 2000000;
constexpr uint32_t kMaxK = 15;
constexpr uint32_t kT = 8;

struct Node {
    std::array<uint64_t, kMaxK> keys{};
    std::array<uint64_t, kMaxK> vals{};
    std::array<uint32_t, kMaxK + 1> children{};
    uint32_t count = 0;
    bool leaf = true;
};

class BTree {
public:
    BTree() {
        nodes_.reserve(16);
        root_ = alloc_node(true);
    }

    void insert(uint64_t key, uint64_t val) {
        if (at(root_).count == kMaxK) {
            const uint32_t s = alloc_node(false);
            at(s).children[0] = root_;
            root_ = s;
            split_child(s, 0);
        }
        uint32_t x = root_;
        for (;;) {
            Node *n = &at(x);
            uint32_t i = n->count;
            while (i > 0 && key < n->keys[i - 1]) --i;
            if (i > 0 && n->keys[i - 1] == key) {
                n->vals[i - 1] = val;
                return;
            }
            if (n->leaf) {
                for (uint32_t k = n->count; k > i; --k) {
                    n->keys[k] = n->keys[k - 1];
                    n->vals[k] = n->vals[k - 1];
                }
                n->keys[i] = key;
                n->vals[i] = val;
                ++n->count;
                return;
            }
            if (at(n->children[i]).count == kMaxK) {
                split_child(x, i);
                n = &at(x);
                if (key == n->keys[i]) {
                    n->vals[i] = val;
                    return;
                }
                if (key > n->keys[i]) ++i;
            }
            x = n->children[i];
        }
    }

    void traverse(uint64_t &checksum, uint64_t &pos) const { traverse_node(root_, checksum, pos); }
    std::size_t node_count() const noexcept { return nodes_.size(); }

private:
    uint32_t alloc_node(bool leaf) {
        const uint32_t id = static_cast<uint32_t>(nodes_.size());
        Node n;
        n.leaf = leaf;
        nodes_.push_back(n);
        return id;
    }

    Node &at(uint32_t id) {
        if (id >= nodes_.size()) std::abort();
        return nodes_[id];
    }

    const Node &at(uint32_t id) const {
        if (id >= nodes_.size()) std::abort();
        return nodes_[id];
    }

    void split_child(uint32_t p, uint32_t i) {
        const uint32_t l = at(p).children[i];
        const bool l_leaf = at(l).leaf;
        const uint32_t r = alloc_node(l_leaf);
        Node &left = at(l);
        Node &right = at(r);
        Node &par = at(p);

        right.count = kT - 1;
        for (uint32_t k = 0; k < kT - 1; ++k) {
            right.keys[k] = left.keys[k + kT];
            right.vals[k] = left.vals[k + kT];
        }
        if (!left.leaf) {
            for (uint32_t k = 0; k < kT; ++k) right.children[k] = left.children[k + kT];
        }
        left.count = kT - 1;
        for (uint32_t k = par.count; k > i; --k) par.children[k + 1] = par.children[k];
        par.children[i + 1] = r;
        for (uint32_t k = par.count; k > i; --k) {
            par.keys[k] = par.keys[k - 1];
            par.vals[k] = par.vals[k - 1];
        }
        par.keys[i] = left.keys[kT - 1];
        par.vals[i] = left.vals[kT - 1];
        ++par.count;
    }

    void traverse_node(uint32_t id, uint64_t &checksum, uint64_t &pos) const {
        const Node &n = at(id);
        for (uint32_t i = 0; i < n.count; ++i) {
            if (!n.leaf) traverse_node(n.children[i], checksum, pos);
            checksum += (n.keys[i] ^ pos) + n.vals[i];
            ++pos;
        }
        if (!n.leaf) traverse_node(n.children[n.count], checksum, pos);
    }

    std::vector<Node> nodes_;
    uint32_t root_ = 0;
};

}  // namespace

int main() {
    BTree t;
    bench::Sampler s(kN);
    uint64_t checksum = 0, pos = 0;

    const uint64_t start = bench::now_ns();
    bench::Lcg lcg;
    for (uint64_t i = 0; i < kN; ++i) {
        const uint64_t key = lcg.next();
        const bool w = s.want(i);
        if (w) s.begin();
        t.insert(key, i);
        if (w) s.end();
    }
    t.traverse(checksum, pos);
    checksum ^= static_cast<uint64_t>(t.node_count());
    const uint64_t ns = bench::now_ns() - start;

    if (pos != kN) std::abort();
    s.report(kN, ns, checksum);
    return 0;
}
