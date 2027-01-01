package check

import (
	"maps"
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/resolve"
)

// A named function reaches a thread_local of its module without an argument
// that says so. The caller may have lent that storage to a scoped worker, to
// another argument or to an enclosing binding (Rules 5.4.2, 5.4.4, 5.5.3), so
// a call also makes the accesses its callee makes by name.
//
// The graph covers every user module at once. An exported access constant
// lends a thread_local to other modules, and a function passed to one can
// lead back. Library callbacks are tracked by type. Generic library bodies
// can also destroy their arguments.
//
// Workers are not callees: another thread has its own instance.

// callNode is a function, a closure, a function-valued parameter, a set of
// values of one function type, or a call.
type callNode struct {
	accs    []*access // accesses to thread_locals, by place
	succs   []*callNode
	preds   []*callNode
	queue   bool
	drops   []*resolve.TypeParamType // generic values destroyed by this body
	callee  *callNode                // only this edge receives the call substitution
	handles handleTypes              // of scoped workers
	apart   []*callNode              // callees that matter only for handles
	actuals map[string]resolve.Type  // substitution at a generic call
	params  []*resolve.TypeParamType // declared by this function or destructor
}

func (n *callNode) calls(targets ...*callNode) {
	for _, t := range targets {
		if t != nil && t != n && !slices.Contains(n.succs, t) {
			n.succs = append(n.succs, t)
		}
	}
}

// add merges one access, keeping the stronger kind for each place.
func (n *callNode) add(a *access) bool {
	for i, b := range n.accs {
		if b.pl.root == a.pl.root && slices.Equal(b.pl.path, a.pl.path) {
			if b.kind == accEdit || a.kind != accEdit {
				return false
			}
			n.accs[i] = a
			return true
		}
	}
	n.accs = append(n.accs, a)
	return true
}

// typeSet holds the functions or closures a value of one type can be.
type typeSet struct {
	t    *resolve.Func
	node *callNode
}

type implKey struct {
	iface *resolve.InterfaceDecl
	name  string
}

// callGraph is the graph while it is built.
type callGraph struct {
	escaped     map[*resolve.FuncDecl]bool
	unknownDrop *callNode
	c           *checker
	nodes       []*callNode
	library     []*resolve.FuncDecl
	order       []*resolve.FuncDecl // functions with a body, in source order
	funcs       map[*resolve.FuncDecl]*callNode
	closures    map[*ast.ClosureExpr]*callNode
	destructors map[*ast.Destructor]*callNode
	boundDrops  []boundDrop
	workers     map[*ast.CallExpr]*callNode   // what each spawn starts
	bodies      map[*ast.Block]*callNode      // all that an outermost function runs
	results     bool                          // a scoped worker has a result to destroy
	params      map[*resolve.Symbol]*callNode // by-value function parameters
	sites       map[*ast.CallExpr]*callNode
	releases    map[*ast.CallExpr]*callNode // what runs when the result's access ends
	sets        []*typeSet
	members     []typeSet // the values that flow into sets
	impls       map[implKey]*callNode
	boundCalls  []boundCall
	foreign     foreignParams
}

func (g *callGraph) node() *callNode {
	n := &callNode{}
	g.nodes = append(g.nodes, n)
	return n
}

func (g *callGraph) declare(fd *resolve.FuncDecl) {
	n := g.node()
	n.params = slices.Concat(fd.TypeParams, fd.OwnerParams, fd.BodyParams())
	g.funcs[fd] = n
}

// callEffects are the accesses to thread_locals that the callee of each call
// can make, and those of the release function its result carries.
type callEffects struct {
	unknownDrop     []*access
	scoped          bool // some resolved call can create a scoped worker
	calls, releases map[*ast.CallExpr][]*access
	destructors     map[*ast.Destructor][]*access
	boundDrops      []boundDrop
	handles         *handleEffects
	paramDrops      map[*resolve.TypeParamType][]*access
}

func programEffects(prog *resolve.Program) callEffects {
	var files []*ast.File
	declared := false
	add := func(m *resolve.Module) {
		files = append(files, m.Files...)
		declared = declared || len(m.Globals) > 0
	}
	for _, name := range slices.Sorted(maps.Keys(prog.Modules)) {
		if m := prog.Modules[name]; m != prog.Main && !m.Std {
			add(m)
		}
	}
	if prog.Main != nil && !prog.Main.Std {
		add(prog.Main)
	}
	if !declared {
		return callEffects{}
	}
	g := buildGraph(prog, files, nil)
	paramDrops := g.link()
	if g.results {
		handles := g.solveHandles()
		g = buildGraph(prog, files, handles)
		paramDrops = g.link()
	}
	return g.solve(paramDrops)
}

// buildGraph finds the calls and accesses of every body. handles is nil
// in the pass that finds it.
func buildGraph(prog *resolve.Program, files []*ast.File, handles *handleEffects) *callGraph {
	// The ownership facts and the diagnostics of this pass are discarded.
	info := *prog.Info
	info.Drops = map[any][]*resolve.Symbol{}
	info.AssignDrop = map[*ast.Assign]bool{}
	info.TwoPhase = map[resolve.TwoPhaseArg]bool{}
	info.OwnedSubject = map[any]bool{}
	g := &callGraph{
		c:           &checker{prog: prog, info: &info, effects: callEffects{handles: handles}},
		funcs:       map[*resolve.FuncDecl]*callNode{},
		closures:    map[*ast.ClosureExpr]*callNode{},
		destructors: map[*ast.Destructor]*callNode{},
		params:      map[*resolve.Symbol]*callNode{},
		sites:       map[*ast.CallExpr]*callNode{},
		releases:    map[*ast.CallExpr]*callNode{},
		workers:     map[*ast.CallExpr]*callNode{},
		bodies:      map[*ast.Block]*callNode{},
		impls:       map[implKey]*callNode{},
	}
	g.c.graph = g
	// Include imports and library bodies. Checking only the outer call
	// misses generic helpers that start a worker on a borrowed scope.
	for _, call := range info.Calls {
		if call != nil && call.Intrinsic == "scope.spawn" {
			g.c.effects.scoped = true
			break
		}
	}

	type destructor struct {
		file string
		impl *ast.ImplDecl
	}
	var destructors []destructor
	declare := func(d *ast.FuncDecl) {
		if fd := info.Funcs[d]; fd != nil && d.Body != nil {
			g.declare(fd)
			g.order = append(g.order, fd)
		}
	}
	for _, f := range files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				declare(d)
			case *ast.ImplDecl:
				for _, fn := range d.Funcs {
					declare(fn)
				}
				if d.Destructor != nil {
					g.destructors[d.Destructor] = g.node()
					destructors = append(destructors, destructor{f.Name, d})
				}
			}
		}
	}
	escaped := map[*resolve.FuncDecl]bool{}
	g.escaped = escaped
	for _, f := range files {
		g.findValues(f, escaped)
	}
	for _, fd := range g.order {
		if implements(fd) {
			escaped[fd] = true
		}
		for _, p := range fd.Params {
			if sym := info.Decls[p]; sym != nil {
				g.param(sym, escaped[fd])
			}
		}
	}
	for _, fd := range g.order {
		g.c.checkFunc(fd.File, fd, fd.AST.Body, false)
	}
	for _, d := range destructors {
		g.c.checkDestructor(d.file, d.impl)
	}
	// A generic library body can drop a caller's type even though
	// it cannot name the caller's thread-local. Visit only bodies
	// reached through specializations, including their callees.
	for i := 0; i < len(g.library); i++ {
		fd := g.library[i]
		g.c.checkFunc(fd.File, fd, fd.AST.Body, false)
	}
	return g
}

// link connects function types to their values and generic drops to the
// types they stand for.
func (g *callGraph) link() map[*resolve.TypeParamType]*callNode {
	for _, s := range g.sets {
		for _, v := range g.members {
			if resolve.MayMatch(s.t, v.t) {
				s.node.calls(v.node)
			}
		}
	}
	if !g.results || g.c.effects.handles != nil {
		for _, call := range g.boundCalls {
			g.boundArguments(call.site, call.info)
		}
	}
	return g.linkDrops()
}

// solve propagates accesses against the calls until nothing changes, which
// also covers recursion: no access is rewritten on the way, so the places
// are finitely many.
func (g *callGraph) solve(paramDrops map[*resolve.TypeParamType]*callNode) callEffects {
	// A widened result may call any user destructor or bound method.
	if g.unknownDrop != nil {
		for _, n := range g.destructors {
			g.unknownDrop.calls(n)
		}
		for _, d := range g.boundDrops {
			g.unknownDrop.calls(d.node)
		}
		for _, fd := range g.order {
			if implements(fd) {
				g.unknownDrop.calls(g.funcs[fd])
			}
		}
	}
	// A call inside a generic body can destroy an open parameter while
	// a local loan is live. Use all instantiations for this check only.
	if len(paramDrops) != 0 {
		for _, site := range g.sites {
			for _, tp := range site.drops {
				site.calls(paramDrops[tp])
			}
		}
	}
	for _, n := range g.nodes {
		for _, t := range n.succs {
			t.preds = append(t.preds, n)
		}
	}
	work := slices.Clone(g.nodes)
	for _, n := range work {
		n.queue = true
	}
	for len(work) > 0 {
		n := work[len(work)-1]
		work = work[:len(work)-1]
		n.queue = false
		for _, p := range n.preds {
			changed := false
			for _, a := range n.accs {
				changed = p.add(a) || changed
			}
			if changed && !p.queue {
				p.queue = true
				work = append(work, p)
			}
		}
	}
	found := func(nodes map[*ast.CallExpr]*callNode) map[*ast.CallExpr][]*access {
		out := map[*ast.CallExpr][]*access{}
		for x, n := range nodes {
			if n != nil && len(n.accs) > 0 {
				out[x] = n.accs
			}
		}
		return out
	}
	out := callEffects{scoped: g.c.effects.scoped, calls: found(g.sites), releases: found(g.releases), handles: g.c.effects.handles}
	if g.unknownDrop != nil {
		out.unknownDrop = g.unknownDrop.accs
	}
	for tp, n := range paramDrops {
		if len(n.accs) != 0 {
			if out.paramDrops == nil {
				out.paramDrops = map[*resolve.TypeParamType][]*access{}
			}
			out.paramDrops[tp] = n.accs
		}
	}
	for d, n := range g.destructors {
		if len(n.accs) > 0 {
			if out.destructors == nil {
				out.destructors = map[*ast.Destructor][]*access{}
			}
			out.destructors[d] = n.accs
		}
	}
	for _, d := range g.boundDrops {
		if len(d.node.accs) != 0 {
			// Keep the solved accesses, not the call graph.
			out.boundDrops = append(out.boundDrops, boundDrop{d.owner, &callNode{accs: d.node.accs}})
		}
	}
	return out
}

// findValues collects the functions a file names as values: these may be
// called through any expression of their type. A callee is not such a use,
// nor is the function a spawn starts.
func (g *callGraph) findValues(f *ast.File, escaped map[*resolve.FuncDecl]bool) {
	for _, x := range g.c.info.FuncValues[f.Name] {
		fd, subst := g.named(x)
		if fd == nil {
			continue
		}
		if t, ok := resolve.Subst(fd.Type, subst).(*resolve.Func); ok {
			escaped[fd] = true
			n := g.node()
			n.calls(g.instance(fd, subst, true, boundSet{})...)
			g.members = append(g.members, typeSet{t, n})
		}
	}
}

// named returns the function an expression names as a value.
func (g *callGraph) named(e ast.Expr) (*resolve.FuncDecl, map[string]resolve.Type) {
	info := g.c.info
	switch x := unparen(e).(type) {
	case *ast.Ident:
		if sym := info.Idents[x]; sym != nil && sym.Kind == resolve.SymFunc {
			return sym.Func, nil
		}
	case *ast.FieldExpr:
		if s := info.StaticFuncs[x]; s != nil {
			return s.Func, s.Subst
		}
	case *ast.IndexExpr:
		if fx, ok := x.X.(*ast.FieldExpr); ok {
			return g.named(fx)
		}
		if subst := info.FuncInsts[x]; subst != nil {
			fd, _ := g.named(x.X)
			return fd, subst
		}
	}
	return nil, nil
}

// implements reports whether fd can be called through an interface bound.
func implements(fd *resolve.FuncDecl) bool {
	if fd.Receiver != nil {
		for iface := range fd.Receiver.Impls {
			if iface.Methods[fd.Name] != nil {
				return true
			}
		}
	}
	return false
}

// param makes the node of a by-value function parameter. Its values come
// from the calls that name its function (flow), unless the function or
// closure that declares it can also be called in a way that hides the
// arguments.
func (g *callGraph) param(sym *resolve.Symbol, hidden bool) {
	t, ok := sym.Type.(*resolve.Func)
	if !ok || sym.Conv != ast.ConvValue || g.params[sym] != nil {
		return
	}
	n := g.node()
	g.params[sym] = n
	if hidden {
		n.calls(g.set(t))
	}
}

func (g *callGraph) set(t *resolve.Func) *callNode {
	for _, s := range g.sets {
		if resolve.Identical(s.t, t) {
			return s.node
		}
	}
	s := &typeSet{t, g.node()}
	g.sets = append(g.sets, s)
	return s.node
}

func open(t resolve.Type) bool {
	switch t := t.(type) {
	case *resolve.TypeParamType:
		return true
	case *resolve.Array:
		return open(t.Elem)
	case *resolve.Slice:
		return open(t.Elem)
	case *resolve.Access:
		return open(t.Elem)
	case *resolve.RawPtr:
		return open(t.Elem)
	case *resolve.Tuple:
		return slices.ContainsFunc(t.Elems, open)
	case *resolve.Named:
		return slices.ContainsFunc(t.Args, open)
	case *resolve.Func:
		return slices.ContainsFunc(t.Params, func(p resolve.FuncParam) bool { return open(p.Type) }) || slices.ContainsFunc(t.Ret, open)
	}
	return false
}

// boundSet holds the types one expansion has visited, each with an interface
// or, for its type arguments, nil. An argument is reached both through the
// declared bounds and through each selected method, so without the set the
// work doubles with each level of nesting. A repeat adds nothing: the caller
// takes the union.
type boundSet map[boundKey]bool

type boundKey struct {
	t     resolve.Type
	iface *resolve.InterfaceDecl
}

// visit reports whether t has not been expanded for iface before.
func (s boundSet) visit(t resolve.Type, iface *resolve.InterfaceDecl) bool {
	key := boundKey{t, iface}
	if s[key] {
		return false
	}
	s[key] = true
	return true
}

// A callee does not know which function its own parameter, or which method
// its own type parameter, stands for. inside selects the answer for the
// body itself, which must allow for every one. Otherwise nothing is
// returned: each caller adds what it passes.

// instance is a declared function with its type arguments.
func (g *callGraph) instance(fd *resolve.FuncDecl, args map[string]resolve.Type, inside bool, seen boundSet) []*callNode {
	if len(g.destructors) != 0 && len(args) != 0 && g.funcs[fd] == nil && fd.AST != nil && fd.AST.Body != nil && g.c.prog.IsStd(fd.Module) {
		g.declare(fd)
		g.library = append(g.library, fd)
	}
	var out []*callNode
	if n := g.funcs[fd]; n != nil {
		if len(args) > 0 && len(g.destructors) > 0 {
			site := g.node()
			site.calls(n)
			site.callee = n
			site.actuals = args
			n = site
		}
		out = append(out, n)
	}
	for _, tps := range [][]*resolve.TypeParamType{fd.TypeParams, fd.OwnerParams, fd.Where} {
		for _, tp := range tps {
			out = append(out, g.methods(args[tp.Name], tp.Constraints, inside, seen)...)
		}
	}
	return out
}

// methods are those of t that a bound lets generic code call.
func (g *callGraph) methods(t resolve.Type, bounds []*resolve.Constraint, inside bool, seen boundSet) []*callNode {
	var out []*callNode
	var decl *resolve.TypeDecl
	switch t := t.(type) {
	case *resolve.TypeParamType:
		if inside {
			for _, b := range bounds {
				if b.Iface != nil {
					for _, name := range b.Iface.Order {
						out = append(out, g.impl(b.Iface, name))
					}
				}
			}
		}
		return out
	case *resolve.Array:
		return g.methods(t.Elem, bounds, inside, seen)
	case *resolve.Prim:
		decl = g.c.prog.Core.Types["prim_"+t.Name]
	case *resolve.Named:
		decl = t.Decl
		if seen.visit(t, nil) {
			for i, tp := range decl.TypeParams {
				if i < len(t.Args) {
					out = append(out, g.methods(t.Args[i], tp.Constraints, inside, seen)...)
				}
			}
		}
	}
	if decl == nil {
		return out
	}
	for _, b := range bounds {
		if b.Iface == nil || !seen.visit(t, b.Iface) {
			continue
		}
		for _, name := range b.Iface.Order {
			fd := decl.Methods[name]
			if fd == nil {
				continue
			}
			// A method selected through a bound can drop fields of own self.
			// Bind its impl parameters as for a direct method call.
			var args map[string]resolve.Type
			if v, ok := t.(*resolve.Named); ok && len(v.Args) != 0 {
				args = make(map[string]resolve.Type, len(v.Args))
				for i, tp := range fd.OwnerParams {
					if i < len(v.Args) {
						args[tp.Name] = v.Args[i]
					}
				}
			}
			out = append(out, g.instance(fd, args, inside, seen)...)
		}
	}
	return out
}

// impl is every implementation of an interface method in the program.
func (g *callGraph) impl(iface *resolve.InterfaceDecl, name string) *callNode {
	key := implKey{iface, name}
	n := g.impls[key]
	if n == nil {
		n = g.node()
		g.impls[key] = n
		for _, fd := range g.order {
			if fd.Name == name && fd.Receiver != nil && fd.Receiver.Impls[iface] {
				n.calls(g.funcs[fd])
			}
		}
	}
	return n
}

// value is what calling the function value e can run.
func (g *callGraph) value(e ast.Expr, inside bool) []*callNode {
	e = unparen(e)
	if cl, ok := e.(*ast.ClosureExpr); ok {
		return []*callNode{g.closure(cl)}
	}
	if fd, subst := g.named(e); fd != nil {
		return g.instance(fd, subst, inside, boundSet{})
	}
	if id, ok := e.(*ast.Ident); ok {
		if n := g.params[g.c.info.Idents[id]]; n != nil {
			if inside {
				return []*callNode{n}
			}
			return nil
		}
	}
	if t, ok := valueType(g.c.info.Types[e]).(*resolve.Func); ok {
		return []*callNode{g.set(t)}
	}
	return nil
}

func (g *callGraph) closure(cl *ast.ClosureExpr) *callNode {
	n := g.closures[cl]
	if n == nil {
		n = g.node()
		g.closures[cl] = n
		if info := g.c.info.Closures[cl]; info != nil {
			g.members = append(g.members, typeSet{info.Type, n})
			for _, sym := range info.Params {
				g.param(sym, true)
			}
		}
	}
	return n
}

// flow records the function values passed to a declared function.
func (g *callGraph) flow(fd *resolve.FuncDecl, args []*ast.Arg) {
	if fd == nil || g.funcs[fd] == nil {
		return
	}
	for i, p := range fd.Params {
		if n := g.params[g.c.info.Decls[p]]; n != nil && i < len(args) {
			n.calls(g.value(args[i].X, true)...)
		}
	}
}

// boundArguments specializes the method's own parameters at an interface
// call. A bound supplies the receiver separately. The implementation can
// rename these parameters, so pair them by declaration order.
func (g *callGraph) boundArguments(n *callNode, info *resolve.CallInfo) {
	fd := info.Fn
	if len(fd.TypeParams) == 0 || len(g.destructors) == 0 {
		return
	}
	for _, impl := range g.order {
		if impl.Name != fd.Name || impl.Receiver == nil || !impl.Receiver.Impls[fd.Iface] {
			continue
		}
		args := map[string]resolve.Type{}
		for i, tp := range impl.TypeParams {
			if i < len(fd.TypeParams) {
				if actual := info.TypeArgs[fd.TypeParams[i].Name]; actual != nil {
					args[tp.Name] = actual
				}
			}
		}
		if len(args) != 0 {
			n.calls(g.instance(impl, args, true, boundSet{})...)
		}
	}
}

// call records a call made by f. args include the receiver and the
// capabilities, so that they line up with the parameters.
func (g *callGraph) call(f *fn, x *ast.CallExpr, info *resolve.CallInfo, args []*ast.Arg) {
	if g.sites[x] != nil {
		return // a loop condition is checked again on the back edge
	}
	site := g.node()
	g.sites[x] = site
	g.inside(f).around(site)
	// The closure can invoke callbacks captured from its enclosing
	// function. These are visible at the call site inside the closure.
	if f.parent != nil {
		f.graphNode.around(site)
	}
	// Another thread can take out what these hold, and destroy it.
	if fd := info.Fn; f.graphNode != nil && fd != nil && fd.Receiver != nil && fd.Receiver.Module == "core" && (fd.Receiver.Name == "Mutex" || fd.Receiver.Name == "Shared") {
		for _, t := range info.TypeArgs {
			addType(&f.graphNode.handles.shared, t)
		}
	}
	g.flow(info.Fn, args)
	for _, inside := range [2]bool{true, false} {
		n := site
		if !inside {
			n = f.graphNode
			if n != nil && g.c.effects.handles == nil && f.localScopeCall(info, args) {
				// Keep full effects at the call site. Only this edge to
				// the enclosing body knows the scopes will end here.
				n = g.node()
				n.handles.local = true
				f.graphNode.calls(n)
			}
		}
		if n == nil {
			continue
		}
		if fd := info.Fn; fd == nil {
			n.calls(g.value(x.Fn, inside)...)
		} else {
			if fd.Iface != nil && inside {
				n.calls(g.impl(fd.Iface, fd.Name))

				g.boundCalls = append(g.boundCalls, boundCall{site, info})
			}
			n.calls(g.instance(fd, info.TypeArgs, inside, boundSet{})...)
			if info.Release {
				g.releases[x] = g.release(fd)
				n.calls(g.releases[x])
			}
		}
		for i, a := range args {
			if i >= len(info.Params) {
				break
			}
			if _, ok := info.Params[i].Type.(*resolve.Func); ok {
				// The call already opens the accesses of a closure
				// argument, which must not conflict with themselves.
				if unwrapClosure(a.X) == nil || !inside {
					n.calls(g.value(a.X, inside)...)
				} else {
					n.around(g.value(a.X, inside)...)
				}
			} else if info.Fn != nil && (g.funcs[info.Fn] == nil || g.c.prog.IsStd(info.Fn.Module)) && i < len(info.Fn.Params) {
				// Include callbacks stored in library arguments, even when
				// no library body was needed to track drops.
				g.held(n, info.Fn.Params[i].Type, map[*resolve.TypeDecl]bool{})
			}
		}
	}
}

func (g *callGraph) release(fd *resolve.FuncDecl) *callNode {
	if fd.Receiver != nil {
		if rel := fd.Receiver.Methods[fd.Release]; rel != nil {
			return g.funcs[rel]
		}
	}
	if m := g.c.prog.Modules[fd.Module]; m != nil {
		return g.funcs[m.Funcs[fd.Release]]
	}
	return nil
}

// held adds the sets of the function types stored in a value of type t.
func (g *callGraph) held(n *callNode, t resolve.Type, seen map[*resolve.TypeDecl]bool) {
	switch t := t.(type) {
	case *resolve.Func:
		n.calls(g.set(t))
	case *resolve.Array:
		g.held(n, t.Elem, seen)
	case *resolve.Slice:
		g.held(n, t.Elem, seen)
	case *resolve.Access:
		g.held(n, t.Elem, seen)
	case *resolve.RawPtr:
		g.held(n, t.Elem, seen)
	case *resolve.Named:
		for _, a := range t.Args {
			g.held(n, a, seen)
		}
		if seen[t.Decl] {
			return
		}
		seen[t.Decl] = true
		for _, fl := range t.Decl.Fields {
			g.held(n, fl.Type, seen)
		}
		for _, v := range t.Decl.Variants {
			for _, fl := range v.Fields {
				g.held(n, fl.Type, seen)
			}
		}
	}
}

// calleeAccs opens the accesses the callee makes to thread_locals by name.
// They happen while the call runs, when every argument is live and a
// two-phase argument is active.
func (f *fn) calleeAccs(x *ast.CallExpr, info *resolve.CallInfo, args []*ast.Arg, now int) {
	if g := f.c.graph; g != nil {
		g.call(f, x, info, args)
		return
	}
	accs := f.c.effects.calls[x]
	if len(accs) == 0 {
		return
	}
	callee := "a function value"
	if info.Fn != nil {
		callee = info.Fn.Name
	}
	for _, a := range accs {
		f.accs = append(f.accs, &access{pl: a.pl, kind: a.kind, start: now, end: now, pos: x.Pos, callee: callee})
	}
}

// calleeMayOverlap excuses pairs in which no borrow is live. What a callee
// or a closure reaches by name is borrowed only while it is reached, and
// the body that holds a borrow while calling a function value is checked
// against every function the value can be. Reading below a binding that is
// itself only a view is safe too.
func calleeMayOverlap(a, b *access) bool {
	if a.callee == "" {
		return false
	}
	return b.callee != "" || b.closure != nil || a.kind == accView && b.kind == accFreeze && b.readOnly
}

func describeConflict(own, other *access) string {
	if own.callee != "" && own.closure == nil {
		verb := "reads "
		if own.kind == accEdit {
			verb = "edits "
		}
		return "call to " + own.callee + " " + verb + describePlace(own.pl) + " by name, which conflicts with a live " + describeOther(other)
	}
	return own.kind.String() + " access to " + describePlace(own.pl) + " conflicts with a live " + describeOther(other) + " access"
}

// releaseAccs are the accesses made when the access e opens ends, by the
// release functions of the accessors it is projected from.
func (f *fn) releaseAccs(e ast.Expr) []*access {
	var out []*access
	for len(f.c.effects.releases) > 0 && e != nil {
		x := unwrapCall(e)
		if x == nil || f.c.info.Calls[x] == nil {
			break
		}
		out = append(out, f.c.effects.releases[x]...)
		e = projectionSource(x, f.c.info.Calls[x])
	}
	return out
}

// endBindings checks the releases that run as control leaves scopes,
// innermost first. A worker started inside the binding can still hold what
// its release function names. Borrows older than the binding have been
// compared with the release at the accessor's call.
func (f *fn) endBindings(st *flow, scopes []*bindScope) {
	if len(f.c.effects.releases) == 0 || st.dead {
		return
	}
	workers := slices.Clone(st.workers)
	for _, sc := range slices.Backward(scopes) {
		if sc.scopeSym != nil {
			workers = slices.DeleteFunc(workers, func(w workerLoan) bool { return w.scope == sc.scopeSym })
		}
		for _, a := range sc.release {
			now := f.tick()
			use := &access{pl: a.pl, kind: a.kind, start: now, end: now}
			if slices.ContainsFunc(workers, func(w workerLoan) bool { return conflicts(f.underlying(w).acc, use) }) {
				f.errorf("ACC_CONFLICT", sc.releasePos, "the release at the end of this binding reaches %s by name while a scoped worker borrows it", describePlace(a.pl))
				break
			}
		}
	}
}

// underlying follows a worker's loan through the bindings it was made from.
func (f *fn) underlying(w workerLoan) workerLoan {
	for w.acc.pl.root != nil {
		r := f.binding(w.acc.pl.root)
		if r == nil || !r.isAccess || r.pl.root == nil || r.pl.root == w.acc.pl.root {
			break
		}
		w = w.rebase(r)
	}
	return w
}
