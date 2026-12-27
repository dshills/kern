// ring_buffer: 50,000,000 push/pop operations through an inline 1024-slot ring.
package main

import "github.com/dshills/kern/bench/go/benchutil"

const (
	nOps = uint64(50000000)
	capN = 1024
)

type ring struct {
	slots [capN]uint64
	head  int
	tail  int
	len   int
}

func (r *ring) push(v uint64) bool {
	if r.len == capN {
		return false
	}
	r.slots[r.tail] = v
	r.tail = (r.tail + 1) & (capN - 1)
	r.len++
	return true
}

func (r *ring) pop() (uint64, bool) {
	if r.len == 0 {
		return 0, false
	}
	v := r.slots[r.head]
	r.head = (r.head + 1) & (capN - 1)
	r.len--
	return v, true
}

func main() {
	var r ring
	for i := uint64(0); i < 512; i++ {
		if !r.push(i) {
			benchutil.Abort()
		}
	}
	s := benchutil.NewSampler(nOps)
	var checksum uint64

	start := benchutil.NowNS()
	for i := uint64(0); i < nOps; i++ {
		w := s.Want(i)
		if w {
			s.Begin()
		}
		if !r.push(512 + i) {
			benchutil.Abort()
		}
		p, ok := r.pop()
		if !ok {
			benchutil.Abort()
		}
		if w {
			s.End()
		}
		checksum = (checksum ^ p) * 0x100000001b3
	}
	ns := benchutil.NowNS() - start

	if r.len != 512 {
		benchutil.Abort()
	}
	s.Report(nOps, ns, checksum)
}
