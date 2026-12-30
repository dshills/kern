package interp

import (
	"io"
	"maps"
	"strings"
	"sync"
	"testing"

	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/source"
)

func TestCoverageUserEdges(t *testing.T) {
	mod, why := lowerFor([]*source.File{{Name: "m.kern", Bytes: []byte(`module m
func keep[T](v: edit[Vec[T]], x: own T) { v.push(x) }
func main() -> i32 {
    v := Vec[u64].new()
    for i in 0u64..5u64 { keep[u64](v, i) }
    expect(v.len() == 5usize)
    return 0i32
}
`)}}, "debug")
	if mod == nil {
		t.Fatal(why)
	}
	var first map[Edge]struct{}
	for _, generic := range []bool{false, true} {
		it := New(mod, "m.kern", io.Discard, io.Discard)
		it.genericExec = generic
		var c Coverage
		it.SetCoverage(&c)
		if it.Run() != 0 {
			t.Fatal("program failed")
		}
		seen := make(map[Edge]struct{})
		if !c.AddTo(seen) || c.AddTo(seen) {
			t.Fatal("repeated edges counted as new")
		}
		if first == nil {
			first = seen
		} else if !maps.Equal(seen, first) {
			t.Fatal("compiled and generic edges differ")
		}
		known := false
		for _, f := range mod.Funcs {
			if f.Library {
				for _, b := range f.Blocks {
					for edge := range seen {
						if edge.to == b {
							t.Fatalf("library block recorded in %s", f.Name)
						}
					}
				}
			}
			if strings.Contains(f.Name, ".keep[") {
				_, known = seen[Edge{nil, f.Entry}]
			}
		}
		if !known || len(seen) < 4 {
			t.Fatalf("missing generic function or loop: %v", seen)
		}
	}
}

func TestCoverageThreads(t *testing.T) {
	it := New(&ir.Module{}, "m.kern", io.Discard, io.Discard)
	var c Coverage
	it.SetCoverage(&c)
	var wg sync.WaitGroup
	seen := make(map[Edge]struct{})
	for range 8 {
		child := it.child()
		b := &ir.Block{}
		wg.Go(func() {
			for range 100 {
				child.coverage.hit(nil, b)
			}
		})
		c.AddTo(seen)
	}
	wg.Wait()
	c.AddTo(seen)
	if len(seen) != 8 {
		t.Fatal(seen)
	}
}
