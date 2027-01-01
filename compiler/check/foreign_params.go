package check

import (
	"maps"
	"slices"
	"strconv"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/resolve"
)

// Substitution at a call goes by name, which suits the callee's own types.
// A type that a bound call takes from a caller can mention that caller's
// parameters, and their names can recur in every function between the two.
// Such a parameter is replaced by a foreign one, whose name no source can
// contain. Only a call of the function that declares the original binds it.

type foreignParam struct {
	base *resolve.TypeParamType
	tp   *resolve.TypeParamType // stands for base in the types of other bodies
	// A function that can be active twice has several instances of base
	// at once. The nearest call may bind the wrong one, so none does, and
	// tp stands for every instantiation.
	recursive bool
}

type foreignParams struct {
	all    []*foreignParam // in order of discovery
	byBase map[*resolve.TypeParamType]*foreignParam
	byTP   map[*resolve.TypeParamType]*foreignParam
}

// of returns the foreign parameter for base. fr decides if it is recursive.
func (ps *foreignParams) of(base *resolve.TypeParamType, fr *frames) *foreignParam {
	if p := ps.byBase[base]; p != nil {
		return p
	}
	if ps.byBase == nil {
		ps.byBase = map[*resolve.TypeParamType]*foreignParam{}
		ps.byTP = map[*resolve.TypeParamType]*foreignParam{}
	}
	stand := *base // the bounds decide whether a value needs a drop
	stand.Name += "#" + strconv.Itoa(len(ps.all))
	p := &foreignParam{base, &stand, fr.recursive(base)}
	ps.all = append(ps.all, p)
	ps.byBase[base], ps.byTP[p.tp] = p, p
	return p
}

// actual is what tp stands for at the call n, or nil if the call does not
// bind it.
func (ps *foreignParams) actual(n *callNode, tp *resolve.TypeParamType) resolve.Type {
	if p := ps.byTP[tp]; p != nil {
		if p.recursive {
			return nil
		}
		return n.binds(p.base)
	}
	return n.actuals[tp.Name]
}

// binds is the argument for tp at the call n if its callee declares tp.
func (n *callNode) binds(tp *resolve.TypeParamType) resolve.Type {
	if n.callee == nil || !slices.Contains(n.callee.params, tp) {
		return nil
	}
	return n.actuals[tp.Name]
}

// toForeign replaces the type parameters in t.
func (g *callGraph) toForeign(t *resolve.Named, fr *frames) *resolve.Named {
	subst := map[string]resolve.Type{}
	eachParam(t, func(tp *resolve.TypeParamType) {
		if g.foreign.byTP[tp] == nil {
			subst[tp.Name] = g.foreign.of(tp, fr).tp
		}
	})
	if len(subst) == 0 {
		return t
	}
	return resolve.Subst(t, subst).(*resolve.Named)
}

// eachParam visits the type parameters written in t.
func eachParam(t resolve.Type, visit func(*resolve.TypeParamType)) {
	switch v := t.(type) {
	case *resolve.TypeParamType:
		visit(v)
	case *resolve.Access:
		eachParam(v.Elem, visit)
	case *resolve.Array:
		eachParam(v.Elem, visit)
	case *resolve.Slice:
		eachParam(v.Elem, visit)
	case *resolve.RawPtr:
		eachParam(v.Elem, visit)
	case *resolve.Tuple:
		for _, e := range v.Elems {
			eachParam(e, visit)
		}
	case *resolve.Func:
		for _, p := range v.Params {
			eachParam(p.Type, visit)
		}
		for _, r := range v.Ret {
			eachParam(r, visit)
		}
	case *resolve.Named:
		for _, a := range v.Args {
			eachParam(a, visit)
		}
	}
}

// bindForeign adds the foreign parameters to the substitutions of the calls
// that bind them, for handleTypes.include.
func (g *callGraph) bindForeign() {
	if len(g.foreign.all) == 0 {
		return
	}
	for _, n := range g.nodes {
		if n.callee == nil {
			continue
		}
		cloned := false
		for _, tp := range n.callee.params {
			p, t := g.foreign.byBase[tp], n.actuals[tp.Name]
			if p == nil || p.recursive || t == nil {
				continue
			}
			if !cloned { // the resolver's tables share the map
				n.actuals, cloned = maps.Clone(n.actuals), true
			}
			n.actuals[p.tp.Name] = t
		}
	}
}

// frames answers whether a function can be active twice on one stack.
type frames struct {
	g      *callGraph
	bodies map[*callNode]*callNode // all that the body of a function runs
}

func (g *callGraph) newFrames() *frames {
	fr := &frames{g, map[*callNode]*callNode{}}
	for fd, n := range g.funcs {
		if body := g.bodies[fd.AST.Body]; body != nil {
			fr.bodies[n] = body
		}
	}
	for d, n := range g.destructors {
		if body := g.bodies[d.Body]; body != nil {
			fr.bodies[n] = body
		}
	}
	return fr
}

// recursive reports whether a function that declares tp can reach one that
// does. Methods of one impl share its parameters. Bound calls and function
// values count as calls of everything they can stand for.
func (fr *frames) recursive(tp *resolve.TypeParamType) bool {
	seen := map[*callNode]bool{}
	var work []*callNode
	next := func(n *callNode) {
		work = append(work, n.succs...)
		work = append(work, n.apart...)
	}
	// The body's node leads back to its own function: start past it.
	declares := func(n *callNode) bool { return slices.Contains(n.params, tp) }
	for _, n := range fr.g.nodes {
		if !declares(n) {
			continue
		}
		next(n)
		if body := fr.bodies[n]; body != nil {
			work = append(work, body.succs...)
			for _, t := range body.apart {
				if t != n {
					work = append(work, t)
				}
			}
		}
	}
	for len(work) > 0 {
		n := work[len(work)-1]
		work = work[:len(work)-1]
		if n == nil || seen[n] {
			continue
		}
		seen[n] = true
		if declares(n) {
			return true
		}
		next(n)
		if body := fr.bodies[n]; body != nil {
			work = append(work, body)
		}
	}
	return false
}

// foreignDrops makes the nodes for dropping a foreign parameter inside a
// body that does not declare it: any instantiation may be meant.
func (g *callGraph) foreignDrops(params map[*resolve.TypeParamType]*callNode) *foreignParams {
	if g.c.effects.handles == nil {
		return &foreignParams{}
	}
	foreign := &g.c.effects.handles.foreign
	for _, p := range foreign.all {
		params[p.tp] = g.node()
		g.dropInstances(params[p.tp], p.base)
	}
	return foreign
}

// dropInstances makes out drop every argument a call passes for tp.
func (g *callGraph) dropInstances(out *callNode, tp *resolve.TypeParamType) {
	f := fn{c: g.c, graphNode: out}
	for _, n := range g.nodes {
		if actual := n.binds(tp); actual != nil {
			f.dropAccess(nil, actual, ast.Pos{})
		}
	}
}

// completeDrops adds the instantiations that linking has since found, in
// destructors, and the parameters that only foreign ones lead to.
func (g *callGraph) completeDrops(params map[*resolve.TypeParamType]*callNode, foreign *foreignParams) {
	var work []*callNode
	for _, p := range foreign.all {
		g.dropInstances(params[p.tp], p.base)
		work = append(work, params[p.tp])
	}
	for i := 0; i < len(work); i++ {
		for _, tp := range work[i].drops {
			if params[tp] == nil {
				params[tp] = g.node()
				g.dropInstances(params[tp], tp)
				work = append(work, params[tp])
			}
		}
	}
}
