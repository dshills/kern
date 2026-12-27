// arena_ast: build a balanced 1,000,000-node binary expression tree in a
// slice arena addressed by u32 index, then evaluate modulo 2^32 - 5.
package main

import "github.com/dshills/kern/bench/go/benchutil"

const (
	nOps = uint64(1000000)
	mod  = uint64(4294967291)

	kindNum uint8 = 0
	kindAdd uint8 = 1
	kindMul uint8 = 2
)

type expr struct {
	num  uint64
	l, r uint32
	kind uint8
}

type arena struct {
	nodes []expr
	samp  *benchutil.Sampler
}

func (a *arena) alloc(e expr) uint32 {
	w := a.samp.Want(uint64(len(a.nodes)))
	if w {
		a.samp.Begin()
	}
	id := uint32(len(a.nodes))
	a.nodes = append(a.nodes, e)
	if w {
		a.samp.End()
	}
	return id
}

func (a *arena) build(lcg *benchutil.LCG, n uint64) uint32 {
	if n == 1 {
		return a.alloc(expr{num: lcg.Next() >> 40, kind: kindNum})
	}
	m := n - 1
	l := m / 2
	if l%2 == 0 {
		l--
	}
	left := a.build(lcg, l)
	right := a.build(lcg, m-l)
	k := kindMul
	if lcg.Next()>>63 != 0 {
		k = kindAdd
	}
	return a.alloc(expr{l: left, r: right, kind: k})
}

func (a *arena) eval(id uint32) uint64 {
	e := &a.nodes[id]
	switch e.kind {
	case kindNum:
		return e.num
	case kindAdd:
		return (a.eval(e.l) + a.eval(e.r)) % mod
	default:
		return (a.eval(e.l) * a.eval(e.r)) % mod
	}
}

func main() {
	samp := benchutil.NewSampler(nOps)
	a := arena{samp: &samp}

	start := benchutil.NowNS()
	lcg := benchutil.NewLCG(benchutil.LCGSeed)
	a.alloc(expr{kind: kindNum})
	root := a.build(&lcg, nOps-1)
	checksum := a.eval(root) + nOps
	ns := benchutil.NowNS() - start

	if uint64(len(a.nodes)) != nOps {
		benchutil.Abort()
	}
	samp.Report(nOps, ns, checksum)
}
