package opt

import (
	"testing"

	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

func TestStaticIndexProofs(t *testing.T) {
	mod := proveWith(t, `module t
func write_index(i: edit[usize], x: usize) { i = x }
func local(x: usize) -> u8 {
    var a: [8]u8 = zero()
    i := x & 7usize
    return a[i] ^ a[7usize] ^ a[x % 8usize]
}
func mixed(x: usize) -> u8 {
    var a: [8]u8 = zero()
    return a[x & 7usize] ^ a[x] ^ a[x]
}
func boundary(x: usize) -> u8 {
    var a: [8]u8 = zero()
    return a[x & 8usize] ^ a[8usize]
}
func paired() -> u8 {
    var a: [8]u8 = zero()
    var b: [2]u8 = zero()
    if len(a) == len(b) { return a[7usize] }
    return a[7usize]
}
func aliased(x: usize) -> u8 {
    var a: [8]u8 = zero()
    i := x & 7usize
    write_index(i, x)
    return a[i]
}
func replaced(x: usize) -> u8 {
    var a: [8]u8 = zero()
    i := x & 7usize
    if x > 10usize { i = x }
    return a[i]
}
func masked_loop(x: usize) -> u8 {
    var a: [8]u8 = zero()
    i := 0usize
    s := 0u8
    while i < x { s = s ^ a[i & 7usize]; i = i + 1usize }
    return s
}`)
	for name, want := range map[string]string{
		"local":    "constant constant constant",
		"mixed":    "constant runtime dominated_by_check",
		"boundary": "runtime runtime",
		// Even on the impossible edge, the general solver uses the
		// smaller length, and the report must keep its original label.
		"paired":      "runtime constant",
		"aliased":     "runtime",
		"replaced":    "runtime",
		"masked_loop": "constant",
	} {
		if got := checkLabels(mod, "t."+name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func TestStaticIndicesKeepLoopAlignment(t *testing.T) {
	mod := runWith(t, `module t
func main() -> i32 {
    var a: [8]u8 = zero()
    i := 0usize
    while i + 1usize < len(a) {
        print_u64(u64(a[i & 7usize]))
        i = i + 2usize
    }
    return 0i32
}`, ExecOptionsFor("release"))
	if !hasLoopMask(mod, ^uint64(1)) || checkLabels(mod, "t.main") != "constant" {
		t.Fatal("expected a constant proof and an aligned loop limit")
	}
}

func TestStaticIndexFallbackIsAtomic(t *testing.T) {
	idx, n := &ir.Value{ID: 0, Type: &resolve.Prim{Name: "usize"}}, &ir.Value{ID: 1}
	p := &prover{def: []ir.Instr{&ir.Const{Dst: idx, Int: 2}}, clen: map[*ir.Value]uint64{n: 3}}
	first := &ir.CheckBounds{Index: idx, Len: n, Prov: ir.RuntimeChecked}
	slice := &ir.CheckBounds{Len: n, Prov: ir.RuntimeChecked}
	b := &ir.Block{Instrs: []ir.Instr{first, slice}}
	if p.staticIndices([]*ir.Block{b}) || first.Prov != ir.RuntimeChecked {
		t.Fatal("partial proof escaped before a slice forced full analysis")
	}
	b.Instrs = b.Instrs[:1]
	if !p.staticIndices([]*ir.Block{b}) || first.Prov.ProvenBy != "constant" {
		t.Fatal("literal index should not need control-flow analysis")
	}
}
