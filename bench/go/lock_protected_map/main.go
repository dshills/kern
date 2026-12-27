// lock_protected_map: 4 goroutines sharing an open-addressing hash map behind
// one sync.Mutex (1M ops each: 25% inserts, 75% lookups).
package main

import (
	"sync"

	"github.com/dshills/kern/bench/go/benchutil"
)

const (
	nOps      = uint64(4000000)
	threads   = 4
	perThread = nOps / threads
	initKeys  = uint64(262144)
	gold      = uint64(0x9E3779B97F4A7C15)
	full      = uint8(2)
)

type hashMap struct {
	states []uint8
	keys   []uint64
	vals   []uint64
	cap    uint64
	count  uint64
	bits   uint
}

func newHashMap(bits uint) hashMap {
	c := uint64(1) << bits
	return hashMap{
		states: make([]uint8, c),
		keys:   make([]uint64, c),
		vals:   make([]uint64, c),
		cap:    c,
		bits:   bits,
	}
}

func (m *hashMap) probe(key uint64) uint64 {
	mask := m.cap - 1
	i := (key * gold) >> (64 - m.bits)
	for m.states[i] == full && m.keys[i] != key {
		i = (i + 1) & mask
	}
	return i
}

func (m *hashMap) grow() {
	next := newHashMap(m.bits + 1)
	for i := uint64(0); i < m.cap; i++ {
		if m.states[i] == full {
			next.insert(m.keys[i], m.vals[i])
		}
	}
	*m = next
}

func (m *hashMap) insert(key, val uint64) {
	if m.count*4 >= m.cap*3 {
		m.grow()
	}
	i := m.probe(key)
	if m.states[i] == full {
		m.vals[i] = val
		return
	}
	m.states[i] = full
	m.keys[i] = key
	m.vals[i] = val
	m.count++
}

func (m *hashMap) find(key uint64) (uint64, bool) {
	i := m.probe(key)
	if m.states[i] != full {
		return 0, false
	}
	return m.vals[i], true
}

func main() {
	var mu sync.Mutex
	m := newHashMap(4)
	for k := uint64(0); k < initKeys; k++ {
		m.insert(k, k*gold)
	}

	var perCS [threads]uint64
	s0 := benchutil.NewSampler(nOps)
	var wg sync.WaitGroup
	wg.Add(threads)

	start := benchutil.NowNS()
	for t := 0; t < threads; t++ {
		id := t
		go func() {
			defer wg.Done()
			lcg := benchutil.NewLCG(benchutil.LCGSeed + uint64(id))
			var cs uint64
			for i := uint64(0); i < perThread; i++ {
				x := lcg.Next()
				w := id == 0 && s0.Want(i)
				if w {
					s0.Begin()
				}
				if x>>62 == 0 {
					key := initKeys + (x >> 46)
					mu.Lock()
					m.insert(key, key*gold)
					mu.Unlock()
					cs += key
				} else {
					key := x >> 46
					mu.Lock()
					val, ok := m.find(key)
					mu.Unlock()
					if !ok {
						benchutil.Abort()
					}
					cs += val ^ key
				}
				if w {
					s0.End()
				}
			}
			perCS[id] = cs
		}()
	}
	wg.Wait()
	ns := benchutil.NowNS() - start

	var checksum uint64
	for _, c := range perCS {
		checksum += c
	}
	checksum += m.count
	s0.Report(nOps, ns, checksum)
}
