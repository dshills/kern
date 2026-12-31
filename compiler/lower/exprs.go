package lower

import (
	"github.com/dshills/kern/compiler/layout"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// operand is the result of lowering an expression: a value, a place, an
// access value (a projection), or a tuple of accesses.
type operand struct {
	val        *ir.Value
	owned      bool // val is an owned temporary (move-only)
	pl         ir.Place
	perm       ast.Conv // strongest permission on pl
	access     *ir.Value
	ownsAccess bool // the access must be ended by the consumer
	tuple      []*ir.Value
	release    bool
}

func (o operand) isPlace() bool { return o.pl.Local != nil || o.pl.Access != nil || o.pl.Global != nil }

// value lowers e in value position: Copy places are loaded, move-only
// places are moved, projections are read (Copy) and ended.
func (fl *fnLower) value(e ast.Expr, want resolve.Type) *ir.Value {
	mark := len(fl.top().temps)
	r := fl.expr(e, want)
	v := fl.toValue(r, e)
	fl.dropExprTemps(mark)
	return v
}

// Materialized owners backing a field, index or len are needed through
// the read, including any early exit from a later operand. Once we have
// a value there is no outstanding borrow. Keeping them until block exit
// would overwrite a live owner on each trip through a loop condition.
func (fl *fnLower) dropExprTemps(mark int) {
	fr := fl.top()
	for i := len(fr.temps) - 1; i >= mark; i-- {
		tmp := fr.temps[i]
		fl.emitDrop(ir.Place{Local: tmp}, tmp.Type, ast.Pos{})
	}
	fr.temps = fr.temps[:mark]
}

func (fl *fnLower) toValue(r operand, e ast.Expr) *ir.Value {
	t := fl.typeOf(e)
	if a, ok := t.(*resolve.Access); ok {
		t = accessElem(a)
	}
	switch {
	case r.val != nil:
		return r.val
	case r.isPlace():
		// a place, possibly a path through a projection
		v := fl.newValue(t)
		if resolve.IsCopy(t) || isClosure(t) {
			// a closure parameter is read (its function and environment),
			// never moved: it is second-class and dies with its call
			fl.emit(&ir.Load{Dst: v, Place: r.pl, Pos: e.Span()})
		} else {
			fl.emit(&ir.Move{Dst: v, Src: r.pl, Pos: e.Span()})
		}
		if r.access != nil && r.ownsAccess {
			fl.endAccess(r.access)
		}
		return v
	case r.access != nil:
		v := fl.newValue(t)
		fl.emit(&ir.Load{Dst: v, Place: ir.Place{Access: r.access}, Pos: e.Span()})
		if r.ownsAccess {
			fl.endAccess(r.access)
		}
		return v
	}
	fl.fail(e.Span(), "expression has no value")
	return nil
}

func accessElem(a *resolve.Access) resolve.Type {
	if a.Seq {
		return &resolve.Slice{Elem: a.Elem}
	}
	return a.Elem
}

// place lowers a place expression.
func (fl *fnLower) place(e ast.Expr) operand {
	r := fl.expr(e, nil)
	if r.access != nil && !r.isPlace() {
		return operand{pl: ir.Place{Access: r.access}, perm: permOf(r.access), access: r.access, ownsAccess: r.ownsAccess}
	}
	return r
}

func permOf(v *ir.Value) ast.Conv {
	if a, ok := v.Type.(*resolve.Access); ok && a.Edit {
		return ast.ConvEdit
	}
	return ast.ConvView
}

func (fl *fnLower) constInt(t resolve.Type, n uint64) *ir.Value {
	v := fl.newValue(t)
	fl.emit(&ir.Const{Dst: v, Int: n})
	return v
}

// expr lowers an expression.
func (fl *fnLower) expr(e ast.Expr, want resolve.Type) operand {
	t := fl.typeOf(e)
	switch x := e.(type) {
	case *ast.Paren:
		return fl.expr(x.X, want)
	case *ast.IntLit:
		v := fl.newValue(t)
		if resolve.IsFloat(t) {
			fl.emit(&ir.Const{Dst: v, Float: resolve.IntegerFloat(x, t)})
		} else {
			fl.emit(&ir.Const{Dst: v, Int: x.Value, Neg: x.Neg})
		}
		return operand{val: v}
	case *ast.FloatLit:
		v := fl.newValue(t)
		fl.emit(&ir.Const{Dst: v, Float: x.Value})
		return operand{val: v}
	case *ast.BoolLit:
		v := fl.newValue(t)
		fl.emit(&ir.Const{Dst: v, Bool: x.Value})
		return operand{val: v}
	case *ast.UnitLit:
		v := fl.newValue(t)
		fl.emit(&ir.Const{Dst: v, Unit: true})
		return operand{val: v}
	case *ast.StringLit:
		v := fl.newValue(t)
		fl.emit(&ir.Const{Dst: v, Bytes: []byte(x.Value)})
		return operand{access: v, ownsAccess: false}
	case *ast.Ident:
		return fl.ident(x)
	case *ast.ClosureExpr:
		return fl.closure(x)
	case *ast.FieldExpr:
		if sym := fl.l.info.CapFields[x]; sym != nil {
			return fl.identSym(sym, sym.Name, x.Pos, t)
		}
		if k := fl.l.info.ImportedConsts[x]; k != nil {
			return fl.constant(k, t)
		}
		return fl.field(x)
	case *ast.IndexExpr:
		// a generic function as a value, f[T]: a reference to that instance,
		// its arguments read in this function's own instance
		if inst, ok := fl.l.info.FuncInsts[x]; ok {
			id, _ := x.X.(*ast.Ident)
			if sym := fl.l.info.Idents[id]; id != nil && sym != nil && sym.Kind == resolve.SymFunc {
				subst := make(map[string]resolve.Type, len(inst))
				for name, arg := range inst {
					subst[name] = fl.ty(arg)
				}
				v := fl.newValue(t)
				fl.emit(&ir.FuncRef{Dst: v, Name: fl.l.request(sym.Func, subst, fl.file), Pos: x.Pos})
				return operand{val: v}
			}
		}
		if field, ok := x.X.(*ast.FieldExpr); ok {
			if sf := fl.l.info.StaticFuncs[field]; sf != nil {
				return fl.memberValue(sf, t, x.Pos)
			}
		}
		return fl.index(x)
	case *ast.SliceExpr:
		return fl.slice(x)
	case *ast.CallExpr:
		return fl.call(x, want)
	case *ast.Binary:
		return fl.binary(x)
	case *ast.Unary:
		xv := fl.value(x.X, t)
		v := fl.newValue(t)
		if x.Op == "-" {
			if resolve.IsInteger(t) {
				zero := fl.constInt(t, 0)
				fl.emit(&ir.CheckOverflow{Op: "-", L: zero, R: xv, Type: t.String(), Prov: ir.RuntimeChecked, Pos: x.Pos})
			}
			fl.emit(&ir.Unary{Dst: v, Op: "neg", X: xv})
		} else {
			fl.emit(&ir.Unary{Dst: v, Op: "!", X: xv})
		}
		return operand{val: v}
	case *ast.Try:
		return fl.try(x)
	case *ast.Move:
		sym := fl.consumed(x)
		if sym == nil {
			fl.fail(x.Pos, "move of unknown %s", x.Name)
		}
		v := fl.newValue(t)
		fl.emit(&ir.Move{Dst: v, Src: ir.Place{Local: fl.local(sym)}, Pos: x.Pos})
		return operand{val: v, owned: true}
	case *ast.Copy:
		fl.requireDeepCopy(t, x.Pos)
		r := fl.place(x.X)
		if r.val != nil {
			if resolve.IsCopy(t) {
				return r
			}
			// A temporary owner lives just through this copy.
			r.pl = ir.Place{Local: fl.newTemp(t)}
			fl.emit(&ir.Store{Place: r.pl, Src: r.val})
			fl.emit(&ir.Init{Place: r.pl})
		}
		v := fl.copyPlace(r.pl, t, x.Pos)
		if r.val != nil {
			fl.emitDrop(r.pl, t, x.Pos)
		}
		if r.access != nil && r.ownsAccess {
			fl.endAccess(r.access)
		}
		return operand{val: v, owned: !resolve.IsCopy(t)}
	case *ast.Take:
		r := fl.place(x.Place)
		v := fl.newValue(t)
		fl.emit(&ir.Move{Dst: v, Src: r.pl, Pos: x.Pos})
		fl.emit(&ir.Store{Place: r.pl, Src: fl.defaultValue(t, x.Pos)})
		if r.access != nil && r.ownsAccess {
			fl.endAccess(r.access)
		}
		return operand{val: v, owned: true}
	case *ast.Replace:
		nv := fl.value(x.Value, t)
		mark := len(fl.held)
		fl.hold(nv)
		r := fl.place(x.Place)
		fl.release(mark)
		v := fl.newValue(t)
		fl.emit(&ir.Move{Dst: v, Src: r.pl, Pos: x.Pos})
		fl.emit(&ir.Store{Place: r.pl, Src: nv})
		if r.access != nil && r.ownsAccess {
			fl.endAccess(r.access)
		}
		return operand{val: v, owned: true}
	case *ast.Drop:
		sym := fl.consumed(x)
		if sym != nil {
			loc := fl.local(sym)
			fl.emitDrop(ir.Place{Local: loc}, loc.Type, x.Pos)
		}
		v := fl.newValue(&resolve.Unit{})
		fl.emit(&ir.Const{Dst: v, Unit: true})
		return operand{val: v}
	case *ast.TrapExpr:
		fl.emit(&ir.Trap{Kind: "explicit", Pos: x.Pos})
		v := fl.newValue(&resolve.Unit{})
		fl.emit(&ir.Const{Dst: v, Unit: true})
		return operand{val: v}
	case *ast.ConvExpr:
		xv := fl.value(x.X, nil)
		v := fl.newValue(t)
		if !x.Truncate {
			fl.emit(&ir.CheckConv{X: xv, To: x.To, Prov: ir.RuntimeChecked, Pos: x.Pos})
		}
		fl.emit(&ir.Conv{Dst: v, To: x.To, X: xv, Truncate: x.Truncate})
		return operand{val: v}
	case *ast.ArrayLit:
		arr := t.(*resolve.Array)
		var elems []*ir.Value
		mark := len(fl.held)
		for _, el := range x.Elems {
			ev := fl.value(el, arr.Elem)
			fl.hold(ev)
			elems = append(elems, ev)
		}
		fl.release(mark)
		v := fl.newValue(t)
		fl.emit(&ir.MakeArray{Dst: v, Elems: elems})
		return operand{val: v, owned: true}
	case *ast.StructLit:
		n, ok := t.(*resolve.Named)
		if !ok {
			fl.fail(x.Pos, "struct literal of non-struct")
		}
		byName := map[string]*ir.Value{}
		mark := len(fl.held)
		for _, fi := range x.Fields {
			_, ft := resolve.FieldType(n, fi.Name)
			fv := fl.value(fi.Value, fl.ty(ft))
			fl.hold(fv)
			byName[fi.Name] = fv
		}
		fl.release(mark)
		var fields []*ir.Value
		for _, fd := range n.Decl.Fields {
			fields = append(fields, byName[fd.Name])
		}
		v := fl.newValue(t)
		fl.emit(&ir.MakeStruct{Dst: v, Fields: fields})
		return operand{val: v, owned: !resolve.IsCopy(t)}
	case *ast.TypeArgExpr:
		fl.fail(x.Pos, "type in expression position")
	case *ast.RangeExpr:
		fl.fail(x.Pos, "range outside for")
	}
	fl.fail(e.Span(), "unsupported expression %T", e)
	return operand{}
}

// defaultValue yields the declared default of a type for take (spec §5.1):
// the zero value for zeroable types, None for Option, and the clone-free
// empty value for library containers.
func (fl *fnLower) defaultValue(t resolve.Type, pos ast.Pos) *ir.Value {
	v := fl.newValue(t)
	switch resolve.DefaultForTake(t) {
	case resolve.TakeZero:
		fl.emit(&ir.Zero{Dst: v})
	case resolve.TakeNone:
		fl.emit(&ir.MakeUnion{Dst: v, Tag: 1})
	case resolve.TakeEmptyVec:
		n := t.(*resolve.Named)
		fl.emit(&ir.Call{Dsts: []*ir.Value{v}, Callee: fl.l.request(n.Decl.Methods["new"], typeArgs(n), fl.file), Pos: pos, TypeArgs: n.Args})
	default:
		panic(lowerError{code: "CONSTRAINT_UNSATISFIED", file: fl.file, pos: pos, msg: "type " + t.String() + " has no default for take, use replace with an explicit value"})
	}
	return v
}

// consumed returns the variable a `move x` or `drop(x)` expression names,
// through the identifier the resolver made for it. (It was found by
// scanning every identifier of the program for the expression's position
// and name, which two files of one module can share: the lowering then
// took whichever the map's order gave, and failed on the other file's.)
func (fl *fnLower) consumed(x ast.Expr) *resolve.Symbol {
	if id := fl.l.info.Consumed[x]; id != nil {
		return fl.l.info.Idents[id]
	}
	return nil
}

func (fl *fnLower) ident(x *ast.Ident) operand {
	sym := fl.l.info.Idents[x]
	t := fl.typeOf(x)
	if sym == nil {
		fl.fail(x.Pos, "unresolved identifier %s", x.Name)
	}
	return fl.identSym(sym, x.Name, x.Pos, t)
}

func (fl *fnLower) identSym(sym *resolve.Symbol, name string, pos ast.Pos, t resolve.Type) operand {
	switch sym.Kind {
	case resolve.SymLocal, resolve.SymParam:
		if acc, ok := fl.accs[sym]; ok {
			return operand{pl: ir.Place{Access: acc}, perm: permOf(acc)}
		}
		perm := ast.ConvEdit
		return operand{pl: ir.Place{Local: fl.local(sym)}, perm: perm}
	case resolve.SymAccess:
		acc := fl.accs[sym]
		if acc == nil {
			fl.fail(pos, "binding %s has no access value", sym.Name)
		}
		return operand{pl: ir.Place{Access: acc}, perm: permOf(acc)}
	case resolve.SymConst:
		return fl.constant(sym.Const, t)
	case resolve.SymGlobal:
		g := fl.l.global(sym.Global)
		if fl.l.incremental {
			fl.l.readValue(g.Name, g)
		}
		return operand{pl: ir.Place{Global: g}, perm: ast.ConvEdit}
	case resolve.SymFunc:
		v := fl.newValue(t)
		fl.emit(&ir.FuncRef{Dst: v, Name: fl.l.request(sym.Func, nil, fl.file), Pos: pos})
		return operand{val: v}
	case resolve.SymType:
		// a bare variant without payload (e.g. None resolved through bareVariant)
		if n, ok := t.(*resolve.Named); ok && n.Decl.Kind == resolve.KindUnion {
			for _, vd := range n.Decl.Variants {
				if vd.Name == name {
					v := fl.newValue(t)
					fl.emit(&ir.MakeUnion{Dst: v, Tag: vd.Index})
					return operand{val: v, owned: !resolve.IsCopy(t)}
				}
			}
		}
	}
	fl.fail(pos, "identifier %s is not a value", name)
	return operand{}
}

func (fl *fnLower) memberValue(sf *resolve.StaticFunc, t resolve.Type, pos ast.Pos) operand {
	sub := make(map[string]resolve.Type, len(sf.Subst))
	for k, a := range sf.Subst {
		sub[k] = fl.ty(a)
	}
	v := fl.newValue(t)
	fl.emit(&ir.FuncRef{Dst: v, Name: fl.l.request(sf.Func, sub, fl.file), Pos: pos})
	return operand{val: v}
}

func (fl *fnLower) field(x *ast.FieldExpr) operand {
	t := fl.typeOf(x)
	// payload-free variant through a type: Option[u64].None
	if n, ok := t.(*resolve.Named); ok && n.Decl.Kind == resolve.KindUnion && fl.l.info.Fields[x] == nil {
		if _, isType := fl.l.info.Types[x.X]; !isType || fl.isTypeExpr(x.X) {
			for _, vd := range n.Decl.Variants {
				if vd.Name == x.Name {
					v := fl.newValue(t)
					fl.emit(&ir.MakeUnion{Dst: v, Tag: vd.Index})
					return operand{val: v, owned: !resolve.IsCopy(t)}
				}
			}
		}
	}
	if fl.l.info.Fields[x] == nil {
		if sf := fl.l.info.StaticFuncs[x]; sf != nil {
			return fl.memberValue(sf, t, x.Pos)
		}
		fl.fail(x.Pos, "unsupported field expression %s", x.Name)
	}
	base := fl.expr(x.X, nil)
	bt := fl.typeOf(x.X)
	if a, ok := bt.(*resolve.Access); ok {
		bt = a.Elem
	}
	n, ok := bt.(*resolve.Named)
	if !ok {
		fl.fail(x.Pos, "field of non-struct")
	}
	idx := fieldIndex(n, x.Name)
	el := ir.PathElem{Kind: ir.PathField, Field: idx, Name: x.Name}
	return fl.extend(base, el)
}

// isTypeExpr reports whether e denotes a type (resolved as SymType).
func (fl *fnLower) isTypeExpr(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		s := fl.l.info.Idents[x]
		return s != nil && s.Kind == resolve.SymType
	case *ast.IndexExpr:
		return fl.isTypeExpr(x.X)
	}
	return false
}

// extend appends a path element to a place or projection operand.
func (fl *fnLower) extend(base operand, el ir.PathElem) operand {
	switch {
	case base.isPlace():
		np := base.pl
		np.Path = append(append([]ir.PathElem{}, base.pl.Path...), el)
		return operand{pl: np, perm: base.perm, access: base.access, ownsAccess: base.ownsAccess, release: base.release}
	case base.access != nil:
		return operand{pl: ir.Place{Access: base.access, Path: []ir.PathElem{el}}, perm: permOf(base.access), access: base.access, ownsAccess: base.ownsAccess, release: base.release}
	}
	if base.val != nil {
		return fl.extend(fl.materialize(base), el)
	}
	fl.fail(ast.Pos{}, "field of a non-place")
	return operand{}
}

// materialize gives a temporary value a place, so that it can be projected,
// indexed, sliced, measured or iterated like a variable. A module-level
// const is lowered as its initializer at every use (ident), so an array or
// struct const is such a value; so is any array or struct literal used
// directly. Place and access operands are returned unchanged.
func (fl *fnLower) materialize(base operand) operand {
	if base.val == nil || base.isPlace() || base.access != nil {
		return base
	}
	tmp := fl.newTemp(base.val.Type)
	fl.emit(&ir.Store{Place: ir.Place{Local: tmp}, Src: base.val})
	fl.emit(&ir.Init{Place: ir.Place{Local: tmp}})
	if !resolve.IsCopy(base.val.Type) {
		fl.top().temps = append(fl.top().temps, tmp)
	}
	return operand{pl: ir.Place{Local: tmp}, perm: ast.ConvEdit}
}

func (fl *fnLower) index(x *ast.IndexExpr) operand {
	base := fl.materialize(fl.expr(x.X, nil))
	usize := &resolve.Prim{Name: "usize"}
	pending := len(fl.pendingAccs)
	if base.access != nil && base.ownsAccess {
		fl.pendingAccs = append(fl.pendingAccs, base.access)
	}
	idx := fl.value(x.Args[0], usize)
	fl.pendingAccs = fl.pendingAccs[:pending]
	var seq ir.Place
	switch {
	case base.isPlace():
		seq = base.pl
	case base.access != nil:
		seq = ir.Place{Access: base.access}
	default:
		fl.fail(x.Pos, "index of a non-place")
	}
	ln := fl.newValue(usize)
	fl.emit(&ir.Len{Dst: ln, Place: seq})
	fl.emit(&ir.CheckBounds{Index: idx, Len: ln, Prov: ir.RuntimeChecked, Pos: x.Pos})
	return fl.extend(base, ir.PathElem{Kind: ir.PathIndex, Index: idx})
}

func (fl *fnLower) slice(x *ast.SliceExpr) operand {
	base := fl.materialize(fl.expr(x.X, nil))
	usize := &resolve.Prim{Name: "usize"}
	var seq ir.Place
	perm := base.perm
	switch {
	case base.isPlace():
		seq = base.pl
	case base.access != nil:
		seq = ir.Place{Access: base.access}
		perm = permOf(base.access)
	default:
		fl.fail(x.Pos, "slice of a non-place")
	}
	ln := fl.newValue(usize)
	fl.emit(&ir.Len{Dst: ln, Place: seq})
	pending := len(fl.pendingAccs)
	if base.access != nil && base.ownsAccess {
		fl.pendingAccs = append(fl.pendingAccs, base.access)
	}
	var lo, hi *ir.Value
	if x.Lo != nil {
		lo = fl.value(x.Lo, usize)
	} else {
		lo = fl.constInt(usize, 0)
	}
	if x.Hi != nil {
		hi = fl.value(x.Hi, usize)
	} else {
		hi = ln
	}
	fl.pendingAccs = fl.pendingAccs[:pending]
	fl.emit(&ir.CheckBounds{Lo: lo, Hi: hi, Len: ln, Prov: ir.RuntimeChecked, Pos: x.Pos})
	t := fl.typeOf(x)
	// A by-value parameter can occupy a writable slot but yield a view.
	// Conversely, a closure may capture a mutable array read-only.
	// A slice must respect both the expression and its actual base.
	if a, ok := t.(*resolve.Access); ok && a.Edit && perm != ast.ConvEdit {
		t = &resolve.Access{Seq: a.Seq, Elem: a.Elem}
	}
	v := fl.newValue(t)
	np := seq
	np.Path = append(append([]ir.PathElem{}, seq.Path...), ir.PathElem{Kind: ir.PathSlice, Lo: lo, Hi: hi})
	fl.emit(&ir.AccessBegin{Dst: v, Edit: permOf(v) == ast.ConvEdit, Place: np, Pos: x.Pos})
	if base.access != nil && base.ownsAccess {
		// Keep any release hook (and chained parent accesses) or tied
		// temporaries alive until this sub-slice ends, while ending a
		// release-free parent access immediately so returning the sub-slice
		// does not leave the parent open across return.
		if _, hasRel := fl.relOf[base.access]; hasRel || len(fl.after[base.access]) > 0 {
			fl.endAfter(v, []*ir.Value{base.access})
		} else {
			fl.emit(&ir.AccessEnd{Access: base.access})
			fl.tie(v, fl.tied[base.access])
		}
	}
	return operand{access: v, ownsAccess: true}
}

func (fl *fnLower) binary(x *ast.Binary) operand {
	t := fl.typeOf(x)
	if x.Op == "&&" || x.Op == "||" {
		boolT := &resolve.Prim{Name: "bool"}
		res := fl.newTemp(boolT)
		l := fl.value(x.L, boolT)
		fl.emit(&ir.Store{Place: ir.Place{Local: res}, Src: l})
		fl.emit(&ir.Init{Place: ir.Place{Local: res}})
		rhs := fl.newBlock("sc.rhs")
		join := fl.newBlock("sc.join")
		if x.Op == "&&" {
			fl.terminate(&ir.CondBr{Cond: l, Then: rhs, Else: join})
		} else {
			fl.terminate(&ir.CondBr{Cond: l, Then: join, Else: rhs})
		}
		fl.cur = rhs
		r := fl.value(x.R, boolT)
		fl.emit(&ir.Store{Place: ir.Place{Local: res}, Src: r})
		fl.terminate(&ir.Br{Target: join})
		fl.cur = join
		v := fl.newValue(boolT)
		fl.emit(&ir.Load{Dst: v, Place: ir.Place{Local: res}})
		return operand{val: v}
	}
	lt := fl.typeOf(x.L)
	if a, ok := lt.(*resolve.Access); ok {
		lt = accessElem(a)
	}
	l := fl.value(x.L, lt)
	r := fl.value(x.R, lt)
	v := fl.newValue(t)
	switch x.Op {
	case "+", "-", "*", "/", "%", "<<":
		if resolve.IsInteger(lt) {
			fl.emit(&ir.CheckOverflow{Op: x.Op, L: l, R: r, Type: lt.String(), Prov: ir.RuntimeChecked, Pos: x.Pos})
		}
	case ">>":
		if resolve.IsInteger(lt) {
			fl.emit(&ir.CheckOverflow{Op: x.Op, L: l, R: r, Type: lt.String(), Prov: ir.RuntimeChecked, Pos: x.Pos})
		}
	}
	fl.emit(&ir.Binary{Dst: v, Op: x.Op, L: l, R: r})
	return operand{val: v}
}

// try lowers `x?`: on Err the function returns Err(e) after running the
// error-path drops; on Ok the payload is the value.
func (fl *fnLower) try(x *ast.Try) operand {
	rt := fl.typeOf(x.X)
	if a, ok := rt.(*resolve.Access); ok {
		rt = accessElem(a)
	}
	n, ok := rt.(*resolve.Named)
	if !ok {
		fl.fail(x.Pos, "? on non-Result")
	}
	rv := fl.value(x.X, rt)
	tmp := fl.newTemp(rt)
	fl.emit(&ir.Store{Place: ir.Place{Local: tmp}, Src: rv})
	fl.emit(&ir.Init{Place: ir.Place{Local: tmp}})
	tag := fl.newValue(&resolve.Prim{Name: "u32"})
	fl.emit(&ir.Tag{Dst: tag, Place: ir.Place{Local: tmp}})
	okBlk := fl.newBlock("try.ok")
	errBlk := fl.newBlock("try.err")
	fl.terminate(&ir.Switch{Tag: tag, Cases: map[int]*ir.Block{0: okBlk, 1: errBlk}, Default: errBlk})
	// error path
	fl.cur = errBlk
	errT := fl.ty(n.Args[1])
	ev := fl.newValue(errT)
	fl.emit(&ir.Move{Dst: ev, Src: ir.Place{Local: tmp, Path: []ir.PathElem{{Kind: ir.PathVariant, Tag: 1, Field: 0, Name: "Err"}}}})
	// the accesses that enclosing calls opened for their earlier
	// arguments end here, newest first, before anything they reach into
	// is destroyed (the ok path goes on to the calls, which end them)
	for i := len(fl.pendingAccs) - 1; i >= 0; i-- {
		fl.endAccess(fl.pendingAccs[i])
	}
	// and the values those expressions had already evaluated are
	// destroyed: nothing will consume them
	fl.dropHeld()
	fl.exit(fl.l.info.Drops[x], 0)
	fl.outputPoint(outputFail, ir.Place{}, x.Pos)
	retT := fl.f.Rets[0]
	rv2 := fl.newValue(retT)
	fl.emit(&ir.MakeUnion{Dst: rv2, Tag: 1, Fields: []*ir.Value{ev}})
	fl.terminate(&ir.Ret{Vals: []*ir.Value{rv2}})
	// ok path
	fl.cur = okBlk
	okT := fl.ty(n.Args[0])
	v := fl.newValue(okT)
	fl.emit(&ir.Move{Dst: v, Src: ir.Place{Local: tmp, Path: []ir.PathElem{{Kind: ir.PathVariant, Tag: 0, Field: 0, Name: "Ok"}}}})
	for _, sym := range fl.l.info.OutputArgs(x.X) {
		fl.emit(&ir.Init{Place: ir.Place{Local: fl.local(sym)}})
	}
	return operand{val: v, owned: !resolve.IsCopy(okT)}
}

// ---- calls ----

func (fl *fnLower) call(x *ast.CallExpr, want resolve.Type) operand {
	info := fl.l.info.Calls[x]
	t := fl.typeOf(x)
	if info == nil {
		fl.fail(x.Pos, "unresolved call")
	}
	if resolve.CopiesElement(info.Fn) {
		fl.requireDeepCopy(fl.ty(info.TypeArgs["T"]), x.Pos)
	}
	switch info.Intrinsic {
	case "simd_reduce_add":
		vt := fl.ty(info.TypeArgs["T"])
		v := fl.newValue(t)
		fl.emit(&ir.Call{Dsts: []*ir.Value{v}, Intrinsic: "simd_reduce_add", Args: []*ir.Value{fl.value(x.Args[0].X, vt)}, Pos: x.Pos, TypeArgs: []resolve.Type{vt}})
		return operand{val: v}
	case "len":
		base := fl.materialize(fl.expr(x.Args[0].X, nil))
		var seq ir.Place
		switch {
		case base.isPlace():
			seq = base.pl
		case base.access != nil:
			seq = ir.Place{Access: base.access}
		default:
			fl.fail(x.Pos, "len of a non-place")
		}
		v := fl.newValue(t)
		fl.emit(&ir.Len{Dst: v, Place: seq})
		if base.access != nil && base.ownsAccess {
			fl.endAccess(base.access)
		}
		return operand{val: v}
	case "thread.spawn", "scope.spawn":
		return fl.spawn(x, info, t)
	}
	// the §4.1 wrapping forms are binary operations in wrapping mode
	if info.Fn != nil && info.Fn.Module == "core" && info.Fn.Receiver == nil {
		if op, ok := map[string]string{"wrapping_add": "+", "wrapping_sub": "-", "wrapping_mul": "*", "wrapping_shl": "<<", "wrapping_shr": ">>"}[info.Fn.Name]; ok {
			l := fl.value(x.Args[0].X, t)
			rt := t
			if op == "<<" || op == ">>" {
				rt = &resolve.Prim{Name: "u32"} // the count; wrapping mode masks it to width - 1
			}
			r := fl.value(x.Args[1].X, rt)
			v := fl.newValue(t)
			fl.emit(&ir.Binary{Dst: v, Op: op, L: l, R: r, Mode: "wrapping"})
			return operand{val: v}
		}
		if info.Fn.Name == "wrapping_neg" {
			xv := fl.value(x.Args[0].X, t)
			v := fl.newValue(t)
			fl.emit(&ir.Unary{Dst: v, Op: "neg", X: xv}) // negation without the overflow check wraps
			return operand{val: v}
		}
	}
	// the bit-count and float operations are unary operations on the operand's type
	if info.Fn != nil && info.Fn.Module == "core" && info.Fn.Receiver == nil {
		if op, ok := map[string]string{"count_trailing_zeros": "ctz", "count_leading_zeros": "clz", "count_ones": "popcount", "sqrt": "sqrt"}[info.Fn.Name]; ok {
			xv := fl.value(x.Args[0].X, fl.typeOf(x.Args[0].X))
			v := fl.newValue(t)
			fl.emit(&ir.Unary{Dst: v, Op: op, X: xv})
			return operand{val: v}
		}
	}
	// load_be[T] and load_le[T] are one bounds check on the last byte read,
	// then an intrinsic call the backends turn into one wide load
	if info.Fn != nil && info.Fn.Module == "core" && info.Fn.Receiver == nil && (info.Fn.Name == "load_be" || info.Fn.Name == "load_le") {
		return fl.loadWide(x, info.Fn.Name, t)
	}
	// store_be[T] and store_le[T] are the same check, then one wide store
	if info.Fn != nil && info.Fn.Module == "core" && info.Fn.Receiver == nil && (info.Fn.Name == "store_be" || info.Fn.Name == "store_le") {
		return fl.storeWide(x, info.Fn.Name, fl.ty(info.TypeArgs["T"]))
	}
	// zero[T]() is the Zero instruction
	if info.Fn != nil && info.Fn.Module == "core" && info.Fn.Name == "zero" && info.Fn.Receiver == nil {
		// Copy parameters can become function values after substitution.
		// The bound has already excluded every type that is not Copy.
		if !resolve.IsZeroable(t) {
			panic(lowerError{code: "CONSTRAINT_UNSATISFIED", file: fl.file, pos: x.Pos, msg: resolve.ZeroFuncMessage(t)})
		}
		v := fl.newValue(t)
		fl.emit(&ir.Zero{Dst: v})
		return operand{val: v}
	}
	// trap_kind(kind) is the Trap instruction with a literal kind
	if info.Fn != nil && info.Fn.Module == "core" && info.Fn.Name == "trap_kind" && info.Fn.Receiver == nil {
		fl.emit(&ir.Trap{Kind: fl.trapKindArg(x), Pos: x.Pos})
		v := fl.newValue(&resolve.Unit{})
		fl.emit(&ir.Const{Dst: v, Unit: true})
		return operand{val: v}
	}
	// variant constructor
	if info.Fn == nil && len(info.Params) == 0 && info.Intrinsic == "" {
		if n, ok := t.(*resolve.Named); ok && n.Decl.Kind == resolve.KindUnion {
			return fl.variantCtor(x, n)
		}
	}
	var args []*ir.Value
	var argAccs []*ir.Value
	// an access opened for one argument is open while the later arguments
	// are evaluated: a `?` among them ends it on its error path
	pending := len(fl.pendingAccs)
	mark := len(fl.held)
	opened := func(accs ...*ir.Value) {
		argAccs = append(argAccs, accs...)
		fl.pendingAccs = append(fl.pendingAccs, accs...)
	}
	var callTemps []*ir.Local // temporaries this call viewed that have destructors
	var argExprs []*ast.Arg
	if info.Method {
		recv := x.Selector().X
		argExprs = append(argExprs, &ast.Arg{Pos: recv.Span(), X: recv})
	}
	argExprs = append(argExprs, x.Args...)
	argExprs = append(argExprs, info.ExtraArgs...)
	var fnVal *ir.Value
	if info.Fn == nil {
		fnVal = fl.value(x.Fn, nil)
	}
	var outLocals []*ir.Local
	// two-phase edit arguments the checker relied on begin their access
	// after the other arguments (Rule 5.4.3, specs/two-phase-edit)
	type deferred struct {
		output bool
		acc    *ir.Value
		pl     ir.Place
		pos    ast.Pos
	}
	var late []deferred
	for i, a := range argExprs {
		if i >= len(info.Params) {
			break
		}
		p := info.Params[i]
		pt := fl.ty(p.Type)
		switch p.Conv {
		case ast.ConvView, ast.ConvEdit:
			r := fl.expr(a.X, nil)
			var acc *ir.Value
			switch {
			case r.access != nil && !r.isPlace() && seqOfArray(pt, r.access.Type):
				// an array an accessor returned, for a sequence parameter:
				// an access to its elements made from the accessor's, as
				// for an array place (the accessor's own is to the array,
				// which is not what the callee is passed)
				if r.ownsAccess {
					opened(r.access) // the parent ends after its child
				}
				acc = fl.newValue(pt)
				fl.emit(&ir.AccessBegin{Dst: acc, Edit: p.Conv == ast.ConvEdit, Place: ir.Place{Access: r.access}, Pos: a.Pos})
				opened(acc)
			case r.access != nil && !r.isPlace():
				acc = r.access
				if r.ownsAccess {
					opened(acc)
				}
			case fl.l.info.TwoPhase[resolve.TwoPhaseArg{Call: x, Arg: i}]:
				// the checker records only a field path, which lowers to a
				// place with no access of its own to end
				if !r.isPlace() || p.Conv != ast.ConvEdit || r.access != nil && r.ownsAccess {
					fl.fail(a.Pos, "two-phase argument is not a plain place")
				}
				acc = fl.newValue(pt)
				late = append(late, deferred{acc: acc, pl: r.pl, pos: a.Pos})
			case r.isPlace():
				if r.access != nil && r.ownsAccess {
					opened(r.access) // the parent ends after its child
				}
				acc = fl.newValue(pt)
				fl.emit(&ir.AccessBegin{Dst: acc, Edit: p.Conv == ast.ConvEdit, Place: r.pl, Pos: a.Pos})
				opened(acc)
			default:
				// a temporary value viewed: materialize it; one that is
				// not Copy is destroyed when the call returns, or when the
				// access the call returns ends (below)
				tmp := fl.newTemp(r.val.Type)
				fl.emit(&ir.Store{Place: ir.Place{Local: tmp}, Src: r.val})
				fl.emit(&ir.Init{Place: ir.Place{Local: tmp}})
				if !resolve.IsCopy(r.val.Type) {
					callTemps = append(callTemps, tmp)
					fl.holdTemp(tmp)
				}
				acc = fl.newValue(pt)
				fl.emit(&ir.AccessBegin{Dst: acc, Edit: p.Conv == ast.ConvEdit, Place: ir.Place{Local: tmp}, Pos: a.Pos})
				opened(acc)
			}
			args = append(args, acc)
		case ast.ConvOut:
			id := a.X.(*ast.Ident)
			sym := fl.l.info.Idents[id]
			loc := fl.local(sym)
			acc := fl.newValue(&resolve.Access{Edit: true, Elem: loc.Type})
			pl := ir.Place{Local: loc}
			if ownedOutput(loc) {
				// Evaluate all arguments before retiring earlier partial writes.
				late = append(late, deferred{acc: acc, pl: pl, pos: a.Pos, output: true})
			} else {
				fl.emit(&ir.AccessBegin{Dst: acc, Edit: true, Place: pl, Pos: a.Pos})
				opened(acc)
			}
			args = append(args, acc)
			outLocals = append(outLocals, loc)
		default:
			n := len(fl.closureAccs)
			av := fl.value(a.X, pt)
			fl.hold(av)
			args = append(args, av)
			// a closure argument's capture accesses end with the call
			opened(fl.closureAccs[n:]...)
			fl.closureAccs = fl.closureAccs[:n]
		}
	}
	fl.pendingAccs = fl.pendingAccs[:pending] // every argument is evaluated: the call's own path ends them
	fl.release(mark)                          // and the call has the values
	// the two-phase accesses begin here, after every argument: no `?` can
	// come between them and the call, so they are never pending
	for _, d := range late {
		if d.output {
			fl.outputPoint(outputForward, d.pl, d.pos)
		}
		fl.emit(&ir.AccessBegin{Dst: d.acc, Edit: true, Place: d.pl, Pos: d.pos})
		argAccs = append(argAccs, d.acc)
	}
	var dsts []*ir.Value
	for _, rt := range info.Ret {
		dsts = append(dsts, fl.newValue(fl.ty(rt)))
	}
	callee := ""
	intrinsic := ""
	fn := info.Fn
	var sub map[string]resolve.Type
	if fn != nil {
		sub = fl.callSubst(info)
		if fn.Iface != nil {
			// a call through an interface constraint: the receiver's type is
			// known here, so the call goes to its implementing method
			fn, sub = fl.dispatch(fn, info, x.Pos)
		}
		callee = fl.l.request(fn, sub, fl.file)
		if fn.Intrinsic {
			intrinsic = intrinsicName(fn)
		}
	}
	rel := ""
	if fn != nil && fn.Release != "" {
		var relFn *resolve.FuncDecl
		if fn.Receiver != nil {
			relFn = fn.Receiver.Methods[fn.Release]
		}
		if relFn == nil {
			if mod := fl.l.prog.Modules[fn.Module]; mod != nil {
				relFn = mod.Funcs[fn.Release]
			}
		}
		if relFn != nil {
			rel = fl.l.request(relFn, sub, fl.file)
			if relFn.Intrinsic {
				rel = intrinsicName(relFn)
			}
		}
	}
	var targs []resolve.Type
	if fn != nil {
		for _, tp := range fn.OwnerParams {
			targs = append(targs, sub[tp.Name])
		}
		for _, tp := range fn.TypeParams {
			targs = append(targs, sub[tp.Name])
		}
	}
	fl.emit(&ir.Call{Dsts: dsts, Callee: callee, Fn: fnVal, Args: args, Intrinsic: intrinsic, Pos: x.Pos, Release: rel, TypeArgs: targs})
	// infallible out calls initialize their storage
	isResult := false
	if n, ok := t.(*resolve.Named); ok && n.Decl.Name == "Result" && n.Decl.Module == "core" {
		isResult = true
	}
	for _, loc := range outLocals {
		if !isResult {
			fl.emit(&ir.Init{Place: ir.Place{Local: loc}})
		}
	}
	// result projections stay open; argument accesses end now
	retIsAccess := false
	for _, d := range dsts {
		if _, ok := d.Type.(*resolve.Access); ok {
			retIsAccess = true
		}
	}
	// A temporary this call viewed, and one an argument access is derived
	// from (`make().as_view()` passed on), dies with the call unless the
	// call returns an access, which may be derived from it: then it lives
	// as long as that access (the first of a tuple, which ends last).
	// An argument access that came with a release function is released
	// here too, when the call that consumed it has returned (Rule 5.3.5),
	// unless the call returns an access: that one may be derived from it,
	// and the release waits for it. (Until 2026-11-10 an access passed as
	// an argument ended without its release function: `bump(m.lock())`
	// left the Mutex locked.)
	var released []*ir.Value // oldest first
	for i := len(argAccs) - 1; i >= 0; i-- {
		acc := argAccs[i]
		if !retIsAccess {
			fl.endAccess(acc)
			continue
		}
		if _, ok := fl.relOf[acc]; ok || len(fl.after[acc]) > 0 {
			released = append([]*ir.Value{acc}, released...)
			continue
		}
		fl.emit(&ir.AccessEnd{Access: acc})
		callTemps = append(callTemps, fl.tied[acc]...)
	}
	if retIsAccess {
		fl.endAfter(dsts[0], released)
		fl.tie(dsts[0], callTemps)
	} else {
		for i := len(callTemps) - 1; i >= 0; i-- {
			fl.emitDrop(ir.Place{Local: callTemps[i]}, callTemps[i].Type, x.Pos)
		}
	}
	if retIsAccess {
		if len(dsts) > 1 {
			if rel != "" {
				fl.relOf[dsts[0]] = releaseInfo{fn: rel, recv: args[0]}
			}
			return operand{tuple: dsts}
		}
		if rel != "" {
			fl.relOf[dsts[0]] = releaseInfo{fn: rel, recv: args[0]}
		}
		return operand{access: dsts[0], ownsAccess: true, release: rel != ""}
	}
	if len(dsts) == 0 {
		v := fl.newValue(&resolve.Unit{})
		fl.emit(&ir.Const{Dst: v, Unit: true})
		return operand{val: v}
	}
	return operand{val: dsts[0], owned: !resolve.IsCopy(dsts[0].Type)}
}

// callSubst builds the substitution for a callee instantiation: the call's
// inferred type arguments, themselves substituted by the caller's.
// dispatch resolves a call to an interface method signature im, made
// through a constraint on a type parameter, to the implementing method of
// the receiver's type under this instantiation (Self), with that method's
// owner parameters bound to the type's arguments and its own parameters to
// the call's.
func (fl *fnLower) dispatch(im *resolve.FuncDecl, info *resolve.CallInfo, pos ast.Pos) (*resolve.FuncDecl, map[string]resolve.Type) {
	self := fl.ty(info.TypeArgs["Self"])
	var td *resolve.TypeDecl
	var args []resolve.Type
	switch t := self.(type) {
	case *resolve.Named:
		td, args = t.Decl, t.Args
	case *resolve.Prim:
		td = fl.l.prog.Core.Types["prim_"+t.Name]
	}
	if td == nil || td.Methods[im.Name] == nil {
		fl.fail(pos, "%s has no implementation of %s.%s", self, im.Iface.Name, im.Name)
	}
	impl := td.Methods[im.Name]
	sub := map[string]resolve.Type{}
	for i, tp := range impl.OwnerParams {
		if i < len(args) {
			sub[tp.Name] = args[i]
		}
	}
	// the method's own type parameters correspond by position to the
	// signature's (their names may differ)
	for i, tp := range impl.TypeParams {
		if i < len(im.TypeParams) {
			if v, ok := info.TypeArgs[im.TypeParams[i].Name]; ok {
				sub[tp.Name] = fl.ty(v)
			}
		}
	}
	return impl, sub
}

func (fl *fnLower) callSubst(info *resolve.CallInfo) map[string]resolve.Type {
	m := map[string]resolve.Type{}
	for k, v := range info.TypeArgs {
		if k == "Self" {
			continue
		}
		m[k] = fl.ty(v)
	}
	return m
}

// intrinsicName names a runtime-provided prelude function: "Type.method" or
// the bare function name.
// loadWide lowers load_be[T](p, at) and load_le[T](p, at): the view
// argument as for any view parameter, the index, a check that the last
// byte read is in range (at + size - 1, a checked addition like the
// source's own `at + k` so the proof pass reads it as base + offset), then
// the intrinsic call reading the bytes at the index.
func (fl *fnLower) loadWide(x *ast.CallExpr, name string, t resolve.Type) operand {
	v, end := fl.wideAccess(x, name, t, false)
	end()
	return operand{val: v}
}

// storeWide lowers store_be[T](p, at, v) and store_le[T](p, at, v): the
// edit argument, the index and the same last-byte check as loadWide, then
// the intrinsic call writing v's bytes at the index.
func (fl *fnLower) storeWide(x *ast.CallExpr, name string, t resolve.Type) operand {
	_, end := fl.wideAccess(x, name, t, true)
	end()
	v := fl.newValue(&resolve.Unit{})
	fl.emit(&ir.Const{Dst: v, Unit: true})
	return operand{val: v}
}

// wideAccess emits the common part of the byte-order intrinsics: the
// sequence access (a view or an edit), the index, the last-byte check and
// the call; it returns the call's result (the loaded value, or nil for a
// store) and the function that ends the accesses it opened.
func (fl *fnLower) wideAccess(x *ast.CallExpr, name string, t resolve.Type, edit bool) (*ir.Value, func()) {
	usize := &resolve.Prim{Name: "usize"}
	r := fl.expr(x.Args[0].X, nil)
	var acc *ir.Value
	var opened []*ir.Value
	pt := &resolve.Access{Seq: true, Elem: &resolve.Prim{Name: "u8"}, Edit: edit}
	// a two-phase edit argument the checker relied on (Rule 5.4.3,
	// specs/two-phase-edit): the length is read from the place itself and
	// the access begins after the value argument, at the call
	late := fl.l.info.TwoPhase[resolve.TwoPhaseArg{Call: x, Arg: 0}]
	if late && (!edit || !r.isPlace() || r.access != nil && r.ownsAccess) {
		fl.fail(x.Args[0].Pos, "two-phase argument is not a plain place")
	}
	lenOf := ir.Place{}
	switch {
	case late:
		acc = fl.newValue(pt)
		lenOf = r.pl
	case r.access != nil && !r.isPlace():
		acc = r.access
		if r.ownsAccess {
			opened = append(opened, acc)
		}
	case r.isPlace():
		if r.access != nil && r.ownsAccess {
			opened = append(opened, r.access)
		}
		acc = fl.newValue(pt)
		fl.emit(&ir.AccessBegin{Dst: acc, Edit: edit, Place: r.pl, Pos: x.Args[0].Pos})
		opened = append(opened, acc)
	default:
		tmp := fl.newTemp(r.val.Type)
		fl.emit(&ir.Store{Place: ir.Place{Local: tmp}, Src: r.val})
		fl.emit(&ir.Init{Place: ir.Place{Local: tmp}})
		acc = fl.newValue(pt)
		fl.emit(&ir.AccessBegin{Dst: acc, Edit: edit, Place: ir.Place{Local: tmp}, Pos: x.Args[0].Pos})
		opened = append(opened, acc)
	}
	pending := len(fl.pendingAccs)
	fl.pendingAccs = append(fl.pendingAccs, opened...)
	idx := fl.value(x.Args[1].X, usize)
	last := idx
	if size := layout.ForTarget(fl.l.prog.Target).Of(t).Size; size > 1 {
		k := fl.constInt(usize, uint64(size-1))
		fl.emit(&ir.CheckOverflow{Op: "+", L: idx, R: k, Type: "usize", Prov: ir.RuntimeChecked, Pos: x.Pos})
		last = fl.newValue(usize)
		fl.emit(&ir.Binary{Dst: last, Op: "+", L: idx, R: k})
	}
	ln := fl.newValue(usize)
	if !late {
		lenOf = ir.Place{Access: acc}
	}
	fl.emit(&ir.Len{Dst: ln, Place: lenOf})
	fl.emit(&ir.CheckBounds{Index: last, Len: ln, Prov: ir.RuntimeChecked, Pos: x.Pos})
	end := func() {
		for i := len(opened) - 1; i >= 0; i-- {
			fl.endAccess(opened[i]) // with its release function, if it came with one
		}
	}
	if edit {
		val := fl.value(x.Args[2].X, t)
		fl.pendingAccs = fl.pendingAccs[:pending]
		if late {
			fl.emit(&ir.AccessBegin{Dst: acc, Edit: true, Place: r.pl, Pos: x.Args[0].Pos})
			opened = append(opened, acc)
		}
		fl.emit(&ir.Call{Intrinsic: name, Args: []*ir.Value{acc, idx, val}, Pos: x.Pos, TypeArgs: []resolve.Type{t}})
		return nil, end
	}
	fl.pendingAccs = fl.pendingAccs[:pending]
	v := fl.newValue(t)
	fl.emit(&ir.Call{Dsts: []*ir.Value{v}, Intrinsic: name, Args: []*ir.Value{acc, idx}, Pos: x.Pos, TypeArgs: []resolve.Type{t}})
	return v, end
}

func intrinsicName(fd *resolve.FuncDecl) string {
	if fd.Receiver != nil {
		return fd.Receiver.Name + "." + fd.Name
	}
	return fd.Name
}

func (fl *fnLower) variantCtor(x *ast.CallExpr, n *resolve.Named) operand {
	var name string
	switch fn := x.Fn.(type) {
	case *ast.Ident:
		name = fn.Name
	case *ast.FieldExpr:
		name = fn.Name
	}
	var vd *resolve.VariantDecl
	for _, v := range n.Decl.Variants {
		if v.Name == name {
			vd = v
		}
	}
	if vd == nil {
		fl.fail(x.Pos, "unknown variant %s", name)
	}
	fts := resolve.VariantFieldTypes(n, vd)
	var fields []*ir.Value
	mark := len(fl.held)
	for i, a := range x.Args {
		fv := fl.value(a.X, fl.ty(fts[i]))
		fl.hold(fv)
		fields = append(fields, fv)
	}
	fl.release(mark)
	v := fl.newValue(n)
	fl.emit(&ir.MakeUnion{Dst: v, Tag: vd.Index, Fields: fields})
	return operand{val: v, owned: !resolve.IsCopy(n)}
}

func (fl *fnLower) spawn(x *ast.CallExpr, info *resolve.CallInfo, t resolve.Type) operand {
	fnVal := fl.value(x.Args[0].X, nil)
	args := []*ir.Value{fnVal}
	var recvAcc *ir.Value
	pending := len(fl.pendingAccs)
	heldMark := len(fl.held)
	scopeFrame := -1
	if info.Intrinsic == "scope.spawn" {
		recvExpr := x.Fn.(*ast.FieldExpr).X
		if id, ok := recvExpr.(*ast.Ident); ok {
			if sym := fl.l.info.Idents[id]; sym != nil {
				scopeFrame = fl.frameOf(sym)
			}
		}
		recv := fl.expr(recvExpr, nil)
		if recv.isPlace() {
			recvAcc = fl.newValue(&resolve.Access{Edit: true, Elem: fl.typeOf(recvExpr)})
			fl.emit(&ir.AccessBegin{Dst: recvAcc, Edit: true, Place: recv.pl, Pos: x.Pos})
		} else {
			recvAcc = recv.access
		}
		if recvAcc != nil {
			fl.pendingAccs = append(fl.pendingAccs, recvAcc)
		}
		args = append(args, recvAcc)
	}
	var spawned []*ir.Value
	// owned arguments with a destructor, kept in temporaries so that a
	// failed spawn can destroy them (Rule 5.5.3: on Err, own arguments have
	// been destroyed); on success the new thread owns them
	var owned []*ir.Local
	for i, a := range x.Args[1:] {
		if i+1 >= len(info.Params) {
			break
		}
		p := info.Params[i+1]
		switch p.Conv {
		case ast.ConvView, ast.ConvEdit:
			r := fl.expr(a.X, nil)
			var acc *ir.Value
			if r.access != nil && !r.isPlace() {
				acc = r.access
			} else {
				acc = fl.newValue(fl.ty(p.Type))
				fl.emit(&ir.AccessBegin{Dst: acc, Edit: p.Conv == ast.ConvEdit, Place: r.pl, Pos: a.Pos})
			}
			args = append(args, acc)
			spawned = append(spawned, acc)
			fl.pendingAccs = append(fl.pendingAccs, acc)
		default:
			pt := fl.ty(p.Type)
			av := fl.value(a.X, pt)
			args = append(args, av)
			if !resolve.IsCopy(pt) && !isClosure(pt) {
				tmp := fl.newTemp(pt)
				fl.emit(&ir.Store{Place: ir.Place{Local: tmp}, Src: av})
				fl.emit(&ir.Init{Place: ir.Place{Local: tmp}})
				owned = append(owned, tmp)
				fl.holdTemp(tmp)
			}
		}
	}
	fl.pendingAccs = fl.pendingAccs[:pending]
	fl.release(heldMark)
	v := fl.newValue(t)
	fl.emit(&ir.Call{Dsts: []*ir.Value{v}, Intrinsic: info.Intrinsic, Args: args, Pos: x.Pos})
	if len(owned) > 0 {
		// Result[_, SpawnErr]: tag 1 is Err, and no thread exists
		res := fl.newTemp(t)
		fl.emit(&ir.Store{Place: ir.Place{Local: res}, Src: v})
		fl.emit(&ir.Init{Place: ir.Place{Local: res}})
		tag := fl.newValue(&resolve.Prim{Name: "u32"})
		fl.emit(&ir.Tag{Dst: tag, Place: ir.Place{Local: res}})
		failed := fl.newBlock("spawn.failed")
		join := fl.newBlock("spawn.join")
		fl.terminate(&ir.Switch{Tag: tag, Cases: map[int]*ir.Block{0: join, 1: failed}, Default: join})
		fl.cur = failed
		for _, tmp := range owned {
			fl.emitDrop(ir.Place{Local: tmp}, tmp.Type, x.Pos)
		}
		fl.terminate(&ir.Br{Target: join})
		fl.cur = join
		v = fl.newValue(t)
		fl.emit(&ir.Move{Dst: v, Src: ir.Place{Local: res}})
	}
	if recvAcc != nil && info.Intrinsic == "scope.spawn" {
		fl.emit(&ir.AccessEnd{Access: recvAcc})
	}
	// scoped accesses stay open until the scope block ends (after the join).
	// A spawn in a block nested inside the scope's (an if, a loop body) runs
	// on some paths only, and an access ended at the scope's exits would be
	// ended on paths that never opened it; it is ended at its own block's
	// exits instead, which every path through the spawn reaches. That is
	// bookkeeping: an access without a release does nothing when it ends,
	// and the checker keeps the argument borrowed until the scope joins. An
	// access with a release must end after the join, at the scope's exits,
	// which a nested spawn cannot reach on every path: that is reported
	// rather than lowered to invalid IR (none reaches a spawn today: the
	// checker rejects a lock guard as an argument).
	if scopeFrame >= 0 {
		inner := len(fl.frames) - 1
		for _, acc := range spawned {
			at := scopeFrame
			if inner > scopeFrame {
				if _, rel := fl.relOf[acc]; rel || len(fl.after[acc]) > 0 {
					fl.fail(x.Pos, "a scoped spawn argument with a release must be spawned in the scope's own block, not in a block nested inside it")
				}
				at = inner
			}
			fl.frames[at].late = append(fl.frames[at].late, acc)
		}
	} else {
		for _, acc := range spawned {
			fl.endAccess(acc)
		}
	}
	return operand{val: v, owned: true}
}

var _ = strings.HasPrefix

// trapKindArg reads the literal TrapKind variant passed to trap_kind: a bare
// variant (`bounds`) or a qualified one (`TrapKind.bounds`), checked against
// the resolver's symbol rather than its spelling.
func (fl *fnLower) trapKindArg(x *ast.CallExpr) string {
	isTrapKind := func(id *ast.Ident) bool {
		sym := fl.l.info.Idents[id]
		return sym != nil && sym.Kind == resolve.SymType && sym.TDecl != nil && sym.TDecl.Module == "core" && sym.TDecl.Name == "TrapKind"
	}
	if len(x.Args) == 1 {
		switch a := x.Args[0].X.(type) {
		case *ast.Ident:
			if isTrapKind(a) {
				return a.Name
			}
		case *ast.FieldExpr:
			if id, ok := a.X.(*ast.Ident); ok && isTrapKind(id) {
				return a.Name
			}
		}
	}
	fl.fail(x.Pos, "trap_kind requires a literal trap kind")
	return ""
}

// A generic body may have been resolved before the concrete type was
// known. Reject unsupported owners before emitting any storage loads.
func (fl *fnLower) requireDeepCopy(t resolve.Type, pos ast.Pos) {
	if !resolve.CanDeepCopy(t) {
		panic(lowerError{code: "CONSTRAINT_UNSATISFIED", file: fl.file, pos: pos, msg: t.String() + " does not support a deep copy"})
	}
}

// copyPlace keeps a single evaluation of the source. A whole-record
// clone would duplicate the backing pointers of nested Vec and Box
// fields. Project each field and use the same explicit copy as at top level.
func (fl *fnLower) copyPlace(src ir.Place, t resolve.Type, pos ast.Pos) *ir.Value {
	v := fl.newValue(t)
	if resolve.IsCopy(t) {
		fl.emit(&ir.Load{Dst: v, Place: src, Pos: pos})
		return v
	}
	if a, ok := t.(*resolve.Array); ok {
		fl.copyArray(v, src, a, pos)
		return v
	}
	if n, ok := t.(*resolve.Named); ok && n.Decl.Kind == resolve.KindUnion && !layout.Opaque(n) {
		// Only the active payload is initialized. Reconstruct it in its own
		// block, then move out of the common destination at the join.
		dst := ir.Place{Local: fl.newTemp(t)}
		tag := fl.newValue(&resolve.Prim{Name: "u32"})
		fl.emit(&ir.Tag{Dst: tag, Place: src})
		join := fl.newBlock("copy.join")
		bad := fl.newBlock("copy.unreachable")
		bad.Instrs = append(bad.Instrs, &ir.Trap{Kind: "unreachable", Pos: pos})
		bad.Term = &ir.Unreachable{}
		sw := &ir.Switch{Tag: tag, Cases: map[int]*ir.Block{}, Default: bad}
		fl.terminate(sw)
		for _, variant := range n.Decl.Variants {
			fl.cur = fl.newBlock("copy.variant")
			sw.Cases[variant.Index] = fl.cur
			fields := make([]*ir.Value, len(variant.Fields))
			for i, ft := range resolve.VariantFieldTypes(n, variant) {
				field := fl.extend(operand{pl: src}, ir.PathElem{Kind: ir.PathVariant, Tag: variant.Index, Field: i, Name: variant.Name})
				fields[i] = fl.copyPlace(field.pl, ft, pos)
			}
			value := fl.newValue(t)
			fl.emit(&ir.MakeUnion{Dst: value, Tag: variant.Index, Fields: fields})
			fl.emit(&ir.Store{Place: dst, Src: value})
			fl.emit(&ir.Init{Place: dst})
			fl.terminate(&ir.Br{Target: join})
		}
		fl.cur = join
		fl.emit(&ir.Move{Dst: v, Src: dst})
		return v
	}
	if n, ok := t.(*resolve.Named); ok && n.Decl.Kind == resolve.KindStruct && !n.Decl.Std && !layout.Opaque(n) {
		fields := make([]*ir.Value, len(n.Decl.Fields))
		for i, f := range n.Decl.Fields {
			_, ft := resolve.FieldType(n, f.Name)
			field := fl.extend(operand{pl: src}, ir.PathElem{Kind: ir.PathField, Field: i, Name: f.Name})
			fields[i] = fl.copyPlace(field.pl, ft, pos)
		}
		fl.emit(&ir.MakeStruct{Dst: v, Fields: fields})
		return v
	}
	acc := fl.newValue(&resolve.Access{Elem: t})
	fl.emit(&ir.AccessBegin{Dst: acc, Place: src, Pos: pos})
	call := &ir.Call{Dsts: []*ir.Value{v}, Callee: fl.cloneMethod(t), Args: []*ir.Value{acc}, Pos: pos}
	if call.Callee == "" {
		// The native backend needs the concrete type to retain Shared
		// handles and reject opaque handles that cannot be cloned.
		call.Intrinsic = "clone"
		call.TypeArgs = []resolve.Type{t}
	}
	fl.emit(call)
	fl.emit(&ir.AccessEnd{Access: acc})
	return v
}

// copyArray constructs one fresh element at a time. The zeroed temporary
// only provides backing storage (including for the interpreter). No element
// can be read or dropped until all the stores complete. The synthesized loop
// has no early exits and its size is independent of the array length.
func (fl *fnLower) copyArray(v *ir.Value, src ir.Place, a *resolve.Array, pos ast.Pos) {
	dst := ir.Place{Local: fl.newTemp(a)}
	storage := fl.newValue(a)
	fl.emit(&ir.Zero{Dst: storage})
	fl.emit(&ir.Store{Place: dst, Src: storage})
	usize := &resolve.Prim{Name: "usize"}
	counter := ir.Place{Local: fl.newTemp(usize)}
	start := fl.constInt(usize, 0)
	limit := fl.constInt(usize, uint64(a.Len))
	fl.emit(&ir.Store{Place: counter, Src: start})
	fl.emit(&ir.Init{Place: counter})
	head := fl.newBlock("copy.head")
	body := fl.newBlock("copy.element")
	done := fl.newBlock("copy.done")
	fl.terminate(&ir.Br{Target: head})
	fl.cur = head
	idx := fl.newValue(usize)
	fl.emit(&ir.Load{Dst: idx, Place: counter})
	more := fl.newValue(&resolve.Prim{Name: "bool"})
	fl.emit(&ir.Binary{Dst: more, Op: "<", L: idx, R: limit})
	fl.terminate(&ir.CondBr{Cond: more, Then: body, Else: done})
	fl.cur = body
	fl.emit(&ir.CheckBounds{Index: idx, Len: limit, Prov: ir.Provenance{Label: "proven", ProvenBy: "loop_bound"}, Pos: pos})
	path := ir.PathElem{Kind: ir.PathIndex, Index: idx}
	elem := fl.copyPlace(fl.extend(operand{pl: src}, path).pl, a.Elem, pos)
	fl.emit(&ir.Store{Place: fl.extend(operand{pl: dst}, path).pl, Src: elem})
	one := fl.constInt(usize, 1)
	next := fl.newValue(usize)
	fl.emit(&ir.Binary{Dst: next, Op: "+", L: idx, R: one, Mode: "wrapping"})
	fl.emit(&ir.Store{Place: counter, Src: next})
	fl.terminate(&ir.Br{Target: head})
	fl.cur = done
	fl.emit(&ir.Init{Place: dst})
	fl.emit(&ir.Move{Dst: v, Src: dst})
}

// cloneMethod returns the instantiated clone method of a standard library
// type, or "" when t has none.
func (fl *fnLower) cloneMethod(t resolve.Type) string {
	n, ok := t.(*resolve.Named)
	if !ok || !n.Decl.Std {
		return ""
	}
	m := n.Decl.Methods["clone"]
	if m == nil || m.Intrinsic {
		return ""
	}
	return fl.l.request(m, typeArgs(n), fl.file)
}

// seqOfArray reports whether a parameter of type param takes a sequence
// while the access given is to an array.
func seqOfArray(param, given resolve.Type) bool {
	pa, ok := param.(*resolve.Access)
	if !ok || !pa.Seq {
		return false
	}
	ga, ok := given.(*resolve.Access)
	if !ok || ga.Seq {
		return false
	}
	_, isArray := ga.Elem.(*resolve.Array)
	return isArray
}
