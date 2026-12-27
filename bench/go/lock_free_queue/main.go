// lock_free_queue: bounded 4096-slot SPSC ring with cache-line-separated
// atomic.Uint64 indices and B-Queue batching (B = 64).
package main

import (
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/dshills/kern/bench/go/benchutil"
)

const (
	nOps       = uint64(8000000)
	capN       = 4096
	batch      = 64
	fnvPrime   = uint64(0x100000001b3)
	failPrefix = uint64(5120)
)

type side struct {
	pos   uint64
	cache uint64
}

type spsc struct {
	slots    [capN]uint64
	_        [128]byte
	head     atomic.Uint64
	_        [128]byte
	tail     atomic.Uint64
	_        [128]byte
	goFlag   atomic.Bool
	expected uint64
}

func (q *spsc) push(p *side, v uint64) bool {
	if p.pos-p.cache == capN {
		p.cache = q.head.Load()
		if p.pos-p.cache == capN {
			return false
		}
	}
	q.slots[p.pos&(capN-1)] = v
	p.pos++
	if p.pos&(batch-1) == 0 {
		q.tail.Store(p.pos)
	}
	return true
}

func (q *spsc) publishTail(p *side) { q.tail.Store(p.pos) }

func (q *spsc) pop(c *side) (uint64, bool) {
	if c.pos == c.cache {
		c.cache = q.tail.Load()
		if c.pos == c.cache {
			return 0, false
		}
	}
	v := q.slots[c.pos&(capN-1)]
	c.pos++
	if c.pos&(batch-1) == 0 {
		q.head.Store(c.pos)
	}
	return v, true
}

func (q *spsc) publishHead(c *side) { q.head.Store(c.pos) }

func main() {
	failMode := benchutil.FailMode()
	var q spsc
	s := benchutil.NewSampler(nOps)
	var consumerCS, popped uint64
	var failures, first uint64
	lcg := benchutil.NewLCG(benchutil.LCGSeed)
	var p side
	var wg sync.WaitGroup
	wg.Add(1)

	start := benchutil.NowNS()
	go func() {
		defer wg.Done()
		for spins := 0; !q.goFlag.Load(); spins++ {
			if spins&63 == 63 {
				runtime.Gosched()
			}
		}
		var cs uint64
		expected := q.expected
		var c side
		for i := uint64(0); i < expected; i++ {
			w := s.Want(i)
			if w {
				s.Begin()
			}
			var v uint64
			for spins := 0; ; spins++ {
				var ok bool
				if v, ok = q.pop(&c); ok {
					break
				}
				q.publishHead(&c)
				if spins&63 == 63 {
					runtime.Gosched()
				}
			}
			if w {
				s.End()
			}
			cs = (cs ^ v) * fnvPrime
		}
		q.publishHead(&c)
		consumerCS = cs
		popped = expected
	}()

	if failMode {
		for i := uint64(0); i < failPrefix; i++ {
			if !q.push(&p, lcg.Next()) {
				failures++
			}
		}
		q.publishTail(&p)
		first = failPrefix
	}
	q.expected = nOps - failures
	q.goFlag.Store(true)
	for i := first; i < nOps; i++ {
		v := lcg.Next()
		for spins := 0; !q.push(&p, v); spins++ {
			q.publishTail(&p)
			if spins&63 == 63 {
				runtime.Gosched()
			}
		}
	}
	q.publishTail(&p)
	wg.Wait()
	ns := benchutil.NowNS() - start

	if popped != nOps-failures || (failMode && failures != failPrefix-capN) {
		benchutil.Abort()
	}
	checksum := consumerCS + popped
	if failMode {
		s.ReportFailures(nOps, ns, checksum, failures)
	} else {
		s.Report(nOps, ns, checksum)
	}
}
