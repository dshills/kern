package opt

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/ir"
)

func TestAlignLoopBounds(t *testing.T) {
	const program = `module t
func bump(i: edit[usize]) { i = i + 1usize }
func scan(p: view[]u8, n: usize) -> u64 {
    i := %s
    s := 0u64
    while i + %dusize %s n {
        s = wrapping_add(s, u64(p[i]))
        %s
    }
    return s
}
func main() -> i32 {
    var b: [35]u8 = zero()
    for j in 0usize..35usize { b[j] = u8(j + 1usize) }
    for n in 0usize..36usize {
        print_u64(scan(b, n))
        println()
    }
    return 0i32
}
`
	for _, tc := range []struct {
		name, start, step string
		last              uint64
		want              bool
	}{
		{"pairs", "0usize", "i = i + 2usize", 1, true},
		{"words", "4usize", "i = i + 4usize", 3, true},
		{"larger_step", "0usize", "i = i + 16usize", 7, true},
		{"odd_initial", "1usize", "i = i + 2usize", 1, false},
		{"unaligned_step", "0usize", "i = i + 2usize", 3, false},
		{"non_power_of_two", "0usize", "i = i + 3usize", 2, false},
		{"dynamic_initial", "n / 2usize", "i = i + 2usize", 1, false},
		{"alias", "0usize", "bump(i)", 1, false},
		{"other_store", "0usize", "if i == 0usize { i = 1usize } else { i = i + 2usize }", 1, false},
		{"overflow", "18446744073709551615usize", "i = i + 2usize", 1, false},
	} {
		for _, op := range []string{"<", "<="} {
			t.Run(tc.name+"/"+op, func(t *testing.T) {
				offset := tc.last
				if op == "<=" {
					offset++
				}
				src := fmt.Sprintf(program, tc.start, offset, op, tc.step)
				before, after := lowerSrc(t, src), lowerSrc(t, src)
				if err := Run(after, ExecOptionsFor("release")); err != nil {
					t.Fatal(err)
				}
				wantOut, wantStatus := run(t, before)
				if got, status := run(t, after); got != wantOut || status != wantStatus {
					t.Fatalf("got %q (%d), want %q (%d)", got, status, wantOut, wantStatus)
				}
				if tc.name == "overflow" && !strings.Contains(wantOut, "overflow") {
					t.Fatalf("expected an overflow trap, got %q", wantOut)
				}
				if aligned := hasLoopMask(after, ^tc.last); aligned != tc.want {
					t.Fatalf("alignment mask present = %v, want %v", aligned, tc.want)
				}
			})
		}
	}
}

func hasLoopMask(m *ir.Module, mask uint64) bool {
	for _, f := range m.Funcs {
		if f.Inlined {
			continue
		}
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				if c, ok := in.(*ir.Const); ok && c.Int == mask {
					return true
				}
			}
		}
	}
	return false
}

// Three increments of 2^62 fit. The next guard must trap even though
// its rounded-down limit equals the current index.
func TestAlignedGuardOverflow(t *testing.T) {
	const src = `module t
func scan(p: view[]u8, n: usize) -> u64 {
    i := 0usize
    s := 0u64
    while i + 4611686018427387904usize <= n {
        s = wrapping_add(s, u64(p[i >> 62u32]))
        i = i + 4611686018427387904usize
    }
    return s
}
func main() -> i32 {
    var b: [4]u8 = zero()
    print_u64(scan(b, 18446744073709551615usize))
    return 0i32
}
`
	m := lowerSrc(t, src)
	want, status := run(t, m)
	if !strings.Contains(want, "overflow") {
		t.Fatalf("expected an overflow trap, got %q", want)
	}
	if err := Run(m, ExecOptionsFor("release")); err != nil {
		t.Fatal(err)
	}
	if !hasLoopMask(m, ^uint64(1<<62-1)) {
		t.Fatal("test did not exercise an aligned loop")
	}
	if got, code := run(t, m); got != want || code != status {
		t.Fatalf("got %q (%d), want %q (%d)", got, code, want, status)
	}
}
