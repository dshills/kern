package tests

import (
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/resolve"
)

// TestSameNameTypesLowerApart lowers tests/run/same_name_types, whose two
// modules each declare Acc, Tok, Kind and Node, and requires a function of
// its own for each module's method, destructor and instantiation. They
// were one function before: the lowering named a method after its type's
// bare name, and the second module's calls ran the first one's body.
func TestSameNameTypesLowerApart(t *testing.T) {
	_, all := loadFixture(t, "run/same_name_types")
	prog := resolve.Resolve(all)
	if len(prog.Diags) == 0 {
		prog.Diags = append(prog.Diags, check.Check(prog)...)
	}
	for _, d := range prog.Diags {
		t.Fatalf("%s: %s: %s", d.File, d.Code, d.Message)
	}
	mod, ds := lower.Lower(prog)
	for _, d := range ds {
		t.Fatalf("%s: %s: %s", d.File, d.Code, d.Message)
	}
	pairs := [][2]string{
		{"one.Acc.Add", "two.Acc.Add"},
		{"one.Acc.Get", "two.Acc.Get"},
		{"one.Tok.destructor", "two.Tok.destructor"},
		{"one.Node.destructor", "two.Node.destructor"},
		{"app.keep[T=one.Acc]", "app.keep[T=two.Acc]"},
		{"Vec.push[T=one.Acc]", "Vec.push[T=two.Acc]"},
		{"Vec[one.Tok].destructor", "Vec[two.Tok].destructor"},
	}
	for _, p := range pairs {
		fa, fb := mod.Func(p[0]), mod.Func(p[1])
		if fa == nil || fb == nil {
			t.Errorf("the module lacks %s or %s", p[0], p[1])
			continue
		}
		if fa == fb {
			t.Errorf("%s and %s are one function", p[0], p[1])
		}
	}
	// no function is named after a bare clashing type any more
	for _, f := range mod.Funcs {
		for _, bare := range []string{"Acc.Add", "Acc.Get", "Tok.destructor", "Node.destructor"} {
			if f.Name == bare {
				t.Errorf("the module holds %s, named after a type two modules declare", bare)
			}
		}
	}
	// a type one module alone declares keeps its bare name
	if mod.Func("app.main") == nil {
		t.Errorf("the module lacks app.main")
	}
}
