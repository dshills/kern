package check

import (
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/resolve"
)

// A thread_local is not captured: the closure reaches it by name, directly
// or through an access constant. Its caller must still see those accesses
// (Rule 5.4.4). Keep each path, so that constant ranges that are disjoint
// from the other arguments stay usable inside the closure.
func (f *fn) noteGlobal(pl place, kind accKind, pos ast.Pos) {
	if f.parent == nil || pl.root == nil || pl.root.Kind != resolve.SymGlobal {
		return
	}
	if kind != accView {
		kind = accEdit
	}
	for _, g := range f.globals {
		if g.pl.root == pl.root && slices.Equal(g.pl.path, pl.path) {
			if kind == accEdit {
				g.kind = accEdit
			}
			return
		}
	}
	f.globals = append(f.globals, &access{pl: pl, kind: kind, pos: pos})
}

// globalAccs opens the accesses a closure's body makes to thread_locals for
// the call the closure is an argument of, as its captures are. The body's
// own check has already compared them with each other in execution order.
func (f *fn) globalAccs(cl *ast.ClosureExpr, globals []*access) []*access {
	if len(globals) == 0 {
		return nil
	}
	start := f.tick()
	accs := make([]*access, len(globals))
	for i, g := range globals {
		accs[i] = &access{pl: g.pl, kind: g.kind, start: start, end: forever, pos: cl.Pos, closure: cl}
	}
	f.accs = append(f.accs, accs...)
	return accs
}

// noteMatch records a match on a thread_local place. Reading the variant is
// a view, and an arm that binds an edit of the payload writes through it.
func (f *fn) noteMatch(s *ast.Match, r *result) {
	if r == nil {
		return
	}
	kind := accView
	for _, arm := range s.Arms {
		for i := range arm.BindPos {
			if sym := f.c.info.Decls[&arm.BindPos[i]]; sym != nil && sym.Kind == resolve.SymAccess && sym.Conv == ast.ConvEdit {
				kind = accEdit
			}
		}
	}
	f.noteGlobal(r.pl, kind, s.Subject.Span())
}
