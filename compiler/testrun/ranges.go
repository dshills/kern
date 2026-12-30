package testrun

import (
	"fmt"
	"math/bits"
	"strconv"
	"strings"
)

// Flip the sign bit to compare two's-complement values as unsigned ranks.
// This works even at MinInt64 and for ranges wider than MaxInt64.
type interval struct{ lo, hi uint64 }

func (a scalar) rank(text string) (uint64, error) {
	width := bits.Len64(a.mask)
	if a.sign == 0 {
		return strconv.ParseUint(text, 10, width)
	}
	n, err := strconv.ParseInt(text, 10, width)
	return (uint64(n) & a.mask) ^ a.sign, err
}

func applyRanges(inputs []scalar, specs []string) error {
	for _, spec := range specs {
		name, value, _ := strings.Cut(spec, "=")
		var a *scalar
		for i := range inputs {
			if inputs[i].name == name {
				a = &inputs[i]
				break
			}
		}
		if a == nil || a.typ == "bool" {
			return fmt.Errorf("range.%s requires an integer parameter named %s", name, name)
		}
		if a.bounds != nil {
			return fmt.Errorf("duplicate range.%s", name)
		}
		l, h, ok := strings.Cut(value, "..=")
		lo, le := a.rank(l)
		hi, he := a.rank(h)
		if !ok || le != nil || he != nil || lo > hi {
			return fmt.Errorf("range.%s expects ordered inclusive %s bounds, e.g. range.%s=1..=10", name, a.typ, name)
		}
		a.bounds = &interval{lo, hi}
	}
	return nil
}

func (a scalar) bounded(v uint64, edge bool) uint64 {
	v &= a.mask
	b := a.bounds
	if b == nil {
		return v
	}
	r := v ^ a.sign
	if b.lo <= r && r <= b.hi {
		return v
	}
	if edge {
		return min(max(r, b.lo), b.hi) ^ a.sign
	}
	// An unrestricted 64-bit interval would have matched above.
	return (b.lo + v%(b.hi-b.lo+1)) ^ a.sign
}

func (t Test) outsideRange(tape []uint64) string {
	for i, a := range t.inputs {
		if a.bounds == nil {
			continue
		}
		var v uint64
		if i < len(tape) {
			v = tape[i] & a.mask
		}
		if v != a.bounded(v, true) {
			return a.name
		}
	}
	return ""
}
