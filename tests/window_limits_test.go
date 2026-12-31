package tests

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
)

// windowLimitCapacity is window.max_capacity, written out so that a change
// to the documented limit fails here.
const windowLimitCapacity = 1 << 22

// windowLimitsProgram fills a window of max_capacity with the minimum sample,
// then pushes a few more, each of which evicts a minimum. It writes one line
// for the full window and one after each eviction: the window, its count, its
// total and its mean or rms, in digits that read back as the same f64. The
// verbs are the samples pushed last, for Mean and then for Rms.
const windowLimitsProgram = `module t
import "std/str"
import "std/window"

func value(v: Option[f64]) {
    match v {
        Some(x) => {
            s := str.String.new()
            s.push_f64(x)
            print_str(s.as_view())
        }
        None => print_str("none")
    }
    println()
}

func mean_state(w: view[window.Mean]) {
    if !w.is_full() { trap() }
    print_str("mean ")
    print_u64(u64(w.count()))
    print_str(" ")
    print_i64(w.sum())
    print_str(" ")
    value(w.mean())
}

func rms_state(w: view[window.Rms]) {
    if !w.is_full() { trap() }
    print_str("rms ")
    print_u64(u64(w.count()))
    print_str(" ")
    print_u64(w.sum_squares())
    print_str(" ")
    value(w.rms())
}

func mean_push(w: edit[window.Mean], storage: edit[]i32, x: i32) {
    match w.push(storage, x) { Ok(u) => {}; Err(e) => trap() }
}

func rms_push(w: edit[window.Rms], storage: edit[]i16, x: i16) {
    match w.push(storage, x) { Ok(u) => {}; Err(e) => trap() }
}

func means() -> Result[(), window.TooLarge] {
    storage := Vec[i32].new()
    storage.resize(window.max_capacity, 0i32)
    w := window.Mean.new(storage.as_view())?
    for i in 0usize..window.max_capacity { mean_push(w, storage.as_edit(), -2147483648i32) }
    mean_state(w)
    for x in [%s] {
        mean_push(w, storage.as_edit(), x)
        mean_state(w)
    }
    return Ok(())
}

func levels() -> Result[(), window.TooLarge] {
    storage := Vec[i16].new()
    storage.resize(window.max_capacity, 0i16)
    w := window.Rms.new(storage.as_view())?
    for i in 0usize..window.max_capacity { rms_push(w, storage.as_edit(), -32768i16) }
    rms_state(w)
    for x in [%s] {
        rms_push(w, storage.as_edit(), x)
        rms_state(w)
    }
    return Ok(())
}

func main() {
    match means() { Ok(u) => {}; Err(e) => trap() }
    match levels() { Ok(u) => {}; Err(e) => trap() }
}
`

// TestWindowLimits runs std/window at max_capacity, where the total of Mean
// reaches -2^53 and that of Rms 2^52. It is compiled only: some eight million
// pushes are too slow for the interpreter, so this is not a run fixture. The
// totals are modelled here in integers, and the results are checked against
// them in exact rational arithmetic, with no f64 division or square root.
func TestWindowLimits(t *testing.T) {
	// the first of each is the largest change one eviction can make; most of
	// the rest leave totals that do not divide evenly
	means := []int64{math.MaxInt32, 0, -1, 12345, math.MinInt32, 7}
	levels := []int64{0, math.MaxInt16, -1, 12345, math.MinInt16, 7}
	src := fmt.Sprintf(windowLimitsProgram, kernLiterals(means, "i32"), kernLiterals(levels, "i16"))

	type state struct {
		name  string
		total int64
	}
	mean, squares := int64(-1<<53), int64(1<<52)
	want := []state{{"mean", mean}}
	for _, x := range means {
		mean += x - math.MinInt32
		want = append(want, state{"mean", mean})
	}
	want = append(want, state{"rms", squares})
	for _, x := range levels {
		squares += x*x - 1<<30
		want = append(want, state{"rms", squares})
	}

	for _, opt := range []string{"debug", "release"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildProgram(t, src, native.Options{Opt: opt})
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, exe).Output()
			if err != nil {
				var ee *exec.ExitError
				if errors.As(err, &ee) {
					t.Fatalf("native run: %v, stderr %q", err, ee.Stderr)
				}
				t.Fatalf("native run: %v", err)
			}
			lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
			if len(lines) != len(want) {
				t.Fatalf("%d lines, want %d:\n%s", len(lines), len(want), out)
			}
			for i, w := range want {
				prefix := fmt.Sprintf("%s %d %d ", w.name, windowLimitCapacity, w.total)
				text, ok := strings.CutPrefix(lines[i], prefix)
				if !ok {
					t.Errorf("line %d is %q, want it to start %q", i, lines[i], prefix)
					continue
				}
				got, err := strconv.ParseFloat(text, 64)
				if err != nil || math.IsNaN(got) || math.IsInf(got, 0) {
					t.Errorf("line %d: %q is not a finite f64", i, lines[i])
					continue
				}
				average := big.NewRat(w.total, windowLimitCapacity)
				if w.name == "mean" {
					// the true average, rounded once
					if nearest, _ := average.Float64(); got != nearest {
						t.Errorf("line %d: mean %v, want %v", i, got, nearest)
					}
				} else if i == len(means)+1 {
					// The initial RMS is exactly representable.
					if got != 32768 {
						t.Errorf("full RMS %v, want 32768", got)
					}
				} else if !rootWithinULP(got, average) {
					t.Errorf("line %d: rms %v is not within one ulp of the square root of %v", i, got, average)
				}
			}
		})
	}
}

// rootWithinULP reports whether the positive r is within one unit in its last
// place of the square root of square. It squares the two ends exactly. Below
// a power of two the unit is the smaller one, which is the stricter test.
func rootWithinULP(r float64, square *big.Rat) bool {
	if r <= 0 {
		return false
	}
	ulp := new(big.Rat).SetFloat64(r - math.Nextafter(r, 0))
	at := new(big.Rat).SetFloat64(r)
	low, high := new(big.Rat).Sub(at, ulp), new(big.Rat).Add(at, ulp)
	return low.Mul(low, low).Cmp(square) <= 0 && high.Mul(high, high).Cmp(square) >= 0
}

// kernLiterals writes xs as the elements of a Kern array of type ty.
func kernLiterals(xs []int64, ty string) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = fmt.Sprintf("%d%s", x, ty)
	}
	return strings.Join(parts, ", ")
}
