package llvm_test

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

func TestRepeatArrayEligibility(t *testing.T) {
	const fields = "a: u64; b: i64; c: usize"
	const same = "x, x, x, x, x, x, x, x"
	for _, tc := range []struct {
		name, decl, elems string
		length            int
		want              bool
	}{
		{"words", "{" + fields + "}", same, 8, true},
		{"distinct", "{" + fields + "}", "x, x, x, x, y, x, x, x", 8, false},
		{"packed", "packed {" + fields + "}", same, 8, false},
		{"padding", "{a: u64; b: u8; c: u64}", same, 8, false},
		{"float", "{a: u64; b: f64; c: u64}", same, 8, false},
		{"small", "{" + fields + "}", "x, x, x, x", 4, false},
		{"wide", "{" + fields + "}", strings.Repeat("x, ", 21) + "x", 22, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf("module t\nstruct R %s\nfunc fill(x: R, y: R) -> [%d]R { return [%s] }\n", tc.decl, tc.length, tc.elems)
			for _, opts := range []llvm.Options{
				{Release: true},
				{},
				{Release: true, Freestanding: true},
				{Release: true, Sources: map[string][]byte{"t.kern": []byte(src)}},
			} {
				opts.Triple = "aarch64-apple-macosx"
				body := emitWith(t, src, opts)
				want := tc.want && opts.Release && !opts.Freestanding && opts.Sources == nil
				if strings.Contains(body, "shufflevector") != want {
					t.Fatalf("release=%v freestanding=%v DWARF=%v: want shuffle=%v\n%s", opts.Release, opts.Freestanding, opts.Sources != nil, want, body)
				}
			}
		})
	}
}

// Check the register return boundary (128 bytes), odd lane counts,
// generic fields, and an update to just one copy after construction.
func TestRepeatArrayValues(t *testing.T) {
	if !native.Available() {
		t.Skip("no clang")
	}
	const src = `module t
struct Pair[T: Copy] { a: T; b: T }
struct Triple { a: u64; b: u64; c: u64 }
func pairs(x: Pair[u64]) -> [8]Pair[u64] { return [x,x,x,x,x,x,x,x] }
func triples(x: Triple) -> [7]Triple { return [x,x,x,x,x,x,x] }
func main() -> i32 {
    a := pairs(Pair[u64] { a: 12u64, b: 81u64 })
    b := triples(Triple { a: 7u64, b: 29u64, c: 55u64 })
    a[4usize].a = 13u64
    b[5usize].c = 56u64
    for i in 0usize..8usize {
        print_u64(a[i].a)
        print_u64(a[i].b)
    }
    for i in 0usize..7usize {
        print_u64(b[i].a)
        print_u64(b[i].b)
        print_u64(b[i].c)
    }
    return 0i32
}
`
	body := emitWith(t, src, llvm.Options{Triple: native.HostTriple(), Release: true})
	if strings.Count(body, "store <8 x i64>") != 2 || strings.Count(body, "store <21 x i64>") != 1 {
		t.Error("expected two half-array stores for pairs and one full store for triples")
	}
	exe := filepath.Join(t.TempDir(), "repeat")
	ds, err := native.Build([]*source.File{{Name: "t.kern", Bytes: []byte(src)}}, exe, native.Options{Opt: "release"})
	if err != nil || len(ds) != 0 {
		t.Fatalf("build: %v %v", err, ds)
	}
	want := strings.Repeat("1281", 4) + "1381" + strings.Repeat("1281", 3) + strings.Repeat("72955", 5) + "7295672955"
	if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != want {
		t.Fatalf("got %q, %v; want %q", out, err, want)
	}
}
