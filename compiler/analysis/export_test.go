package analysis

import (
	"sort"

	"github.com/dshills/kern/compiler/ir"
)

// DeclName is the name of the declaration a user function of the plain
// module was lowered from, for the tests of the reach analysis.
func (cs *CallStructure) DeclName(f *ir.Func) (string, bool) {
	d := cs.declOf[f]
	if d == nil {
		return "", false
	}
	return d.name, true
}

// MemberNames lists the IR names of a reach's members, sorted.
func MemberNames(r *Reach) []string {
	var out []string
	for f := range r.Members {
		out = append(out, f.Name)
	}
	sort.Strings(out)
	return out
}

// AmbiguousRootFault is the fault of a name that two declarations of a
// program's own have. No source program is known to make one (a
// function's name carries its module, a method's its type's printed
// name), so the index is built by hand.
func AmbiguousRootFault() RootFault {
	cs := newCallStructure(&ir.Module{})
	cs.addDecl(&reachDecl{name: "m.f", file: "a.kern", start: 0, end: 10, body: true})
	cs.addDecl(&reachDecl{name: "m.f", file: "b.kern", start: 0, end: 10, body: true})
	_, fault := cs.Reach("m.f")
	return fault
}
