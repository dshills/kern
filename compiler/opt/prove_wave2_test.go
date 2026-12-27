package opt_test

import (
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func runProve(t *testing.T, src string) *ir.Module {
	t.Helper()
	prog := resolve.Resolve([]*source.File{{Name: "t.kern", Bytes: []byte(src)}})
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %v", prog.Diags)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %v", ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %v", ds)
	}
	if err := opt.Run(mod, opt.OptionsFor("debug")); err != nil {
		t.Fatalf("opt: %v", err)
	}
	return mod
}

// An Interior local whose view escaped to a call/spawn may be mutated through
// interior mutability while another call (e.g. an atomic synchronization load)
// runs; opt.Prove must NOT keep stale bounds facts on its fields across calls.
func TestProveInteriorInvalidatedAcrossCall(t *testing.T) {
	mod := runProve(t, `module t
struct Cell { idx: usize }
unsafe assert Interior for Cell
unsafe assert Share for Cell
unsafe assert Send for Cell

func worker(c: view[Cell]) {}

func check_it(arr: view[]u64, done: view[Atomic[u32]]) -> Result[u64, SpawnErr] {
    var c: Cell = Cell { idx: 0usize }
    with s := thread.scope() {
        j := s.spawn(worker, c)?
        if c.idx < len(arr) {
            d := done.load(acquire)
            return Ok(arr[c.idx] + u64(d))
        }
        drop(j)
    }
    return Ok(0u64)
}
`)
	f := mod.Func("t.check_it")
	if f == nil {
		t.Fatal("missing t.check_it")
	}
	checks := 0
	for _, b := range f.Blocks {
		for _, in := range b.Instrs {
			if cb, ok := in.(*ir.CheckBounds); ok {
				checks++
				if cb.Prov.Label == "proven" {
					t.Fatalf("unsoundly proved bounds check on Interior local across synchronization call")
				}
			}
		}
	}
	if checks == 0 {
		t.Fatal("expected bounds check on arr[c.idx]")
	}
}

// Slicing a[0usize:len(b)] after `if len(a) == len(b)` should prove the slice check
// because len(a) and len(b) are in the same equivalence class.
func TestProveSliceHiEquivLen(t *testing.T) {
	mod := runProve(t, `module t
func same_len(a: view[]u8, b: view[]u8) -> usize {
    if len(a) == len(b) {
        with s := a[0usize:len(b)] {
            return len(s)
        }
    }
    return 0usize
}
`)
	f := mod.Func("t.same_len")
	if f == nil {
		t.Fatal("missing t.same_len")
	}
	for _, b := range f.Blocks {
		for _, in := range b.Instrs {
			if cb, ok := in.(*ir.CheckBounds); ok {
				if cb.Prov.Label != "proven" {
					t.Fatalf("expected slice check a[0usize:len(b)] to be proven when len(a) == len(b), got %q", cb.Prov.Label)
				}
			}
		}
	}
}
