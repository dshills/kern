package opt

import (
	"testing"

	"github.com/dshills/kern/compiler/ir"
)

// TestHoistChecksMonotoneAndMasked verifies that HoistChecks lifts
// first-iteration loop-body bounds checks on monotone-decreasing and
// masked-cursor locals, so Prove eliminates the in-loop checks while
// preserving exact behavior on valid, zero-iteration, and trapping inputs.
func TestHoistChecksMonotoneAndMasked(t *testing.T) {
	t.Run("monotone_slot_and_shift", func(t *testing.T) {
		src := `module t
struct Node { keys: [15]u64; vals: [15]u64; count: u32 }
func slot(n: view[Node], key: u64) -> usize {
    i := usize(n.count)
    while i > 0usize && key < n.keys[i - 1usize] { i = i - 1usize }
    return i
}
func shift_insert(n: edit[Node], key: u64, val: u64) {
    i := slot(n, key)
    k := usize(n.count)
    while k > i {
        n.keys[k] = n.keys[k - 1usize]
        n.vals[k] = n.vals[k - 1usize]
        k = k - 1usize
    }
    n.keys[i] = key
    n.vals[i] = val
    n.count = n.count + 1u32
}
func main() -> i32 {
    var n: Node = zero()
    shift_insert(n, 30u64, 1u64)
    shift_insert(n, 10u64, 2u64)
    shift_insert(n, 20u64, 3u64)
    shift_insert(n, 5u64, 4u64)
    print_u64(n.keys[0]); print_str(" ")
    print_u64(n.keys[1]); print_str(" ")
    print_u64(n.keys[2]); print_str(" ")
    print_u64(n.keys[3]); println()
    return 0i32
}
`
		plain := lowerSrc(t, src)
		hoisted := lowerSrc(t, src)
		if err := Run(hoisted, ExecOptionsFor("release")); err != nil {
			t.Fatalf("opt.Run: %v", err)
		}
		// In slot and shift_insert, every in-loop CheckBounds (blocks other than hoist.pre)
		// must be proven.
		for _, fnName := range []string{"t.slot", "t.shift_insert"} {
			f := hoisted.Func(fnName)
			if f == nil || f.Inlined {
				continue
			}
			hasPre := false
			for _, b := range f.Blocks {
				if b.Name == "hoist.pre" {
					hasPre = true
					continue
				}
				if !onCycle(b) {
					continue
				}
				for _, in := range b.Instrs {
					if cb, ok := in.(*ir.CheckBounds); ok && cb.Prov.Label != "proven" {
						t.Errorf("%s: in-loop bounds check in %s remained unproven: %+v", fnName, b.Name, cb.Prov)
					}
				}
			}
			if !hasPre {
				t.Errorf("%s: expected hoist.pre block to be created", fnName)
			}
		}
		wantOut, wantCode := run(t, plain)
		gotOut, gotCode := run(t, hoisted)
		if gotOut != wantOut || gotCode != wantCode {
			t.Fatalf("mismatch:\n got (%d): %q\nwant (%d): %q", gotCode, gotOut, wantCode, wantOut)
		}
	})

	t.Run("masked_cursor_loop", func(t *testing.T) {
		src := `module t
struct Bits { words: [16]u64; hint: usize }
func find_word(b: view[Bits]) -> usize {
    w := b.hint
    for step in 0usize..16usize {
        if b.words[w] != 0u64 { return w }
        w = (w + 1usize) & 15usize
    }
    return 99usize
}
func main() -> i32 {
    var b: Bits = zero()
    b.words[3] = 7u64
    b.hint = 10usize
    print_u64(u64(find_word(b))); println()
    return 0i32
}
`
		plain := lowerSrc(t, src)
		hoisted := lowerSrc(t, src)
		if err := Run(hoisted, ExecOptionsFor("release")); err != nil {
			t.Fatalf("opt.Run: %v", err)
		}
		for _, f := range hoisted.Funcs {
			if f.Inlined || f.Library || f.Entry == nil {
				continue
			}
			for _, b := range f.Blocks {
				if !onCycle(b) {
					continue
				}
				for _, in := range b.Instrs {
					if cb, ok := in.(*ir.CheckBounds); ok && cb.Prov.Label != "proven" {
						t.Errorf("%s: in-loop bounds check remained unproven", f.Name)
					}
				}
			}
		}
		wantOut, wantCode := run(t, plain)
		gotOut, gotCode := run(t, hoisted)
		if gotOut != wantOut || gotCode != wantCode {
			t.Fatalf("mismatch:\n got (%d): %q\nwant (%d): %q", gotCode, gotOut, wantCode, wantOut)
		}
	})

	t.Run("trap_semantics_preserved", func(t *testing.T) {
		cases := []struct {
			name string
			src  string
		}{
			{
				name: "slot_oob_traps_identically",
				src: `module t
struct Node { keys: [4]u64; count: u32 }
func slot(n: view[Node], key: u64) -> usize {
    i := usize(n.count)
    while i > 0usize && key < n.keys[i - 1usize] { i = i - 1usize }
    return i
}
func main() -> i32 {
    var n: Node = zero()
    n.count = 5u32
    return i32(slot(n, 0u64))
}
`,
			},
			{
				name: "shift_zero_iters_at_limit_does_not_trap",
				src: `module t
struct Node { keys: [4]u64; count: u32 }
func shift(n: edit[Node], i: usize) -> usize {
    k := usize(n.count)
    while k > i {
        n.keys[k] = n.keys[k - 1usize]
        k = k - 1usize
    }
    return k
}
func main() -> i32 {
    var n: Node = zero()
    n.count = 4u32
    return i32(shift(n, 4usize))
}
`,
			},
			{
				name: "shift_oob_traps_same_site_before_store",
				src: `module t
struct Node { keys: [4]u64; count: u32 }
func shift(n: edit[Node], i: usize) -> usize {
    k := usize(n.count)
    while k > i {
        n.keys[k] = n.keys[k - 1usize]
        k = k - 1usize
    }
    return k
}
func main() -> i32 {
    var n: Node = zero()
    n.count = 4u32
    return i32(shift(n, 1usize))
}
`,
			},
			{
				name: "masked_cursor_oob_hint_traps",
				src: `module t
struct Bits { words: [8]u64; hint: usize }
func find_word(b: view[Bits]) -> usize {
    w := b.hint
    for step in 0usize..8usize {
        if b.words[w] != 0u64 { return w }
        w = (w + 1usize) & 7usize
    }
    return 0usize
}
func main() -> i32 {
    var b: Bits = zero()
    b.hint = 8usize
    return i32(find_word(b))
}
`,
			},
			{
				name: "back_to_back_loops",
				src: `module t
struct Pair { a: [8]u64; b: [8]u64; na: usize; nb: usize }
func scan(p: view[Pair], key: u64) -> usize {
    i := p.na
    while i > 0usize && key < p.a[i - 1usize] { i = i - 1usize }
    j := p.nb
    while j > 0usize && key < p.b[j - 1usize] { j = j - 1usize }
    return i + j
}
func main() -> i32 {
    var p: Pair = zero()
    p.na = 3usize
    p.nb = 2usize
    p.a[0] = 10u64; p.a[1] = 20u64; p.a[2] = 30u64
    p.b[0] = 5u64; p.b[1] = 15u64
    return i32(scan(p, 12u64))
}
`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				plain := lowerSrc(t, tc.src)
				hoisted := lowerSrc(t, tc.src)
				if err := Run(hoisted, ExecOptionsFor("release")); err != nil {
					t.Fatalf("opt.Run: %v", err)
				}
				wantOut, wantCode := run(t, plain)
				gotOut, gotCode := run(t, hoisted)
				if gotOut != wantOut || gotCode != wantCode {
					t.Fatalf("mismatch:\n got (%d): %q\nwant (%d): %q", gotCode, gotOut, wantCode, wantOut)
				}
			})
		}
	})

	t.Run("non_monotone_not_hoisted", func(t *testing.T) {
		src := `module t
struct Arr { xs: [16]u64; n: usize }
func sum(a: view[Arr]) -> u64 {
    acc := 0u64
    k := 0usize
    while k < a.n {
        acc = wrapping_add(acc, a.xs[k])
        k = k + 1usize
    }
    return acc
}
func main() -> i32 {
    var a: Arr = zero()
    a.n = 4usize
    return i32(sum(a))
}
`
		mod := lowerSrc(t, src)
		HoistChecks(mod)
		if errs := ir.Validate(mod); len(errs) > 0 {
			t.Fatalf("validate: %v", errs[0])
		}
		for _, f := range mod.Funcs {
			for _, b := range f.Blocks {
				if b.Name == "hoist.pre" || b.Name == "hoist.guard" {
					t.Errorf("%s: ascending unbounded loop should not be hoisted", f.Name)
				}
			}
		}
	})
}
