package analysis

import (
	"maps"
	"testing"

	"github.com/dshills/kern/compiler/ir"
)

func TestAffectedOpaqueAndUnreachable(t *testing.T) {
	// A test calling foreign code is always retained. It cannot by itself
	// establish that a change has a known caller.
	m := &ir.Module{
		Tests:        []string{"a", "b", "c"},
		TestSetup:    []string{"", "", ""},
		TestTeardown: []string{"", "hook", ""},
	}
	m.Add(&ir.Func{Name: "a", Blocks: []*ir.Block{{Instrs: []ir.Instr{&ir.Call{Callee: "leaf"}}}}})
	m.Add(&ir.Func{Name: "leaf"})
	m.Add(&ir.Func{Name: "b"})
	m.Add(&ir.Func{Name: "hook", Blocks: []*ir.Block{{Instrs: []ir.Instr{&ir.Call{Callee: "foreign"}}}}})
	m.Add(&ir.Func{Name: "foreign", Extern: "foreign"})
	m.Add(&ir.Func{Name: "c"})
	m.Add(&ir.Func{Name: "unused"})
	if got := AffectedTests(m, "leaf"); !maps.Equal(got, map[string]bool{"a": true, "b": true}) {
		t.Fatal(got)
	}
	if got := AffectedTests(m, "unused"); got != nil {
		t.Fatal(got)
	}
}
