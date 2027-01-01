package lower

import (
	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

func (fl *fnLower) block(b *ast.Block) {
	fl.pushFrame()
	for _, s := range b.Stmts {
		if fl.cur == nil {
			break
		}
		fl.stmt(s)
	}
	if fl.cur != nil {
		fl.exit(fl.l.info.Drops[b], len(fl.frames)-1)
	}
	fl.popFrame()
}

func (fl *fnLower) stmt(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.VarDecl:
		sym := fl.l.info.Decls[s]
		if sym == nil {
			return
		}
		loc := fl.local(sym)
		fl.bindSym(sym)
		if s.Init != nil {
			v := fl.value(s.Init, loc.Type)
			fl.emit(&ir.Store{Place: ir.Place{Local: loc}, Src: v})
			fl.emit(&ir.Init{Place: ir.Place{Local: loc}})
		}
	case *ast.ShortDecl:
		sym := fl.l.info.Decls[s]
		if sym == nil {
			return
		}
		loc := fl.local(sym)
		fl.bindSym(sym)
		v := fl.value(s.Value, loc.Type)
		fl.emit(&ir.Store{Place: ir.Place{Local: loc}, Src: v})
		fl.emit(&ir.Init{Place: ir.Place{Local: loc}})
	case *ast.Assign:
		fl.assign(s)
	case *ast.With:
		fl.with(s)
	case *ast.Match:
		fl.match(s)
	case *ast.For:
		fl.forStmt(s)
	case *ast.While:
		fl.whileStmt(s)
	case *ast.If:
		fl.ifStmt(s)
	case *ast.Return:
		fl.ret(s)
	case *ast.Break:
		if len(fl.loops) == 0 {
			fl.fail(s.Pos, "break outside a loop")
		}
		lp := fl.loops[len(fl.loops)-1]
		if lp.breakBlk == nil {
			lp.breakBlk = fl.newBlock("while.exit")
		}
		fl.exit(fl.l.info.Drops[s], fl.loopFrame())
		for d := fl.unsafeDepth; d > lp.unsafeDepth; d-- {
			fl.emit(&ir.UnsafeEnd{})
		}
		fl.terminate(&ir.Br{Target: lp.breakBlk})
	case *ast.Continue:
		if len(fl.loops) == 0 {
			fl.fail(s.Pos, "continue outside a loop")
		}
		lp := fl.loops[len(fl.loops)-1]
		fl.exit(fl.l.info.Drops[s], fl.loopFrame())
		for d := fl.unsafeDepth; d > lp.unsafeDepth; d-- {
			fl.emit(&ir.UnsafeEnd{})
		}
		fl.terminate(&ir.Br{Target: lp.continueBlk})
	case *ast.Unsafe:
		fl.emit(&ir.UnsafeBegin{})
		fl.unsafeDepth++
		fl.block(s.Body)
		fl.unsafeDepth--
		if fl.cur != nil {
			fl.emit(&ir.UnsafeEnd{})
		}
	case *ast.Provide:
		if b := s.Lowered(); b != nil {
			fl.block(b)
		}
	case *ast.Block:
		fl.block(s)
	case *ast.ExprStmt:
		// Expression lowering owns the trap location, including inside
		// parentheses. Only the enclosing statement ends the block.
		mark := len(fl.top().temps)
		r := fl.expr(s.X, nil)
		if fl.l.info.Terminates(s.X) {
			fl.terminate(&ir.Unreachable{})
			return
		}
		fl.discard(r)
		fl.dropExprTemps(mark)
	}
}

// discard releases a result that is not consumed: a projection is ended, an
// owned temporary is dropped.
func (fl *fnLower) discard(r operand) {
	switch {
	case r.access != nil && r.ownsAccess:
		fl.endAccess(r.access)
	case r.val != nil && r.owned && !resolve.IsCopy(r.val.Type):
		tmp := fl.newTemp(r.val.Type)
		fl.emit(&ir.Store{Place: ir.Place{Local: tmp}, Src: r.val})
		fl.emit(&ir.Init{Place: ir.Place{Local: tmp}})
		fl.emitDrop(ir.Place{Local: tmp}, tmp.Type, ast.Pos{})
	}
}

func (fl *fnLower) assign(s *ast.Assign) {
	// Spec §4 and the checker evaluate the RHS value before evaluating the
	// target place (so the value may read what the target edits, and an index
	// or call in the target sees any side effects from the RHS). Hold the
	// owned RHS value across target evaluation so `?` inside the target drops
	// it cleanly.
	v := fl.value(s.Value, fl.typeOf(s.Target))
	mark := len(fl.held)
	fl.hold(v)
	target := fl.place(s.Target)
	fl.release(mark)
	if !target.isPlace() {
		fl.fail(s.Pos, "assignment target is not a place")
	}
	// An output field may have a different previous owner on each path.
	output := ownedOutput(target.pl.Local) && (len(target.pl.Path) == 0 || len(target.pl.Path) == 1 && target.pl.Path[0].Kind == ir.PathField)
	if output {
		fl.outputPoint(outputWrite, target.pl, s.Pos)
	} else {
		for _, sym := range fl.l.info.Drops[s] {
			fl.dropSym(sym, s.Pos)
		}
	}
	if !output && fl.l.info.AssignDrop[s] {
		// Rule 5.1.9: the value is evaluated, then the previous value of
		// the place is destroyed, then the new value is stored
		tt := fl.typeOf(s.Target)
		if a, ok := tt.(*resolve.Access); ok {
			tt = a.Elem
		}
		if !resolve.IsCopy(tt) {
			fl.emitDrop(target.pl, tt, s.Pos)
		}
	}
	fl.emit(&ir.Store{Place: target.pl, Src: v})
	if target.pl.Local != nil {
		fl.emit(&ir.Init{Place: target.pl})
	}
	if target.access != nil && target.ownsAccess {
		fl.endAccess(target.access)
	}
}

func (fl *fnLower) with(s *ast.With) {
	// Materialized projections belong to the scope of their borrow.
	fr := fl.pushFrame()
	r := fl.expr(s.Subject, nil)
	var bindVals []*ir.Value
	switch {
	case r.tuple != nil:
		bindVals = r.tuple
	case r.access != nil:
		v := r.access
		if !r.ownsAccess {
			// A string literal (including an alias) has static storage.
			// Give the binding its own access to end at the scope exit.
			v = fl.newValue(r.access.Type)
			fl.emit(&ir.AccessBegin{Dst: v, Place: ir.Place{Access: r.access}, Pos: s.Subject.Span()})
		}
		bindVals = []*ir.Value{v}
	case r.isPlace():
		// a place used as a with subject: open an access on it
		v := fl.newValue(&resolve.Access{Edit: r.perm == ast.ConvEdit, Elem: fl.typeOf(s.Subject)})
		fl.emit(&ir.AccessBegin{Dst: v, Edit: r.perm == ast.ConvEdit, Place: r.pl, Pos: s.Subject.Span()})
		bindVals = []*ir.Value{v}
	default:
		// owned value: the block owns a temporary
		tmp := fl.newTemp(r.val.Type)
		fl.emit(&ir.Store{Place: ir.Place{Local: tmp}, Src: r.val})
		fl.emit(&ir.Init{Place: ir.Place{Local: tmp}})
		v := fl.newValue(&resolve.Access{Edit: true, Elem: r.val.Type})
		fl.emit(&ir.AccessBegin{Dst: v, Edit: true, Place: ir.Place{Local: tmp}, Pos: s.Subject.Span()})
		bindVals = []*ir.Value{v}
		fr.temps = append(fr.temps, tmp)
	}
	// the bindings' access values are ended by their symbols' exits; the
	// values the lowering created without a symbol end with the frame
	bound := map[*ir.Value]bool{}
	if single := fl.l.info.Decls[s]; single != nil && len(bindVals) > 0 {
		fl.accs[single] = bindVals[0]
		fl.bindSym(single)
		bound[bindVals[0]] = true
	}
	for i := range s.NamePos {
		if sym := fl.l.info.Decls[&s.NamePos[i]]; sym != nil && i < len(bindVals) {
			fl.accs[sym] = bindVals[i]
			fl.bindSym(sym)
			bound[bindVals[i]] = true
		}
	}
	for _, v := range bindVals {
		if !bound[v] {
			fr.accs = append(fr.accs, v)
		}
	}
	fl.block(s.Body)
	if fl.cur != nil {
		fl.exit(fl.l.info.Drops[s], len(fl.frames)-1)
	}
	fl.popFrame()
}

func (fl *fnLower) match(s *ast.Match) {
	mf := fl.pushFrame()
	r := fl.expr(s.Subject, nil)
	subjT := fl.typeOf(s.Subject)
	if a, ok := subjT.(*resolve.Access); ok {
		subjT = a.Elem
	}
	n, ok := subjT.(*resolve.Named)
	if !ok {
		fl.fail(s.Pos, "match subject is not a union")
	}
	var subj ir.Place
	owned := fl.l.info.OwnedSubject[s] || s.Move
	var tmp *ir.Local
	switch {
	case r.access != nil && r.pl.Access == nil:
		subj = ir.Place{Access: r.access}
	case r.isPlace():
		// also a part of what an accessor returned (get(i).field): the
		// place is the access with its path
		if owned && r.pl.Local != nil && len(r.pl.Path) == 0 {
			tmp = fl.newTemp(r.pl.Local.Type)
			mv := fl.newValue(r.pl.Local.Type)
			fl.emit(&ir.Move{Dst: mv, Src: r.pl, Pos: s.Subject.Span()})
			fl.emit(&ir.Store{Place: ir.Place{Local: tmp}, Src: mv})
			fl.emit(&ir.Init{Place: ir.Place{Local: tmp}})
			subj = ir.Place{Local: tmp}
		} else {
			subj = r.pl
		}
	default:
		// Materialization does not change the checker's ownership
		// decision. A constant can back a borrowed arm binding.
		tmp = fl.newTemp(r.val.Type)
		fl.emit(&ir.Store{Place: ir.Place{Local: tmp}, Src: r.val})
		fl.emit(&ir.Init{Place: ir.Place{Local: tmp}})
		subj = ir.Place{Local: tmp}
	}
	// An access the subject made (an accessor's result) is open for an arm
	// only while the arm has a binding that is an access into it: an arm
	// whose bindings are all copies, or that has none, leaves the matched
	// place free (Rule 5.3.1), so the access ends on entering it. One with
	// a release function is the exception: it is held for the whole match,
	// so that the release runs at one point whichever arm is taken.
	var armAcc *ir.Value
	if r.access != nil && r.ownsAccess {
		if r.release {
			mf.accs = append(mf.accs, r.access)
		} else {
			armAcc = r.access
		}
	}
	if tmp != nil && !owned {
		mf.temps = append(mf.temps, tmp)
	}
	tag := fl.newValue(&resolve.Prim{Name: "u32"})
	fl.emit(&ir.Tag{Dst: tag, Place: subj})
	join := fl.newBlock("match.join")
	sw := &ir.Switch{Tag: tag, Cases: map[int]*ir.Block{}}
	head := fl.cur
	fl.terminate(sw)
	outputs := fl.l.info.OutputArgs(s.Subject)
	seenErr := false
	joinHasPred := false
	for _, arm := range s.Arms {
		blk := fl.newBlock("arm")
		fl.cur = blk
		vd := fl.l.info.Variants[arm]
		if arm.Wild || vd == nil {
			sw.Default = blk
		} else {
			sw.Cases[vd.Index] = blk
		}
		if len(outputs) != 0 {
			// After an explicit Err, the wildcard is the success edge.
			// The checker rejects a wildcard covering both outcomes.
			if arm.Variant == "Ok" || (arm.Wild && seenErr) {
				for _, sym := range outputs {
					fl.emit(&ir.Init{Place: ir.Place{Local: fl.local(sym)}})
				}
			}
			if arm.Variant == "Err" {
				seenErr = true
			}
		}
		af := fl.pushFrame()
		holds := false
		if vd == nil && owned && tmp != nil {
			// a wildcard arm of an owned subject: nothing is bound, so the
			// whole subject is destroyed on entry
			fl.emitDrop(ir.Place{Local: tmp}, tmp.Type, arm.Pos)
		}
		if vd != nil {
			fts := resolve.VariantFieldTypes(n, vd)
			for i := range vd.Fields {
				fieldPlace := subj
				fieldPlace.Path = append(append([]ir.PathElem{}, subj.Path...), ir.PathElem{Kind: ir.PathVariant, Tag: vd.Index, Field: i, Name: vd.Name})
				var sym *resolve.Symbol
				if i < len(arm.BindPos) {
					sym = fl.l.info.Decls[&arm.BindPos[i]]
				}
				ft := fl.ty(fts[i])
				switch {
				case sym == nil:
					if owned && !resolve.IsCopy(ft) {
						fl.emitDrop(fieldPlace, ft, arm.Pos)
					}
				case sym.Kind == resolve.SymLocal:
					loc := fl.local(sym)
					fl.bindSym(sym)
					v := fl.newValue(ft)
					if resolve.IsCopy(ft) {
						fl.emit(&ir.Load{Dst: v, Place: fieldPlace, Pos: arm.BindPos[i]})
					} else {
						fl.emit(&ir.Move{Dst: v, Src: fieldPlace})
					}
					fl.emit(&ir.Store{Place: ir.Place{Local: loc}, Src: v})
					fl.emit(&ir.Init{Place: ir.Place{Local: loc}})
				default:
					v := fl.newValue(&resolve.Access{Edit: sym.Conv == ast.ConvEdit, Elem: ft})
					fl.emit(&ir.AccessBegin{Dst: v, Edit: sym.Conv == ast.ConvEdit, Place: fieldPlace, Pos: arm.BindPos[i]})
					fl.accs[sym] = v
					fl.bindSym(sym)
					holds = true
				}
			}
		}
		if armAcc != nil {
			if holds {
				af.late = append(af.late, armAcc) // after the bindings into it
			} else {
				fl.endAccess(armAcc)
			}
		}
		fl.block(arm.Body)
		if fl.cur != nil {
			fl.exit(fl.l.info.Drops[arm], len(fl.frames)-1)
			fl.terminate(&ir.Br{Target: join})
			joinHasPred = true
		}
		fl.popFrame()
	}
	if sw.Default == nil {
		dflt := fl.newBlock("match.unreachable")
		dflt.Instrs = append(dflt.Instrs, &ir.Trap{Kind: "unreachable", Pos: s.Pos})
		dflt.Term = &ir.Unreachable{}
		sw.Default = dflt
	}
	_ = head
	fl.cur = join
	if !joinHasPred {
		fl.popFrame()
		fl.terminate(&ir.Unreachable{})
		return
	}
	fl.exit(nil, len(fl.frames)-1)
	fl.popFrame()
}

func (fl *fnLower) forStmt(s *ast.For) {
	if b := s.Cursor(); b != nil {
		fl.block(b) // a cursor-protocol for, desugared by the resolver
		return
	}
	sym := fl.l.info.Decls[s]
	if rg, ok := s.Iter.(*ast.RangeExpr); ok {
		t := fl.typeOf(rg)
		lo := fl.value(rg.Lo, t)
		hi := fl.value(rg.Hi, t)
		counter := fl.newTemp(t)
		fl.emit(&ir.Store{Place: ir.Place{Local: counter}, Src: lo})
		fl.emit(&ir.Init{Place: ir.Place{Local: counter}})
		head := fl.newBlock("for.head")
		body := fl.newBlock("for.body")
		step := fl.newBlock("for.step")
		exit := fl.newBlock("for.exit")
		fl.terminate(&ir.Br{Target: head})
		fl.cur = head
		cv := fl.newValue(t)
		fl.emit(&ir.Load{Dst: cv, Place: ir.Place{Local: counter}})
		cond := fl.newValue(&resolve.Prim{Name: "bool"})
		fl.emit(&ir.Binary{Dst: cond, Op: "<", L: cv, R: hi})
		fl.terminate(&ir.CondBr{Cond: cond, Then: body, Else: exit})
		fl.cur = body
		lf := fl.pushFrame()
		lf.isLoop = true
		if sym != nil {
			loc := fl.local(sym)
			fl.bindSym(sym)
			v := fl.newValue(t)
			fl.emit(&ir.Load{Dst: v, Place: ir.Place{Local: counter}})
			fl.emit(&ir.Store{Place: ir.Place{Local: loc}, Src: v})
			fl.emit(&ir.Init{Place: ir.Place{Local: loc}})
		}
		fl.loops = append(fl.loops, &loopCtx{breakBlk: exit, continueBlk: step, unsafeDepth: fl.unsafeDepth})
		fl.block(s.Body)
		fl.loops = fl.loops[:len(fl.loops)-1]
		if fl.cur != nil {
			fl.exit(fl.l.info.Drops[s], len(fl.frames)-1)
			fl.terminate(&ir.Br{Target: step})
		}
		fl.popFrame()
		fl.cur = step
		one := fl.newValue(t)
		fl.emit(&ir.Const{Dst: one, Int: 1})
		cur := fl.newValue(t)
		fl.emit(&ir.Load{Dst: cur, Place: ir.Place{Local: counter}})
		next := fl.newValue(t)
		fl.emit(&ir.Binary{Dst: next, Op: "+", L: cur, R: one, Mode: "wrapping"})
		fl.emit(&ir.Store{Place: ir.Place{Local: counter}, Src: next})
		fl.terminate(&ir.Br{Target: head})
		fl.cur = exit
		return
	}
	// iteration over an array place or a sequence access; an array value
	// (a const, or a literal) is given a place first
	of := fl.pushFrame() // holds the sequence and its access for the loop
	r := fl.materialize(fl.expr(s.Iter, nil))
	var seq ir.Place
	var seqAccess *ir.Value
	edit := false
	switch {
	case r.access != nil:
		seqAccess = r.access
		seq = ir.Place{Access: r.access}
		// A field or index can select an array inside the access.
		// Keep the guard for cleanup, but measure and index the array.
		if r.isPlace() {
			seq = r.pl
		}
		if a, ok := r.access.Type.(*resolve.Access); ok {
			edit = a.Edit
		}
	case r.isPlace():
		// A mutable array still needs only a view when the loop reads
		// copies. An exclusive access here would reject an inner view.
		edit = r.perm == ast.ConvEdit && sym != nil && sym.Conv == ast.ConvEdit
		v := fl.newValue(&resolve.Access{Edit: edit, Seq: true, Elem: elemTypeOf(fl.typeOf(s.Iter))})
		fl.emit(&ir.AccessBegin{Dst: v, Edit: edit, Place: r.pl, Pos: s.Iter.Span()})
		seqAccess = v
		seq = ir.Place{Access: v}
		r.ownsAccess = true
	default:
		fl.fail(s.Iter.Span(), "cannot iterate over a value")
	}
	if r.ownsAccess && seqAccess != nil {
		of.accs = append(of.accs, seqAccess)
	}
	usize := &resolve.Prim{Name: "usize"}
	ln := fl.newValue(usize)
	fl.emit(&ir.Len{Dst: ln, Place: seq})
	counter := fl.newTemp(usize)
	zero := fl.newValue(usize)
	fl.emit(&ir.Const{Dst: zero})
	fl.emit(&ir.Store{Place: ir.Place{Local: counter}, Src: zero})
	fl.emit(&ir.Init{Place: ir.Place{Local: counter}})
	head := fl.newBlock("for.head")
	body := fl.newBlock("for.body")
	step := fl.newBlock("for.step")
	exit := fl.newBlock("for.exit")
	fl.terminate(&ir.Br{Target: head})
	fl.cur = head
	cv := fl.newValue(usize)
	fl.emit(&ir.Load{Dst: cv, Place: ir.Place{Local: counter}})
	cond := fl.newValue(&resolve.Prim{Name: "bool"})
	fl.emit(&ir.Binary{Dst: cond, Op: "<", L: cv, R: ln})
	fl.terminate(&ir.CondBr{Cond: cond, Then: body, Else: exit})
	fl.cur = body
	idx := fl.newValue(usize)
	fl.emit(&ir.Load{Dst: idx, Place: ir.Place{Local: counter}})
	// the loop bound proves the index in range
	fl.emit(&ir.CheckBounds{Index: idx, Len: ln, Prov: ir.Provenance{Label: "proven", ProvenBy: "loop_bound"}, Pos: s.Pos})
	elemPlace := fl.extend(operand{pl: seq}, ir.PathElem{Kind: ir.PathIndex, Index: idx}).pl
	var elemAcc *ir.Value
	lf := fl.pushFrame()
	lf.isLoop = true
	if isym := fl.l.info.Decls[s.IndexKey()]; isym != nil {
		// the index of `for i, x in xs`
		loc := fl.local(isym)
		fl.bindSym(isym)
		fl.emit(&ir.Store{Place: ir.Place{Local: loc}, Src: idx})
		fl.emit(&ir.Init{Place: ir.Place{Local: loc}})
	}
	if sym != nil {
		fl.bindSym(sym)
		et := fl.ty(sym.Type)
		if sym.Kind == resolve.SymLocal {
			loc := fl.local(sym)
			v := fl.newValue(et)
			fl.emit(&ir.Load{Dst: v, Place: elemPlace, Pos: s.VarPos})
			fl.emit(&ir.Store{Place: ir.Place{Local: loc}, Src: v})
			fl.emit(&ir.Init{Place: ir.Place{Local: loc}})
		} else {
			elemAcc = fl.newValue(&resolve.Access{Edit: edit && sym.Conv == ast.ConvEdit, Elem: et})
			fl.emit(&ir.AccessBegin{Dst: elemAcc, Edit: edit && sym.Conv == ast.ConvEdit, Place: elemPlace, Pos: s.VarPos})
			fl.accs[sym] = elemAcc
		}
	}
	fl.loops = append(fl.loops, &loopCtx{breakBlk: exit, continueBlk: step})
	fl.block(s.Body)
	fl.loops = fl.loops[:len(fl.loops)-1]
	if fl.cur != nil {
		fl.exit(fl.l.info.Drops[s], len(fl.frames)-1)
		fl.terminate(&ir.Br{Target: step})
	}
	fl.popFrame()
	fl.cur = step
	one := fl.newValue(usize)
	fl.emit(&ir.Const{Dst: one, Int: 1})
	cur := fl.newValue(usize)
	fl.emit(&ir.Load{Dst: cur, Place: ir.Place{Local: counter}})
	next := fl.newValue(usize)
	fl.emit(&ir.Binary{Dst: next, Op: "+", L: cur, R: one, Mode: "wrapping"})
	fl.emit(&ir.Store{Place: ir.Place{Local: counter}, Src: next})
	fl.terminate(&ir.Br{Target: head})
	fl.cur = exit
	fl.exit(nil, len(fl.frames)-1)
	fl.popFrame()
	_ = elemAcc
}

func elemTypeOf(t resolve.Type) resolve.Type {
	switch x := t.(type) {
	case *resolve.Array:
		return x.Elem
	case *resolve.Slice:
		return x.Elem
	case *resolve.Access:
		if x.Seq {
			return x.Elem
		}
		return elemTypeOf(x.Elem)
	}
	return t
}

// condBr branches on a condition: `a && b` tests b only when a holds,
// `a || b` only when a fails, `!a` swaps the targets, `(a)` is lowered
// as a is (specs/paren-conditions P1), and any other condition is
// evaluated to a value. Each comparison then terminates its
// own block, so the proof pass reads every operand's bound on the edge it
// establishes (specs/prove-guards/SPEC.md F2); the operands are evaluated
// in source order, each at most once, as the value lowering evaluates
// them.
func (fl *fnLower) condBr(e ast.Expr, then, els *ir.Block) {
	switch x := e.(type) {
	case *ast.Binary:
		if x.Op == "&&" || x.Op == "||" {
			rhs := fl.newBlock("cond.rhs")
			if x.Op == "&&" {
				fl.condBr(x.L, rhs, els)
			} else {
				fl.condBr(x.L, then, rhs)
			}
			fl.cur = rhs
			fl.condBr(x.R, then, els)
			return
		}
	case *ast.Unary:
		if x.Op == "!" {
			fl.condBr(x.X, els, then)
			return
		}
	case *ast.Paren:
		fl.condBr(x.X, then, els)
		return
	}
	cond := fl.value(e, &resolve.Prim{Name: "bool"})
	fl.terminate(&ir.CondBr{Cond: cond, Then: then, Else: els})
}

func (fl *fnLower) whileStmt(s *ast.While) {
	head := fl.newBlock("while.head")
	body := fl.newBlock("while.body")
	lp := &loopCtx{continueBlk: head, unsafeDepth: fl.unsafeDepth}
	fl.terminate(&ir.Br{Target: head})
	fl.cur = head
	// A literal true loop has no zero-trip path. Its first break
	// creates the exit block if there is one.
	if resolve.AlwaysTrue(s.Cond) {
		fl.terminate(&ir.Br{Target: body})
	} else {
		lp.breakBlk = fl.newBlock("while.exit")
		fl.condBr(s.Cond, body, lp.breakBlk)
	}
	fl.cur = body
	lf := fl.pushFrame()
	lf.isLoop = true
	fl.loops = append(fl.loops, lp)
	fl.block(s.Body)
	fl.loops = fl.loops[:len(fl.loops)-1]
	if fl.cur != nil {
		fl.terminate(&ir.Br{Target: head})
	}
	fl.popFrame()
	fl.cur = lp.breakBlk
}

func (fl *fnLower) ifStmt(s *ast.If) {
	then := fl.newBlock("if.then")
	join := fl.newBlock("if.join")
	els := join
	joinHasPred := s.Else == nil
	if s.Else != nil {
		els = fl.newBlock("if.else")
	}
	fl.condBr(s.Cond, then, els)
	fl.cur = then
	fl.block(s.Then)
	if fl.cur != nil {
		fl.terminate(&ir.Br{Target: join})
		joinHasPred = true
	}
	if s.Else != nil {
		fl.cur = els
		switch e := s.Else.(type) {
		case *ast.If:
			fl.ifStmt(e)
		case *ast.Block:
			fl.block(e)
		}
		if fl.cur != nil {
			fl.terminate(&ir.Br{Target: join})
			joinHasPred = true
		}
	}
	fl.cur = join
	if !joinHasPred {
		fl.terminate(&ir.Unreachable{})
	}
}

func (fl *fnLower) ret(s *ast.Return) {
	if s.Value == nil {
		fl.exit(fl.l.info.Drops[s], 0)
		fl.terminate(&ir.Ret{})
		return
	}
	// access-returning functions: the returned projection stays open across
	// the return (its AccessEnd belongs to the caller)
	if len(fl.f.Rets) > 0 {
		if _, isAcc := fl.f.Rets[0].(*resolve.Access); isAcc || len(fl.f.Rets) > 1 {
			r := fl.expr(s.Value, nil)
			var vals []*ir.Value
			switch {
			case r.tuple != nil:
				vals = r.tuple
			case r.access != nil:
				vals = []*ir.Value{r.access}
			default:
				v := fl.newValue(fl.f.Rets[0])
				fl.emit(&ir.AccessBegin{Dst: v, Edit: fl.f.Rets[0].(*resolve.Access).Edit, Place: r.pl, Pos: s.Pos})
				vals = []*ir.Value{v}
			}
			fl.exitExcept(fl.l.info.Drops[s], vals)
			fl.terminate(&ir.Ret{Vals: vals})
			return
		}
	}
	v := fl.value(s.Value, fl.f.Rets[0])
	v = fl.exitWithValue(s, v)
	fl.terminate(&ir.Ret{Vals: []*ir.Value{v}})
}

// exitExcept is exit(list, 0) that keeps the returned access values open
// (their AccessEnd belongs to the caller).
func (fl *fnLower) exitExcept(list []*resolve.Symbol, keep []*ir.Value) {
	keepSet := map[*ir.Value]bool{}
	for _, k := range keep {
		keepSet[k] = true
	}
	saved := make([][]*ir.Value, len(fl.frames))
	for i, fr := range fl.frames {
		saved[i] = fr.accs
		var accs []*ir.Value
		for _, a := range fr.accs {
			if !keepSet[a] {
				accs = append(accs, a)
			}
		}
		fr.accs = accs
	}
	fl.exit(list, 0)
	for i, fr := range fl.frames {
		fr.accs = saved[i] // other exit paths keep their obligations
	}
}
