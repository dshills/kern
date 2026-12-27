// intrusive_run_queue: 1024 tasks with embedded doubly-linked priority list.
package main

import "github.com/dshills/kern/bench/go/benchutil"

const (
	nOps     = uint64(10000000)
	numTasks = 1024
)

type task struct {
	next *task
	prev *task
	prio uint64
	id   uint32
}

type runQueue struct {
	head *task
	tail *task
	len  int
}

func (q *runQueue) pop() *task {
	t := q.head
	if t == nil {
		return nil
	}
	q.head = t.next
	if q.head != nil {
		q.head.prev = nil
	} else {
		q.tail = nil
	}
	t.next = nil
	t.prev = nil
	q.len--
	return t
}

func (q *runQueue) insert(t *task) {
	p := q.tail
	for p != nil && p.prio > t.prio {
		p = p.prev
	}
	t.prev = p
	if p != nil {
		t.next = p.next
		p.next = t
	} else {
		t.next = q.head
		q.head = t
	}
	if t.next != nil {
		t.next.prev = t
	} else {
		q.tail = t
	}
	q.len++
}

func main() {
	var tasks [numTasks]task
	var q runQueue
	for i := uint32(0); i < numTasks; i++ {
		tasks[i].id = i
		tasks[i].prio = uint64(i)
		q.insert(&tasks[i])
	}
	s := benchutil.NewSampler(nOps)
	var checksum uint64
	lcg := benchutil.NewLCG(benchutil.LCGSeed)

	start := benchutil.NowNS()
	for i := uint64(0); i < nOps; i++ {
		delta := 1024 + (lcg.Next() >> 58)
		w := s.Want(i)
		if w {
			s.Begin()
		}
		t := q.pop()
		if t == nil {
			benchutil.Abort()
		}
		t.prio += delta
		q.insert(t)
		if w {
			s.End()
		}
		checksum += uint64(t.id) ^ t.prio
	}
	ns := benchutil.NowNS() - start

	if q.len != numTasks {
		benchutil.Abort()
	}
	var k uint64
	for t := q.head; t != nil; t = t.next {
		checksum += (k + 1) * (uint64(t.id) + 1)
		k++
	}
	if k != numTasks {
		benchutil.Abort()
	}
	s.Report(nOps, ns, checksum)
}
