package resolve

import (
	"slices"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
)

// call types a call expression: plain, generic, method, static, variant
// constructor, intrinsic (thread.spawn / Scope.spawn) or function value.
// isUnsafeOp reports the prelude's enumerated unsafe operations (§6): raw
// pointer operations, inline assembly, and allocator internals.
func isUnsafeOp(f *FuncDecl) bool {
	if f.Module == "mem" && f.Receiver == nil {
		// std/mem's page mapping: memory the caller must unmap, and
		// memory that must not be used afterwards
		return f.Name == "mem_map" || f.Name == "mem_unmap" || f.Name == "mem_map_file" || f.Name == "mem_sync"
	}
	if f.Module != "core" {
		return false
	}
	if f.Receiver == nil {
		return strings.HasPrefix(f.Name, "ptr_") || f.Name == "asm"
	}
	if f.Receiver.Name == "Mutex" && (f.Name == "try_acquire" || f.Name == "held") {
		// a lock taken, or a guarded value reached, with nothing to
		// release it: the runtime-exclusive escalation of rule 5.3.6
		// without its release function (Mutex.try_with is the safe form)
		return true
	}
	return f.Receiver.Name == "SystemAllocator" && (f.Name == "alloc" || f.Name == "realloc" || f.Name == "alloc_zeroed" || f.Name == "free")
}

// wrappingIntrinsics are the prelude's wrapping arithmetic forms (§4.1).
var wrappingIntrinsics = map[string]bool{"wrapping_add": true, "wrapping_sub": true, "wrapping_mul": true, "wrapping_neg": true, "wrapping_shl": true, "wrapping_shr": true,
	"saturating_add": true, "saturating_sub": true, "saturating_mul": true,
	"checked_add": true, "checked_sub": true, "checked_mul": true, "checked_div": true, "checked_rem": true, "checked_shl": true, "checked_shr": true}

// bitCountIntrinsics are the prelude's bit-count operations, integer-only
// like the wrapping forms.
var bitCountIntrinsics = map[string]bool{"count_trailing_zeros": true, "count_leading_zeros": true, "count_ones": true}

// floatIntrinsics are the prelude's IEEE-754 floating-point operations,
// restricted to f32 and f64.
var floatIntrinsics = map[string]bool{"sqrt": true}

// loadIntrinsics are the prelude's byte-order reads and writes, integer-only too.
var loadIntrinsics = map[string]bool{"load_be": true, "load_le": true, "store_be": true, "store_le": true}

// A single subscript can select a callback from an array field, even
// when the receiver also has a method with the same name. Look up the
// argument without evaluating the receiver or the subscript twice.
func (c *fnCtx) memberTypeArgs(sc *scope, args []ast.Expr) bool {
	if len(args) != 1 {
		return true
	}
	arg := args[0]
	if index, ok := arg.(*ast.IndexExpr); ok {
		arg = index.X
	}
	switch a := arg.(type) {
	case *ast.Ident:
		if sym := sc.lookup(a.Name); sym != nil {
			return sym.Kind == SymTypeParam
		}
		// An unknown name should be diagnosed at the argument itself,
		// without treating a method as a field in the surrounding call.
		return c.m.Consts[a.Name] == nil && c.m.Globals[a.Name] == nil &&
			c.m.Funcs[a.Name] == nil && sc.lookupCapName(a.Name) == nil
	case *ast.FieldExpr:
		if id, ok := a.X.(*ast.Ident); ok && sc.lookup(id.Name) == nil {
			if mod := c.m.Imports[id.Name]; mod != nil {
				return mod.Consts[a.Name] == nil && mod.Funcs[a.Name] == nil && mod.Caps[a.Name] == nil
			}
		}
	case *ast.UnitLit, *ast.TypeArgExpr:
		return true
	}
	return false
}

func (c *fnCtx) call(sc *scope, x *ast.CallExpr, want Type) Type {
	info := &CallInfo{}
	c.r.prog.Info.Calls[x] = info
	callee := x.Fn
	var memberArgs []Type
	if index, ok := callee.(*ast.IndexExpr); ok {
		if field, ok := index.X.(*ast.FieldExpr); ok && c.memberTypeArgs(sc, index.Args) {
			callee = field
			before := len(c.r.prog.Diags)
			memberArgs = c.typeArgsOf(sc, index.Args)
			if len(c.r.prog.Diags) != before {
				return &Bad{}
			}
		}
	}
	switch fn := callee.(type) {
	case *ast.Ident:
		if fn.Name == "len" && sc.lookup("len") == nil && c.m.Funcs["len"] == nil {
			return c.lenBuiltin(sc, x, info)
		}
		if fn.Name == "simd_reduce_add" && sc.lookup(fn.Name) == nil && c.m.Funcs[fn.Name] == nil {
			return c.reduceBuiltin(sc, x, info)
		}
		if sc.lookup(fn.Name) == nil {
			if f, ok := c.m.Funcs[fn.Name]; ok {
				c.r.prog.Info.Idents[fn] = &Symbol{Kind: SymFunc, Name: fn.Name, Func: f}
				return c.callFunc(sc, x, info, f, nil, nil, want)
			}
			if td, ok := c.m.Types[fn.Name]; ok && td.Kind == KindUnion {
				c.errorf("NAME_UNRESOLVED", fn.Pos, "%s is a union; construct a variant", fn.Name)
				return &Bad{}
			}
			found, vd, count := c.findVariant(fn.Name, want)
			if count == 1 {
				c.r.prog.Info.Idents[fn] = &Symbol{Kind: SymType, Name: found.Name, TDecl: found}
				return c.variantCtor(sc, x.Pos, found, vd, nil, want, x.Args)
			}
			if count > 1 {
				c.errorf("NAME_UNRESOLVED", fn.Pos, "variant %s is ambiguous; qualify it with the union name", fn.Name)
				return &Bad{}
			}
		}
	case *ast.IndexExpr:
		if id, ok := fn.X.(*ast.Ident); ok && sc.lookup(id.Name) == nil {
			if f, ok := c.m.Funcs[id.Name]; ok {
				c.r.prog.Info.Idents[id] = &Symbol{Kind: SymFunc, Name: id.Name, Func: f}
				args := c.typeArgsOf(sc, fn.Args)
				return c.callFunc(sc, x, info, f, nil, args, want)
			}
		}
	case *ast.FieldExpr:
		// Static member: Type.method(...), Type[Args].Variant(...), module.func(...)
		if id, ok := fn.X.(*ast.Ident); ok {
			if sym := sc.lookup(id.Name); sym != nil && sym.Kind == SymTypeParam {
				// T.f(...): a function without a receiver that one of the
				// parameter's interfaces declares, dispatched like a
				// method to the implementing type's
				for _, cs := range sym.TParam.Constraints {
					if cs.Iface == nil {
						continue
					}
					im, ok := cs.Iface.Methods[fn.Name]
					if !ok {
						continue
					}
					if len(im.Params) > 0 && im.Params[0].Self {
						c.errorf("TYPE_MISMATCH", fn.Pos, "%s.%s is a method; call it on a value", id.Name, fn.Name)
						return &Bad{}
					}
					c.r.prog.Info.Idents[id] = sym
					return c.callFunc(sc, x, info, im, cs.methodArgs(sym.TParam), memberArgs, want)
				}
				c.errorf("CONSTRAINT_REQUIRED", fn.Pos, "type parameter %s has no interface constraint providing %s", id.Name, fn.Name)
				return &Bad{}
			}
		}
		if td, explicit, ok := c.typeExprOf(sc, fn.X); ok {
			for _, v := range td.Variants {
				if v.Name == fn.Name {
					if memberArgs != nil {
						c.errorf("TYPE_ARITY", x.Pos, "variant %s takes no type arguments", fn.Name)
						return &Bad{}
					}
					return c.variantCtor(sc, x.Pos, td, v, explicit, want, x.Args)
				}
			}
			if td.Name == "thread" && fn.Name == "spawn" {
				return c.spawn(sc, x, info, "thread.spawn", want)
			}
			m := td.Methods[fn.Name]
			if m == nil {
				c.errorf("NAME_UNRESOLVED", fn.Pos, "%s has no function %s", td.Name, fn.Name)
				return &Bad{}
			}
			if len(m.Params) > 0 && m.Params[0].Self {
				c.errorf("TYPE_MISMATCH", fn.Pos, "%s.%s is a method; call it on a value", td.Name, fn.Name)
				return &Bad{}
			}
			var recvArgs map[string]Type
			if explicit != nil {
				recvArgs = map[string]Type{}
				owners := m.OwnerParams
				if len(owners) == 0 {
					owners = td.TypeParams
				}
				for i, tp := range owners {
					if i < len(explicit) {
						recvArgs[tp.Name] = explicit[i]
					}
				}
			}
			return c.callFunc(sc, x, info, m, recvArgs, memberArgs, want)
		}
		if id, ok := fn.X.(*ast.Ident); ok && sc.lookup(id.Name) == nil {
			if mod, ok := c.m.Imports[id.Name]; ok {
				if !mod.Std && mod.Globals[fn.Name] != nil {
					c.errorf("NAME_PRIVATE", fn.Pos, "%s.%s is private to module %s", id.Name, fn.Name, mod.Name)
					return &Bad{}
				}
				f, ok := mod.Funcs[fn.Name]
				if !ok || f.Module != mod.Name {
					c.errorf("NAME_UNRESOLVED", fn.Pos, "module %s has no function %s", id.Name, fn.Name)
					return &Bad{}
				}
				c.r.prog.Info.Idents[id] = &Symbol{Kind: SymModule, Name: id.Name, Module: mod}
				if !isExported(fn.Name) && !mod.Std {
					c.errorf("NAME_PRIVATE", fn.Pos, "%s.%s is private to module %s", id.Name, fn.Name, mod.Name)
				}
				return c.callFunc(sc, x, info, f, nil, memberArgs, want)
			}
		}
		// Method call on a value.
		recvT := c.expr(sc, fn.X, nil)
		vt := valueOf(recvT)
		var td *TypeDecl
		var recvTypeArgs []Type
		switch t := vt.(type) {
		case *Bad:
			return t
		case *Named:
			td = t.Decl
			recvTypeArgs = t.Args
			if td.Name == "Scope" && td.Module == "core" && fn.Name == "spawn" {
				return c.spawn(sc, x, info, "scope.spawn", want)
			}
		case *Prim:
			td = c.r.core.Types["prim_"+t.Name]
		case *TypeParamType:
			for _, cs := range t.Constraints {
				if cs.Iface != nil {
					if im, ok := cs.Iface.Methods[fn.Name]; ok {
						if len(im.Params) == 0 || !im.Params[0].Self {
							c.errorf("TYPE_MISMATCH", fn.Pos, "%s.%s is not a method; call it on the type parameter", cs.Iface.Name, fn.Name)
							return &Bad{}
						}
						info.Method = true
						c.checkReceiver(sc, fn, im.Params[0].Conv, recvT)
						return c.callFunc(sc, x, info, im, cs.methodArgs(t), memberArgs, want)
					}
				}
			}
			c.errorf("CONSTRAINT_REQUIRED", fn.Pos, "type parameter %s has no interface constraint providing %s", t.Name, fn.Name)
			return &Bad{}
		}
		if td == nil {
			c.errorf("NAME_UNRESOLVED", fn.Pos, "%s has no method %s", typeString(vt), fn.Name)
			return &Bad{}
		}
		m := td.Methods[fn.Name]
		if m == nil {
			if fd, _ := FieldType(&Named{Decl: td}, fn.Name); fd != nil {
				if memberArgs != nil {
					c.errorf("TYPE_ARITY", x.Pos, "field %s takes no type arguments", fn.Name)
					return &Bad{}
				}
				// calling a function-pointer field
				ft := c.field(sc, fn)
				c.r.prog.Info.Types[fn] = ft
				return c.callValue(sc, x, info, valueOf(ft))
			}
			c.errorf("NAME_UNRESOLVED", fn.Pos, "%s has no method %s", td.Name, fn.Name)
			names := slices.DeleteFunc(keys(td.Methods), func(name string) bool { return MethodPrivate(td, name, c.m) })
			if s := nearest(fn.Name, names); s != "" {
				// the field expression spans the receiver too; the name is its tail
				c.fix(diag.Replace(c.file, diag.Span{Start: fn.End - len(fn.Name), End: fn.End}, s))
			}
			return &Bad{}
		}
		if len(m.Params) == 0 || !m.Params[0].Self {
			c.errorf("TYPE_MISMATCH", fn.Pos, "%s.%s is not a method", td.Name, fn.Name)
			return &Bad{}
		}
		if MethodPrivate(td, fn.Name, c.m) {
			c.errorf("NAME_PRIVATE", fn.Pos, "method %s is private to module %s", fn.Name, td.Module)
		}
		info.Method = true
		recvArgs := map[string]Type{"Self": vt}
		owners := m.OwnerParams
		if len(owners) == 0 {
			owners = td.TypeParams
		}
		for i, tp := range owners {
			if i < len(recvTypeArgs) {
				recvArgs[tp.Name] = recvTypeArgs[i]
			}
		}
		c.checkReceiver(sc, fn, m.Params[0].Conv, recvT)
		return c.callFunc(sc, x, info, m, recvArgs, memberArgs, want)
	}
	// Call through a function value.
	ft := c.expr(sc, x.Fn, nil)
	return c.callValue(sc, x, info, valueOf(ft))
}

func (c *fnCtx) callValue(sc *scope, x *ast.CallExpr, info *CallInfo, ft Type) Type {
	f, ok := ft.(*Func)
	if !ok {
		if _, bad := ft.(*Bad); bad {
			return &Bad{} // already reported where the callee failed
		}
		c.errorf("TYPE_MISMATCH", x.Fn.Span(), "%s is not callable", typeString(ft))
		return &Bad{}
	}
	info.Params = f.Params
	info.Ret = f.Ret
	c.checkArgs(sc, x, info, f.Params, x.Args, nil, nil)
	return retType(f.Ret)
}

func retType(ret []Type) Type {
	switch len(ret) {
	case 0:
		return &Unit{}
	case 1:
		return ret[0]
	}
	return &Tuple{Elems: ret}
}

// Bind interface arguments from the declared constraint. They cannot be
// inferred independently from the expected type of each method call.
func (c *Constraint) methodArgs(self Type) map[string]Type {
	m := map[string]Type{"Self": self}
	for i, arg := range c.Args {
		m[c.Iface.TypeParams[i].Name] = arg
	}
	return m
}

// callFunc types a call to a declared function or method. recvArgs binds the
// receiver type's parameters (and Self); explicit are explicit function type
// arguments.
func (c *fnCtx) callFunc(sc *scope, x *ast.CallExpr, info *CallInfo, f *FuncDecl, recvArgs map[string]Type, explicit []Type, want Type) Type {
	info.Fn = f
	info.Release = f.Release != ""
	info.MultiAccess = len(f.Ret) > 1
	m := map[string]Type{}
	for k, v := range recvArgs {
		m[k] = v
	}
	params := map[string]bool{}
	for _, tp := range f.TypeParams {
		params[tp.Name] = true
	}
	for _, tp := range f.OwnerParams {
		if _, bound := m[tp.Name]; !bound {
			params[tp.Name] = true
		}
	}
	explicitCount := f.ExplicitTypeParams
	if explicitCount == 0 && len(f.Needs) == 0 {
		explicitCount = len(f.TypeParams)
	}
	if explicit != nil {
		if len(explicit) != explicitCount {
			c.errorf("TYPE_ARITY", x.Pos, "%s expects %d type arguments, got %d", f.Name, explicitCount, len(explicit))
		}
		for i := 0; i < explicitCount && i < len(f.TypeParams); i++ {
			tp := f.TypeParams[i]
			if i < len(explicit) {
				m[tp.Name] = explicit[i]
			}
		}
	}
	// Infer from the expected type when the return type mentions parameters.
	if want != nil && len(f.Ret) == 1 {
		Unify(f.Ret[0], valueOf(want), params, m)
	}
	var fparams []*ParamDecl
	var args []*ast.Arg
	if info.Method {
		fparams = f.Params[1:]
		args = x.Args
	} else {
		fparams = f.Params
		args = x.Args
	}
	fps := make([]FuncParam, len(fparams))
	for i, p := range fparams {
		fps[i] = FuncParam{Conv: p.Conv, Type: p.Type}
	}
	userCount := len(fps) - len(f.Needs)
	c.checkArgs(sc, x, info, fps[:userCount], args, params, m)
	if len(f.Needs) > 0 {
		extra := make([]*ast.Arg, 0, len(f.Needs))
		for i, cd := range f.Needs {
			fp := fps[userCount+i]
			tpName := "$cap_" + cd.Name
			b := sc.lookupCap(cd)
			if b == nil {
				c.errorf("CAP_MISSING", x.Pos, "call to %s requires capability %s, which is not in scope (add `needs { %s }` or wrap in `provide { %s = ... }`)", f.Name, cd.Name, cd.Name, cd.Name)
				m[tpName] = &Bad{}
				continue
			}
			argExpr, argT := c.capArgExpr(b, x.Pos)
			extra = append(extra, &ast.Arg{Pos: x.Pos, X: argExpr})
			if fp.Conv == ast.ConvEdit && !c.capBindingMutable(b) {
				c.errorf("ACC_PERMISSION_ESCALATION", x.Pos, "call to %s needs edit access to capability %s, which is read-only", f.Name, cd.Name)
			}
			Unify(valueOf(fp.Type), valueOf(argT), params, m)
		}
		info.ExtraArgs = extra
	}
	if strings.HasPrefix(f.Name, "simd_") && f.Module == "core" {
		c.checkSIMD(x, f, m)
	}
	if (wrappingIntrinsics[f.Name] || bitCountIntrinsics[f.Name] || loadIntrinsics[f.Name]) && f.Module == "core" {
		if t, ok := m["T"]; ok && !IsInteger(t) {
			c.errorf("TYPE_MISMATCH", x.Pos, "%s requires an integer type, found %s", f.Name, typeString(t))
		}
	}
	if floatIntrinsics[f.Name] && f.Module == "core" {
		if t, ok := m["T"]; ok && !IsFloat(t) {
			c.errorf("TYPE_MISMATCH", x.Pos, "%s requires a floating-point type, found %s", f.Name, typeString(t))
		}
	}
	// Check explicit and inferred arguments together so that a bound can
	// depend on any parameter of the function or its owner.
	for i, tp := range f.TypeParams {
		t, ok := m[tp.Name]
		if !ok {
			c.errorf("TYPE_INFER_FAILED", x.Pos, "cannot infer type parameter %s of %s", tp.Name, f.Name)
			m[tp.Name] = &Bad{}
			continue
		}
		if _, isBad := t.(*Bad); !isBad {
			pos := x.Pos
			if explicit != nil && i < explicitCount {
				pos = x.Fn.Span()
			}
			c.r.checkConstraints(c.file, pos, t, tp, m)
		}
	}
	if CopiesElement(f) {
		if elem := m["T"]; elem != nil && !CanDeepCopy(elem) {
			c.errorf("CONSTRAINT_UNSATISFIED", x.Pos, "%s does not support a deep copy", elem)
		}
	}
	if f.Name == "zero" && f.Module == "core" {
		// The Copy bound above reports the other types that are not zeroable.
		if zt, ok := m["T"]; ok && containsFunc(zt, nil) {
			c.errorf("CONSTRAINT_UNSATISFIED", x.Pos, "%s", ZeroFuncMessage(zt))
		}
	}
	if f.Module == "core" && f.Receiver != nil && f.Receiver.Name == "Atomic" {
		if at, ok := m["T"]; ok {
			if _, isTP := at.(*TypeParamType); !isTP {
				if _, isBad := at.(*Bad); !isBad {
					switch f.Name {
					case "fetch_add", "fetch_sub", "fetch_and", "fetch_or", "fetch_xor":
						if !IsInteger(at) {
							c.errorf("TYPE_MISMATCH", x.Pos, "Atomic.%s requires an integer type, got %s", f.Name, typeString(at))
						}
					default:
						if !IsInteger(at) && !IsBool(at) {
							c.errorf("TYPE_MISMATCH", x.Pos, "Atomic.%s requires an integer or bool type, got %s", f.Name, typeString(at))
						}
					}
				}
			}
		}
	}
	for _, tp := range f.OwnerParams {
		if !params[tp.Name] {
			continue
		}
		t, ok := m[tp.Name]
		if !ok {
			c.errorf("TYPE_INFER_FAILED", x.Pos, "cannot infer type parameter %s; write the receiver type explicitly, e.g. %s[...]", tp.Name, receiverName(f))
			m[tp.Name] = &Bad{}
			continue
		}
		c.r.checkConstraints(c.file, x.Pos, t, tp, m)
	}
	// where-clause bounds on the owner's type parameters
	for _, w := range f.Where {
		if t, ok := m[w.Name]; ok {
			c.r.checkConstraints(c.file, x.Pos, t, w, m)
		}
	}
	info.TypeArgs = m
	var ps []FuncParam
	if info.Method {
		ps = append(ps, FuncParam{Conv: f.Params[0].Conv, Type: Subst(f.Params[0].Type, m)})
	}
	for _, p := range fps {
		ps = append(ps, FuncParam{Conv: p.Conv, Type: Subst(p.Type, m)})
	}
	info.Params = ps
	for _, r := range f.Ret {
		info.Ret = append(info.Ret, Subst(r, m))
	}
	if f.Extern != "" && (f.AST == nil || f.AST.Body == nil) {
		c.unsafeUse(x.Pos, true)
		if c.unsafe == 0 {
			c.errorf("UNSAFE_OP_OUTSIDE_UNSAFE", x.Pos, "calling extern function %s requires unsafe", f.Name)
		}
	}
	if isUnsafeOp(f) {
		c.unsafeUse(x.Pos, false)
		if c.unsafe == 0 {
			c.errorf("UNSAFE_OP_OUTSIDE_UNSAFE", x.Pos, "%s is an unsafe operation and requires unsafe", f.Name)
		}
	}
	return retType(info.Ret)
}

// A view parameter needs only shared access when slicing a mutable
// place. Record that on the slice itself so both checking and lowering
// open a view from the start. Never weaken a call producing the base,
// or an edit used to evaluate a bound.
func (c *fnCtx) viewSliceArgument(e ast.Expr) {
	switch x := e.(type) {
	case *ast.Paren:
		c.viewSliceArgument(x.X)
		c.record(e, c.r.prog.Info.Types[x.X])
	case *ast.SliceExpr:
		if a, ok := c.r.prog.Info.Types[x].(*Access); ok {
			c.record(x, &Access{Seq: true, Elem: a.Elem})
		}
		c.viewSliceArgument(x.X)
	}
}

// checkArgs checks arguments against parameter conventions and types,
// unifying generic parameters when params/m are given.
func (c *fnCtx) checkArgs(sc *scope, x *ast.CallExpr, info *CallInfo, fps []FuncParam, args []*ast.Arg, params map[string]bool, m map[string]Type) {
	if len(args) != len(fps) {
		c.errorf("CALL_ARITY", x.Pos, "expected %d arguments, got %d", len(fps), len(args))
	}
	for i, a := range args {
		if i >= len(fps) {
			c.expr(sc, a.X, nil)
			continue
		}
		p := fps[i]
		var wantArg Type
		if m == nil {
			wantArg = p.Type
		} else if sub := Subst(p.Type, m); !mentionsUnbound(sub, params, m) {
			wantArg = sub
		}
		pt := valueOf(wantArg)
		if pa, ok := p.Type.(*Access); ok && pa.Seq {
			if wantArg != nil {
				pt = &Slice{Elem: valueOf(wantArg).(*Slice).Elem}
			}
		}
		switch p.Conv {
		case ast.ConvOut:
			if !a.Out {
				c.errorf("TYPE_MISMATCH", a.Pos, "argument %d must be written out <ident>", i+1)
				c.expr(sc, a.X, nil)
				continue
			}
			id, ok := a.X.(*ast.Ident)
			if !ok {
				c.errorf("PLACE_REQUIRED", a.Pos, "out argument must be a local")
				continue
			}
			sym := sc.lookup(id.Name)
			if sym == nil || (sym.Kind != SymLocal && (sym.Kind != SymParam || sym.Conv != ast.ConvOut)) {
				c.errorf("PLACE_REQUIRED", a.Pos, "out argument must name an uninitialized local or out parameter")
				continue
			}
			c.ownedUse(sym, "PLACE_REQUIRED", a.Pos, "out argument must name an uninitialized local or out parameter")
			c.r.prog.Info.Idents[id] = sym
			c.r.prog.Info.Types[id] = sym.Type
			c.unifyArg(a.X, p.Type, sym.Type, params, m)
		case ast.ConvView, ast.ConvEdit:
			if a.Out {
				c.errorf("TYPE_MISMATCH", a.Pos, "out is only valid for out parameters")
			}
			if p.Conv == ast.ConvEdit {
				c.demandEdit(sc, a.X)
			}
			at := c.expr(sc, a.X, pt)
			if acc, ok := at.(*Access); ok {
				if p.Conv == ast.ConvView && acc.Seq && acc.Edit {
					c.viewSliceArgument(a.X)
				}
				if p.Conv == ast.ConvEdit && !acc.Edit {
					c.errorf("ACC_PERMISSION_ESCALATION", a.Pos, "edit parameter given a view")
				}
				el := accessElem(acc)
				// an array an accessor returned coerces as an array place does
				if pa, ok := p.Type.(*Access); ok && pa.Seq && !acc.Seq {
					if arr, ok := el.(*Array); ok {
						el = &Slice{Elem: arr.Elem}
					}
				}
				c.unifyArg(a.X, accessElemPattern(p.Type), el, params, m)
				continue
			}
			if !c.isPlace(sc, a.X) {
				c.errorf("PLACE_REQUIRED", a.Pos, "%s parameter requires a place", convName(p.Conv))
				continue
			}
			if p.Conv == ast.ConvEdit && !c.placeIsMutable(sc, a.X) {
				c.errorf("ACC_PERMISSION_ESCALATION", a.Pos, "edit parameter given a read-only place")
			}
			// An array place coerces to a sequence access.
			if pa, ok := p.Type.(*Access); ok && pa.Seq {
				if arr, ok := at.(*Array); ok {
					at = &Slice{Elem: arr.Elem}
				}
			}
			c.unifyArg(a.X, accessElemPattern(p.Type), at, params, m)
		default: // own or by-value
			if a.Out {
				c.errorf("TYPE_MISMATCH", a.Pos, "out is only valid for out parameters")
			}
			at := c.expr(sc, a.X, pt)
			if acc, ok := at.(*Access); ok {
				if !IsCopy(accessElem(acc)) {
					c.errorf("TYPE_MISMATCH", a.Pos, "an access cannot be passed by value; use copy or an owned value")
				}
				at = accessElem(acc)
			}
			c.unifyArg(a.X, p.Type, at, params, m)
		}
	}
}

func convName(cv ast.Conv) string {
	switch cv {
	case ast.ConvView:
		return "view"
	case ast.ConvEdit:
		return "edit"
	case ast.ConvOwn:
		return "own"
	case ast.ConvOut:
		return "out"
	}
	return "value"
}

// accessElemPattern returns the element pattern of an access parameter type:
// view[]T -> []T, view[T] -> T.
func accessElemPattern(t Type) Type {
	if a, ok := t.(*Access); ok {
		return accessElem(a)
	}
	return t
}

func (c *fnCtx) unifyArg(e ast.Expr, pattern, actual Type, params map[string]bool, m map[string]Type) {
	if m == nil {
		if !Identical(pattern, actual) {
			c.errorf("TYPE_MISMATCH", e.Span(), "expected %s, found %s", typeString(pattern), typeString(actual))
		}
		return
	}
	if !Unify(pattern, actual, params, m) {
		c.errorf("TYPE_MISMATCH", e.Span(), "expected %s, found %s", typeString(Subst(pattern, m)), typeString(actual))
	}
}

// spawn types thread.spawn(f, args...) and s.spawn(f, args...) (spec §5.5).
func (c *fnCtx) spawn(sc *scope, x *ast.CallExpr, info *CallInfo, kind string, want Type) Type {
	info.Intrinsic = kind
	if _, explicit := x.Fn.(*ast.IndexExpr); explicit {
		c.errorf("TYPE_ARITY", x.Pos, "%s takes no type arguments", kind)
		return &Bad{}
	}
	if len(x.Args) == 0 {
		c.errorf("CALL_ARITY", x.Pos, "spawn requires a function argument")
		return &Bad{}
	}
	// Exclude only the target itself. Other function values nested in
	// the expression computing it can still escape on this thread.
	outer := c.r.spawnTarget
	c.r.spawnTarget = unwrapParen(x.Args[0].X)
	ft, ok := valueOf(c.expr(sc, x.Args[0].X, nil)).(*Func)
	c.r.spawnTarget = outer
	if !ok {
		c.errorf("TYPE_MISMATCH", x.Args[0].Pos, "spawn requires a function value")
		return &Bad{}
	}
	if ft.Closure {
		c.errorf("SEND_NOT_SEND", x.Args[0].Pos, "a closure is not Send: spawn takes a function and owned arguments")
	}
	if kind == "thread.spawn" {
		for _, p := range ft.Params {
			if p.Conv == ast.ConvView || p.Conv == ast.ConvEdit || p.Conv == ast.ConvOut {
				c.errorf("ACC_LIVE_ACROSS_SPAWN", x.Args[0].Pos, "thread.spawn requires a function whose parameters are all own")
			}
		}
	} else {
		for _, p := range ft.Params {
			if p.Conv == ast.ConvOut {
				c.errorf("ACC_LIVE_ACROSS_SPAWN", x.Args[0].Pos, "a scoped worker cannot initialize an out argument at spawn time")
				break
			}
		}
	}
	info.Params = append([]FuncParam{{Conv: ast.ConvValue, Type: ft}}, ft.Params...)
	c.checkArgs(sc, x, info, ft.Params, x.Args[1:], nil, nil)
	// Send/Share requirements
	for i, p := range ft.Params {
		if i+1 >= len(x.Args) {
			break
		}
		a := x.Args[i+1]
		switch p.Conv {
		case ast.ConvView:
			if !IsShare(valueOf(p.Type)) {
				c.errorf("SHARE_NOT_SHARE", a.Pos, "%s is viewed from another thread but is not Share", typeString(valueOf(p.Type)))
			}
		default:
			if !IsSend(valueOf(p.Type)) {
				c.errorf("SEND_NOT_SEND", a.Pos, "%s is moved to another thread but is not Send", typeString(valueOf(p.Type)))
			}
		}
	}
	r := retType(ft.Ret)
	if !IsSend(r) {
		c.errorf("SEND_NOT_SEND", x.Pos, "thread result %s is not Send", typeString(r))
	}
	wrapper := "Thread"
	if kind == "scope.spawn" {
		wrapper = "Join"
	}
	rt := &Named{Decl: c.r.core.Types[wrapper], Args: []Type{r}}
	res := &Named{Decl: c.r.core.Types["Result"], Args: []Type{rt, &Named{Decl: c.r.core.Types["SpawnErr"]}}}
	info.Ret = []Type{res}
	return res
}

// checkReceiver applies the receiver convention to the receiver expression:
// an edit receiver needs a mutable place or an edit access; an own receiver
// needs an owned value.
func (c *fnCtx) checkReceiver(sc *scope, fn *ast.FieldExpr, conv ast.Conv, recvT Type) {
	switch conv {
	case ast.ConvEdit:
		// the receiver's type was resolved before the method was known to
		// take edit self; a binding's type is the same before and after it
		// becomes an access binding, so nothing recorded is stale
		c.demandEdit(sc, fn.X)
		if acc, ok := recvT.(*Access); ok {
			if !acc.Edit {
				c.errorf("ACC_PERMISSION_ESCALATION", fn.X.Span(), "edit receiver given a view")
			}
			return
		}
		if !c.isPlace(sc, fn.X) {
			c.errorf("PLACE_REQUIRED", fn.X.Span(), "edit receiver requires a place")
			return
		}
		if !c.placeIsMutable(sc, fn.X) {
			c.errorf("ACC_PERMISSION_ESCALATION", fn.X.Span(), "edit receiver given a read-only place")
		}
	case ast.ConvOwn:
		if acc, ok := recvT.(*Access); ok && !IsCopy(accessElem(acc)) {
			c.errorf("TYPE_MISMATCH", fn.X.Span(), "own receiver cannot be an access")
		}
	}
}

// simdVector reports whether t is a SIMD vector type [N]E (N in 2, 4, 8,
// 16; E a number) and returns its element type and length.
func simdVector(t Type) (Type, int, bool) {
	a, ok := t.(*Array)
	if !ok || (a.Len != 2 && a.Len != 4 && a.Len != 8 && a.Len != 16) || (!IsInteger(a.Elem) && !IsFloat(a.Elem)) {
		return nil, 0, false
	}
	return a.Elem, a.Len, true
}

// checkSIMD validates the type arguments of a simd_* intrinsic.
func (c *fnCtx) checkSIMD(x *ast.CallExpr, f *FuncDecl, m map[string]Type) {
	t, ok := m["T"]
	if !ok {
		return
	}
	elem, n, isVec := simdVector(t)
	if !isVec {
		c.errorf("TYPE_MISMATCH", x.Pos, "%s requires a vector [N]E with N in 2, 4, 8, 16 and a numeric E, found %s", f.Name, typeString(t))
		return
	}
	switch f.Name {
	case "simd_and", "simd_or", "simd_xor":
		if !IsInteger(elem) {
			c.errorf("TYPE_MISMATCH", x.Pos, "%s requires integer lanes, found %s", f.Name, typeString(elem))
		}
	case "simd_shuffle":
		it, ok := m["I"]
		ia, isArr := it.(*Array)
		if !ok || !isArr || ia.Len != n || !Identical(ia.Elem, &Prim{Name: "u32"}) {
			c.errorf("TYPE_MISMATCH", x.Pos, "simd_shuffle requires an index vector [%d]u32", n)
		}
	}
}

// reduceBuiltin types simd_reduce_add(v) as the lane type of v.
func (c *fnCtx) reduceBuiltin(sc *scope, x *ast.CallExpr, info *CallInfo) Type {
	info.Intrinsic = "simd_reduce_add"
	if len(x.Args) != 1 {
		c.errorf("CALL_ARITY", x.Pos, "simd_reduce_add takes one argument")
		return &Bad{}
	}
	at := valueOf(c.expr(sc, x.Args[0].X, nil))
	elem, _, ok := simdVector(at)
	if !ok {
		c.errorf("TYPE_MISMATCH", x.Args[0].Pos, "simd_reduce_add requires a vector, found %s", typeString(at))
		return &Bad{}
	}
	info.TypeArgs = map[string]Type{"T": at}
	info.Params = []FuncParam{{Conv: ast.ConvValue, Type: at}}
	info.Ret = []Type{elem}
	return elem
}

// lenBuiltin types len(x) for arrays, slices and sequence accesses (spec §5.2).
func (c *fnCtx) lenBuiltin(sc *scope, x *ast.CallExpr, info *CallInfo) Type {
	info.Intrinsic = "len"
	if len(x.Args) != 1 {
		c.errorf("CALL_ARITY", x.Pos, "len takes one argument")
		return &Prim{Name: "usize"}
	}
	if x.Args[0].Out {
		c.errorf("TYPE_MISMATCH", x.Args[0].Pos, "out is only valid for out parameters")
	}
	at := c.expr(sc, x.Args[0].X, nil)
	var elem Type
	switch t := at.(type) {
	case *Array:
		elem = t.Elem
	case *Slice:
		elem = t.Elem
	case *Access:
		if t.Seq {
			elem = t.Elem
		} else if arr, ok := t.Elem.(*Array); ok {
			elem = arr.Elem
		}
	}
	if elem == nil {
		c.errorf("TYPE_MISMATCH", x.Args[0].Pos, "len requires an array or sequence, found %s", typeString(at))
		return &Prim{Name: "usize"}
	}
	info.Params = []FuncParam{{Conv: ast.ConvView, Type: &Access{Seq: true, Elem: elem}}}
	info.Ret = []Type{&Prim{Name: "usize"}}
	return &Prim{Name: "usize"}
}

func receiverName(f *FuncDecl) string {
	if f.Receiver != nil {
		return f.Receiver.Name
	}
	return f.Name
}

// OutputArgs lists all destinations of a call consumed by ? or match.
// The success edge initializes every one, including forwarded parameters.
func (info *Info) OutputArgs(e ast.Expr) []*Symbol {
	call, ok := unwrapParen(e).(*ast.CallExpr)
	if !ok {
		return nil
	}
	var outputs []*Symbol
	for _, arg := range call.Args {
		if id, ok := arg.X.(*ast.Ident); ok && arg.Out {
			if sym := info.Idents[id]; sym != nil {
				outputs = append(outputs, sym)
			}
		}
	}
	return outputs
}
