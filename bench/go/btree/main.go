// btree: N=2,000,000 distinct u64 keys inserted into an order-16 B-tree
// stored in a slice pool (CLRS preemptive splitting), then in-order traversal.
package main

import "github.com/dshills/kern/bench/go/benchutil"

const (
	nOps = uint64(2000000)
	maxK = uint32(15)
	minT = uint32(8)
)

type node struct {
	keys     [maxK]uint64
	vals     [maxK]uint64
	children [maxK + 1]uint32
	count    uint32
	leaf     bool
}

type btree struct {
	nodes []node
	root  uint32
}

func (t *btree) alloc(leaf bool) uint32 {
	id := uint32(len(t.nodes))
	t.nodes = append(t.nodes, node{leaf: leaf})
	return id
}

func (t *btree) splitChild(p, i uint32) {
	l := t.nodes[p].children[i]
	lLeaf := t.nodes[l].leaf
	r := t.alloc(lLeaf)
	left := &t.nodes[l]
	right := &t.nodes[r]
	par := &t.nodes[p]

	right.count = minT - 1
	for k := uint32(0); k < minT-1; k++ {
		right.keys[k] = left.keys[k+minT]
		right.vals[k] = left.vals[k+minT]
	}
	if !left.leaf {
		for k := uint32(0); k < minT; k++ {
			right.children[k] = left.children[k+minT]
		}
	}
	left.count = minT - 1
	for k := par.count; k > i; k-- {
		par.children[k+1] = par.children[k]
	}
	par.children[i+1] = r
	for k := par.count; k > i; k-- {
		par.keys[k] = par.keys[k-1]
		par.vals[k] = par.vals[k-1]
	}
	par.keys[i] = left.keys[minT-1]
	par.vals[i] = left.vals[minT-1]
	par.count++
}

func (t *btree) insert(key, val uint64) {
	if t.nodes[t.root].count == maxK {
		s := t.alloc(false)
		t.nodes[s].children[0] = t.root
		t.root = s
		t.splitChild(s, 0)
	}
	x := t.root
	for {
		n := &t.nodes[x]
		i := n.count
		for i > 0 && key < n.keys[i-1] {
			i--
		}
		if i > 0 && n.keys[i-1] == key {
			n.vals[i-1] = val
			return
		}
		if n.leaf {
			for k := n.count; k > i; k-- {
				n.keys[k] = n.keys[k-1]
				n.vals[k] = n.vals[k-1]
			}
			n.keys[i] = key
			n.vals[i] = val
			n.count++
			return
		}
		if t.nodes[n.children[i]].count == maxK {
			t.splitChild(x, i)
			n = &t.nodes[x]
			if key == n.keys[i] {
				n.vals[i] = val
				return
			}
			if key > n.keys[i] {
				i++
			}
		}
		x = n.children[i]
	}
}

func (t *btree) traverse(id uint32, checksum, pos *uint64) {
	n := &t.nodes[id]
	for i := uint32(0); i < n.count; i++ {
		if !n.leaf {
			t.traverse(n.children[i], checksum, pos)
		}
		*checksum += (n.keys[i] ^ *pos) + n.vals[i]
		*pos++
	}
	if !n.leaf {
		t.traverse(n.children[n.count], checksum, pos)
	}
}

func main() {
	t := btree{nodes: make([]node, 0, 16)}
	t.root = t.alloc(true)
	s := benchutil.NewSampler(nOps)
	var checksum, pos uint64

	start := benchutil.NowNS()
	lcg := benchutil.NewLCG(benchutil.LCGSeed)
	for i := uint64(0); i < nOps; i++ {
		key := lcg.Next()
		w := s.Want(i)
		if w {
			s.Begin()
		}
		t.insert(key, i)
		if w {
			s.End()
		}
	}
	t.traverse(t.root, &checksum, &pos)
	checksum ^= uint64(len(t.nodes))
	ns := benchutil.NowNS() - start

	if pos != nOps {
		benchutil.Abort()
	}
	s.Report(nOps, ns, checksum)
}
