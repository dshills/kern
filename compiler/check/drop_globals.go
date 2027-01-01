package check

import (
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/resolve"
)

func (f *fn) tracksDrops() bool {
	return len(f.c.effects.destructors) != 0 || len(f.c.effects.boundDrops) != 0 || f.c.graph != nil && len(f.c.graph.destructors) != 0
}

// Keep methods selected by concrete type arguments off the shared
// destructor node. Two instantiations may touch different globals.
type boundDrop struct {
	owner *resolve.Named
	node  *callNode
}

func (g *callGraph) boundDrop(v *resolve.Named) *callNode {
	for _, d := range g.boundDrops {
		if resolve.Identical(d.owner, v) {
			return d.node
		}
	}
	// A destructor is a generic call too. Substitute the owner's arguments
	// before its parameter drops can reach an unrelated enclosing call.
	n := g.node()
	n.callee = g.destructors[v.Decl.Destructor]
	n.calls(n.callee)
	if n.callee != nil {
		n.callee.params = v.Decl.TypeParams
	}
	n.actuals = make(map[string]resolve.Type, len(v.Args))
	for i, tp := range v.Decl.TypeParams {
		if i < len(v.Args) {
			n.actuals[tp.Name] = v.Args[i]
		}
	}
	n.calls(g.methods(v, nil, false, boundSet{})...)
	g.boundDrops = append(g.boundDrops, boundDrop{v, n})
	return n
}

// Dropping an owned value is an implicit call. Borrowed projections and
// pointers do not own their referents. Include every possible union arm.
// st learns of the results left to open scopes, unless it is nil.
func (f *fn) dropAccess(st *flow, t resolve.Type, pos ast.Pos) {
	if !f.tracksDrops() {
		return
	}
	f.dropFields(st, t, pos, map[*resolve.TypeDecl]int{})
}

func (f *fn) dropFields(st *flow, t resolve.Type, pos ast.Pos, depth map[*resolve.TypeDecl]int) {
	g := f.c.graph
	switch v := t.(type) {
	case *resolve.TypeParamType:
		if v == anyHandle {
			if st != nil {
				st.handles.drop(f, st, anyHandle)
			}
			if g == nil {
				f.destructorAccess(f.c.effects.unknownDrop, pos)
			} else if f.graphNode != nil {
				if g.unknownDrop == nil {
					g.unknownDrop = g.node()
				}
				f.graphNode.calls(g.unknownDrop)
			}
			return
		}
		if g == nil {
			f.destructorAccess(f.c.effects.paramDrops[v], pos)
			return
		}
		if n := f.graphNode; n != nil && !slices.Contains(n.drops, v) {
			n.drops = append(n.drops, v)
		}
	case *resolve.Array:
		if v.Len > 0 {
			f.dropFields(st, v.Elem, pos, depth)
		}
	case *resolve.Tuple:
		for _, elem := range v.Elems {
			f.dropFields(st, elem, pos, depth)
		}
	case *resolve.Named:
		if coreType(v, "Join") != nil {
			f.leaveResult(st, v.Args[0])
			if f.onlyLeaves(st, v.Args[0]) {
				return
			}
			// Handles in the result are not from the same spawn.
			defer func(site *ast.CallExpr) { f.dropSite = site }(f.dropSite)
			f.dropSite = nil
		}
		if coreType(v, "Scope") != nil {
			f.dropScope(st, pos, depth)
			return
		}
		// Match the recursive instantiation bound used by requestDestructors.
		if depth[v.Decl] > 8 || (!open(v) && !resolve.HasDestructor(v)) {
			return
		}
		depth[v.Decl]++
		defer func() { depth[v.Decl]-- }()
		if d := v.Decl.Destructor; d != nil {
			// A generic destructor can own elements through raw storage.
			for _, arg := range v.Args {
				f.dropFields(st, arg, pos, depth)
			}

			if g != nil {
				if f.graphNode != nil {
					target := g.destructors[d]
					if len(v.Args) != 0 && target != nil {
						target = g.boundDrop(v)
					}
					f.graphNode.calls(target)
				}
			} else {
				accs := f.c.effects.destructors[d]
				for _, spec := range f.c.effects.boundDrops {
					if resolve.Identical(spec.owner, v) {
						accs = spec.node.accs
						break
					}
				}
				f.destructorAccess(accs, pos)
			}
		}
		for _, field := range v.Decl.Fields {
			_, ft := resolve.FieldType(v, field.Name)
			f.dropFields(st, ft, pos, depth)
		}
		for _, variant := range v.Decl.Variants {
			for _, ft := range resolve.VariantFieldTypes(v, variant) {
				f.dropFields(st, ft, pos, depth)
			}
		}
	}
}

func (f *fn) destructorAccess(accs []*access, pos ast.Pos) {
	for _, a := range accs {
		now := f.tick()
		f.accs = append(f.accs, &access{pl: a.pl, kind: a.kind, start: now, end: now, pos: pos, callee: "destructor"})
	}
}

// A return can cross several scopes. Only workers whose scope still
// encloses the drop are live. Keep the expression's pending accesses
// intact on conditional exits such as error propagation.
func (f *fn) exitDrop(st *flow, level int, sym *resolve.Symbol, t resolve.Type, pos ast.Pos) {
	if !f.tracksDrops() {
		return
	}
	saved := f.accs
	f.accs = nil
	f.dropLevel = level
	f.dropFrom(st, sym, nil, t, pos)
	f.dropLevel = -1
	if len(f.accs) > 0 {
		ended := f.endedScopes(level)
		for _, a := range f.accs {
			a.ended = ended
		}
		at := flow{workers: f.loansBeyond(st, ended)}
		encl := f.encl
		f.encl = encl[:f.scopes[level].encl]
		f.finish(&at, f.scopes[level].node)
		f.encl = encl
	}
	f.accs = saved
}

// A generic callee may drop its argument, pass it on, or move it into
// the return value. Propagate only actual drops, substituting at the
// call site rather than merging unrelated instantiations into the body.
func (g *callGraph) linkDrops() map[*resolve.TypeParamType]*callNode {
	if len(g.destructors) == 0 {
		return nil
	}
	params := map[*resolve.TypeParamType]*callNode{}
	foreign := g.foreignDrops(params)
	for changed := true; changed; {
		changed = false
		for _, n := range g.nodes {
			prior := len(n.drops) + len(n.succs)
			for _, target := range n.succs {
				for _, tp := range target.drops {
					if actual := foreign.actual(n, tp); target == n.callee && actual != nil {
						f := fn{c: g.c, graphNode: n}
						f.dropAccess(nil, actual, ast.Pos{})
					} else if !slices.Contains(n.drops, tp) {
						n.drops = append(n.drops, tp)
					}
				}
			}
			if prior != len(n.drops)+len(n.succs) {
				changed = true
			}
		}
	}

	// Within a generic body a worker may be live at the drop itself.
	// Combine actuals only for this internal check, keeping call sites
	// independent. Forwarded parameters form edges in the same solver.
	for _, n := range g.nodes {
		if n.callee == nil {
			continue
		}
		for _, tp := range n.callee.drops {
			if actual := n.actuals[tp.Name]; actual != nil {
				if params[tp] == nil {
					params[tp] = g.node()
				}
				f := fn{c: g.c, graphNode: params[tp]}
				f.dropAccess(nil, actual, ast.Pos{})
			}
		}
	}
	g.completeDrops(params, foreign)
	for _, n := range params {
		for _, tp := range n.drops {
			if other := params[tp]; other != nil {
				n.calls(other)
			}
		}
	}
	return params
}

// A projection or borrowed argument leaves its temporary owner behind.
func (f *fn) temporary(st *flow, e ast.Expr) *result {
	r := f.expr(st, e)
	f.dropTemporary(st, e, r)
	return r
}

// Each use of a value constant constructs a fresh owner. Account for
// its cleanup here without changing whether a match consumes its subject.
func (f *fn) dropTemporary(st *flow, e ast.Expr, r *result) {
	if r == nil || !f.tracksDrops() {
		return
	}
	if r.owned || f.owningConstant(e, r.t) {
		f.dropFrom(st, nil, e, r.t, e.Span())
	}
}

func (f *fn) owningConstant(e ast.Expr, t resolve.Type) bool {
	_, access := t.(*resolve.Access)
	return !access && f.c.info.Consts[unparen(e)] && resolve.NeedsDrop(t)
}

func (f *fn) stageValue(st *flow, e ast.Expr) {
	f.consumeValue(st, e)
	if f.tracksDrops() {
		f.heldValues = append(f.heldValues, e)
	}
}
