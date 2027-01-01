package check

import (
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/resolve"
)

// What a call does to the handles of scoped workers is known by type. Its
// caller needs it to tell which results are left to a scope, and which
// destructors then run. So the graph is built twice if any worker has a
// result that matters: first for these types, then for the accesses.

// handleTypes are the result types of the handles a body deals with.
type handleTypes struct {
	local   bool           // spawns on this edge are joined within the caller
	spawned []resolve.Type // by spawns on a scope it does not end itself
	dropped []resolve.Type // by handles it can destroy
	shared  []resolve.Type // values that another thread can reach and destroy
}

// A recursive instantiation can nest its argument without end. As in
// dropFields, deeper types have no destructors that the others lack.
const maxHandleDepth = 16

// Expanding recursive calls can have infinitely many result types.
// Widen a saturated set instead of ignoring later specializations.
// This value never reaches name resolution or lowering.
var anyHandle = &resolve.TypeParamType{Name: "<any scoped result>"}

const maxHandleTypes = 128

func typeDepth(t resolve.Type) int {
	depth := 0
	var parts []resolve.Type
	switch v := t.(type) {
	case *resolve.Access:
		parts = []resolve.Type{v.Elem}
	case *resolve.Array:
		parts = []resolve.Type{v.Elem}
	case *resolve.Slice:
		parts = []resolve.Type{v.Elem}
	case *resolve.RawPtr:
		parts = []resolve.Type{v.Elem}
	case *resolve.Tuple:
		parts = v.Elems
	case *resolve.Named:
		parts = v.Args
	}
	for _, p := range parts {
		depth = max(depth, 1+typeDepth(p))
	}
	return depth
}

func addType(list *[]resolve.Type, t resolve.Type) bool {
	if len(*list) == 1 && (*list)[0] == anyHandle {
		return false
	}
	if t == anyHandle || typeDepth(t) > maxHandleDepth {
		*list = []resolve.Type{anyHandle}
		return true
	}
	if slices.ContainsFunc(*list, func(u resolve.Type) bool { return resolve.Identical(t, u) }) {
		return false
	}
	if len(*list) >= maxHandleTypes {
		*list = []resolve.Type{anyHandle}
		return true
	}
	*list = append(*list, t)
	return true
}

// spawn records a worker's result. The end of its scope can destroy the
// handles in that result too.
func (h *handleTypes) spawn(t resolve.Type) bool {
	if !resolve.NeedsDrop(t) {
		return false
	}
	if !addType(&h.spawned, t) {
		return false
	}
	if h.spawned[0] == anyHandle {
		addType(&h.dropped, anyHandle)
		return true
	}
	eachJoin(t, func(r resolve.Type) { addType(&h.dropped, r) })
	return true
}

// include adds the types of a callee as its caller instantiates them.
func (h *handleTypes) include(from *handleTypes, actuals map[string]resolve.Type) bool {
	grew := false
	for _, t := range from.spawned {
		// A local result may itself destroy a caller's handle. Closed
		// types have already contributed those drops in spawn. Preserve
		// open results until they can be instantiated.
		if !h.local || open(t) {
			grew = h.spawn(resolve.Subst(t, actuals)) || grew
		}
	}
	for _, t := range from.dropped {
		grew = addType(&h.dropped, resolve.Subst(t, actuals)) || grew
	}
	for _, t := range from.shared {
		grew = addType(&h.shared, resolve.Subst(t, actuals)) || grew
	}
	return grew
}

// handleEffects are the types of every call, scoped or detached spawn and
// outermost body, and those of the whole program without its generic ones:
// each of these also appears as some caller instantiates it.
type handleEffects struct {
	incoming map[*ast.Block][]resolve.Type
	foreign  foreignParams
	calls    map[*ast.CallExpr]*handleTypes
	bodies   map[*ast.Block]*handleTypes
	spawned  []resolve.Type
	shared   []resolve.Type // results whose handles another thread can destroy
}

type boundCall struct {
	site *callNode
	info *resolve.CallInfo
}

// The handle left on a borrowed scope must reach the bound call inside the
// generic body. Only its callers know the concrete receiver. Index by the
// receiver parameter itself so unrelated uses of the same bound stay apart.
func (g *callGraph) bindHandles() {
	if len(g.boundCalls) == 0 {
		return
	}
	frames := g.newFrames()
	actuals := make(map[*resolve.TypeParamType][]resolve.Type)
	for _, n := range g.nodes {
		if n.callee != nil {
			for _, tp := range n.callee.params {
				if t := n.actuals[tp.Name]; t != nil {
					actuals[tp] = append(actuals[tp], t)
				}
			}
		}
	}
	// A destructor is instantiated by a drop, without a source call.
	for _, d := range g.boundDrops {
		self := g.c.info.Decls[d.owner.Decl.Destructor]
		if self == nil {
			continue
		}
		if owner, ok := valueType(self.Type).(*resolve.Named); ok {
			for i, arg := range owner.Args {
				if tp, ok := arg.(*resolve.TypeParamType); ok && i < len(d.owner.Args) {
					actuals[tp] = append(actuals[tp], d.owner.Args[i])
				}
			}
		}
	}
	resolved := map[*callNode]bool{}
	seen := make(map[*callNode][]resolve.Type)
	for changed := true; changed; {
		changed = false
		for _, call := range g.boundCalls {
			info := call.info
			// Generic wrappers can forward their receiver, including recursively.
			work := []resolve.Type{info.TypeArgs["Self"]}
			for i := 0; i < len(work); i++ {
				if tp, ok := work[i].(*resolve.TypeParamType); ok {
					for _, t := range actuals[tp] {
						if !slices.Contains(work, t) {
							work = append(work, t)
						}
					}
					continue
				}
				if slices.ContainsFunc(seen[call.site], func(t resolve.Type) bool { return resolve.Identical(t, work[i]) }) {
					continue
				}
				seen[call.site] = append(seen[call.site], work[i])
				var decl *resolve.TypeDecl
				var owner []resolve.Type
				switch self := work[i].(type) {
				case *resolve.Named:
					decl, owner = self.Decl, g.toForeign(self, frames).Args
				case *resolve.Prim:
					decl = g.c.prog.Core.Types["prim_"+self.Name]
				}
				if decl == nil {
					continue
				}
				impl := decl.Methods[info.Fn.Name]
				if impl == nil || g.funcs[impl] == nil {
					continue
				}
				// Mirror lower.dispatch. The signature and implementation may
				// use different names for corresponding type parameters.
				args := map[string]resolve.Type{}
				for i, tp := range impl.OwnerParams {
					if i < len(owner) {
						args[tp.Name] = owner[i]
					}
				}
				for i, tp := range impl.TypeParams {
					if i < len(info.Fn.TypeParams) {
						if actual := info.TypeArgs[info.Fn.TypeParams[i].Name]; actual != nil {
							args[tp.Name] = actual
						}
					}
				}
				call.site.around(g.instance(impl, args, false, boundSet{})...)
				resolved[call.site] = true
				if len(args) > 0 {
					for _, params := range [][]*resolve.TypeParamType{impl.OwnerParams, impl.TypeParams} {
						for _, tp := range params {
							if t := args[tp.Name]; t != nil && !slices.Contains(actuals[tp], t) {
								actuals[tp] = append(actuals[tp], t)
								changed = true
							}
						}
					}
				}
			}
		}
	}

	g.bindForeign()
	// Handle summaries can use the actual receivers. The access graph
	// retains the conservative interface edge in its independent solve.
	for _, call := range g.boundCalls {
		if !resolved[call.site] {
			continue
		}
		fallback := g.impl(call.info.Fn.Iface, call.info.Fn.Name)
		call.site.succs = slices.DeleteFunc(call.site.succs, func(n *callNode) bool { return n == fallback })
	}
}

// A direct procedure given only lexical scopes by view and capture-free
// callbacks cannot start a worker on a borrowed scope of this function.
// Keep unknown receivers, other arguments and captured scopes conservative.
func (f *fn) localScopeCall(info *resolve.CallInfo, args []*ast.Arg) bool {
	if info.Fn == nil || len(info.Ret) != 0 || f.parent != nil || len(args) != len(info.Params) {
		return false
	}
	found := false
	for i, a := range args {
		p := info.Params[i]
		if p.Conv == ast.ConvView && coreType(valueType(p.Type), "Scope") != nil {
			id, ok := unparen(a.X).(*ast.Ident)
			if !ok {
				return false
			}
			sym := f.c.info.Idents[id]
			if f.scopeFor(sym) == nil || f.foreignScope(sym) {
				return false
			}
			found = true
			continue
		}
		cl := unwrapClosure(a.X)
		if cl == nil || f.c.info.Closures[cl] == nil || len(f.c.info.Closures[cl].Captures) != 0 {
			return false
		}
	}
	return found
}

// solveHandles follows calls, and also the edges in apart.
func (g *callGraph) solveHandles() *handleEffects {
	g.bindHandles()
	for changed := true; changed; {
		changed = false
		for _, n := range g.nodes {
			for _, t := range n.succs {
				var actuals map[string]resolve.Type
				if t == n.callee {
					actuals = n.actuals
				}
				changed = n.handles.include(&t.handles, actuals) || changed
			}
			for _, t := range n.apart {
				changed = n.handles.include(&t.handles, nil) || changed
			}
		}
	}
	out := &handleEffects{foreign: g.foreign, calls: map[*ast.CallExpr]*handleTypes{}, bodies: map[*ast.Block]*handleTypes{}}
	for x, n := range g.sites {
		out.calls[x] = &n.handles
	}
	for x, n := range g.workers {
		out.calls[x] = &n.handles
	}
	for b, n := range g.bodies {
		out.bodies[b] = &n.handles
	}
	for _, n := range g.nodes {
		for _, t := range n.handles.spawned {
			if t == anyHandle || !open(t) {
				addType(&out.spawned, t)
			}
		}
		for _, t := range n.handles.shared {
			if t == anyHandle || !open(t) {
				eachJoin(t, func(r resolve.Type) { addType(&out.shared, r) })
			}
		}
	}
	out.incoming = map[*ast.Block][]resolve.Type{}
	g.scopeInputs(out)
	return out
}

// inside is the node for all that runs in the outermost function around
// f, whatever its parameters stand for.
func (g *callGraph) inside(f *fn) *callNode {
	root := f.outermost()
	n := g.bodies[root.body]
	if n == nil {
		n = g.node()
		n.apart = append(n.apart, root.graphNode)
		g.bodies[root.body] = n
	}
	return n
}

// around adds a callee whose accesses are not those of the caller: a
// worker has its own thread_locals, and those of a closure argument have
// been opened by the call.
func (n *callNode) around(targets ...*callNode) {
	for _, t := range targets {
		if n != nil && t != nil && t != n && !slices.Contains(n.apart, t) {
			n.apart = append(n.apart, t)
		}
	}
}

// worker records what a spawned function does to handles.
func (g *callGraph) worker(f *fn, x *ast.CallExpr) {
	if g.workers[x] != nil {
		return
	}
	n := g.node()
	g.workers[x] = n
	// Like a direct call, a worker can invoke its function arguments.
	// Keep these edges separate from the spawning thread's accesses.
	for i, a := range x.Args {
		if _, ok := valueType(g.c.info.Types[a.X]).(*resolve.Func); i == 0 || ok {
			n.around(g.value(a.X, true)...)
			f.graphNode.around(g.value(a.X, f.parent != nil)...)
		}
	}
	g.inside(f).around(n)
}

// calleeHandles applies what a call, or the worker that x starts, does to
// the handles and scopes of its caller. lent are scopes it can spawn on.
func (f *fn) calleeHandles(st *flow, x *ast.CallExpr, lent []*resolve.Symbol, callbacks []workerLoan) {
	effects := f.c.effects.handles
	if effects == nil || effects.calls[x] == nil {
		return
	}
	types := effects.calls[x]
	st.handles.drop(f, st, types.dropped...)
	for _, scope := range lent {
		if scope == nil {
			continue
		}
		for _, t := range types.spawned {
			// A closure may be called again, or after another callback
			// has left this result. Earlier loans outside the call stay earlier.
			r := scopedResult{site: x, scope: scope, ty: t, pos: x.Pos, gone: matchesAny(types.dropped, t)}
			r.follow(callbacks)
			st.handles.add(r)
		}
	}
}

// scopeTypes are the results that can be left to a scope this function
// did not open with a with-block, or has replaced.
func (f *fn) scopeTypes() []resolve.Type {
	effects := f.c.effects.handles
	if effects == nil {
		return nil
	}
	root := f.outermost()
	if types, ok := effects.incoming[root.body]; ok {
		return types
	}
	if root.body == nil || f.handleText().foreign {
		return effects.spawned
	}
	if types := effects.bodies[root.body]; types != nil {
		return types.spawned
	}
	return nil
}

// eachNamed visits the named types in t, those of fields included.
func eachNamed(t resolve.Type, visit func(*resolve.Named)) {
	depth := map[*resolve.TypeDecl]int{}
	// Fields can share a whole tree of types. Reuse only complete walks:
	// a depth-limited path may hide a handle visible from a shallower root.
	done := make([]*resolve.Named, 0, 16)
	var path [16]*resolve.Named
	active := path[:0]
	cuts := 0
	var walk func(resolve.Type)
	walk = func(t resolve.Type) {
		switch v := t.(type) {
		case *resolve.Access:
			walk(v.Elem)
		case *resolve.Array:
			walk(v.Elem)
		case *resolve.Slice:
			walk(v.Elem)
		case *resolve.RawPtr:
			walk(v.Elem)
		case *resolve.Tuple:
			for _, e := range v.Elems {
				walk(e)
			}
		case *resolve.Func:
			for _, p := range v.Params {
				walk(p.Type)
			}
			for _, r := range v.Ret {
				walk(r)
			}
		case *resolve.Named:
			if slices.ContainsFunc(done, func(n *resolve.Named) bool { return n == v || resolve.Identical(n, v) }) {
				return
			}
			// Re-entering the same concrete type cannot expose new fields.
			if slices.ContainsFunc(active, func(n *resolve.Named) bool { return n == v || resolve.Identical(n, v) }) {
				return
			}
			if depth[v.Decl] > 8 {
				cuts++
				return
			}
			active = append(active, v)
			start := cuts
			depth[v.Decl]++
			defer func() { depth[v.Decl]-- }()
			visit(v)
			for _, a := range v.Args {
				walk(a)
			}
			for _, field := range v.Decl.Fields {
				_, ft := resolve.FieldType(v, field.Name)
				walk(ft)
			}
			for _, variant := range v.Decl.Variants {
				for _, ft := range resolve.VariantFieldTypes(v, variant) {
					walk(ft)
				}
			}
			active = active[:len(active)-1]
			if cuts == start {
				done = append(done, v)
			}
		}
	}
	walk(t)
}

// eachJoin calls add with the result type of every handle in t.
func eachJoin(t resolve.Type, add func(resolve.Type)) {
	if t == anyHandle {
		add(t)
		return
	}
	eachNamed(t, func(n *resolve.Named) {
		if coreType(n, "Join") != nil && len(n.Args) == 1 {
			add(n.Args[0])
		}
	})
}

func matchesAny(types []resolve.Type, t resolve.Type) bool {
	return slices.ContainsFunc(types, func(u resolve.Type) bool { return open(t) || open(u) || resolve.Identical(t, u) })
}

// settleJoined recognizes a helper whose first statement unconditionally
// consumes a parameter with Join.get. A mere absence of dropped handles
// does not suffice: a helper may return or store its argument.
func (f *fn) settleJoined(st *flow, fd *resolve.FuncDecl, args []*ast.Arg) {
	if fd == nil || fd.Iface != nil || fd.AST == nil || fd.AST.Body == nil || len(fd.AST.Body.Stmts) == 0 {
		return
	}
	d, ok := fd.AST.Body.Stmts[0].(*ast.ShortDecl)
	if !ok {
		return
	}
	call, ok := unparen(d.Value).(*ast.CallExpr)
	if !ok || !isCoreMethod(f.c.info.Calls[call], "Join", "get") || call.Selector() == nil {
		return
	}
	id, ok := unparen(call.Selector().X).(*ast.Ident)
	if !ok || f.c.info.Idents[id] == nil {
		return
	}
	for i, p := range fd.Params {
		if i < len(args) && f.c.info.Idents[id] == f.c.info.Decls[p] {
			st.handles.settle(f.spawnOf(args[i].X))
			return
		}
	}
}

// joinedByWorker is only applied on the success edge. On failure the
// caller destroys the arguments and leaves their results to the scope.
func (f *fn) joinedByWorker(st *flow, e ast.Expr) {
	if len(st.handles.results) == 0 {
		return
	}
	if x := f.scopedSpawn(e); x != nil && len(x.Args) > 1 {
		if id, ok := unparen(x.Args[0].X).(*ast.Ident); ok {
			if sym := f.c.info.Idents[id]; sym != nil && sym.Kind == resolve.SymFunc {
				f.settleJoined(st, sym.Func, x.Args[1:])
			}
		}
	}
}

// mayShare reports whether this body, including the calls and workers
// it can start, can put a handle in shared storage. An open type can
// stand for any matching instantiation in the program.
func (f *fn) mayShare(t resolve.Type) bool {
	effects := f.c.effects.handles
	if !matchesAny(effects.shared, t) {
		return false
	}
	types := effects.bodies[f.outermost().body]
	if types == nil {
		return true
	}
	for _, u := range types.shared {
		if open(u) {
			return true
		}
		found := false
		eachJoin(u, func(r resolve.Type) { found = found || open(t) || resolve.Identical(t, r) })
		if found {
			return true
		}
	}
	return false
}
