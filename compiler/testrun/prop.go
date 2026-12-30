package testrun

import (
	"fmt"
	"strconv"
	"strings"
)

// PropResult records property-testing statistics and any minimized failing
// counterexample tape for replay via --replay=<hex>.
type PropResult struct {
	Coverage       *GuideStats `json:"coverage,omitempty"`
	Regressions    int         `json:"regressions,omitempty"` // saved inputs attempted
	Regression     string      `json:"regression,omitempty"`  // failing saved input
	Captured       string      `json:"captured,omitempty"`    // newly saved input
	Previous       string      `json:"previous,omitempty"`    // dev only: pass or fail on the prior counterexample
	Arguments      []Argument  `json:"arguments,omitempty"`
	Cases          int         `json:"cases"`
	Passed         int         `json:"passed"`
	Seed           uint64      `json:"seed"`
	ShrinkSteps    int         `json:"shrink_steps,omitempty"`
	Counterexample []uint64    `json:"counterexample,omitempty"`
	Replay         string      `json:"replay,omitempty"`
}

// DetSchedResult records deterministic concurrency scheduling statistics and
// the exact failing schedule seed for replay via --det-seed=<seed>.
type DetSchedResult struct {
	Runs        int     `json:"runs"`
	Passed      int     `json:"passed"`
	Seed        uint64  `json:"seed"`
	FailingSeed *uint64 `json:"failing_seed,omitempty"`
	Deadlock    bool    `json:"deadlock,omitempty"`
}

// FormatTape encodes a choice tape as comma-separated lowercase hex u64s.
func FormatTape(tape []uint64) string {
	if len(tape) == 0 {
		return ""
	}
	var b strings.Builder
	for i, v := range tape {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatUint(v, 16))
	}
	return b.String()
}

// ParseTape parses a comma-separated hex choice tape from --replay.
func ParseTape(s string) ([]uint64, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "-" {
		return []uint64{}, nil
	}
	parts := strings.Split(s, ",")
	out := make([]uint64, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			return nil, fmt.Errorf("empty entry in replay tape %q", s)
		}
		v, err := strconv.ParseUint(p, 16, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid hex value %q in replay tape", p)
		}
		out = append(out, v)
	}
	return out, nil
}

func splitmix64(x *uint64) uint64 {
	*x += 0x9e3779b97f4a7c15
	z := *x
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// generateTape produces a deterministic choice tape for trial k under seed.
// Early trials intentionally bias toward edge values and small integers so
// boundary bugs surface quickly, then widen across 8/16/32/64-bit draws.
func generateTape(seed, trial uint64) []uint64 {
	const tapeLen = 128
	state := seed ^ (trial+1)*0x9e3779b97f4a7c15
	tape := make([]uint64, tapeLen)
	if trial == 0 {
		// Trial 0: all zeros (empty/minimal edge case).
		return tape
	}
	for i := range tape {
		r := splitmix64(&state)
		switch r % 10 {
		case 0:
			tape[i] = 0
		case 1:
			tape[i] = 1
		case 2, 3, 4:
			tape[i] = splitmix64(&state) & 0x1f // 0..31 (small sizes & values)
		case 5, 6, 7:
			tape[i] = splitmix64(&state) & 0xff // 0..255
		case 8:
			tape[i] = splitmix64(&state) & 0xffff
		default:
			tape[i] = splitmix64(&state)
		}
	}
	return tape
}

// shrinkTape minimizes a failing choice tape while preserving failure:
//  1. Binary-searches the tape prefix length down to the shortest prefix that
//     still fails (trailing zeros are implicit when exact=true in std/prop).
//  2. Iteratively deletes chunks/elements and binary-searches each choice down
//     toward 0 until a fixed point or evalBudget evaluations are reached.
func shrinkTape(initial []uint64, fails func([]uint64) bool, evalBudget int) ([]uint64, int) {
	best := append([]uint64(nil), initial...)
	steps := 0
	evals := 0
	tryCand := func(cand []uint64) bool {
		if evals >= evalBudget {
			return false
		}
		evals++
		if fails(cand) {
			best = append([]uint64(nil), cand...)
			steps++
			return true
		}
		return false
	}

	// Phase 1: shrink length via binary search on prefix.
	if len(best) > 0 && evals < evalBudget {
		if tryCand([]uint64{}) {
			return best, steps
		}
		lo, hi := 0, len(best)
		for lo+1 < hi && evals < evalBudget {
			mid := lo + (hi-lo)/2
			if tryCand(best[:mid]) {
				hi = mid
			} else {
				lo = mid
			}
		}
		// Drop trailing zeros if they are redundant (exact tape defaults past-end to 0).
		for len(best) > 0 && best[len(best)-1] == 0 && evals < evalBudget {
			if !tryCand(best[:len(best)-1]) {
				break
			}
		}
	}

	// Phase 2: fixed-point deletion and value reduction.
	for evals < evalBudget {
		improved := false

		// 2a. Delete chunks of choices (sizes 8, 4, 2, 1).
		for _, chunk := range []int{8, 4, 2, 1} {
			for i := 0; i+chunk <= len(best) && evals < evalBudget; {
				cand := make([]uint64, 0, len(best)-chunk)
				cand = append(cand, best[:i]...)
				cand = append(cand, best[i+chunk:]...)
				if tryCand(cand) {
					improved = true
				} else {
					i++
				}
			}
		}

		// 2b. Binary-search each non-zero choice toward 0.
		for i := 0; i < len(best) && evals < evalBudget; i++ {
			if best[i] == 0 {
				continue
			}
			// Try 0 immediately.
			cand := append([]uint64(nil), best...)
			cand[i] = 0
			if tryCand(cand) {
				improved = true
				continue
			}
			// Try rapid bit-width drops before binary search.
			for _, mask := range []uint64{0xff, 0xffff, 0xffffffff} {
				if best[i] > mask && evals < evalBudget {
					c2 := append([]uint64(nil), best...)
					c2[i] = best[i] & mask
					if tryCand(c2) {
						improved = true
					}
				}
			}
			// Binary search smallest value in (0, best[i]] that still fails.
			lo, hi := uint64(0), best[i]
			for lo+1 < hi && evals < evalBudget {
				mid := lo + (hi-lo)/2
				c2 := append([]uint64(nil), best...)
				c2[i] = mid
				if tryCand(c2) {
					hi = mid
					improved = true
				} else {
					lo = mid
				}
			}
		}

		// Trim newly zeroed trailing entries.
		for len(best) > 0 && best[len(best)-1] == 0 && evals < evalBudget {
			if tryCand(best[:len(best)-1]) {
				improved = true
			} else {
				break
			}
		}

		if !improved {
			break
		}
	}
	return best, steps
}

func runMatchesExpect(e Expect, r Run) bool {
	if r.Outcome == "timeout" {
		return false
	}
	switch {
	case e.Outcome == "return" && r.Outcome == "return":
		return true
	case e.Outcome == "trap" && r.Outcome == "trap" && r.Trap != nil && r.Trap.Kind == e.Kind:
		return true
	}
	return false
}
