// page_frame_allocator: 65,536-frame bitmap allocator using math/bits.
package main

import (
	"math/bits"

	"github.com/dshills/kern/bench/go/benchutil"
)

const (
	nOps      = uint64(10000000)
	numFrames = 65536
	words     = numFrames / 64
	maxHeld   = 4096
	fnvPrime  = uint64(0x100000001b3)
)

type frameAlloc struct {
	bitmap    [words]uint64
	freeCount uint64
	hint      int
}

func newFrameAlloc(failMode bool) *frameAlloc {
	a := &frameAlloc{freeCount: numFrames}
	for i := range a.bitmap {
		a.bitmap[i] = ^uint64(0)
	}
	if failMode {
		for w := 1024 / 64; w < words; w++ {
			a.bitmap[w] = 0
		}
		a.freeCount = 1024
	}
	return a
}

func (a *frameAlloc) alloc() (uint32, bool) {
	if a.freeCount == 0 {
		return 0, false
	}
	w := a.hint
	for step := 0; step < words; step++ {
		word := a.bitmap[w]
		if word != 0 {
			bit := uint32(bits.TrailingZeros64(word))
			a.bitmap[w] = word & (word - 1)
			a.freeCount--
			a.hint = w
			return uint32(w*64) + bit, true
		}
		w = (w + 1) & (words - 1)
	}
	benchutil.Abort()
	return 0, false
}

func (a *frameAlloc) free(f uint32) bool {
	if f >= numFrames {
		return false
	}
	w := int(f / 64)
	m := uint64(1) << (f % 64)
	if a.bitmap[w]&m != 0 {
		return false
	}
	a.bitmap[w] |= m
	a.freeCount++
	if w < a.hint {
		a.hint = w
	}
	return true
}

func main() {
	failMode := benchutil.FailMode()
	alloc := newFrameAlloc(failMode)
	var held [maxHeld]uint32
	hhead, hlen := 0, 0

	s := benchutil.NewSampler(nOps)
	var checksum, failures uint64
	lcg := benchutil.NewLCG(benchutil.LCGSeed)

	start := benchutil.NowNS()
	for i := uint64(0); i < nOps; i++ {
		x := lcg.Next()
		doAlloc := hlen == 0 || ((x>>63) == 0 && hlen < maxHeld)
		w := s.Want(i)
		if w {
			s.Begin()
		}
		if doAlloc {
			if f, ok := alloc.alloc(); ok {
				held[(hhead+hlen)&(maxHeld-1)] = f
				hlen++
				checksum = (checksum ^ uint64(f)) * fnvPrime
			} else {
				failures++
			}
		} else {
			f := held[hhead]
			hhead = (hhead + 1) & (maxHeld - 1)
			hlen--
			if !alloc.free(f) {
				benchutil.Abort()
			}
			checksum = (checksum ^ (uint64(f) | (uint64(1) << 32))) * fnvPrime
		}
		if w {
			s.End()
		}
	}
	ns := benchutil.NowNS() - start

	checksum += alloc.freeCount
	if !failMode && failures != 0 {
		benchutil.Abort()
	}
	if failMode {
		s.ReportFailures(nOps, ns, checksum, failures)
	} else {
		s.Report(nOps, ns, checksum)
	}
}
