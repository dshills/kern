// thread_pool: 4 worker goroutines pulling 1,000,000 fixed-size jobs from a
// mutex+condvar FIFO ring fed in batches of 1024.
package main

import (
	"sync"

	"github.com/dshills/kern/bench/go/benchutil"
)

const (
	nOps    = uint64(1000000)
	workers = 4
	batch   = 1024
	qCap    = 2048
	blocks  = 4096
	words   = 64
)

type queue struct {
	mu       sync.Mutex
	ready    *sync.Cond
	space    *sync.Cond
	ring     [qCap]uint64
	head     int
	len      int
	total    uint64
	doneJobs uint64
	done     bool
}

func runJob(data []uint64, b uint64) uint64 {
	off := (b & (blocks - 1)) * words
	blk := data[off : off+words]
	var sum uint64
	for _, x := range blk {
		sum += x
	}
	return sum ^ b
}

func main() {
	data := make([]uint64, blocks*words)
	for k := uint64(0); k < uint64(len(data)); k++ {
		data[k] = k * 0x9E3779B97F4A7C15
	}

	var q queue
	q.ready = sync.NewCond(&q.mu)
	q.space = sync.NewCond(&q.mu)

	s0 := benchutil.NewSampler(nOps)
	var wg sync.WaitGroup
	wg.Add(workers)

	start := benchutil.NowNS()
	for t := 0; t < workers; t++ {
		sample := t == 0
		go func() {
			defer wg.Done()
			var pending, i uint64
			have := false
			for {
				w := sample && s0.Want(i)
				if w {
					s0.Begin()
				}
				q.mu.Lock()
				if have {
					q.total += pending
					q.doneJobs++
				}
				for q.len == 0 && !q.done {
					q.ready.Wait()
				}
				if q.len == 0 {
					q.mu.Unlock()
					return
				}
				b := q.ring[q.head]
				q.head = (q.head + 1) & (qCap - 1)
				q.len--
				if q.len == batch {
					q.space.Signal()
				}
				q.mu.Unlock()
				pending = runJob(data, b)
				have = true
				if w {
					s0.End()
				}
				i++
			}
		}()
	}

	for b := uint64(0); b < nOps; b += batch {
		n := min(nOps-b, uint64(batch))
		q.mu.Lock()
		for q.len > batch {
			q.space.Wait()
		}
		for k := uint64(0); k < n; k++ {
			q.ring[(q.head+q.len)&(qCap-1)] = b + k
			q.len++
		}
		q.ready.Broadcast()
		q.mu.Unlock()
	}
	q.mu.Lock()
	q.done = true
	q.ready.Broadcast()
	q.mu.Unlock()
	wg.Wait()
	ns := benchutil.NowNS() - start

	if q.doneJobs != nOps {
		benchutil.Abort()
	}
	checksum := q.total + nOps
	s0.Report(nOps, ns, checksum)
}
