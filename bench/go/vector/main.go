// vector: 4 rounds of 5,000,000 u64 pushes into a cleared slice (capacity
// retained), then a sum pass over the slice view.
package main

import "github.com/dshills/kern/bench/go/benchutil"

const (
	rounds = uint64(4)
	per    = uint64(5000000)
	ops    = rounds * per
)

func sumSlice(items []uint64) uint64 {
	var total uint64
	for _, x := range items {
		total += x
	}
	return total
}

func main() {
	var v []uint64
	s := benchutil.NewSampler(ops)
	var checksum uint64

	start := benchutil.NowNS()
	for r := uint64(0); r < rounds; r++ {
		v = v[:0]
		for k := uint64(0); k < per; k++ {
			g := r*per + k
			w := s.Want(g)
			if w {
				s.Begin()
			}
			v = append(v, g*3)
			if w {
				s.End()
			}
		}
		checksum += sumSlice(v)
	}
	ns := benchutil.NowNS() - start

	if v[0] != (rounds-1)*per*3 {
		benchutil.Abort()
	}
	s.Report(ops, ns, checksum)
}
