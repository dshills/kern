package check

import (
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/resolve"
)

// result describes what evaluating an expression produced for the access
// checker: a place (for place expressions), a returned projection (isAccess),
// an owned temporary (owned), or a plain value.
type result struct {
	pl        place
	isAccess  bool    // a projection returned by a call (or a slice), live until consumed
	acc       *access // the live access record for a projection
	owned     bool    // an owned move-only temporary or `move x`
	tempPart  bool    // a field or element whose temporary owner is still intact
	ownedRoot *resolve.Symbol
	release   bool
	rawAccess bool // an access opened on raw memory (ptr_view and its kin): returnable from unsafe code
	t         resolve.Type
}

// guard is the lock that protects a projection, or nil.
func (r *result) guard() resolve.Type {
	if r.acc == nil {
		return nil
	}
	return r.acc.guard
}

// placeOf returns the place denoted by a place expression (identifier, field,
// index, slice chains rooted in a local, parameter or binding), or nil.
// It does not record accesses; callers do. When read is true, uninitialized
// or moved roots are reported.
func (f *fn) placeOf(st *flow, e ast.Expr, read bool) *place {
	switch x := e.(type) {
	case *ast.Paren:
		return f.placeOf(st, x.X, read)
	case *ast.Ident:
		sym := f.c.info.Idents[x]
		if sym == nil {
			return nil
		}
		switch sym.Kind {
		case resolve.SymLocal, resolve.SymParam, resolve.SymAccess, resolve.SymGlobal:
		default:
			return nil
		}
		perm := ast.ConvEdit
		if sym.Kind == resolve.SymAccess && sym.Conv == ast.ConvView || sym.Kind == resolve.SymParam && sym.Conv == ast.ConvView {
			perm = ast.ConvView
		}
		if conv, captured := f.captureConv[sym]; captured && conv == ast.ConvView {
			perm = ast.ConvView // captured by view: read-only inside the closure
		}
		if read {
			f.checkReadable(st, sym, x.Pos, nil)
		}
		return &place{root: sym, perm: perm}
	case *ast.FieldExpr:
		if sym := f.c.info.CapFields[x]; sym != nil {
			perm := ast.ConvEdit
			if sym.Kind == resolve.SymAccess && sym.Conv == ast.ConvView || sym.Kind == resolve.SymParam && sym.Conv == ast.ConvView {
				perm = ast.ConvView
			}
			if conv, captured := f.captureConv[sym]; captured && conv == ast.ConvView {
				perm = ast.ConvView
			}
			if read {
				f.checkReadable(st, sym, x.Pos, nil)
			}
			return &place{root: sym, perm: perm}
		}
		p := f.placeOf(st, x.X, false)
		if p == nil {
			return nil
		}
		np := *p
		np.path = append(append([]pathElem{}, p.path...), pathElem{kind: peField, name: x.Name})
		if read {
			f.checkReadable(st, np.root, x.Pos, np.path)
		}
		return &np
	case *ast.IndexExpr:
		before := len(f.c.diags)
		p := f.placeOf(st, x.X, read)
		if p == nil || len(x.Args) != 1 {
			return nil
		}
		f.consumeValue(st, x.Args[0])
		// Computing the subscript can move the array. The element is
		// accessed only afterwards. Stores check the final state in assign.
		if read && len(f.c.diags) == before {
			f.checkReadable(st, p.root, x.Pos, p.path)
		}
		np := *p
		np.path = append(append([]pathElem{}, p.path...), f.indexStep(x.Args[0]))
		return &np
	case *ast.SliceExpr:
		before := len(f.c.diags)
		p := f.placeOf(st, x.X, read)
		if p == nil {
			return nil
		}
		if x.Lo != nil {
			f.consumeValue(st, x.Lo)
		}
		if x.Hi != nil {
			f.consumeValue(st, x.Hi)
		}
		if read && len(f.c.diags) == before {
			f.checkReadable(st, p.root, x.Pos, p.path)
		}
		np := *p
		np.path = append(append([]pathElem{}, p.path...), f.sliceStep(x))
		return &np
	}
	return nil
}

func (f *fn) indexStep(e ast.Expr) pathElem {
	i, ok := f.constInt(e)
	return pathElem{kind: peIndex, idx: i, isConst: ok}
}

func (f *fn) sliceStep(x *ast.SliceExpr) pathElem {
	lo, lok := f.constInt(x.Lo)
	hi, hok := f.constInt(x.Hi)
	return pathElem{kind: peSlice, lo: lo, hi: hi, loOpen: x.Lo == nil, hiOpen: x.Hi == nil,
		isConst: (lok || x.Lo == nil) && (hok || x.Hi == nil)}
}

func (f *fn) constInt(e ast.Expr) (int64, bool) {
	if lit, ok := e.(*ast.IntLit); ok {
		v := int64(lit.Value)
		if lit.Neg {
			v = -v
		}
		return v, true
	}
	if p, ok := e.(*ast.Paren); ok {
		return f.constInt(p.X)
	}
	return 0, false
}

// checkReadable reports use of a moved or uninitialized variable.
func (f *fn) checkReadable(st *flow, sym *resolve.Symbol, pos ast.Pos, path []pathElem) {
	if len(st.handles.owners) != 0 {
		st.handles.forgetOwner(sym, path)
	}
	vs, ok := st.vars[sym]
	if !ok || vs.invalid {
		return
	}
	if len(st.handles.results) != 0 && coreType(sym.Type, "Join") != nil {
		st.handles.releaseHolder(sym)
	}
	switch vs.st {
	case stMoved:
		vs.invalid = true
		f.errorf("OWN_USE_AFTER_MOVE", pos, "%s is used after being moved", sym.Name)
	case stUninit:
		vs.invalid = true
		f.errorf("INIT_UNINITIALIZED_READ", pos, "%s is read before initialization", sym.Name)
	case stPartial:
		if len(path) >= 1 && path[0].kind == peField && vs.fields[path[0].name] {
			return
		}
		vs.invalid = true
		f.errorf("INIT_UNINITIALIZED_READ", pos, "%s is only partially initialized", sym.Name)
	}
}

func (f *fn) markMoved(st *flow, sym *resolve.Symbol, pos ast.Pos) {
	vs := st.get(sym)
	// checkReadable already diagnosed a failed read. Moving the same
	// place must not turn one bad drop into two diagnostics.
	if vs.invalid || vs.st == stMoved {
		return
	}
	if vs.st == stUninit {
		f.checkReadable(st, sym, pos, nil)
		return
	}
	vs.st = stMoved
	vs.movedAt = pos
}

// consumeValue evaluates e in value position: a move-only place is moved
// (consume), a Copy place is read (instantaneous view), a projection is read
// and closed.
func (f *fn) consumeValue(st *flow, e ast.Expr) *result {
	return f.consumeResult(st, e, f.expr(st, e))
}

func (f *fn) consumeResult(st *flow, e ast.Expr, r *result) *result {
	if r == nil {
		return nil
	}
	if r.isAccess || r.tempPart {
		// A field or element may have a plain value type. Its owner
		// still drops it, even when the owner is a temporary.
		t := r.t
		if a, ok := t.(*resolve.Access); ok && !a.Seq {
			t = a.Elem
		}
		if _, seq := t.(*resolve.Access); !seq && t != nil && !resolve.IsCopy(t) {
			f.errorf("OWN_PARTIAL_MOVE", unparen(e).Span(), "cannot move a field or element through a projection; bind the owner and use take or replace")
		}
		f.closeAccess(r)
		return r
	}
	if r.pl.root != nil && !r.owned {
		if ft, ok := r.t.(*resolve.Func); ok && ft.Closure {
			// a closure parameter passed on or called: second-class, so the
			// use is a view of it for the statement, never a move
			t := f.tick()
			f.accs = append(f.accs, &access{pl: r.pl, kind: accView, start: t, end: t, pos: e.Span()})
			return r
		}
		if resolve.IsCopy(r.t) {
			t := f.tick()
			f.accs = append(f.accs, &access{pl: r.pl, kind: accView, start: t, end: t, pos: e.Span()})
			return r
		}
		f.consumePlace(st, r, e.Span())
	}
	return r
}

// consumePlace moves out of a place: only whole variables may be moved.
func (f *fn) consumePlace(st *flow, r *result, pos ast.Pos) {
	root := r.pl.root
	if _, captured := f.captureConv[root]; captured {
		f.errorf("OWN_PARTIAL_MOVE", pos, "cannot move %s out of the closure that captured it; use take or replace", root.Name)
		return
	}
	if len(r.pl.path) > 0 || root.Kind == resolve.SymAccess || (root.Kind == resolve.SymParam && (root.Conv == ast.ConvView || root.Conv == ast.ConvEdit)) {
		f.errorf("OWN_PARTIAL_MOVE", pos, "cannot move out of %s; use take or replace", describePlace(r.pl))
		return
	}
	t := f.tick()
	f.accs = append(f.accs, &access{pl: r.pl, kind: accConsume, start: t, end: t, pos: pos})
	f.markMoved(st, root, pos)
}

// closeAccess ends a projection's live interval at the current time.
func (f *fn) closeAccess(r *result) {
	if r.acc != nil && r.acc.end == forever {
		r.acc.end = f.tick()
	}
}

// An exchange reads the old value and writes through the same place.
// Evaluate the target once, including calls returning a projection. End
// that projection at the write so the edit cannot conflict with itself.
func (f *fn) exchange(st *flow, target ast.Expr, pos ast.Pos, op string) {
	r := f.expr(st, target)
	if r == nil {
		return
	}
	f.closeAccess(r)
	if r.pl.perm != ast.ConvEdit {
		f.errorf("ACC_PERMISSION_ESCALATION", pos, "%s through a view", op)
		return
	}
	tk := f.tick()
	f.accs = append(f.accs, &access{pl: r.pl, kind: accEdit, start: tk, end: tk, pos: pos, guard: r.guard()})
}

// expr evaluates an expression for access checking, recording argument
// accesses in evaluation order (spec §4).
func (f *fn) expr(st *flow, e ast.Expr) *result {
	return f.exprUse(st, e, outValue)
}

type outUse uint8

const (
	outValue     outUse = iota
	outDiscarded        // expression statement
	outHandled          // direct operand of ? or match
)

// Only parentheses preserve the enclosing use. A receiver or argument
// of a handled call must have its own match or ? to initialize its outputs.
func (f *fn) exprUse(st *flow, e ast.Expr, use outUse) *result {
	t := f.c.info.Types[e]
	switch x := e.(type) {
	case *ast.Paren:
		return f.exprUse(st, x.X, use)
	case *ast.Ident, *ast.FieldExpr, *ast.IndexExpr, *ast.SliceExpr:
		p := f.placeOf(st, e, true)
		_, projection := e.(*ast.SliceExpr)
		var release bool
		if a, ok := t.(*resolve.Access); ok && f.c.info.Consts[e] {
			p, release = f.constantPlace(e, a)
			projection = true
		}
		if p != nil {
			r := &result{pl: *p, t: t, release: release}
			if projection {
				r.isAccess = true
				r.acc = &access{pl: *p, kind: accView, start: f.tick(), end: forever, pos: e.Span(), release: release}
				// The resolver may narrow a mutable slice to the view
				// requested by its parameter. Respect both permissions.
				if a, ok := t.(*resolve.Access); p.perm == ast.ConvEdit && (!ok || a.Edit) {
					r.acc.kind = accEdit
				}
				f.accs = append(f.accs, r.acc)
			}
			return r
		}
		if fx, ok := e.(*ast.FieldExpr); ok {
			base := f.temporary(st, fx.X)
			if base != nil && base.isAccess {
				np := base.pl
				np.path = append(append([]pathElem{}, base.pl.path...), pathElem{kind: peField, name: fx.Name})
				return &result{pl: np, isAccess: true, acc: base.acc, release: base.release, t: t}
			}
		}
		if sx, ok := e.(*ast.SliceExpr); ok {
			base := f.temporary(st, sx.X)
			if sx.Lo != nil {
				f.consumeValue(st, sx.Lo)
			}
			if sx.Hi != nil {
				f.consumeValue(st, sx.Hi)
			}
			if base != nil && base.isAccess {
				// slicing a projection yields a projection over the same place
				return &result{pl: base.pl, isAccess: true, acc: base.acc, release: base.release, t: t}
			}
			return &result{t: t}
		}
		if ix, ok := e.(*ast.IndexExpr); ok {
			base := f.temporary(st, ix.X)
			for _, a := range ix.Args {
				f.consumeValue(st, a)
			}
			if base != nil && base.isAccess && len(ix.Args) == 1 {
				np := base.pl
				np.path = append(append([]pathElem{}, base.pl.path...), f.indexStep(ix.Args[0]))
				return &result{pl: np, isAccess: true, acc: base.acc, release: base.release, t: t}
			}
		}
		return &result{t: t, tempPart: f.c.info.MemberProjection(e)}
	case *ast.CallExpr:
		if use != outHandled {
			f.checkOutResult(x, use)
		}
		return f.call(st, x)
	case *ast.Binary:
		f.consumeValue(st, x.L)
		if x.Op == "&&" || x.Op == "||" {
			// the right operand is a conditional path (spec/types.md §5)
			branch := st.clone()
			f.consumeValue(branch, x.R)
			merged := f.join([]*flow{st, branch}, x.Pos)
			st.vars = merged.vars
			st.workers = merged.workers
			st.handles = merged.handles
			return &result{t: t}
		}
		f.consumeValue(st, x.R)
		return &result{t: t}
	case *ast.Unary:
		f.consumeValue(st, x.X)
		return &result{t: t}
	case *ast.Try:
		prior := f.beforeSpawn(st, x.X)
		f.consumeResult(st, x.X, f.handledUse(st, x.X))
		failed := f.failing(st, &prior, x.X)
		// the error path exits every scope (spec §4.1 error propagation),
		// after the operand's own moves have taken effect
		for _, held := range f.heldValues {
			f.dropFrom(failed, nil, held, f.c.info.Types[held], held.Span())
		}
		f.c.info.Drops[x] = f.exitSyms(failed, 0)
		f.failedOutputs(failed, x.Pos)
		f.callbackExit(failed)
		f.endBindings(failed, f.scopes)
		f.joinedByWorker(st, x.X)
		for _, sym := range f.c.info.OutputArgs(x.X) {
			v := st.get(sym)
			v.st, v.fields = stInit, nil
		}
		return &result{t: t, owned: true}
	case *ast.Move:
		sym := f.consumed(x)
		if sym == nil {
			return &result{t: t}
		}
		r := &result{pl: place{root: sym, perm: ast.ConvEdit}, t: t, owned: true, ownedRoot: sym}
		f.checkReadable(st, sym, x.Pos, nil)
		f.consumePlace(st, r, x.Pos)
		return &result{t: t, owned: true}
	case *ast.Copy:
		r := f.temporary(st, x.X)
		if r != nil {
			if r.isAccess {
				f.closeAccess(r)
			} else if r.pl.root != nil {
				tk := f.tick()
				f.accs = append(f.accs, &access{pl: r.pl, kind: accView, start: tk, end: tk, pos: x.Pos})
			}
		}
		return &result{t: t, owned: true}
	case *ast.Take:
		f.exchange(st, x.Place, x.Pos, "take")
		return &result{t: t, owned: true}
	case *ast.Replace:
		mark := len(f.heldValues)
		f.stageValue(st, x.Value)
		f.exchange(st, x.Place, x.Pos, "replace")
		f.heldValues = f.heldValues[:mark]
		return &result{t: t, owned: true}
	case *ast.Drop:
		if sym := f.consumed(x); sym != nil {
			f.dropFrom(st, sym, nil, sym.Type, x.Pos)
			r := &result{pl: place{root: sym, perm: ast.ConvEdit}, t: sym.Type}
			f.checkReadable(st, sym, x.Pos, nil)
			f.consumePlace(st, r, x.Pos)
		}
		return &result{t: t}
	case *ast.ConvExpr:
		f.consumeValue(st, x.X)
		return &result{t: t}
	case *ast.ArrayLit:
		mark := len(f.heldValues)
		for _, el := range x.Elems {
			f.stageValue(st, el)
		}
		f.heldValues = f.heldValues[:mark]
		return &result{t: t, owned: true}
	case *ast.StructLit:
		mark := len(f.heldValues)
		for _, fi := range x.Fields {
			if ft := f.c.info.Types[fi.Value]; ft != nil {
				if _, isAcc := ft.(*resolve.Access); isAcc && !resolve.IsCopy(valueType(ft)) {
					f.errorf("ACC_ESCAPE_STORE", fi.Pos, "field %s stores a second-class access", fi.Name)
				}
			}
			f.stageValue(st, fi.Value)
		}
		f.heldValues = f.heldValues[:mark]
		return &result{t: t, owned: true}
	case *ast.IntLit, *ast.FloatLit, *ast.StringLit, *ast.BoolLit, *ast.UnitLit, *ast.TrapExpr:
		return &result{t: t}
	case *ast.RangeExpr:
		f.consumeValue(st, x.Lo)
		f.consumeValue(st, x.Hi)
		return &result{t: t}
	}
	return &result{t: t}
}

func valueType(t resolve.Type) resolve.Type {
	if a, ok := t.(*resolve.Access); ok {
		if a.Seq {
			return &resolve.Slice{Elem: a.Elem}
		}
		return a.Elem
	}
	return t
}

func (f *fn) checkOutResult(call *ast.CallExpr, use outUse) {
	result, ok := f.c.info.Types[call].(*resolve.Named)
	if !ok || result.Decl.Name != "Result" || result.Decl.Module != "core" {
		return
	}
	for _, arg := range call.Args {
		if !arg.Out {
			continue
		}
		f.errorf("INIT_OUT_RESULT_UNHANDLED", call.Pos, "the result of a fallible out call must be consumed by ? or match")
		// A value context may require the Result itself. Appending ?
		// would change the type of the expression to its success payload.
		if use == outDiscarded && len(f.fd.Ret) == 1 {
			if ret, ok := f.fd.Ret[0].(*resolve.Named); ok && ret.Decl == result.Decl && len(ret.Args) == 2 && len(result.Args) == 2 && resolve.Identical(ret.Args[1], result.Args[1]) {
				f.fix(diag.InsertAt(f.file, call.End, "?"))
			}
		}
		return
	}
}

// call records argument accesses in evaluation order, closes them when the
// call returns, and produces the call's result (a projection when the callee
// returns accesses, derived from its single access argument).
func (f *fn) call(st *flow, x *ast.CallExpr) *result {
	info := f.c.info.Calls[x]
	t := f.c.info.Types[x]
	if info == nil {
		for _, a := range x.Args {
			f.consumeValue(st, a.X)
		}
		return &result{t: t}
	}
	if info.Intrinsic == "thread.spawn" || info.Intrinsic == "scope.spawn" {
		return f.spawnCall(st, x, info)
	}
	if info.Fn == nil && !info.Method && info.Intrinsic == "" {
		// call through a function value: evaluate the callee expression first (spec §4)
		f.consumeValue(st, x.Fn)
	}
	if (isCoreMethod(info, "Condvar", "wait") && len(x.Args) == 1) || (isCoreMethod(info, "Condvar", "wait_ns") && len(x.Args) == 2) {
		// the guard must be the edit a Mutex lock bound, unprojected: the
		// runtime recovers the Mutex from it (spec §5.5)
		id, _ := x.Args[0].X.(*ast.Ident)
		if id == nil || !f.guards[f.c.info.Idents[id]] {
			f.errorf("CONDVAR_NOT_GUARD", x.Args[0].Pos, "Condvar.wait takes the edit bound by a Mutex lock")
		}
	}
	var argAccs []*access
	var sourceAcc *access
	var sourceType resolve.Type
	var sourcePlace *place
	var srcResult *result
	args := x.Args
	if len(info.ExtraArgs) > 0 {
		args = append(append([]*ast.Arg(nil), x.Args...), info.ExtraArgs...)
	}
	params := info.Params
	if info.Method {
		recv := x.Selector().X
		// A direct get has no other arguments and consumes this local.
		// Settle its alternatives before reading it forgets the holder.
		if len(st.handles.results) > 0 && isCoreMethod(info, "Join", "get") {
			if id, ok := unparen(recv).(*ast.Ident); ok {
				sym := f.c.info.Idents[id]
				st.handles.results = slices.DeleteFunc(st.handles.results, func(r scopedResult) bool { return sym != nil && r.holder == sym && !r.many })
			}
		}
		args = append([]*ast.Arg{{Pos: recv.Span(), X: recv}}, args...)
	}
	var callbacks []workerLoan
	var lent []*resolve.Symbol
	mark := len(f.heldValues)
	for i, a := range args {
		if i >= len(params) {
			f.stageValue(st, a.X)
			continue
		}
		p := params[i]
		switch p.Conv {
		case ast.ConvView, ast.ConvEdit:
			r := f.temporary(st, a.X)
			if r == nil {
				continue
			}
			if coreType(valueType(p.Type), "Scope") != nil {
				lent = append(lent, f.workerScope(r.pl.root))
			}
			kind := accView
			if p.Conv == ast.ConvEdit {
				kind = accEdit
			}
			if r.isAccess {
				// a projection passed down is reborrowed at the parameter's kind
				// for the duration of the call
				f.closeAccess(r)
				acc := &access{pl: r.pl, kind: kind, start: f.tick(), end: forever, pos: a.Pos, release: r.release, guard: r.guard()}
				f.accs = append(f.accs, acc)
				argAccs = append(argAccs, acc)
				sourceAcc, sourcePlace, srcResult = acc, &r.pl, r
				sourceType = valueType(f.c.info.Types[a.X])
				continue
			}
			if r.pl.root == nil {
				continue
			}
			acc := &access{pl: r.pl, kind: kind, start: f.tick(), end: forever, pos: a.Pos}
			if kind == accEdit && resolve.FieldPath(a.X) {
				// a two-phase argument: reserved until the call (Rule 5.4.3)
				acc.reserved, acc.call, acc.arg = true, x, i
			}
			f.accs = append(f.accs, acc)
			argAccs = append(argAccs, acc)
			sourceAcc, sourcePlace, srcResult = acc, &r.pl, r
			sourceType = valueType(f.c.info.Types[a.X])
		case ast.ConvOut:
			id, ok := a.X.(*ast.Ident)
			if !ok {
				continue
			}
			sym := f.c.info.Idents[id]
			if sym == nil {
				continue
			}
			vs := st.get(sym)
			if vs.st != stInit {
				// Fresh out storage can recover from an earlier bad read.
				vs.invalid = false
			} else if !vs.invalid {
				vs.invalid = true
				f.errorf("ACC_CONFLICT", a.Pos, "%s is already initialized; out requires uninitialized storage", sym.Name)
			}
			acc := &access{pl: place{root: sym, perm: ast.ConvEdit}, kind: accInit, start: f.tick(), end: forever, pos: a.Pos}
			f.accs = append(f.accs, acc)
			argAccs = append(argAccs, acc)
			// infallible out call initializes unconditionally; fallible ones are
			// resolved by ? or match (stmts.go)
			if sym.Conv == ast.ConvOut {
				continue
			}
			if n, ok := t.(*resolve.Named); !ok || n.Decl.Name != "Result" || n.Decl.Module != "core" {
				vs.st = stInit
				vs.fields = nil
			}
		default:
			if cl := unwrapClosure(a.X); cl != nil {
				start := len(st.workers)
				argAccs = append(argAccs, f.closureArg(st, cl)...)
				callbacks = append(callbacks, st.workers[start:]...)
				continue
			}
			f.stageValue(st, a.X)
		}
	}
	f.heldValues = f.heldValues[:mark]
	if len(f.outParams) != 0 {
		f.forwardOutputs(st, argAccs, t)
	}
	end := f.tick()
	f.calleeAccs(x, info, args, end)
	f.calleeHandles(st, x, lent, callbacks)
	if isCoreMethod(info, "Join", "get") {
		st.handles.settle(f.spawnOf(x.Selector().X))
	} else if len(st.handles.results) > 0 {
		f.settleJoined(st, info.Fn, args)
	}
	cursor := f.c.info.CursorCalls[x]
	for _, a := range argAccs {
		if a.end == forever {
			a.end = end
		}
		if a.reserved {
			a.active = end
		}
		a.cursor = cursor
	}
	f.checkAtomicOrdering(x, info)
	// the result's interval starts strictly after the arguments' intervals end
	start := f.tick()
	// Result
	retIsAccess := false
	anyEdit := false
	for _, r := range info.Ret {
		if a, ok := r.(*resolve.Access); ok {
			retIsAccess = true
			if a.Edit {
				anyEdit = true
			}
		}
	}
	if !retIsAccess {
		return &result{t: t, owned: !resolve.IsCopy(t)}
	}
	kind, perm := accView, ast.ConvView
	if anyEdit {
		kind, perm = accEdit, ast.ConvEdit
	}
	if sourcePlace == nil {
		// Intrinsic without a place source (e.g. a raw pointer projection).
		return &result{pl: place{perm: perm}, t: t, isAccess: true, acc: &access{kind: kind, start: start, end: forever}, rawAccess: isRawAccessOp(info.Fn)}
	}
	// A view result stays read-only even when its owner is mutable.
	projected := *sourcePlace
	projected.perm = perm
	acc := &access{pl: projected, kind: kind, start: start, end: forever, pos: x.Pos, release: info.Release, cursor: cursor}
	// What a call derives from a guard is still behind that lock.
	acc.guard = sourceAcc.guard
	if acc.guard == nil && len(info.Ret) == 1 && sourceAcc.kind == accView && info.Fn != nil {
		if n, ok := sourceType.(*resolve.Named); ok && info.Fn.Receiver == n.Decl && resolve.Escalates(n, info.Ret[0], info.Release) {
			acc.guard = n
		}
	}
	f.accs = append(f.accs, acc)
	return &result{pl: projected, isAccess: true, acc: acc, release: info.Release || (srcResult != nil && srcResult.release), t: t}
}

// isCoreMethod reports whether info resolves to the prelude method
// recv.name.
func isCoreMethod(info *resolve.CallInfo, recv, name string) bool {
	return info != nil && info.Fn != nil && info.Fn.Module == "core" && info.Fn.Receiver != nil &&
		info.Fn.Receiver.Name == recv && info.Fn.Name == name
}

// spawnCall applies the §5.5 rules for thread.spawn and Scope.spawn.
func (f *fn) spawnCall(st *flow, x *ast.CallExpr, info *resolve.CallInfo) *result {
	t := f.c.info.Types[x]
	if len(x.Args) == 0 {
		return &result{t: t}
	}
	var scopeSym *resolve.Symbol
	var owner place
	if info.Intrinsic == "scope.spawn" {
		if fe, ok := x.Fn.(*ast.FieldExpr); ok {
			if receiver := f.expr(st, fe.X); receiver != nil {
				scopeSym = f.workerScope(receiver.pl.root)
				if !receiver.isAccess {
					owner = receiver.pl
				}
				if receiver.isAccess {
					f.closeAccess(receiver)
				} else if receiver.pl.root != nil {
					// The receiver must still be available, even when
					// another binding has frozen its original name.
					t := f.tick()
					f.accs = append(f.accs, &access{pl: receiver.pl, kind: accView, start: t, end: t, pos: fe.X.Span()})
				}
			}
		}
	}
	f.consumeValue(st, x.Args[0].X)
	if g := f.c.graph; g != nil {
		fd, actuals := g.named(x.Args[0].X)
		if fd != nil && len(actuals) != 0 && len(g.destructors) != 0 {
			// A drop inside the worker can conflict with its own loans.
			// Record its specialization without connecting its thread-local
			// accesses to the spawning function.
			g.instance(fd, actuals, true, boundSet{})
		}
		g.flow(fd, x.Args[1:])
		g.worker(f, x)
	}
	// If startup fails, owned arguments drop on the parent. Only loans
	// from earlier spawns exist on that path.
	failure := f.tick()
	dropped := st
	if f.handled == x {
		dropped = nil // see failing
	}
	var lent []*resolve.Symbol
	for i, a := range x.Args[1:] {
		if i+1 >= len(info.Params) {
			f.consumeValue(st, a.X)
			continue
		}
		p := info.Params[i+1]
		switch p.Conv {
		case ast.ConvView, ast.ConvEdit:
			r := f.temporary(st, a.X)
			if r == nil {
				continue
			}
			if coreType(valueType(p.Type), "Scope") != nil {
				lent = append(lent, f.workerScope(r.pl.root))
			}
			if r.pl.root == nil {
				// A literal has static storage. A temporary owner could
				// be destroyed at the end of the spawning statement.
				if _, literal := unparen(a.X).(*ast.StringLit); !literal {
					f.errorf("ACC_LIVE_ACROSS_SPAWN", a.Pos, "worker argument needs storage that outlives the scope")
				}
				continue
			}
			kind := accView
			if p.Conv == ast.ConvEdit {
				kind = accEdit
				if r.pl.perm != ast.ConvEdit {
					f.errorf("ACC_PERMISSION_ESCALATION", a.Pos, "edit argument given a view place")
				}
			}
			if info.Intrinsic == "thread.spawn" {
				f.errorf("ACC_LIVE_ACROSS_SPAWN", a.Pos, "access passed to thread.spawn")
				continue
			}
			// scoped: the access lives until the end of the enclosing with-block
			if scopeSym == nil {
				f.errorf("ACC_LIVE_ACROSS_SPAWN", a.Pos, "borrowed worker arguments require a scope owned by a with block")
				continue
			}
			if r.release {
				f.errorf("ACC_LIVE_ACROSS_SPAWN", a.Pos, "worker argument would be released before the join")
				continue
			}
			if f.declaredInsideScope(r.pl.root, scopeSym) {
				f.errorf("ACC_LIVE_ACROSS_SPAWN", a.Pos, "%s is declared inside the scope block and would be released before the join", r.pl.root.Name)
				continue
			}
			if r.isAccess {
				f.closeAccess(r)
				if r.acc.kind == accEdit {
					f.errorf("ACC_CONFLICT", a.Pos, "bind the edit projection before spawning a worker")
					continue
				}
			}
			acc := &access{pl: r.pl, kind: kind, start: f.tick(), end: forever, pos: a.Pos}
			if kind == accView {
				acc.workerView = valueType(f.c.info.Types[a.X])
			}
			f.accs = append(f.accs, acc)
			st.workers = append(st.workers, workerLoan{scope: scopeSym, acc: acc, site: x})
		default:
			f.consumeValue(st, a.X)
			first := len(f.accs)
			f.dropFrom(dropped, nil, a.X, p.Type, a.Pos)
			for _, acc := range f.accs[first:] {
				acc.start, acc.end = failure, failure
			}
		}
	}
	if info.Intrinsic == "scope.spawn" {
		f.startResult(st, x, scopeSym, owner, t)
	}
	f.calleeHandles(st, x, lent, nil)
	return &result{t: t, owned: true}
}

// consumed returns the variable a `move x` or `drop(x)` expression names,
// through the identifier the resolver made for it. (It was found by
// scanning every identifier of the program for the expression's position
// and name, which two files of one module can share: the variable of the
// other file was then the one counted as moved.)
func (f *fn) consumed(x ast.Expr) *resolve.Symbol {
	if id := f.c.info.Consumed[x]; id != nil {
		return f.c.info.Idents[id]
	}
	return nil
}

func (f *fn) scopeFor(sym *resolve.Symbol) *bindScope {
	for i := len(f.scopes) - 1; i >= 0; i-- {
		if f.scopes[i].scopeSym == sym && sym != nil {
			return f.scopes[i]
		}
	}
	return nil
}

var loadOrders = map[string]bool{"relaxed": true, "acquire": true, "seq_cst": true}
var storeOrders = map[string]bool{"relaxed": true, "release": true, "seq_cst": true}
var fenceOrders = map[string]bool{"acquire": true, "release": true, "acq_rel": true, "seq_cst": true}
var cmpxchgFailure = map[string]map[string]bool{
	"relaxed": {"relaxed": true},
	"acquire": {"relaxed": true, "acquire": true},
	"release": {"relaxed": true},
	"acq_rel": {"relaxed": true, "acquire": true},
	"seq_cst": {"relaxed": true, "acquire": true, "seq_cst": true},
}

// checkAtomicOrdering enforces the permitted orderings of §5.5.
// shadows reports whether a bare name would resolve to something other
// than a prelude variant in this function: a local, parameter or binding
// declared in the file, or a module-level name (the resolver looks those up
// before bare variants).
func (f *fn) shadows(name string) bool {
	for _, sym := range f.c.info.Decls {
		if sym != nil && sym.Name == name && sym.File == f.file {
			return true
		}
	}
	m := f.c.prog.Modules[f.fd.Module]
	if m == nil {
		return false
	}
	_, fn := m.Funcs[name]
	_, k := m.Consts[name]
	_, g := m.Globals[name]
	_, t := m.Types[name]
	_, i := m.Imports[name]
	return fn || k || g || t || i
}

func (f *fn) checkAtomicOrdering(x *ast.CallExpr, info *resolve.CallInfo) {
	if info.Fn == nil {
		return
	}
	isAtomic := info.Fn.Receiver != nil && info.Fn.Receiver.Name == "Atomic" && info.Fn.Receiver.Module == "core"
	isFence := info.Fn.Name == "fence" && info.Fn.Module == "core"
	if !isAtomic && !isFence {
		return
	}
	isOrderingSym := func(sym *resolve.Symbol) bool {
		return sym != nil && sym.Kind == resolve.SymType && sym.TDecl != nil && sym.TDecl.Name == "Ordering" && sym.TDecl.Module == "core"
	}
	name := func(e ast.Expr) string {
		for {
			if p, ok := e.(*ast.Paren); ok {
				e = p.X
				continue
			}
			break
		}
		switch v := e.(type) {
		case *ast.Ident:
			if isOrderingSym(f.c.info.Idents[v]) {
				return v.Name
			}
		case *ast.FieldExpr:
			if id, ok := v.X.(*ast.Ident); ok && isOrderingSym(f.c.info.Idents[id]) {
				return v.Name
			}
		}
		return ""
	}
	// orderFix replaces the ordering with o when the argument is a bare
	// name that resolved as a variant of the core Ordering union (not a
	// local or a constant), so the replacement, another of its variants,
	// resolves the same way
	orderFix := func(a *ast.Arg, o string) {
		id, ok := a.X.(*ast.Ident)
		if !ok || f.shadows(o) {
			return
		}
		if isOrderingSym(f.c.info.Idents[id]) {
			f.fix(diag.Replace(f.file, span(a.Pos), o))
		}
	}
	args := x.Args
	switch info.Fn.Name {
	case "load":
		if len(args) == 1 && !loadOrders[name(args[0].X)] {
			f.errorf("ATOMIC_INVALID_ORDERING", args[0].Pos, "load permits relaxed, acquire or seq_cst")
			orderFix(args[0], "acquire")
		}
	case "store":
		if len(args) == 2 && !storeOrders[name(args[1].X)] {
			f.errorf("ATOMIC_INVALID_ORDERING", args[1].Pos, "store permits relaxed, release or seq_cst")
			orderFix(args[1], "release")
		}
	case "fence":
		if len(args) == 1 && !fenceOrders[name(args[0].X)] {
			f.errorf("ATOMIC_INVALID_ORDERING", args[0].Pos, "fence permits acquire, release, acq_rel or seq_cst")
			orderFix(args[0], "seq_cst")
		}
	case "swap", "fetch_add", "fetch_sub", "fetch_and", "fetch_or", "fetch_xor":
		if len(args) == 2 && name(args[1].X) == "" {
			f.errorf("ATOMIC_INVALID_ORDERING", args[1].Pos, "%s requires a constant Ordering variant", info.Fn.Name)
		}
	case "compare_exchange", "compare_exchange_weak":
		if len(args) == 4 {
			s, fl := name(args[2].X), name(args[3].X)
			if allowed, ok := cmpxchgFailure[s]; !ok || !allowed[fl] {
				f.errorf("ATOMIC_INVALID_ORDERING", args[3].Pos, "failure ordering %s is not permitted with success ordering %s", fl, s)
				if ok {
					orderFix(args[3], "relaxed")
				}
			}
		}
	}
}

func unparen(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.Paren)
		if !ok {
			return e
		}
		e = p.X
	}
}

func unwrapClosure(e ast.Expr) *ast.ClosureExpr {
	cl, _ := unparen(e).(*ast.ClosureExpr)
	return cl
}

// declaredInsideScope reports whether sym's underlying storage, or any
// intermediate binding with a release hook or owned subject (e.g. a Mutex
// lock guard), was declared inside scopeSym's scope block and would be
// released before the scoped thread joins.
func (f *fn) declaredInsideScope(sym, scopeSym *resolve.Symbol) bool {
	seen := map[*resolve.Symbol]bool{}
	for cur := sym; cur != nil && !seen[cur]; {
		seen[cur] = true
		if cur.Kind == resolve.SymGlobal {
			// A thread_local lives as long as its thread, which joins the
			// scope. Its ID only records the first use in some function.
			return false
		}
		if cur.Kind != resolve.SymAccess {
			return cur.ID > scopeSym.ID
		}
		br := f.binding(cur)
		if br == nil {
			return cur.ID > scopeSym.ID
		}
		if cur.ID > scopeSym.ID && (br.release || !br.isAccess) {
			return true
		}
		if br.pl.root == nil || br.pl.root == cur {
			return cur.ID > scopeSym.ID
		}
		cur = br.pl.root
	}
	return false
}

// isRawAccessOp reports the prelude intrinsics that open an access on raw
// memory (ptr_view, ptr_edit, ptr_view_seq, ptr_edit_seq, ptr_edit2,
// ptr_view2, ptr_view_edit).
func isRawAccessOp(fd *resolve.FuncDecl) bool {
	if fd == nil || fd.Module != "core" || fd.Receiver != nil {
		return false
	}
	switch fd.Name {
	case "ptr_view", "ptr_edit", "ptr_view_seq", "ptr_edit_seq", "ptr_edit2", "ptr_view2", "ptr_view_edit":
		return true
	}
	return false
}

// closureArg records a closure argument's captures as accesses live for
// the call (a view, or an edit where the body writes), checks that an edit
// capture has an editable source, and checks the closure's body as a
// function of its own whose captured symbols are access-like parameters.
func (f *fn) closureArg(st *flow, cl *ast.ClosureExpr) []*access {
	info := f.c.info.Closures[cl]
	if info == nil {
		return nil
	}
	var accs []*access
	for _, cp := range info.Captures {
		f.checkReadable(st, cp.Sym, cp.Ident.Pos, nil)
		src := f.placeOf(st, cp.Ident, false)
		if src == nil {
			continue
		}
		kind := accView
		if cp.Edit {
			kind = accEdit
			if src.perm != ast.ConvEdit {
				f.errorf("ACC_PERMISSION_ESCALATION", cp.Ident.Pos, "closure edits %s, which it can only view", cp.Sym.Name)
			}
		}
		acc := &access{pl: *src, kind: kind, start: f.tick(), end: forever, pos: cl.Pos}
		f.accs = append(f.accs, acc)
		accs = append(accs, acc)
	}
	// A callee may invoke the closure repeatedly. Borrowing its captures
	// again must be legal while the previous invocation's workers run.
	workers, results, globals := f.checkClosureBody(cl, info)
	accs = append(accs, f.globalAccs(cl, globals)...)
	for _, w := range workers {
		a := *w.acc
		a.start = f.tick()
		w.acc = &a
		st.workers = append(st.workers, w)
		f.accs = append(f.accs, &a)
	}
	st.handles.follow(workers)
	for _, r := range results {
		r.many = true
		r.follow(workers)
		st.handles.add(r)
	}
	return accs
}

// checkClosureBody checks a closure's body as a nested function: its
// parameters are initialized, its captures are initialized access-like
// roots (read-only when captured by view), and its returns are typed by the
// closure's result. Unsafe inside the body counts for the enclosing
// function's contract obligation.
func (f *fn) checkClosureBody(cl *ast.ClosureExpr, info *resolve.ClosureInfo) ([]workerLoan, []scopedResult, []*access) {
	fd := &resolve.FuncDecl{Name: "closure", Ret: info.Type.Ret, Pos: cl.Pos, Type: info.Type}
	nf := &fn{c: f.c, file: f.file, fd: fd, params: map[string]*resolve.Symbol{}, unsafe: f.unsafe, captureConv: map[*resolve.Symbol]ast.Conv{}, parent: f, dropLevel: -1}
	if g := f.c.graph; g != nil {
		nf.graphNode = g.closure(cl)
	}
	st := newFlow()
	for _, sym := range info.Params {
		nf.params[sym.Name] = sym
		switch sym.Conv {
		case ast.ConvView, ast.ConvEdit:
			nf.accessParams = append(nf.accessParams, sym)
		case ast.ConvOut:
			// rejected by the resolver (a closure parameter cannot be out);
			// kept uninitialized here as a function's would be
			st.vars[sym] = &varState{st: stUninit, fields: map[string]bool{}}
			nf.outParams = append(nf.outParams, sym)
		default:
			st.vars[sym] = &varState{st: stInit}
		}
	}
	for _, cp := range info.Captures {
		conv := ast.ConvView
		if cp.Edit {
			conv = ast.ConvEdit
		}
		nf.captureConv[cp.Sym] = conv
		if cp.Sym.Kind == resolve.SymLocal || (cp.Sym.Kind == resolve.SymParam && (cp.Sym.Conv == ast.ConvOwn || cp.Sym.Conv == ast.ConvValue)) {
			st.vars[cp.Sym] = &varState{st: stInit}
		}
	}
	outer := nf.pushScope(cl.Body)
	for _, sym := range info.Params {
		if sym.Conv == ast.ConvOwn || sym.Conv == ast.ConvValue {
			outer.owned = append(outer.owned, sym)
		}
	}
	end := nf.block(st, cl.Body)
	if !end.dead {
		nf.normalReturn(end, cl.Body.Pos)
		f.c.info.Drops[cl] = nf.exitSyms(end, 0)
		nf.callbackExit(end)
	}
	nf.popScope()
	if nf.hasUnsafe {
		f.hasUnsafe = true
	}
	return nf.returned, nf.leftResults.results, nf.globals
}
