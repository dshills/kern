// buffer_pool: 256 4 KiB frames with LRU eviction over a 1024-page backing store.
package main

import (
	"encoding/binary"
	"math"

	"github.com/dshills/kern/bench/go/benchutil"
)

const (
	nOps      = uint64(5000000)
	numPages  = 1024
	numFrames = 256
	pageSize  = 4096
	noneFrame = uint32(0xFFFFFFFF)
	emptyPage = math.MaxUint64
)

type frame struct {
	data  [pageSize]byte
	page  uint64
	last  uint64
	pins  uint32
	dirty bool
}

type bufferPool struct {
	frames    [numFrames]frame
	table     [numPages]uint32
	tick      uint64
	evictions uint64
	store     [][pageSize]byte
}

func newBufferPool() *bufferPool {
	bp := &bufferPool{
		store: make([][pageSize]byte, numPages),
	}
	for p := uint64(0); p < numPages; p++ {
		binary.LittleEndian.PutUint64(bp.store[p][0:8], p)
		bp.table[p] = noneFrame
	}
	for i := range bp.frames {
		bp.frames[i].page = emptyPage
	}
	return bp
}

func (bp *bufferPool) pin(p uint64) (int, bool) {
	f := bp.table[p]
	if f != noneFrame {
		bp.frames[f].pins++
		return int(f), true
	}
	victim := -1
	best := uint64(math.MaxUint64)
	for i := range bp.frames {
		fr := &bp.frames[i]
		if fr.pins == 0 && fr.last < best {
			best = fr.last
			victim = i
		}
	}
	if victim < 0 {
		return -1, false
	}
	fr := &bp.frames[victim]
	if fr.page != emptyPage {
		bp.table[fr.page] = noneFrame
		if fr.dirty {
			bp.store[fr.page] = fr.data
		}
		fr.dirty = false
		bp.evictions++
	}
	fr.data = bp.store[p]
	fr.page = p
	fr.pins = 1
	bp.table[p] = uint32(victim)
	return victim, true
}

func (bp *bufferPool) unpin(f int) {
	bp.frames[f].pins--
	bp.tick++
	bp.frames[f].last = bp.tick
}

func main() {
	failMode := benchutil.FailMode()
	bp := newBufferPool()
	if failMode {
		for p := uint64(0); p < numFrames; p++ {
			f, ok := bp.pin(p)
			if !ok || f != int(p) {
				benchutil.Abort()
			}
		}
	}

	s := benchutil.NewSampler(nOps)
	var checksum, failures uint64
	lcg := benchutil.NewLCG(benchutil.LCGSeed)

	start := benchutil.NowNS()
	for i := uint64(0); i < nOps; i++ {
		x := lcg.Next()
		var p uint64
		if x>>56 < 224 {
			p = (x >> 32) & 127
		} else {
			p = (x >> 32) & 1023
		}
		w := s.Want(i)
		if w {
			s.Begin()
		}
		f, ok := bp.pin(p)
		if ok {
			fr := &bp.frames[f]
			if binary.LittleEndian.Uint64(fr.data[0:8]) != p {
				benchutil.Abort()
			}
			cnt := binary.LittleEndian.Uint64(fr.data[8:16])
			binary.LittleEndian.PutUint64(fr.data[8:16], cnt+1)
			fr.dirty = true
			bp.unpin(f)
		}
		if w {
			s.End()
		}
		if ok {
			checksum += p | (uint64(f) << 16)
		} else {
			failures++
		}
	}
	ns := benchutil.NowNS() - start

	for i := range bp.frames {
		fr := &bp.frames[i]
		if fr.page != emptyPage && fr.dirty {
			bp.store[fr.page] = fr.data
		}
	}
	for p := uint64(0); p < numPages; p++ {
		checksum += binary.LittleEndian.Uint64(bp.store[p][8:16]) * (p + 1)
	}
	checksum += bp.evictions
	if !failMode && failures != 0 {
		benchutil.Abort()
	}

	if failMode {
		s.ReportFailures(nOps, ns, checksum, failures)
	} else {
		s.Report(nOps, ns, checksum)
	}
}
