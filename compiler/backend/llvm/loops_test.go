package llvm_test

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/opt"
)

const wordReduction = `module t
func read(p: view[]u8, pos: usize) -> u16 { return load_be[u16](p, pos) }
func sum(p: view[]u8) -> u32 {
    s := 0u32
    n := len(p)
    i := 0usize
    while i + 1usize < n {
        s = wrapping_add(s, u32(read(p, i)))
        i = i + 2usize
    }
    return s
}
func main() -> i32 {
    var b: [65]u8 = zero()
    for n in 0usize..66usize { print_u64(u64(sum(b[0usize:n]))) }
    return 0i32
}
`

func TestWordSumVersioning(t *testing.T) {
	const x86 = "x86_64-unknown-linux-gnu"
	for _, tc := range []struct {
		name, old, replacement string
	}{
		{"inlined", "", ""},
		{"direct", "read(p, i)", "load_be[u16](p, i)"},
		{"inclusive", "i + 1usize < n", "i + 2usize <= n"},
		{"odd_start", "i := 0usize", "i := 1usize"},
		{"checked", "wrapping_add(s, u32(read(p, i)))", "s + u32(read(p, i))"},
		{"unchecked_end", "i + 1usize < n", "i < n"},
		{"other_stride", "i + 2usize", "i + 4usize"},
		{"other_order", "load_be", "load_le"},
		{"not_reduction", "wrapping_add(s, u32(read(p, i)))", "u32(read(p, i))"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(wordReduction, tc.old, tc.replacement, 1)
			mod := lowerSrc(t, src)
			if err := opt.Run(mod, opt.ExecOptionsFor("release")); err != nil {
				t.Fatal(err)
			}
			before := ir.Print(mod)
			emitTarget := func(opts llvm.Options) string {
				t.Helper()
				text, errs := llvm.EmitWith(mod, opts)
				if len(errs) != 0 {
					t.Fatal(errs)
				}
				return text
			}
			release := llvm.Options{Triple: x86, Release: true}
			text := emitTarget(release)
			want := 0
			if tc.name == "inlined" || tc.name == "direct" || tc.name == "inclusive" {
				want = 1
			}
			if got := strings.Count(text, ", !llvm.loop !"); got != want {
				t.Fatalf("got %d loop annotations, want %d\n%s", got, want, before)
			}
			if want != 0 {
				for _, frag := range []string{"icmp uge i64", "llvm.loop.vectorize.width", "llvm.loop.unroll.disable", "llvm.loop.vectorize.followup_vectorized", "distinct !{!0,"} {
					if !strings.Contains(text, frag) {
						t.Errorf("missing %q", frag)
					}
				}
			}
			for _, o := range []llvm.Options{
				{Triple: x86},
				{Triple: "aarch64-apple-macosx", Release: true},
				{Triple: x86, Release: true, Freestanding: true},
				{Triple: x86, Release: true, Sources: map[string][]byte{"t.kern": []byte(src)}},
			} {
				if strings.Contains(emitTarget(o), "!llvm.loop") {
					t.Errorf("unexpected versioned loop for %s", o.Triple)
				}
			}
			if ir.Print(mod) != before || emitTarget(release) != text {
				t.Fatal("emission mutated the input or produced unstable IR")
			}
		})
	}
}

// Distinct reductions in the same unit must not share loop IDs, even
// when their bodies are identical after inlining.
func TestWordSumMetadataIDs(t *testing.T) {
	src, _, _ := strings.Cut(wordReduction, "func main")
	_, helper, _ := strings.Cut(src, "func sum")
	src += "func other" + helper + `func main() -> i32 {
        var b: [65]u8 = zero()
        for n in 0usize..66usize {
            print_u64(u64(sum(b[0usize:n])))
            print_u64(u64(other(b[0usize:n])))
        }
        return 0i32
    }
`
	mod := lowerSrc(t, src)
	if err := opt.Run(mod, opt.ExecOptionsFor("release")); err != nil {
		t.Fatal(err)
	}
	text, errs := llvm.EmitWith(mod, llvm.Options{Triple: "x86_64-unknown-linux-gnu", Release: true})
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	for _, id := range []string{"!0", "!1"} {
		if strings.Count(text, ", !llvm.loop "+id+"\n") != 1 || strings.Count(text, id+" = distinct !{"+id+",") != 1 {
			t.Errorf("missing distinct back edge and loop definition for %s", id)
		}
	}
}
