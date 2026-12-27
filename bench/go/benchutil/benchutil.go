// Package benchutil provides shared timing, latency sampling, protocol output,
// and LCG helpers for the Go benchmark workloads (bench/PROTOCOL.md).
package benchutil

import (
	"fmt"
	"os"
	"slices"
	"time"
)

const (
	MaxSamples = 4096
	LCGSeed    = uint64(42)
)

var monotonicOrigin = time.Now()

// NowNS returns a monotonic timestamp in nanoseconds.
func NowNS() uint64 {
	return uint64(time.Since(monotonicOrigin).Nanoseconds())
}

// LCG is the 64-bit linear congruential generator shared across all languages.
type LCG struct {
	State uint64
}

// NewLCG returns an LCG seeded with seed.
func NewLCG(seed uint64) LCG { return LCG{State: seed} }

// Next advances the generator once and returns the new state.
func (g *LCG) Next() uint64 {
	g.State = g.State*6364136223846793005 + 1442695040888963407
	return g.State
}

// Sampler records up to MaxSamples per-operation latency samples.
type Sampler struct {
	samples [MaxSamples]uint64
	n       int
	stride  uint64
	t0      uint64
}

// NewSampler creates a sampler configured for ops timed operations.
func NewSampler(ops uint64) Sampler {
	stride := ops / MaxSamples
	if stride == 0 {
		stride = 1
	}
	return Sampler{stride: stride}
}

// Want reports whether operation i should be sampled.
func (s *Sampler) Want(i uint64) bool { return i%s.stride == 0 && s.n < MaxSamples }

// Begin starts timing one sampled operation.
func (s *Sampler) Begin() { s.t0 = NowNS() }

// End records the elapsed time of the sampled operation.
func (s *Sampler) End() {
	s.samples[s.n] = NowNS() - s.t0
	s.n++
}

func (s *Sampler) percentiles() (p50, p99 uint64) {
	if s.n == 0 {
		return 0, 0
	}
	xs := s.samples[:s.n]
	slices.Sort(xs)
	return xs[s.n/2], xs[s.n*99/100]
}

// Report prints the standard protocol line.
func (s *Sampler) Report(ops, ns, checksum uint64) {
	p50, p99 := s.percentiles()
	fmt.Printf("ops=%d ns=%d p50=%d p99=%d checksum=%d\n", ops, ns, p50, p99, checksum)
}

// ReportFailures prints the protocol line with a failure-path count.
func (s *Sampler) ReportFailures(ops, ns, checksum, failures uint64) {
	p50, p99 := s.percentiles()
	fmt.Printf("ops=%d ns=%d p50=%d p99=%d checksum=%d failures=%d\n", ops, ns, p50, p99, checksum, failures)
}

// FailMode reports whether KERN_BENCH_FAIL=1 is set.
func FailMode() bool { return os.Getenv("KERN_BENCH_FAIL") == "1" }

// Abort terminates the benchmark with a non-zero exit code on invariant failure.
func Abort() { os.Exit(1) }
