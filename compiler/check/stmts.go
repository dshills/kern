package check

import (
	"fmt"
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/resolve"
)

// block checks a block, returning the state at its end. Owned locals
// declared in the block are destroyed at its end (statically).
func (f *fn) block(st *flow, b *ast.Block) *flow {
	f.pushScope(b)
	cur := st
	for _, s := range b.Stmts {
		if cur.dead {
			break
		}
		cur = f.stmt(cur, s)
	}
	if !cur.dead {
		f.c.info.Drops[b] = f.exitSyms(cur, len(f.scopes)-1)
	}
	f.popScope()
	return cur
}

// stmt checks one statement and returns the resulting state.
func (f *fn) stmt(st *flow, s ast.Stmt) *flow {
	f.accs = f.accs[:0]
	switch s := s.(type) {
	case *ast.VarDecl:
		sym := f.c.info.Decls[s]
		if s.Init != nil {
			f.consumeLocal(st, sym, s.Init)
			f.finish(st, s)
			if sym != nil {
				st.vars[sym] = &varState{st: stInit}
				f.curScope().owned = append(f.curScope().owned, sym)
			}
			return st
		}
		if sym != nil {
			st.vars[sym] = &varState{st: stUninit}
			f.curScope().owned = append(f.curScope().owned, sym)
		}
		return st
	case *ast.ShortDecl:
		f.consumeLocal(st, f.c.info.Decls[s], s.Value)
		f.finish(st, s)
		if sym := f.c.info.Decls[s]; sym != nil {
			st.vars[sym] = &varState{st: stInit}
			f.curScope().owned = append(f.curScope().owned, sym)
		}
		return st
	case *ast.Assign:
		return f.assign(st, s)
	case *ast.With:
		return f.with(st, s)
	case *ast.Match:
		return f.match(st, s)
	case *ast.For:
		return f.forStmt(st, s)
	case *ast.While:
		return f.loop(st, s.Cond, s.Body, s.Pos)
	case *ast.If:
		return f.ifStmt(st, s)
	case *ast.Return:
		return f.ret(st, s)
	case *ast.Break, *ast.Continue:
		out := st.clone()
		out.dead = true
		f.c.info.Drops[s] = f.exitSyms(st, f.loopScopeIndex())
		f.endBindings(st, f.scopes[f.loopScopeIndex():])
		f.recordLoopExit(st, s)
		return out
	case *ast.Unsafe:
		f.unsafe++
		f.hasUnsafe = true
		out := f.block(st, s.Body)
		f.unsafe--
		return out
	case *ast.Provide:
		if b := s.Lowered(); b != nil {
			return f.block(st, b)
		}
		return f.block(st, s.Body)
	case *ast.Block:
		return f.block(st, s)
	case *ast.ExprStmt:
		r := f.exprUse(st, s.X, outDiscarded)
		if r != nil && r.isAccess {
			f.closeAccess(r)
		} else {
			f.dropTemporary(st, s.X, r)
		}
		f.finish(st, s)
		if f.c.info.Terminates(s.X) {
			out := st.clone()
			out.dead = true
			return out
		}
		return st
	}
	return st
}

func unwrapCall(e ast.Expr) *ast.CallExpr {
	call, _ := unparen(e).(*ast.CallExpr)
	return call
}

// finish runs the conflict check for the accesses of the statement.
func (f *fn) finish(st *flow, s ast.Node) {
	if len(f.accs) == 0 {
		return
	}
	if f.watchLoop {
		f.loopUses = append(f.loopUses, f.accs...)
	}
	for _, a := range f.accs {
		f.noteGlobal(a.pl, a.kind, a.pos, a.callee)
	}
	all := make([]*access, 0, len(f.encl)+len(st.workers)+len(f.accs))
	all = append(all, f.encl...)
	for _, w := range st.workers {
		// A new worker's argument is already in evaluation order below.
		if !slices.Contains(f.accs, w.acc) {
			all = append(all, w.acc)
		}
	}
	enclCount := len(all)
	all = append(all, f.accs...)
	var reported map[[2]*access]bool
	var reportedRoot map[*resolve.Symbol]bool
	for i := 0; i < len(all); i++ {
		jStart := i + 1
		if jStart < enclCount {
			jStart = enclCount
		}
		for j := jStart; j < len(all); j++ {
			a, b := all[i], all[j]
			if a.kind == accFreeze && b.kind == accFreeze {
				continue
			}
			if a.sequenceView && b.sequenceView && slices.Equal(a.pl.path, b.pl.path) {
				continue
			}
			if a.closure != nil && a.closure == b.closure {
				continue
			}
			if cursorRead(a, b) || cursorRead(b, a) {
				continue
			}
			if calleeMayOverlap(a, b) || calleeMayOverlap(b, a) || !conflicts(a, b) {
				continue
			}
			if r := twoPhaseExcused(a, b); r != nil {
				if a.callee != "" || b.callee != "" {
					// The callee ends before the argument's own call, which
					// the lowering does not have to know: it always began
					// such an argument's access before the callee ran.
					continue
				}
				// the lowering begins this argument's access at the call
				f.c.info.TwoPhase[resolve.TwoPhaseArg{Call: r.call, Arg: r.arg}] = true
				continue
			}
			// report on the statement's own access
			own := b
			other := a
			if i >= enclCount {
				// both in this statement: report on the later one
				if a.start > b.start {
					own, other = a, b
				}
			}
			key := [2]*access{own, other}
			if reported[key] || reportedRoot[own.pl.root] {
				continue
			}
			if reported == nil {
				reported = map[[2]*access]bool{}
				reportedRoot = map[*resolve.Symbol]bool{}
			}
			reported[key] = true
			reportedRoot[own.pl.root] = true
			if own.kind == accConsume && len(own.pl.path) == 0 {
				f.errorf("OWN_USE_AFTER_MOVE", own.pos, "%s is moved while another access to it is live", own.pl.root.Name)
				continue
			}
			if other.kind == accConsume && len(other.pl.path) == 0 {
				f.errorf("OWN_USE_AFTER_MOVE", own.pos, "%s is used after being moved in this statement", own.pl.root.Name)
				continue
			}
			if own.cursor {
				if f.cursorConflicts[own.pos] {
					continue
				}
				if f.cursorConflicts == nil {
					f.cursorConflicts = map[ast.Pos]bool{}
				}
				f.cursorConflicts[own.pos] = true
			}
			f.errorf("ACC_CONFLICT", own.pos, "%s", describeConflict(own, other))
			// a freeze that a write through a Copy arm binding caused says
			// where that write is
			for _, a := range [2]*access{own, other} {
				if a.note != nil {
					f.c.related(*a.note)
					break
				}
			}
		}
	}
	f.accs = f.accs[:0]
}

// cursorRead reports a nested cursor loop's view access to a place that an
// enclosing cursor loop's view binding froze: both only read the place.
func cursorRead(freeze, a *access) bool {
	return freeze.kind == accFreeze && freeze.cursorView && a.cursor && a.kind == accView
}

func describeOther(a *access) string {
	if a.kind == accFreeze {
		return "binding of " + describePlace(a.pl)
	}
	return a.kind.String() + " access to " + describePlace(a.pl)
}

func describePlace(p place) string {
	if p.root == nil {
		// an access a call opened on raw memory or a literal (ptr_view,
		// ptr_edit): it has no root variable to name
		return "raw memory"
	}
	s := p.root.Name
	for _, e := range p.path {
		switch e.kind {
		case peField:
			s += "." + e.name
		case peIndex:
			s += "[..]"
		case peSlice:
			s += "[..:..]"
		}
	}
	return s
}

func (f *fn) assign(st *flow, s *ast.Assign) *flow {
	// RHS first (spec §4), then the target's edit access at store time.
	id, _ := unparen(s.Target).(*ast.Ident)
	f.consumeLocal(st, f.c.info.Idents[id], s.Value)
	target := f.placeOf(st, s.Target, false)
	if target != nil && id == nil {
		st.handles.forgetOwner(target.root, target.path)
	}
	if target == nil {
		r := f.expr(st, s.Target)
		if r != nil && r.isAccess {
			// assignment through a returned projection, e.g. v.at(i) = x
			// the projection ends where the store through it happens: left
			// open across the store's own access it conflicted with itself,
			// which refused every such assignment
			f.closeAccess(r)
			t := f.tick()
			f.accs = append(f.accs, &access{pl: r.pl, kind: accEdit, start: t, end: t, pos: s.Target.Span(), guard: r.guard()})
			if r.pl.perm != ast.ConvEdit {
				f.errorf("ACC_PERMISSION_ESCALATION", s.Target.Span(), "assignment through a view")
			}
			// the projected place holds a value, which the store replaces
			f.c.info.AssignDrop[s] = true
			f.dropAccess(st, valueType(f.c.info.Types[s.Target]), s.Target.Span())
		}
		f.finish(st, s)
		return st
	}
	root := target.root
	vs := st.vars[root]
	if len(target.path) == 0 {
		// whole-variable assignment: initializes or replaces
		st.handles.releaseHolder(root)
		if vs != nil {
			vs.invalid = false
		}
		if vs != nil && (vs.st == stUninit || vs.st == stMoved || vs.st == stPartial) {
			if root.Conv == ast.ConvOut {
				f.dropOutput(st, root, vs, s.Target.Span())
			}
			if vs.st == stPartial {
				t := f.tick()
				f.accs = append(f.accs, &access{pl: *target, kind: accEdit, start: t, end: t, pos: s.Target.Span()})
			}
			f.finish(st, s)
			st.vars[root] = &varState{st: stInit}
			f.assignHolder(st, root, s.Value)
			return st
		}
		// A callback receives a capture as an access, even when the
		// enclosing function owns the local. Replace its referent without
		// dropping the capture parameter itself.
		_, captured := f.captureConv[root]
		if captured || root.Kind == resolve.SymAccess || root.Kind == resolve.SymParam && (root.Conv == ast.ConvView || root.Conv == ast.ConvEdit) {
			f.c.info.AssignDrop[s] = true
			f.dropAccess(st, valueType(f.c.info.Types[s.Target]), s.Target.Span())
		} else if (vs == nil || vs.st == stInit) && !resolve.IsCopy(root.Type) && (root.Kind == resolve.SymLocal || root.Kind == resolve.SymParam) {
			f.c.info.Drops[s] = []*resolve.Symbol{root}
			f.dropAccess(st, root.Type, s.Target.Span())
		}
	} else if vs != nil && vs.st != stInit {
		// field assignment on uninitialized or moved storage
		if vs.st == stMoved {
			f.errorf("OWN_USE_AFTER_MOVE", s.Target.Span(), "%s was moved", root.Name)
			f.finish(st, s)
			return st
		}
		if root.Conv == ast.ConvOut && target.path[0].kind == peField && len(target.path) == 1 {
			if vs.fields == nil {
				vs.fields = map[string]bool{}
			}
			if vs.fields[target.path[0].name] {
				// Only definite replacements are unconditional drops.
				f.c.info.AssignDrop[s] = true
			}
			if vs.ownsField(target.path[0].name) {
				f.dropAccess(st, valueType(f.c.info.Types[s.Target]), s.Target.Span())
			}
			t := f.tick()
			f.accs = append(f.accs, &access{pl: *target, kind: accEdit, start: t, end: t, pos: s.Target.Span()})
			vs.fields[target.path[0].name] = true
			vs.storeOutputField(root, target.path[0].name)
			vs.st = stPartial
			if f.allFieldsInit(root, vs) {
				vs.st = stInit
				vs.outputs = nil
				vs.fields = nil
				vs.invalid = false
			}
			f.finish(st, s)
			return st
		}
		f.errorf("INIT_FIELD_OF_UNINITIALIZED", s.Target.Span(), "field of %s assigned before %s is initialized", root.Name, root.Name)
		f.finish(st, s)
		st.vars[root] = &varState{st: stInit} // recover: suppress cascading reads
		return st
	}
	if target.perm != ast.ConvEdit && !f.interiorEscalation(target) {
		f.errorf("ACC_PERMISSION_ESCALATION", s.Target.Span(), "assignment through a view binding")
	}
	if len(target.path) > 0 {
		// a field or an element of an initialized value: the store
		// replaces the value it holds
		f.c.info.AssignDrop[s] = true
		f.dropAccess(st, valueType(f.c.info.Types[s.Target]), s.Target.Span())
	}
	t := f.tick()
	f.accs = append(f.accs, &access{pl: *target, kind: accEdit, start: t, end: t, pos: s.Target.Span()})
	f.finish(st, s)
	return st
}

func (f *fn) allFieldsInit(root *resolve.Symbol, vs *varState) bool {
	n, ok := root.Type.(*resolve.Named)
	if !ok {
		return true
	}
	for _, fl := range n.Decl.Fields {
		if !vs.fields[fl.Name] {
			return false
		}
	}
	return true
}

func (f *fn) with(st *flow, s *ast.With) *flow {
	r := f.expr(st, s.Subject)
	if r != nil && r.owned && r.ownedRoot != nil {
		// block owns the value: consume it now
		t := f.tick()
		f.accs = append(f.accs, &access{pl: place{root: r.ownedRoot}, kind: accConsume, start: t, end: t, pos: s.Subject.Span()})
		f.markMoved(st, r.ownedRoot, s.Subject.Span())
	}
	if r != nil {
		// A slice of a temporary or a named constant can have no local
		// place to freeze. Its binding still ends on every exit from with.
		if _, ok := r.t.(*resolve.Access); ok || s.BorrowPlace {
			r.isAccess = true
		} else if f.c.info.Decls[s] != nil {
			// Resolution permits a single non-access binding only for a
			// whole move-only value. This includes constants constructed
			// at use and variants with no payload and no constructor call.
			r.owned = true
		}
		f.closeAccess(r)
	}
	f.finish(st, s)
	sc := f.pushScope(s)
	sc.release, sc.releasePos = f.releaseAccs(s.Subject), s.Subject.Span()
	// Bindings
	single := f.c.info.Decls[s]
	if r != nil && (r.isAccess || r.owned) {
		if r.isAccess && r.pl.root != nil {
			// freeze the underlying place for the block
			if r.acc == nil {
				kind := accView // a provided field opens no access of its own
				if single != nil && single.Conv == ast.ConvEdit {
					kind = accEdit
				}
				f.noteGlobal(r.pl, kind, s.Subject.Span(), "")
			}
			f.encl = append(f.encl, &access{pl: r.pl, kind: accFreeze, start: 0, end: forever, pos: s.Subject.Span(), release: r.release, cursorView: f.c.info.CursorViews[s], readOnly: !f.bindsEdit(s)})
		}
		if single != nil {
			f.bindAccess(single, r)
			sc.bindings = append(sc.bindings, single)
			if n, ok := single.Type.(*resolve.Named); ok && r.owned && n.Decl.Name == "Scope" && n.Decl.Module == "core" {
				sc.scopeSym = single
				if call := unwrapCall(s.Subject); call == nil || !isCoreMethod(f.c.info.Calls[call], "thread", "scope") {
					// Workers can have started before the block.
					f.leaveTypes(st, s, single, s.Subject.Span(), nil)
				}
			}
			if call, ok := s.Subject.(*ast.CallExpr); ok && isCoreMethod(f.c.info.Calls[call], "Mutex", "lock") {
				if f.guards == nil {
					f.guards = map[*resolve.Symbol]bool{}
				}
				f.guards[single] = true
			}
		}
		for i := range s.NamePos {
			if sym := f.c.info.Decls[&s.NamePos[i]]; sym != nil {
				f.bindAccess(sym, r)
				sc.bindings = append(sc.bindings, sym)
			}
		}
	}
	if r != nil && r.owned {
		f.c.info.OwnedSubject[s] = true
	}
	firstJump := len(f.loopExits)
	out := f.block(st, s.Body)
	f.endBindings(out, []*bindScope{sc})
	out.endWith(sc, r)
	for _, jump := range f.loopExits[firstJump:] {
		jump.st.endWith(sc, r)
		if sc.scopeSym != nil {
			jump.st.handles.forget(sc.scopeSym)
		}
	}
	if !out.dead {
		f.c.info.Drops[s] = f.exitSyms(out, len(f.scopes)-1)
	}
	if sc.scopeSym != nil {
		out.handles.forget(sc.scopeSym)
	}
	f.popScope()
	return out
}

// bindsEdit reports whether a with gives write access to its subject.
func (f *fn) bindsEdit(s *ast.With) bool {
	if sym := f.c.info.Decls[s]; sym != nil && sym.Conv == ast.ConvEdit {
		return true
	}
	for i := range s.NamePos {
		if sym := f.c.info.Decls[&s.NamePos[i]]; sym != nil && sym.Conv == ast.ConvEdit {
			return true
		}
	}
	return false
}

// bindAccess records that binding sym derives from r's place (for the
// spawn root-scope rule and for permission checks).
func (f *fn) bindAccess(sym *resolve.Symbol, r *result) {
	if f.bindRoots == nil {
		f.bindRoots = map[*resolve.Symbol]*result{}
	}
	f.bindRoots[sym] = r
}

func (f *fn) match(st *flow, s *ast.Match) *flow {
	prior := f.beforeSpawn(st, s.Subject)
	r := f.handledUse(st, s.Subject)
	if r != nil && r.owned && r.ownedRoot != nil {
		t := f.tick()
		f.accs = append(f.accs, &access{pl: place{root: r.ownedRoot}, kind: accConsume, start: t, end: t, pos: s.Subject.Span()})
		f.markMoved(st, r.ownedRoot, s.Subject.Span())
	} else if s.Move && r != nil && !r.owned {
		// `match move x`: the match consumes the whole owned variable
		// (Rule 5.3.1); borrowed places, accesses, fields and closure
		// captures cannot be moved out of.
		if r.pl.root != nil && !r.isAccess {
			f.consumePlace(st, r, s.Subject.Span())
		} else if r.isAccess {
			f.errorf("OWN_PARTIAL_MOVE", s.Subject.Span(), "cannot move out of an access; use take or replace")
		}
	}
	if r != nil && r.isAccess {
		f.closeAccess(r)
	}
	if r != nil && (r.owned || s.Move) {
		for _, arm := range s.Arms {
			if arm.Wild {
				f.dropFrom(nil, nil, s.Subject, r.t, arm.Pos)
				break
			}
		}
	}
	f.finish(st, s)
	f.noteMatch(s, r)
	sc := f.pushScope(s)
	sc.release, sc.releasePos = f.releaseAccs(s.Subject), s.Subject.Span()
	if r != nil && r.owned {
		f.c.info.OwnedSubject[s] = true
	}
	outputs := f.c.info.OutputArgs(s.Subject)
	seenOk, seenErr := false, false
	var results []*flow
	for _, arm := range s.Arms {
		armSt := st.clone()
		if arm.Variant == "Err" {
			armSt = f.failing(armSt, &prior, s.Subject)
			armSt.handles.settle(f.spawnOf(s.Subject))
		}
		// After an explicit Err, a wildcard is the success arm for both
		// spawn arguments and fallible output initialization.
		success := arm.Variant == "Ok" || arm.Wild && seenErr
		if success {
			f.joinedByWorker(armSt, s.Subject)
		} else if arm.Wild {
			f.failedArgs(armSt, s.Subject)
		}
		if r != nil && (r.owned || s.Move) {
			f.dropUnbound(armSt, s.Subject, r.t, arm)
		}
		if len(outputs) != 0 {
			if arm.Wild && seenOk == seenErr {
				f.errorf("INIT_OUT_RESULT_UNHANDLED", arm.Pos, "wildcard arm matches both Ok and Err of a fallible out call")
			}
			for _, sym := range outputs {
				v := armSt.get(sym)
				v.fields = nil
				v.outputs = nil
				v.st = stUninit
				if success {
					v.st = stInit
				}
			}
		}
		seenOk = seenOk || arm.Variant == "Ok"
		seenErr = seenErr || arm.Variant == "Err"
		armScope := f.pushScope(arm)
		// The subject is frozen in an arm that holds an access binding, and
		// only there: an arm that binds nothing, or only Copy values it
		// reads (copied when the arm is entered), leaves it free
		// (specs/match-bindings M6). The freeze ends with the arm's scope.
		if r != nil && r.pl.root != nil && !s.Move {
			if frozen, note := armFreeze(f.c.info, arm); frozen {
				f.encl = append(f.encl, &access{pl: r.pl, kind: accFreeze, start: 0, end: forever, pos: s.Subject.Span(), note: note, readOnly: !armEdits(f.c.info, arm)})
			}
		}
		for i := range arm.BindPos {
			if sym := f.c.info.Decls[&arm.BindPos[i]]; sym != nil {
				if sym.Kind == resolve.SymLocal {
					armSt.vars[sym] = &varState{st: stInit}
					armScope.owned = append(armScope.owned, sym)
				} else {
					armScope.bindings = append(armScope.bindings, sym)
					if r != nil {
						f.bindAccess(sym, r)
					}
				}
			}
		}
		end := f.block(armSt, arm.Body)
		if !end.dead {
			f.c.info.Drops[arm] = f.exitSyms(end, len(f.scopes)-1)
		}
		f.popScope()
		results = append(results, end)
	}
	out := f.join(results, s.Pos)
	if !out.dead {
		f.exitSyms(out, len(f.scopes)-1)
	}
	f.popScope()
	f.endBindings(out, []*bindScope{sc})
	return out
}

// armFreeze reports whether a match arm holds an access binding, which
// keeps the subject frozen for the arm. When every such binding is a Copy
// binding that the arm made an edit by writing it, the freeze exists only
// because of those writes, and note points at the first of them in the
// source (specs/match-bindings M7).
func armFreeze(info *resolve.Info, arm *ast.Arm) (frozen bool, note *diag.Related) {
	var first *resolve.Symbol
	onlyWritten := true
	for i := range arm.BindPos {
		sym := info.Decls[&arm.BindPos[i]]
		if sym == nil || sym.Kind != resolve.SymAccess {
			continue
		}
		frozen = true
		if sym.EditUse == nil {
			onlyWritten = false
		} else if first == nil || sym.EditUse.Start < first.EditUse.Start {
			first = sym
		}
	}
	if frozen && onlyWritten && first != nil {
		note = &diag.Related{
			Label: fmt.Sprintf("the arm writes %s here, which makes %s an edit of the matched place", first.Name, first.Name),
			Start: first.EditUse.Start, End: first.EditUse.End,
		}
	}
	return frozen, note
}

func (f *fn) forStmt(st *flow, s *ast.For) *flow {
	if b := s.Cursor(); b != nil {
		return f.block(st, b) // a cursor-protocol for, desugared by the resolver
	}
	var r *result
	if _, isRange := s.Iter.(*ast.RangeExpr); isRange {
		rg := s.Iter.(*ast.RangeExpr)
		f.consumeValue(st, rg.Lo)
		f.consumeValue(st, rg.Hi)
	} else {
		r = f.temporary(st, s.Iter)
	}
	sym := f.c.info.Decls[s]
	view := false
	if r != nil && r.isAccess {
		f.closeAccess(r)
	} else if r != nil && r.pl.root != nil {
		// A plain place has no access until the loop traverses it. Check
		// this use against enclosing bindings and live workers. Only
		// identical field paths can share a read-only loop's freeze.
		kind := accView
		if sym != nil && sym.Conv == ast.ConvEdit {
			kind = accEdit
		}
		view = kind == accView && !slices.ContainsFunc(r.pl.path, func(e pathElem) bool { return e.kind != peField })
		t := f.tick()
		f.accs = append(f.accs, &access{pl: r.pl, kind: kind, start: t, end: t, pos: s.Iter.Span(), sequenceView: view})
	}
	f.finish(st, s)
	// The sequence is released once, after the loop.
	seq := f.pushScope(s)
	seq.release, seq.releasePos = f.releaseAccs(s.Iter), s.Iter.Span()
	sc := f.pushScope(s)
	sc.isLoop = true
	if r != nil && r.pl.root != nil {
		f.encl = append(f.encl, &access{pl: r.pl, kind: accFreeze, start: 0, end: forever, pos: s.Iter.Span(), sequenceView: view, readOnly: sym == nil || sym.Conv != ast.ConvEdit})
	}
	isym := f.c.info.Decls[s.IndexKey()] // the index of `for i, x in xs`
	out := f.loopBody(st, func(in *flow) *flow {
		b := in.clone()
		if isym != nil {
			b.vars[isym] = &varState{st: stInit}
			sc.owned = append(sc.owned, isym)
		}
		if sym != nil {
			if sym.Kind == resolve.SymLocal {
				b.vars[sym] = &varState{st: stInit}
				sc.owned = append(sc.owned, sym)
			} else {
				sc.bindings = append(sc.bindings, sym)
				if r != nil {
					f.bindAccess(sym, r)
				}
			}
		}
		end := f.block(b, s.Body)
		if !end.dead {
			f.c.info.Drops[s] = f.exitSyms(end, len(f.scopes)-1)
		}
		return end
	}, s.Pos)
	f.popScope()
	f.popScope()
	f.endBindings(out, []*bindScope{seq})
	return out
}

func (f *fn) loop(st *flow, cond ast.Expr, body *ast.Block, pos ast.Pos) *flow {
	f.consumeValue(st, cond)
	f.finish(st, body)
	reeval := func(back *flow) {
		// the condition is evaluated again on every back edge
		f.accs = f.accs[:0]
		f.consumeValue(back, cond)
		f.finish(back, body)
	}
	sc := f.pushScope(body)
	sc.isLoop = true
	out := f.loopBodyWith(st, func(in *flow) *flow { return f.block(in, body) }, reeval, pos, resolve.AlwaysTrue(cond))
	f.popScope()
	return out
}

// loopBody checks a loop body once from the entry state and requires the
// state at the back edge to agree with the entry state for variables declared
// outside the loop (spec §5.1: static moved-ness).
func (f *fn) loopBody(entry *flow, body func(*flow) *flow, pos ast.Pos) *flow {
	return f.loopBodyWith(entry, body, nil, pos, false)
}

// loopBodyWith is loopBody with a transfer function applied to every back
// edge (the while condition's re-evaluation) before the comparison.
func (f *fn) loopBodyWith(entry *flow, body func(*flow) *flow, backEdge func(*flow), pos ast.Pos, unconditional bool) *flow {
	// A later iteration can see a different handle at the same site.
	entry.handles.owners = nil
	for i := range entry.handles.results {
		entry.handles.results[i].holder = nil
	}
	watching, firstUse, firstEnd := f.watchLoop, len(f.loopUses), len(f.loopEnds)
	before := len(f.c.diags)
	f.watchLoop = f.hasWorkerScope()
	saved := f.loopExits
	f.loopExits = nil
	start := entry.clone()
	start.handles.dropped = nil
	end := body(start)
	backEdges := []*flow{end}
	var breaks []*flow
	for _, e := range f.loopExits {
		if e.isBreak {
			breaks = append(breaks, e.st)
		} else {
			backEdges = append(backEdges, e.st)
		}
	}
	f.loopExits = saved
	if backEdge != nil {
		for _, be := range backEdges {
			if !be.dead {
				backEdge(be)
			}
		}
	}
	out := entry.clone()
	for _, be := range backEdges {
		if be.dead {
			continue
		}
		for sym, v := range entry.vars {
			bv, ok := be.vars[sym]
			if !ok || bv.invalid || out.vars[sym].invalid {
				continue
			}
			if sym.Conv == ast.ConvOut && (v.st == stPartial || v.st == stUninit) && f.tracksDrops() {
				out.vars[sym].outputs = mergeOutputPaths(out.vars[sym], bv)
			}
			if bv.st != v.st {
				// The loop has no consistent entry state for this binding.
				// Do not diagnose it again when joining the break paths.
				out.vars[sym].invalid = true
				f.errorf("OWN_CONDITIONAL_MOVE", pos, "%s is %s at the end of the loop body but %s at loop entry", sym.Name, stateName(bv.st), stateName(v.st))
			} else if v.st == stPartial {
				// Forwarding out storage can discard the fields the next
				// iteration assumes are live, even if both states are partial.
				for field := range v.fields {
					if !bv.fields[field] {
						out.vars[sym].invalid = true
						f.errorf("OWN_CONDITIONAL_MOVE", pos, "%s must retain its initialized fields before the next iteration", sym.Name)
						break
					}
				}
			}
		}
	}
	var left handleFlow
	for _, be := range backEdges {
		if !be.dead {
			out.workers = mergeWorkers(out.workers, be.workers)
			left.merge(be.handles)
		}
	}
	carried := out.workers[len(entry.workers):]
	left.sweep(entry.handles)
	// A failing back edge (including a conflict while evaluating the
	// condition) cannot proceed to another iteration.
	if len(f.c.diags) == before {
		f.checkCarried(carried, f.loopUses[firstUse:])
		f.recheckEnds(f.loopEnds[firstEnd:], entry, &left, carried)
	}
	f.watchLoop = watching
	if !watching {
		f.loopUses = f.loopUses[:firstUse]
		f.loopEnds = f.loopEnds[:firstEnd]
	}
	// Even a literal-true loop can break on a later iteration.
	for _, exit := range breaks {
		exit.handles.carry(entry.handles, left, slices.Concat(loansSince(exit.workers, entry.workers), carried))
		exit.workers = mergeWorkers(exit.workers, carried)
	}
	out.handles.carry(entry.handles, left, carried)
	// There is no zero-iteration edge for a literal true condition.
	if unconditional {
		out.dead = true
	}
	all := append([]*flow{out}, breaks...)
	return f.join(all, pos)
}

type loopExit struct {
	st      *flow
	isBreak bool
}

func (f *fn) recordLoopExit(st *flow, s ast.Stmt) {
	_, isBreak := s.(*ast.Break)
	f.loopExits = append(f.loopExits, loopExit{st: st.clone(), isBreak: isBreak})
}

func stateName(s initState) string {
	switch s {
	case stUninit:
		return "uninitialized"
	case stInit:
		return "initialized"
	case stMoved:
		return "moved"
	}
	return "partially initialized"
}

func (f *fn) ifStmt(st *flow, s *ast.If) *flow {
	f.consumeValue(st, s.Cond)
	f.finish(st, s)
	thenSt := f.block(st.clone(), s.Then)
	var elseSt *flow
	switch e := s.Else.(type) {
	case *ast.If:
		elseSt = f.ifStmt(st.clone(), e)
	case *ast.Block:
		elseSt = f.block(st.clone(), e)
	default:
		elseSt = st.clone()
	}
	return f.join([]*flow{thenSt, elseSt}, s.Pos)
}

// join merges states at a control-flow join, reporting OWN_CONDITIONAL_MOVE
// and INIT_CONDITIONAL on disagreement for variables still in scope.
func (f *fn) join(states []*flow, pos ast.Pos) *flow {
	var live []*flow
	for _, s := range states {
		if !s.dead {
			live = append(live, s)
		}
	}
	if len(live) == 0 {
		out := newFlow()
		out.dead = true
		if len(states) > 0 {
			out = states[0].clone()
			out.dead = true
		}
		return out
	}
	out := live[0].clone()
	for _, s := range live[1:] {
		out.workers = mergeWorkers(out.workers, s.workers)
		out.handles.merge(s.handles)
		for site, owner := range out.handles.owners {
			other := s.handles.owners[site]
			if owner.root != other.root || !slices.Equal(owner.path, other.path) {
				delete(out.handles.owners, site)
			}
		}
		for sym, v := range out.vars {
			w, ok := s.vars[sym]
			if !ok {
				continue
			}
			if sym.Conv == ast.ConvOut {
				// Even after a failed read, successful exits still require
				// the fields initialized on every incoming path.
				out.vars[sym] = f.mergeOut(sym, v, w)
				out.vars[sym].invalid = v.invalid || w.invalid
				continue
			}
			if v.invalid || w.invalid {
				v.invalid = true
				continue
			}
			if v.st == w.st {
				continue
			}
			if !f.inScope(sym) {
				continue
			}
			switch {
			case v.st == stMoved && w.st == stInit || v.st == stInit && w.st == stMoved:
				f.errorf("OWN_CONDITIONAL_MOVE", pos, "%s is moved on one path but not on another; add drop(%s) on the non-moving path", sym.Name, sym.Name)
				out.vars[sym] = &varState{st: stMoved, invalid: true}
			case (v.st == stUninit || v.st == stPartial) && w.st == stInit || v.st == stInit && (w.st == stUninit || w.st == stPartial):
				f.errorf("INIT_CONDITIONAL", pos, "%s is initialized on one path but not on another", sym.Name)
				out.vars[sym] = &varState{st: stUninit, invalid: true}
			default:
				out.vars[sym] = &varState{st: stUninit}
			}
		}
	}
	return out
}

// inScope reports whether a symbol is still visible at the current point:
// its declaration order precedes the end of the current scope's last binding.
func (f *fn) inScope(sym *resolve.Symbol) bool {
	if _, isParam := f.params[sym.Name]; isParam && f.params[sym.Name] == sym {
		return true
	}
	return f.declaredAtOrAbove(sym)
}

func (f *fn) declaredAtOrAbove(sym *resolve.Symbol) bool {
	for _, s := range f.scopes {
		for _, o := range s.owned {
			if o == sym {
				return true
			}
		}
	}
	return false
}

func (f *fn) ret(st *flow, s *ast.Return) *flow {
	out := st.clone()
	out.dead = true
	defer func() {
		f.endBindings(st, f.scopes)
		f.c.info.Drops[s] = f.exitSyms(st, 0)
		f.callbackExit(st)
	}()
	if s.Value == nil {
		f.normalReturn(st, s.Pos)
		return out
	}
	isErr := f.resultConstructor(s.Value, "Err")
	if len(f.fd.Ret) >= 1 {
		if _, isAcc := f.fd.Ret[0].(*resolve.Access); isAcc || len(f.fd.Ret) > 1 {
			f.returnAccess(st, s)
			f.finish(st, s)
			f.normalReturn(st, s.Pos)
			return out
		}
	}
	f.consumeValue(st, s.Value)
	f.finish(st, s)
	if len(f.outParams) > 0 {
		if t, ok := f.c.info.Types[s.Value].(*resolve.Named); ok && t.Decl.Name == "Result" && t.Decl.Module == "core" && !f.resultConstructor(s.Value, "Ok") {
			f.failedOutputs(st, s.Pos)
		}
	}
	if !isErr {
		f.normalReturn(st, s.Pos)
	}
	return out
}

// resultConstructor reports whether e constructs a given variant of core.Result,
// using the resolver's symbol for the constructor rather than its spelling.
func (f *fn) resultConstructor(e ast.Expr, variant string) bool {
	call := unwrapCall(e)
	if call == nil {
		return false
	}
	isResult := func(sym *resolve.Symbol) bool {
		return sym != nil && sym.Kind == resolve.SymType && sym.TDecl != nil && sym.TDecl.Name == "Result" && sym.TDecl.Module == "core"
	}
	switch fn := call.Fn.(type) {
	case *ast.Ident:
		return fn.Name == variant && isResult(f.c.info.Idents[fn])
	case *ast.FieldExpr:
		if fn.Name != variant {
			return false
		}
		switch base := fn.X.(type) {
		case *ast.Ident:
			return isResult(f.c.info.Idents[base])
		case *ast.IndexExpr:
			if id, ok := base.X.(*ast.Ident); ok {
				return isResult(f.c.info.Idents[id])
			}
		}
	}
	return false
}

// returnAccess checks the elision, permission, release-escape and
// multi-access rules for a function returning accesses (spec §5.3).
func (f *fn) returnAccess(st *flow, s *ast.Return) {
	r := f.expr(st, s.Value)
	if r == nil {
		return
	}
	if !r.isAccess {
		// a place expression: an access to a local or parameter place
		if r.pl.root == nil {
			f.errorf("ACC_ESCAPE_RETURN", s.Value.Span(), "returned expression is not an access")
			return
		}
	}
	if r.isAccess && r.rawAccess && f.unsafe > 0 {
		// an access opened on raw memory (spec §6): its validity is the
		// contract's obligation, not derived from a parameter
		f.closeAccess(r)
		return
	}
	if len(f.accessParams) == 0 {
		f.errorf("ACC_ESCAPE_RETURN", s.Value.Span(), "function has no view/edit parameter to derive the returned access from")
		return
	}
	if len(f.accessParams) > 1 {
		f.errorf("ACC_AMBIGUOUS_SOURCE", s.Value.Span(), "function has %d view/edit parameters; a returned access needs exactly one source", len(f.accessParams))
		return
	}
	root := r.pl.root
	src := f.accessParams[0]
	// a binding stands for what it was bound to, through as many bindings
	// as there are: a match arm's inside a with's
	for hops := 0; root != src && root != nil && root.Kind == resolve.SymAccess && hops < 64; hops++ {
		br := f.bindRoots[root]
		if br == nil || br.pl.root == root {
			break
		}
		if br.release {
			// bound to what a releasing accessor returned (a lock's
			// guard): the access would outlive the release that the end
			// of the binding runs. (It was accepted through a with.)
			f.errorf("ACC_RELEASE_ESCAPE", s.Value.Span(), "returned access derives from %s, which carries a pending release function", rootName(root))
			return
		}
		root = br.pl.root
	}
	if root != src {
		f.errorf("ACC_ESCAPE_RETURN", s.Value.Span(), "returned access derives from %s, not from the access parameter %s", rootName(root), src.Name)
		return
	}
	if r.release {
		f.errorf("ACC_RELEASE_ESCAPE", s.Value.Span(), "returned access carries a pending release function")
	}
	wantEdit := false
	for _, rt := range f.fd.Ret {
		if a, ok := rt.(*resolve.Access); ok && a.Edit {
			wantEdit = true
		}
	}
	if wantEdit && !r.isAccess && r.pl.perm != ast.ConvEdit {
		f.errorf("ACC_PERMISSION_ESCALATION", s.Value.Span(), "returning an edit of a read-only place")
	}
	if r.isAccess {
		f.closeAccess(r)
	}
}

func rootName(s *resolve.Symbol) string {
	if s == nil {
		return "a temporary"
	}
	return s.Name
}

// mergeOut merges two states of out storage: the intersection of initialized
// fields, where stInit means every field and stUninit means none.
// INIT_OUT_NOT_SET is reported at the return (spec §5.2), not at the join.
func (f *fn) mergeOut(sym *resolve.Symbol, v, w *varState) *varState {
	if v.st == stInit && w.st == stInit {
		return &varState{st: stInit}
	}
	fieldsOf := func(x *varState) map[string]bool {
		switch x.st {
		case stInit:
			all := map[string]bool{}
			if n, ok := sym.Type.(*resolve.Named); ok {
				for _, fl := range n.Decl.Fields {
					all[fl.Name] = true
				}
			}
			return all
		case stPartial:
			return x.fields
		}
		return map[string]bool{}
	}
	a, b := fieldsOf(v), fieldsOf(w)
	merged := &varState{st: stPartial, fields: map[string]bool{}}
	for k := range a {
		if b[k] {
			merged.fields[k] = true
		}
	}
	if len(merged.fields) == 0 {
		merged.st = stUninit
	}
	if f.tracksDrops() {
		merged.outputs = mergeOutputPaths(v, w)
	}
	return merged
}
