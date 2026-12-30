package llvm_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/source"
)

// Compare every cached unit byte for byte to fresh dev emission. The same
// declarations are reused across edits, including cross-unit calls.
func TestDevUnitEmission(t *testing.T) {
	files := []*source.File{{Name: "main.kern", Bytes: []byte(strings.Replace(buildMultiFuncSource(60, false), "+ BASE", "+ 17u64", 1))}}
	prog, mod, ds, err := native.Prepare(files, native.Options{Opt: "debug"})
	if err != nil || len(ds) != 0 {
		t.Fatal(ds, err)
	}
	cfg := incremental.Config{Opt: "debug"}
	bodies := incremental.NewBodies(prog, cfg, 1)
	edit := func(from, to string) {
		t.Helper()
		if strings.Count(string(files[0].Bytes), from) != 1 {
			t.Fatal(from)
		}
		files[0].Bytes = []byte(strings.Replace(string(files[0].Bytes), from, to, 1))
		e, ok := bodies.Recheck(files, cfg, nil)
		if !ok {
			t.Fatal("expected body edit")
		}
		var hits int
		mod, hits = e.Lower(mod, prog.Info)
		if mod == nil || hits == 0 {
			t.Fatal("expected reuse")
		}
		bodies = e.Next
	}
	opts := llvm.Options{Triple: native.HostTriple()}
	emit := func(d *llvm.DevUnits, m *ir.Module) []string {
		t.Helper()
		text := make([]string, 4)
		errs := d.EmitEach(m, opts, 4, func(i, n int, s string) error {
			text[i] = s
			return nil
		})
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		return text
	}
	var d llvm.DevUnits
	check := func(hits int) {
		t.Helper()
		if !slices.Equal(emit(&d, mod), emit(&llvm.DevUnits{}, mod)) || d.Hits() != hits {
			t.Fatalf("unexpected units or hits, got %d want %d", d.Hits(), hits)
		}
	}
	check(0)
	check(4)
	edit("x ^ y", "x + y")
	check(3)
	edit("x + y", "x +\ny")
	check(2)
	opts.Backtrace = true
	errs := d.EmitEach(mod, opts, 4, func(int, int, string) error { return errors.New("compile failed") })
	if len(errs) == 0 {
		t.Fatal("lost compiler error")
	}
	opts.Backtrace = false
	check(4)
	opts.StackBytes = 1 << 20
	check(0)
}
