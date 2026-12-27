// hash_table: N=5,000,000 open-addressing inserts (linear probing, Fibonacci
// hash, SoA states/keys/vals, grow at 3/4 load) followed by lookups.
package main

import "github.com/dshills/kern/bench/go/benchutil"

const (
	nOps = uint64(5000000)
	full = uint8(2)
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
	i := (key * 0x9E3779B97F4A7C15) >> (64 - m.bits)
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
	m := newHashMap(4)
	s := benchutil.NewSampler(nOps)
	var checksum uint64

	start := benchutil.NowNS()
	lcg := benchutil.NewLCG(benchutil.LCGSeed)
	for i := uint64(0); i < nOps; i++ {
		key := lcg.Next()
		w := s.Want(i)
		if w {
			s.Begin()
		}
		m.insert(key, i)
		if w {
			s.End()
		}
	}
	lcg = benchutil.NewLCG(benchutil.LCGSeed)
	for i := uint64(0); i < nOps; i++ {
		key := lcg.Next()
		val, ok := m.find(key)
		if !ok {
			benchutil.Abort()
		}
		checksum += val ^ key
	}
	checksum += m.count
	ns := benchutil.NowNS() - start

	s.Report(nOps, ns, checksum)
}
