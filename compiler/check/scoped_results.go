package check

import (
	"maps"
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/resolve"
)

// Destroying the handle of a scoped worker does not destroy its result
// while the scope is open (Rule 5.5.3). The handle leaves the result to the
// scope, whose end joins the workers in creation order and destroys each
// result left to it right after that worker's join. So the destructor runs
// beside the workers started later in the same scope and those of every
// scope that is still open, and beside no others.
//
// A handle dropped after its scope has ended destroys the result itself.
// Where a handle came from is therefore followed as far as one function
// shows it. A handle that may come from elsewhere counts as both.

// scopedResult is the result of a worker on an open scope.
type scopedResult struct {
	site   ast.Node // the spawn, or the call or with that stands for several
	scope  *resolve.Symbol
	holder *resolve.Symbol // local still holding this direct assignment, if proven
	ty     resolve.Type
	pos    ast.Pos
	later  []workerLoan // loans of this scope's workers started after this one
	many   bool         // stands for the results of several iterations
	gone   bool         // its handle may be gone, which leaves it to the scope
}

// handleFlow is what a path knows about scoped workers' handles.
type handleFlow struct {
	owners  map[*ast.CallExpr]place // definite local owner of a scope, by spawn
	results []scopedResult
	dropped []resolve.Type // by handles of unknown origin since the loop began
}

func (h handleFlow) clone() handleFlow {
	return handleFlow{maps.Clone(h.owners), slices.Clone(h.results), slices.Clone(h.dropped)}
}

func (h *handleFlow) find(r scopedResult) *scopedResult {
	for i := range h.results {
		if b := &h.results[i]; b.site == r.site && b.scope == r.scope && resolve.Identical(b.ty, r.ty) {
			return b
		}
	}
	return nil
}

// Results are shared between forks, so a list of loans is never appended
// to in place.
func (r *scopedResult) follow(loans []workerLoan) {
	later := slices.Clip(r.later)
	for _, w := range loans {
		if w.scope == r.scope {
			later = mergeWorkers(later, []workerLoan{w})
		}
	}
	r.later = later
}

func (h *handleFlow) follow(loans []workerLoan) {
	for i := range h.results {
		h.results[i].follow(loans)
	}
}

func (h *handleFlow) add(r scopedResult) {
	prev := h.find(r)
	if prev == nil {
		h.results = append(h.results, r)
		return
	}
	// The holder must agree on all paths where this result exists.
	if prev.holder != r.holder {
		prev.holder = nil
	}
	prev.follow(r.later)
	prev.many = prev.many || r.many
	prev.gone = prev.gone || r.gone
}

func (h *handleFlow) merge(from handleFlow) {
	for _, r := range from.results {
		h.add(r)
	}
	for _, t := range from.dropped {
		addType(&h.dropped, t)
	}
}

func (h *handleFlow) forget(scope *resolve.Symbol) {
	h.results = slices.DeleteFunc(h.results, func(r scopedResult) bool { return r.scope == scope })
}

// settle removes a result that was taken from its handle.
func (h *handleFlow) settle(site *ast.CallExpr) {
	if site != nil {
		h.results = slices.DeleteFunc(h.results, func(r scopedResult) bool { return r.site == site && !r.many })
	}
}

// drop destroys handles of unknown origin. They are not those that a
// variable still holds.
func (h *handleFlow) drop(f *fn, st *flow, types ...resolve.Type) {
	for _, t := range types {
		addType(&h.dropped, t)
	}
	for i := range h.results {
		r := &h.results[i]
		r.gone = r.gone || matchesAny(types, r.ty) && !f.holds(st, r)
	}
}

// sweep applies the drops of a loop to the results of earlier iterations.
// Those from before the loop have met every drop already.
func (h *handleFlow) sweep(entry handleFlow) {
	for i := range h.results {
		r := &h.results[i]
		r.gone = r.gone || entry.find(*r) == nil && matchesAny(h.dropped, r.ty)
	}
}

// carry adds to a flow leaving a loop what an earlier iteration can have
// left. fresh are loans the flow holds or an iteration can leave.
func (h *handleFlow) carry(entry, left handleFlow, fresh []workerLoan) {
	for _, r := range left.results {
		if entry.find(r) == nil {
			r.many = true
			r.follow(fresh)
			h.add(r)
		} else if here := h.find(r); here != nil {
			// The same handle as before the loop: still unsettled only
			// where this path says so.
			here.follow(r.later)
			here.gone = here.gone || r.gone
		}
	}
	h.merge(handleFlow{dropped: slices.Concat(entry.dropped, left.dropped)})
}

// assignHolder proves where a result is until the local is next used.
// Only the direct spawn is new on this path. A move from another local
// could name a result which escaped on a different path.
func (f *fn) assignHolder(st *flow, sym *resolve.Symbol, value ast.Expr) {
	if len(st.handles.results) == 0 || f.parent != nil || f.watchLoop || sym.Kind != resolve.SymLocal || coreType(sym.Type, "Join") == nil {
		return
	}
	x, ok := unparen(value).(*ast.Try)
	if !ok {
		return
	}
	if site := f.scopedSpawn(x.X); site != nil {
		for i := range st.handles.results {
			if st.handles.results[i].site == site {
				st.handles.results[i].holder = sym
			}
		}
	}
}

// releaseHolder ends the proof at the next use, even a potential
// edit through a borrow. The static single-origin rules still apply.
func (h *handleFlow) releaseHolder(sym *resolve.Symbol) {
	for i := range h.results {
		if h.results[i].holder == sym {
			h.results[i].holder = nil
		}
	}
}

// holds reports whether a variable still has the handle of r.
func (f *fn) holds(st *flow, r *scopedResult) bool {
	if r.many {
		return false
	}
	if r.holder != nil && r.holder != f.dropSym {
		if v := st.vars[r.holder]; v != nil && v.st == stInit {
			return true
		}
	}
	for sym, site := range f.handleText().origin {
		if v := st.vars[sym]; ast.Node(site) == r.site && v != nil && v.st == stInit {
			return true
		}
	}
	return false
}

// startResult records the result of a worker that has just started, after
// those whose workers the scope joins before it.
func (f *fn) startResult(st *flow, x *ast.CallExpr, scope *resolve.Symbol, owner place, t resolve.Type) {
	if !f.tracksDrops() {
		return
	}
	res, ok := t.(*resolve.Named)
	if !ok || len(res.Args) == 0 {
		return
	}
	join := coreType(res.Args[0], "Join")
	if join == nil {
		return
	}
	root := f.outermost()
	if root.spawnScopes == nil {
		root.spawnScopes = map[*ast.CallExpr]*resolve.Symbol{}
	}
	root.spawnScopes[x] = scope
	st.handles.follow(slices.DeleteFunc(slices.Clone(st.workers), func(w workerLoan) bool { return w.site != x }))
	ty := join.Args[0]
	if !open(ty) && !resolve.NeedsDrop(ty) {
		return
	}
	if g := f.c.graph; g != nil {
		g.results = true
		if f.graphNode != nil && f.foreignScope(scope) {
			// A fresh scope used only here cannot be the caller's lent
			// scope. Keep its results for local scope destruction only.
			if !open(ty) && f.handleText().private[f.spawnReceiver(x)] {
				g.inside(f).handles.spawn(ty)
				// Its result can still destroy handles lent by the caller.
				eachJoin(ty, func(r resolve.Type) { addType(&f.graphNode.handles.dropped, r) })
			} else {
				f.graphNode.handles.spawn(ty)
				g.inside(f).around(f.graphNode)
			}
		}
	}
	if scope != nil {
		st.handles.add(scopedResult{site: x, scope: scope, ty: ty, pos: x.Pos})
	} else if owner.root != nil && owner.root.Kind == resolve.SymLocal && f.parent == nil && !open(ty) &&
		!slices.ContainsFunc(f.scopes, func(sc *bindScope) bool { return sc.isLoop }) {
		if st.handles.owners == nil {
			st.handles.owners = map[*ast.CallExpr]place{}
		}
		st.handles.owners[x] = owner
	}
}

// forgetOwner discards the proof on a potentially overlapping use.
// A disjoint field still owns the same scope.
func (h *handleFlow) forgetOwner(sym *resolve.Symbol, path []pathElem) {
	for site, p := range h.owners {
		if p.root == sym && pathsOverlap(p.path, path) {
			delete(h.owners, site)
		}
	}
}

// consumeLocal transfers a scope and its fields across a direct move.
// Change the root before consuming the source invalidates its old name.
func (f *fn) consumeLocal(st *flow, dst *resolve.Symbol, e ast.Expr) {
	if len(st.handles.owners) != 0 && dst != nil {
		st.handles.forgetOwner(dst, nil)
		if dst.Kind == resolve.SymLocal {
			var src *resolve.Symbol
			switch x := unparen(e).(type) {
			case *ast.Ident:
				src = f.c.info.Idents[x]
			case *ast.Move:
				src = f.consumed(x)
			}
			for site, p := range st.handles.owners {
				if p.root == src {
					p.root = dst
					st.handles.owners[site] = p
				}
			}
		}
	}
	f.consumeValue(st, e)
}

// foreignScope reports whether a scope can end at a place that does not
// name its spawns: in another function, or after a store to it.
func (f *fn) foreignScope(scope *resolve.Symbol) bool {
	return scope == nil || f.handleText().edited[scope]
}

// leaveResult records that a Join[r] is dropped. A handle that is stored
// in a dropped value is found by its type.
func (f *fn) leaveResult(st *flow, r resolve.Type) {
	known := f.dropSite != nil
	if f.graphNode != nil && (!known || f.foreignScope(f.outermost().spawnScopes[f.dropSite])) {
		addType(&f.graphNode.handles.dropped, r)
	}
	if st == nil {
		return
	}
	if !known {
		st.handles.drop(f, st, r)
		return
	}
	for i := range st.handles.results {
		if res := &st.handles.results[i]; res.site == f.dropSite {
			res.gone = true
		}
	}
}

// handledUse evaluates an operand whose failure the caller treats as a
// path of its own.
func (f *fn) handledUse(st *flow, e ast.Expr) *result {
	saved := f.handled
	f.handled = unwrapCall(e)
	r := f.exprUse(st, e, outHandled)
	f.handled = saved
	return r
}

func (f *fn) scopedSpawn(e ast.Expr) *ast.CallExpr {
	if x := unwrapCall(e); x != nil && f.c.info.Calls[x] != nil && f.c.info.Calls[x].Intrinsic == "scope.spawn" {
		return x
	}
	return nil
}

// Operand evaluation can settle an old handle and reuse its slot. Keep
// independent copies of just the earlier executions at this spawn site.
func (f *fn) beforeSpawn(st *flow, e ast.Expr) flow {
	var prior flow
	if x := f.scopedSpawn(e); x != nil {
		for _, w := range st.workers {
			if w.site == x {
				prior.workers = append(prior.workers, w)
			}
		}
		for _, r := range st.handles.results {
			if r.site == x {
				prior.handles.results = append(prior.handles.results, r)
			}
		}
	}
	return prior
}

// failing is the path on which the operand e has failed. After a spawn no
// thread exists there, so neither its loans nor its result do, and its
// owned arguments are gone. prior is the flow before the spawn, whose loans
// can include an earlier run of the same one.
func (f *fn) failing(st, prior *flow, e ast.Expr) *flow {
	out := *st // the same variables
	out.handles = st.handles.clone()
	if x := f.scopedSpawn(e); x != nil {
		absent := func(w workerLoan) bool {
			return w.site == x && !slices.ContainsFunc(prior.workers, func(v workerLoan) bool { return v.acc == w.acc })
		}
		out.workers = slices.DeleteFunc(slices.Clone(st.workers), absent)
		out.handles.results = slices.DeleteFunc(out.handles.results, func(r scopedResult) bool {
			return r.site == x && prior.handles.find(r) == nil
		})
		for i := range out.handles.results {
			r := &out.handles.results[i]
			r.later = slices.DeleteFunc(slices.Clone(r.later), absent)
		}
	}
	f.failedArgs(&out, e)
	return &out
}

// failedArgs destroys the handles passed to a spawn that failed. Their
// accesses were compared at the spawn.
func (f *fn) failedArgs(st *flow, e ast.Expr) {
	x := unwrapCall(e)
	if x == nil || f.c.info.Calls[x] == nil {
		return
	}
	info := f.c.info.Calls[x]
	if info.Intrinsic != "scope.spawn" && info.Intrinsic != "thread.spawn" {
		return
	}
	for i, a := range x.Args {
		if i > 0 && i < len(info.Params) && info.Params[i].Conv != ast.ConvView && info.Params[i].Conv != ast.ConvEdit {
			f.leaveHandles(st, a.X, info.Params[i].Type)
		}
	}
}

// leaveHandles drops e for its handles alone.
func (f *fn) leaveHandles(st *flow, e ast.Expr, t resolve.Type) {
	saved := f.accs
	f.accs = nil
	f.dropFrom(st, nil, e, t, e.Span())
	f.accs = saved
}

// dropUnbound drops the handles of a consumed subject that its arm does
// not bind.
func (f *fn) dropUnbound(st *flow, subject ast.Expr, t resolve.Type, arm *ast.Arm) {
	if arm.Wild {
		f.leaveHandles(st, subject, t)
		return
	}
	n, ok := t.(*resolve.Named)
	if !ok {
		return
	}
	for _, v := range n.Decl.Variants {
		if v.Name != arm.Variant {
			continue
		}
		for i, ft := range resolve.VariantFieldTypes(n, v) {
			if i < len(arm.BindPos) {
				if sym := f.c.info.Decls[&arm.BindPos[i]]; sym != nil && sym.Kind == resolve.SymLocal {
					continue
				}
			}
			f.leaveHandles(st, subject, ft)
		}
	}
}

// scopeEnd is the end of one scope on one path. A loop keeps those inside
// it until it knows which results and loans an earlier iteration can leave.
type scopeEnd struct {
	scope   *resolve.Symbol
	ended   []*resolve.Symbol // this scope and those inside it
	own     []workerLoan      // the loans of its workers on this path
	outer   []workerLoan
	encl    []*access
	handles handleFlow
}

// endedScopes lists the scopes that have joined once control has left
// f.scopes down to index level.
func (f *fn) endedScopes(level int) []*resolve.Symbol {
	var out []*resolve.Symbol
	for _, sc := range f.scopes[level:] {
		if sc.scopeSym != nil {
			out = append(out, sc.scopeSym)
		}
	}
	return out
}

// loansBeyond are the loans still live then.
func (f *fn) loansBeyond(st *flow, ended []*resolve.Symbol) []workerLoan {
	var out []workerLoan
	for _, w := range st.workers {
		if !slices.Contains(ended, w.scope) {
			out = append(out, f.underlying(w))
		}
	}
	return out
}

// leaveTypes adds the results that workers started out of sight can have
// left to a scope.
func (f *fn) leaveTypes(st *flow, site ast.Node, scope *resolve.Symbol, pos ast.Pos, later []workerLoan) {
	for _, t := range f.scopeTypes() {
		st.handles.add(scopedResult{site: site, scope: scope, ty: t, pos: pos, later: later, gone: true})
	}
}

func (f *fn) endScope(st *flow, level int) {
	if !f.c.effects.scoped || !f.tracksDrops() {
		return
	}
	sc := f.scopes[level]
	end := scopeEnd{scope: sc.scopeSym, ended: f.endedScopes(level), encl: slices.Clone(f.encl[:sc.encl])}
	end.outer = f.loansBeyond(st, end.ended)
	for _, w := range st.workers {
		if w.scope == end.scope {
			end.own = append(end.own, w)
		}
	}
	if f.foreignScope(end.scope) {
		f.leaveTypes(st, sc.node, end.scope, end.scope.Pos, end.own)
	}
	f.destroyResults(&st.handles, end, st)
	if f.watchLoop {
		end.handles = st.handles.clone()
		f.loopEnds = append(f.loopEnds, end)
	}
}

// destroyResults destroys what is left to a scope. A result can hold
// handles itself, whose own results are then left too.
func (f *fn) destroyResults(h *handleFlow, end scopeEnd, current *flow) {
	savedAccs, savedEncl := f.accs, f.encl
	defer func() { f.accs, f.encl = savedAccs, savedEncl }()
	effects := f.c.effects.handles
	st := &flow{handles: *h}
	done := make([]bool, len(h.results))
	for i := 0; i < len(done); i++ {
		r := h.results[i]
		// The first pass does not know what callees drop.
		gone := r.gone || effects == nil || f.mayShare(r.ty) && (current == nil || !f.holds(current, &r))
		if r.scope != end.scope || done[i] || !gone {
			continue
		}
		done[i] = true
		f.accs = nil
		f.joinsEnded = true // a handle stored in the result
		f.dropAccess(st, r.ty, r.pos)
		f.joinsEnded = false
		h.dropped = st.handles.dropped
		i = -1
		if len(f.accs) == 0 {
			continue
		}
		for _, a := range f.accs {
			a.ended = end.ended
		}
		at := flow{workers: slices.Clone(end.outer)}
		for _, w := range r.later {
			at.workers = append(at.workers, f.underlying(w))
		}
		f.encl = end.encl
		before := len(f.c.diags)
		f.finish(&at, nil)
		if len(f.c.diags) > before {
			f.c.related(diag.Related{
				Label: "the end of scope " + end.scope.Name + " destroys a result whose handle is gone",
				Start: end.scope.Pos.Start, End: end.scope.Pos.End,
			})
			if f.c.graph == nil {
				return // one conflict is enough
			}
		}
	}
}

// loansSince are the loans of a flow that were not live at entry.
func loansSince(workers, entry []workerLoan) []workerLoan {
	return slices.DeleteFunc(slices.Clone(workers), func(w workerLoan) bool {
		return slices.ContainsFunc(entry, func(v workerLoan) bool { return v.acc == w.acc })
	})
}

// recheckEnds compares again each scope end inside a loop that an earlier
// iteration's results or loans can reach.
func (f *fn) recheckEnds(ends []scopeEnd, entry *flow, left *handleFlow, workers []workerLoan) {
	for _, end := range ends {
		if !slices.ContainsFunc(left.results, func(r scopedResult) bool { return r.scope == end.scope }) {
			continue
		}
		end.handles = end.handles.clone()
		end.handles.carry(entry.handles, *left, slices.Concat(loansSince(end.own, entry.workers), workers))
		end.outer = slices.Clone(end.outer)
		for _, w := range workers {
			if !slices.Contains(end.ended, w.scope) {
				end.outer = mergeWorkers(end.outer, []workerLoan{f.underlying(w)})
			}
		}
		f.destroyResults(&end.handles, end, nil)
		left.merge(handleFlow{dropped: end.handles.dropped})
	}
	left.sweep(entry.handles)
}

// dropScope ends a scope that no with-block owns.
func (f *fn) dropScope(st *flow, pos ast.Pos, depth map[*resolve.TypeDecl]int) {
	if f.scopeEnded {
		return // one of its results holds a scope in turn
	}
	saved := f.joinsEnded
	f.joinsEnded, f.scopeEnded = true, true
	for _, t := range f.scopeTypes() {
		f.dropFields(st, t, pos, depth)
	}
	f.joinsEnded, f.scopeEnded = saved, false
}

// handleFacts is what the text of one function, its closures included,
// says about the handles in it. It holds on every path and iteration.
type handleFacts struct {
	// origin is the one spawn whose handle a variable can hold
	origin map[*resolve.Symbol]*ast.CallExpr
	// sources are the handles that can be in any other value
	sources []handleSource
	// edited are scopes used as more than a view or a spawn's receiver
	edited map[*resolve.Symbol]bool
	// private scopes are freshly created and used only as spawn receivers.
	private map[*resolve.Symbol]bool
	// foreign means that a scope can come from a caller
	foreign bool
}

// handleSource is a spawn on scope, or on no scope the text shows.
type handleSource struct {
	ty    resolve.Type
	scope *resolve.Symbol
}

func (f *fn) outermost() *fn {
	for f.parent != nil {
		f = f.parent
	}
	return f
}

func coreType(t resolve.Type, name string) *resolve.Named {
	if n, ok := t.(*resolve.Named); ok && n.Decl.Name == name && n.Decl.Module == "core" {
		return n
	}
	return nil
}

func (f *fn) handleText() *handleFacts {
	root := f.outermost()
	if root.handleFacts == nil {
		root.handleFacts = root.readHandles()
	}
	return root.handleFacts
}

func (f *fn) readHandles() *handleFacts {
	info := f.c.info
	h := &handleFacts{
		origin:  map[*resolve.Symbol]*ast.CallExpr{},
		edited:  map[*resolve.Symbol]bool{},
		private: map[*resolve.Symbol]bool{},
	}
	unknown := func(t resolve.Type) {
		eachJoin(t, func(r resolve.Type) { h.sources = append(h.sources, handleSource{ty: r}) })
	}
	param := func(sym *resolve.Symbol) {
		unknown(sym.Type)
		if sym.Conv == ast.ConvView && coreType(valueType(sym.Type), "Scope") != nil {
			return // it can spawn, but not end or replace the scope
		}
		eachNamed(sym.Type, func(n *resolve.Named) { h.foreign = h.foreign || coreType(n, "Scope") != nil })
	}
	for _, sym := range f.params {
		param(sym)
	}
	// A variable keeps its origin only if every use leaves it in place or
	// consumes it. One that is stored to again can hold another handle.
	from := map[*resolve.Symbol]*resolve.Symbol{}
	lost := map[*resolve.Symbol]bool{}
	empty := map[*resolve.Symbol]bool{}
	plain := map[*ast.Ident]bool{}
	allow := func(e ast.Expr) {
		if id, ok := unparen(e).(*ast.Ident); ok {
			plain[id] = true
		}
	}
	bind := func(sym *resolve.Symbol, e ast.Expr) bool {
		if call, ok := unparen(e).(*ast.CallExpr); ok && sym != nil {
			if ci := info.Calls[call]; ci != nil && ci.Fn != nil && ci.Fn.Module == "core" && ci.Fn.Name == "scope" {
				h.private[sym] = true
			}
		}
		site, src := h.originOf(info, e)
		if sym == nil || site == nil {
			return false
		}
		h.origin[sym] = site
		if src != nil {
			from[sym] = src
		}
		return true
	}
	receivers := map[*ast.Ident]bool{}
	ast.Walk(f.body, func(n any) bool {
		switch x := n.(type) {
		case *ast.ShortDecl:
			allow(x.Value)
			bind(info.Decls[x], x.Value)
		case *ast.VarDecl:
			if x.Init != nil {
				allow(x.Init)
				bind(info.Decls[x], x.Init)
			} else if sym := info.Decls[x]; sym != nil {
				empty[sym] = true
			}
		case *ast.Assign:
			allow(x.Value)
			if id, ok := unparen(x.Target).(*ast.Ident); ok && empty[info.Idents[id]] {
				sym := info.Idents[id]
				delete(empty, sym)
				if bind(sym, x.Value) {
					plain[id] = true
				}
			}
		case *ast.Return:
			if x.Value != nil {
				allow(x.Value)
			}
		case *ast.Try:
			allow(x.X)
		case *ast.ArrayLit:
			for _, e := range x.Elems {
				allow(e)
			}
		case *ast.StructLit:
			for _, fi := range x.Fields {
				allow(fi.Value)
			}
		case *ast.Match:
			writes := false
			for _, arm := range x.Arms {
				for i := range arm.BindPos {
					sym := info.Decls[&arm.BindPos[i]]
					if sym == nil {
						continue
					}
					writes = writes || sym.Kind == resolve.SymAccess && sym.Conv == ast.ConvEdit
					if arm.Variant == "Ok" && sym.Kind == resolve.SymLocal {
						bind(sym, x.Subject)
					}
				}
			}
			if !writes {
				allow(x.Subject)
			}
		case *ast.ClosureExpr:
			if cl := info.Closures[x]; cl != nil {
				for _, sym := range cl.Params {
					param(sym)
				}
			}
		case *ast.CallExpr:
			h.readCall(f.c, x, plain, unknown)
			if ci := info.Calls[x]; ci != nil && ci.Intrinsic == "scope.spawn" && x.Selector() != nil {
				id, _ := unparen(x.Selector().X).(*ast.Ident)
				receivers[id] = true
			}
		case *ast.Move:
			delete(h.private, f.consumed(x))
		case *ast.Ident:
			sym := info.Idents[x]
			if !receivers[x] {
				delete(h.private, sym)
			}
			if sym == nil || plain[x] {
				break
			}
			lost[sym] = true
			if sym.Kind == resolve.SymGlobal {
				unknown(sym.Type)
			}
			if sym.Type != nil && coreType(valueType(sym.Type), "Scope") != nil {
				h.edited[sym] = true
			}
		}
		return false
	})
	for sym := range h.origin {
		for src := sym; src != nil; src = from[src] {
			if lost[src] {
				delete(h.origin, sym)
				break
			}
		}
	}
	return h
}

// readCall notes the handles a call can bring into the function. Library
// code only moves those it is given. Any other callee, a callback or a
// worker can pass one from a scope that has ended.
func (h *handleFacts) readCall(c *checker, x *ast.CallExpr, plain map[*ast.Ident]bool, unknown func(resolve.Type)) {
	info := c.info.Calls[x]
	args := x.Args
	if info == nil {
		info = &resolve.CallInfo{}
	}
	spawn := info.Intrinsic == "scope.spawn" || info.Intrinsic == "thread.spawn"
	if fx := x.Selector(); fx != nil && (info.Method || spawn) {
		id, _ := unparen(fx.X).(*ast.Ident)
		if info.Method {
			args = append([]*ast.Arg{{X: fx.X}}, args...)
		} else if id != nil {
			plain[id] = true
		}
		if info.Intrinsic == "scope.spawn" {
			src := handleSource{scope: c.info.Idents[id]}
			if res, ok := c.info.Types[x].(*resolve.Named); ok && len(res.Args) != 0 {
				if join := coreType(res.Args[0], "Join"); join != nil {
					src.ty = join.Args[0]
					h.sources = append(h.sources, src)
					unknown(src.ty)
				}
			}
		}
	}
	library := info.Fn != nil && info.Fn.Iface == nil && c.prog.IsStd(info.Fn.Module) && !spawn
	_, value := valueType(c.info.Types[x.Fn]).(*resolve.Func)
	construct := info.Fn == nil && !value && !spawn
	for i, a := range args {
		id, _ := unparen(a.X).(*ast.Ident)
		if i >= len(info.Params) {
			if id != nil {
				plain[id] = true // passed by value, as call does
			}
			continue
		}
		p := info.Params[i]
		t := valueType(p.Type)
		if id != nil {
			if p.Conv != ast.ConvEdit && p.Conv != ast.ConvOut {
				plain[id] = true
			} else if p.Conv == ast.ConvEdit && coreType(t, "Scope") != nil && unusedScope(c, info.Fn, i) {
				plain[id] = true
			}
		}
		_, callback := t.(*resolve.Func)
		if coreType(t, "Join") != nil && p.Conv != ast.ConvEdit && p.Conv != ast.ConvOut && !spawn {
			continue // the callee can only consume or inspect it
		}
		if !library && !construct || callback {
			unknown(t)
		}
	}
	if !library && !construct && info.Intrinsic != "scope.spawn" {
		unknown(c.info.Types[x])
	}
}

// originOf follows an expression that yields a handle, or the Result with
// it, to its spawn. The symbol is the variable it was read from, if any.
func (h *handleFacts) originOf(info *resolve.Info, e ast.Expr) (*ast.CallExpr, *resolve.Symbol) {
	switch x := unparen(e).(type) {
	case *ast.Try:
		return h.originOf(info, x.X)
	case *ast.CallExpr:
		if c := info.Calls[x]; c != nil && c.Intrinsic == "scope.spawn" {
			return x, nil
		}
	case *ast.Ident:
		sym := info.Idents[x]
		return h.origin[sym], sym
	case *ast.Move:
		if id := info.Consumed[x]; id != nil {
			sym := info.Idents[id]
			return h.origin[sym], sym
		}
	}
	return nil, nil
}

// spawnOf is the spawn whose handle e yields, or nil.
func (f *fn) spawnOf(e ast.Expr) *ast.CallExpr {
	if e == nil || !f.c.effects.scoped || !f.tracksDrops() {
		return nil
	}
	site, _ := f.handleText().originOf(f.c.info, e)
	return site
}

// dropFrom is dropAccess for a value whose handle can be known: that of
// the variable sym, or of the expression e.
func (f *fn) dropFrom(st *flow, sym *resolve.Symbol, e ast.Expr, t resolve.Type, pos ast.Pos) {
	if !f.tracksDrops() {
		return
	}
	if !f.c.effects.scoped {
		f.dropAccess(st, t, pos)
		return
	}
	savedSym, savedSite := f.dropSym, f.dropSite
	f.dropSym = sym
	if sym != nil {
		f.dropSite = f.handleText().origin[sym]
	} else {
		f.dropSite = f.spawnOf(e)
	}
	f.dropAccess(st, t, pos)
	f.dropSym, f.dropSite = savedSym, savedSite
}

func (f *fn) spawnReceiver(site *ast.CallExpr) *resolve.Symbol {
	if fx := site.Selector(); fx != nil {
		if id, ok := unparen(fx.X).(*ast.Ident); ok {
			return f.c.info.Idents[id]
		}
	}
	return nil
}

// onlyLeaves reports whether dropping a Join[r] now only leaves the
// result to a scope that is still open.
func (f *fn) onlyLeaves(st *flow, r resolve.Type) bool {
	if !f.c.effects.scoped || f.joinsEnded || f.outermost().body == nil {
		return false
	}
	h := f.handleText()
	if f.dropSite != nil {
		if st != nil {
			owner := st.handles.owners[f.dropSite].root
			if v := st.vars[owner]; owner != nil && v != nil && v.st == stInit && f.scopeOpen(owner, true) {
				return true
			}
		}
		scope := f.outermost().spawnScopes[f.dropSite]
		if scope == nil {
			scope = f.spawnReceiver(f.dropSite)
			// An owned scope can be moved before its lexical end.
			if scope != nil && scope.Kind == resolve.SymLocal && (open(r) || st == nil || st.vars[scope] == nil || st.vars[scope].st != stInit) {
				return false
			}
		}
		return scope != nil && !h.edited[scope] && f.scopeOpen(scope, true)
	}
	found := false
	for _, s := range h.sources {
		if !resolve.Identical(s.ty, r) && !open(s.ty) && !open(r) {
			continue
		}
		if s.scope == nil || h.edited[s.scope] || !f.scopeOpen(s.scope, false) {
			return false
		}
		found = true
	}
	return found
}

// scopeOpen reports whether scope is still bound at the drop. A name bound
// in a loop or a closure means another scope each time, so a value that was
// declared outside can hold a handle from an earlier one. current says
// that the handle came from the present one.
func (f *fn) scopeOpen(scope *resolve.Symbol, current bool) bool {
	inside := current // the dropped value is declared inside the binding
	for ctx := f; ctx != nil; ctx = ctx.parent {
		scopes := ctx.scopes
		if ctx == f && f.dropLevel >= 0 {
			scopes = scopes[:f.dropLevel]
		}
		for i, sc := range slices.Backward(ctx.scopes) {
			if i < len(scopes) && (slices.Contains(sc.bindings, scope) || current && slices.Contains(sc.owned, scope)) {
				return inside || ctx.parent == nil && !slices.ContainsFunc(scopes[:i], func(s *bindScope) bool { return s.isLoop })
			}
			if f.dropSym != nil && (slices.Contains(sc.owned, f.dropSym) || slices.Contains(sc.bindings, f.dropSym)) {
				inside = true
			}
		}
		if slices.Contains(ctx.accessParams, scope) {
			return inside || ctx.parent == nil
		}
	}
	return false
}

// An unused edit parameter cannot have replaced its caller's scope.
func unusedScope(c *checker, fd *resolve.FuncDecl, i int) bool {
	if fd == nil || fd.Iface != nil || fd.AST == nil || fd.AST.Body == nil || i >= len(fd.Params) {
		return false
	}
	sym := c.info.Decls[fd.Params[i]]
	return sym != nil && sym.Conv == ast.ConvEdit && !ast.Walk(fd.AST.Body, func(n any) bool {
		id, ok := n.(*ast.Ident)
		return ok && c.info.Idents[id] == sym
	})
}
