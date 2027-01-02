package resolve

import (
	"math"
	"strconv"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/target"
)

type capBinding struct {
	cap *CapDecl
	sym *Symbol
}

// scope is a lexical scope for names.
type scope struct {
	parent    *scope
	vars      map[string]*Symbol
	caps      map[*CapDecl]*capBinding
	capByName map[string]*capBinding
	module    *Module
}

func (r *resolver) typeScope(m *Module, tps []*TypeParamType) *scope {
	sc := &scope{vars: map[string]*Symbol{}, module: m}
	for _, tp := range tps {
		sc.vars[tp.Name] = &Symbol{Kind: SymTypeParam, Name: tp.Name, TParam: tp}
	}
	return sc
}

func (s *scope) lookup(name string) *Symbol {
	for sc := s; sc != nil; sc = sc.parent {
		if sym, ok := sc.vars[name]; ok {
			return sym
		}
	}
	return nil
}

func (s *scope) bindCap(cd *CapDecl, b *capBinding) {
	if s.caps == nil {
		s.caps = map[*CapDecl]*capBinding{}
	}
	if s.capByName == nil {
		s.capByName = map[string]*capBinding{}
	}
	s.caps[cd] = b
	s.capByName[cd.Name] = b
}

func (s *scope) lookupCap(cd *CapDecl) *capBinding {
	for sc := s; sc != nil; sc = sc.parent {
		if sc.caps != nil {
			if b, ok := sc.caps[cd]; ok {
				return b
			}
		}
	}
	return nil
}

func (s *scope) lookupCapName(name string) *capBinding {
	for sc := s; sc != nil; sc = sc.parent {
		if sc.capByName != nil {
			if b, ok := sc.capByName[name]; ok {
				return b
			}
		}
	}
	return nil
}

func (s *scope) child() *scope {
	return &scope{parent: s, vars: map[string]*Symbol{}, module: s.module}
}

// Accesses are second-class. Check the element itself, without rejecting
// function values that take accesses as parameters.
func (r *resolver) resolveElement(m *Module, file string, sc *scope, t ast.TypeExpr) Type {
	elem := r.resolveType(m, file, sc, t)
	if _, ok := elem.(*Access); ok {
		r.errorf("ACC_ESCAPE_STORE", file, t.Span(), "an access or unsized slice cannot be used as an element or type argument")
	}
	return elem
}

// resolveType converts a syntactic type to a Type.
func (r *resolver) resolveType(m *Module, file string, sc *scope, t ast.TypeExpr) Type {
	switch t := t.(type) {
	case nil:
		return &Unit{}
	case *ast.PrimType:
		return &Prim{Name: t.Name}
	case *ast.UnitType:
		return &Unit{}
	case *ast.ArrayType:
		elem := r.resolveElement(m, file, sc, t.Elem)
		if r.prog.Target == target.Wasm32 && t.Len > math.MaxUint32 {
			r.errorf("WASM_ABI", file, t.Pos, "array length %d for [%d]%s does not fit usize on %s", t.Len, t.Len, typeString(elem), r.prog.Target)
			return &Bad{}
		}
		return &Array{Len: t.Len, Elem: elem}
	case *ast.SliceType:
		r.errorf("ACC_ESCAPE_STORE", file, t.Span(), "an unsized slice requires a borrow; use view[]T or edit[]T")
		return &Slice{Elem: r.resolveElement(m, file, sc, t.Elem)}
	case *ast.AccessType:
		// view[[]T] and edit[[]T] can borrow a slice directly.
		if slice, ok := t.Elem.(*ast.SliceType); ok && !t.Seq {
			return &Access{Edit: t.Edit, Elem: &Slice{Elem: r.resolveElement(m, file, sc, slice.Elem)}}
		}
		return &Access{Edit: t.Edit, Seq: t.Seq, Elem: r.resolveElement(m, file, sc, t.Elem)}
	case *ast.RawPtrType:
		return &RawPtr{Elem: r.resolveElement(m, file, sc, t.Elem)}
	case *ast.FuncType:
		f := &Func{Closure: t.Closure}
		for _, p := range t.Params {
			if t.Closure && p.Conv == ast.ConvOut {
				r.errorf("TYPE_MISMATCH", file, p.Pos, "a closure parameter cannot be out")
			}
			f.Params = append(f.Params, FuncParam{Conv: p.Conv, Type: r.resolveType(m, file, sc, p.Type)})
		}
		for _, rt := range t.Ret {
			f.Ret = append(f.Ret, r.resolveType(m, file, sc, rt))
		}
		return f
	case *ast.TypeName:
		return r.resolveTypeName(m, file, sc, t)
	}
	r.errorf("TYPE_MISMATCH", file, t.Span(), "unsupported type syntax")
	return &Unit{}
}

func (r *resolver) resolveTypeName(m *Module, file string, sc *scope, t *ast.TypeName) Type {
	if t.Pkg != "" {
		mod, ok := m.Imports[t.Pkg]
		if !ok {
			r.errorf("NAME_UNRESOLVED", file, t.Pos, "unknown module %s", t.Pkg)
			return &Unit{}
		}
		td, ok := mod.Types[t.Name]
		if !ok || td.Module != mod.Name {
			r.errorf("NAME_UNRESOLVED", file, t.Pos, "unknown type %s.%s", t.Pkg, t.Name)
			return &Unit{}
		}
		if !isExported(t.Name) && !mod.Std {
			r.errorf("NAME_PRIVATE", file, t.Pos, "%s.%s is private to module %s", t.Pkg, t.Name, mod.Name)
		}
		r.prog.Info.TypeNames[t] = td
		return r.instantiate(m, file, sc, td, t)
	}
	if sym := sc.lookup(t.Name); sym != nil && sym.Kind == SymTypeParam {
		if len(t.Args) > 0 {
			r.errorf("TYPE_ARITY", file, t.Pos, "type parameter %s takes no arguments", t.Name)
		}
		return sym.TParam
	}
	td, ok := m.Types[t.Name]
	if !ok {
		if _, isIface := m.Ifaces[t.Name]; isIface {
			r.errorf("TYPE_MISMATCH", file, t.Pos, "interface %s is not a type", t.Name)
		} else {
			r.errorf("NAME_UNRESOLVED", file, t.Pos, "unknown type %s", t.Name)
		}
		return &Unit{}
	}
	r.prog.Info.TypeNames[t] = td
	return r.instantiate(m, file, sc, td, t)
}

func (r *resolver) instantiate(m *Module, file string, sc *scope, td *TypeDecl, t *ast.TypeName) Type {
	if len(t.Args) != len(td.TypeParams) {
		r.errorf("TYPE_ARITY", file, t.Pos, "%s expects %d type arguments, got %d", td.Name, len(td.TypeParams), len(t.Args))
		return &Unit{}
	}
	n := &Named{Decl: td}
	for _, a := range t.Args {
		at := r.noClosure(file, a.Span(), r.resolveElement(m, file, sc, a), "a closure type cannot be a type argument")
		n.Args = append(n.Args, at)
	}
	r.checkTypeArgs(file, t.Args, td.TypeParams, n.Args)
	if td.Module == "core" && td.Name == "Atomic" && len(n.Args) == 1 {
		arg := n.Args[0]
		if _, isTP := arg.(*TypeParamType); !isTP {
			if _, isBad := arg.(*Bad); !isBad && !IsInteger(arg) && !IsBool(arg) {
				r.errorf("TYPE_MISMATCH", file, t.Args[0].Span(), "Atomic requires an integer or bool type, got %s", typeString(arg))
			}
		}
	}
	if len(n.Args) > 0 {
		if r.deferConstraints {
			r.pendingPacked = append(r.pendingPacked, pendingPacked{file, t.Pos, n})
		} else {
			r.checkPacked(file, t.Pos, n)
		}
	}
	return n
}

// checkPacked reports TYPE_PACKED_ATOMIC for a generic instantiation whose
// arguments put an Atomic inline in a packed struct it holds inline: the
// instantiated type itself, or a packed struct reachable through its
// fields (a non-packed wrapper around a packed generic). The declaration
// check covers fields whose types name an Atomic directly, so only
// Atomics that arrive through substitution are reported here.
func (r *resolver) checkPacked(file string, pos ast.Pos, n *Named) {
	if p, field := packedAtomic(n, map[string]bool{}); p != nil {
		r.errorf("TYPE_PACKED_ATOMIC", file, pos, "%s holds an Atomic in field %s of packed struct %s, which must keep its natural alignment", n, field, p)
	}
}

// packedAtomic finds a packed struct reachable from t (inline, behind a
// raw pointer or access, or as the contents of an out-of-line library
// object: a packed value on the heap is no better aligned) whose
// substituted fields hold an Atomic inline
// while its declared field types do not, returning it and the field.
func packedAtomic(t Type, visiting map[string]bool) (*Named, string) {
	switch x := t.(type) {
	case *Array:
		return packedAtomic(x.Elem, visiting)
	case *Slice:
		return packedAtomic(x.Elem, visiting)
	case *Access:
		return packedAtomic(x.Elem, visiting) // the referent's layout is the pointee's
	case *RawPtr:
		return packedAtomic(x.Elem, visiting)
	case *Tuple:
		for _, e := range x.Elems {
			if p, f := packedAtomic(e, visiting); p != nil {
				return p, f
			}
		}
	case *Named:
		if outOfLine(x) {
			for _, a := range x.Args {
				if p, f := packedAtomic(a, visiting); p != nil {
					return p, f
				}
			}
			return nil, ""
		}
		if x.Decl.Kind != KindStruct && x.Decl.Kind != KindUnion {
			return nil, ""
		}
		key := x.String()
		if visiting[key] || expansionDepth(visiting, x.Decl) > maxExpansion {
			// a cycle, or an expanding recursive instantiation (rejected at
			// declaration time, TYPE_RECURSIVE_EXPANSION): stop as markerOf does
			return nil, ""
		}
		visiting[key] = true
		defer delete(visiting, key) // visiting is the active path: siblings do not count as nesting
		args := typeArgs(x)
		if x.Decl.Packed {
			for _, f := range x.Decl.Fields {
				if !containsAtomic(f.Type, map[string]bool{}) && containsAtomic(Subst(f.Type, args), map[string]bool{}) {
					return x, f.Name
				}
			}
		}
		switch x.Decl.Kind {
		case KindStruct:
			for _, f := range x.Decl.Fields {
				if p, fn := packedAtomic(Subst(f.Type, args), visiting); p != nil {
					return p, fn
				}
			}
		case KindUnion:
			for _, v := range x.Decl.Variants {
				for _, ft := range VariantFieldTypes(x, v) {
					if p, fn := packedAtomic(ft, visiting); p != nil {
						return p, fn
					}
				}
			}
		}
	}
	return nil, ""
}

// outOfLine reports the library objects that keep their contents out of
// line (the containers, Shared, Mutex and the runtime handles): nothing
// inside them is laid out in the holding struct. Every other named type,
// the prelude's Option and Result included, holds its fields inline.
func outOfLine(n *Named) bool {
	if n.Decl.Module != "core" {
		return false
	}
	switch n.Decl.Name {
	case "Box", "Vec", "Pool", "Arena", "Shared", "Mutex", "Condvar", "Thread", "Join", "Scope", "SystemAllocator":
		return true
	}
	return false
}

// containsAtomic reports whether a value of type t holds an Atomic cell
// inline: directly, or through arrays, tuples and the fields of structs and
// unions; the out-of-line library objects do not count.
func containsAtomic(t Type, visiting map[string]bool) bool {
	switch x := t.(type) {
	case *Array:
		return containsAtomic(x.Elem, visiting)
	case *Tuple:
		for _, e := range x.Elems {
			if containsAtomic(e, visiting) {
				return true
			}
		}
	case *Named:
		if x.Decl.Module == "core" && x.Decl.Name == "Atomic" {
			return true
		}
		if outOfLine(x) {
			return false
		}
		key := x.String()
		if visiting[key] || expansionDepth(visiting, x.Decl) > maxExpansion {
			return false // a cycle or an expanding recursive instantiation, as in markerOf
		}
		visiting[key] = true
		defer delete(visiting, key) // the active path only
		args := typeArgs(x)
		switch x.Decl.Kind {
		case KindStruct:
			for _, f := range x.Decl.Fields {
				if containsAtomic(Subst(f.Type, args), visiting) {
					return true
				}
			}
		case KindUnion:
			for _, v := range x.Decl.Variants {
				for _, ft := range VariantFieldTypes(x, v) {
					if containsAtomic(ft, visiting) {
						return true
					}
				}
			}
		}
	}
	return false
}

func (r *resolver) checkTypeArgs(file string, sites []ast.TypeExpr, params []*TypeParamType, args []Type) {
	bindings := bindTypeArgs(params, args)
	for i, at := range args {
		r.checkConstraints(file, sites[i].Span(), at, params[i], bindings)
	}
}

// checkConstraints reports CONSTRAINT_UNSATISFIED when at does not satisfy tp.
func (r *resolver) checkConstraints(file string, pos ast.Pos, at Type, tp *TypeParamType, bindings map[string]Type) {
	if r.deferConstraints {
		r.pending = append(r.pending, pendingConstraint{file, pos, at, tp, bindings})
		return
	}
	for _, c := range tp.Constraints {
		if !r.satisfies(at, c, bindings) {
			what := c.Marker
			if c.Iface != nil {
				what = c.Iface.Name
				if len(c.Args) > 0 {
					var parts []string
					for _, arg := range c.Args {
						parts = append(parts, typeString(Subst(arg, bindings)))
					}
					what += "[" + strings.Join(parts, ", ") + "]"
				}
			}
			r.errorf("CONSTRAINT_UNSATISFIED", file, pos, "%s does not satisfy %s", at, what)
		}
	}
}

func sameArgs(a []Type, left map[string]Type, b []Type, right map[string]Type) bool {
	if len(a) != len(b) {
		return false
	}
	for i, t := range a {
		if !Identical(Subst(t, left), Subst(b[i], right)) {
			return false
		}
	}
	return true
}

func (r *resolver) satisfies(t Type, c *Constraint, bindings map[string]Type) bool {
	if tp, ok := t.(*TypeParamType); ok {
		for _, cc := range tp.Constraints {
			if cc.Marker == c.Marker && cc.Iface == c.Iface && sameArgs(cc.Args, nil, c.Args, bindings) {
				return true
			}
		}
		return false
	}
	switch c.Marker {
	case "Copy":
		return IsCopy(t)
	case "Send":
		return IsSend(t)
	case "Share":
		return IsShare(t)
	}
	var td *TypeDecl
	var actual map[string]Type
	switch x := t.(type) {
	case *Named:
		td = x.Decl
		if len(c.Args) > 0 {
			actual = typeArgs(x)
		}
	case *Prim:
		td = r.core.Types["prim_"+x.Name]
	}
	if td == nil {
		return false
	}
	return td.Impls[c.Iface] && sameArgs(td.implArgs[c.Iface], actual, c.Args, bindings)
}

// funcSig resolves a function signature. recv is the receiver type for
// methods (nil otherwise); selfT is the Self type parameter for interfaces.
func (r *resolver) funcSig(m *Module, file string, outer *scope, d *ast.FuncDecl, recv Type, selfT *TypeParamType, ownerParams []*TypeParamType) *FuncDecl {
	fd := &FuncDecl{Name: d.Name, Module: m.Name, Pos: d.Pos, Release: d.Release, Contract: d.Contract, Extern: d.Extern, AST: d, OwnerParams: ownerParams, File: file}
	r.checkBudget(file, d)
	fd.TypeParams = newTypeParams(d.TypeParams, d.Name)
	fd.ExplicitTypeParams = len(fd.TypeParams)
	sc := outer.child()
	for i, tp := range fd.TypeParams {
		for _, op := range ownerParams {
			if op.Name == tp.Name {
				pos := d.Pos
				if i < len(d.TypeParams) {
					pos = d.TypeParams[i].Pos
				}
				r.errorf("NAME_DUPLICATE", file, pos, "type parameter %s shadows enclosing type parameter %s", tp.Name, op.Name)
			}
		}
		sc.vars[tp.Name] = &Symbol{Kind: SymTypeParam, Name: tp.Name, TParam: tp}
	}
	// A where clause adds constraints to one of the function's own type
	// parameters (then it is simply part of that parameter) or to one of
	// the owner's (spec/types.md): the body sees the parameter with the
	// added constraints, and every call checks the bound on the owner's
	// argument, as it checks the parameters' own constraints.
	if len(d.Where) > 0 && selfT != nil {
		// a bound on an interface method would be bypassed by a call through
		// the interface's constraint, which knows only the interface's signature
		r.errorf("TYPE_MISMATCH", file, d.Where[0].Pos, "where clause on interface method %s: an interface's methods are unconditional", d.Name)
		d.Where = nil
	}
	// All constraints must resolve against the same strengthened owner
	// parameters, including those mentioned in another parameter's bound.
	strengthened := map[string]Type{}
	for _, clause := range d.Where {
		if sc.vars[clause.Name] != nil {
			continue
		}
		for _, owner := range ownerParams {
			if owner.Name != clause.Name {
				continue
			}
			seen := *owner
			seen.Constraints = append([]*Constraint(nil), owner.Constraints...)
			sc.vars[owner.Name] = &Symbol{Kind: SymTypeParam, Name: owner.Name, TParam: &seen}
			strengthened[owner.Name] = &seen
			fd.bodyParams = append(fd.bodyParams, &seen)
			break
		}
	}
	r.bindConstraints(m, file, sc, d.TypeParams, fd.TypeParams)
	where := newTypeParams(d.Where, d.Name)
	r.bindConstraints(m, file, sc, d.Where, where)
	for i, b := range where {
		sym := sc.vars[b.Name]
		if sym == nil {
			r.errorf("NAME_UNRESOLVED", file, d.Where[i].Pos, "where clause names %s, which is not a type parameter of %s or its owner", b.Name, d.Name)
			continue
		}
		sym.TParam.Constraints = append(sym.TParam.Constraints, b.Constraints...)
		if strengthened[b.Name] != nil {
			b.Owner = sym.TParam.Owner
			fd.Where = append(fd.Where, b)
		}
	}
	if len(strengthened) > 0 && recv != nil {
		// the receiver's fields see the strengthened parameter too; the
		// parameter is Identical to the owner's (same name and owner), so
		// the method still matches every call
		recv = Subst(recv, strengthened)
	}
	ft := &Func{}
	for _, p := range d.Params {
		pd := &ParamDecl{Name: p.Name, Conv: p.Conv, Self: p.Self, Pos: p.Pos, NamePos: p.NamePos}
		if p.Self {
			if recv != nil {
				pd.Type = recv
			} else if selfT != nil {
				pd.Type = selfT
			} else {
				r.errorf("SYNTAX", file, p.Pos, "self outside impl or interface")
				pd.Type = &Unit{}
			}
		} else {
			pd.Type = r.resolveType(m, file, sc, p.Type)
			if _, direct := pd.Type.(*Func); !direct && ContainsClosure(pd.Type) {
				r.errorf("TYPE_MISMATCH", file, p.Type.Span(), "a closure type appears only as a parameter's own type")
			}
			if a, ok := pd.Type.(*Access); ok {
				if a.Edit {
					pd.Conv = ast.ConvEdit
				} else {
					pd.Conv = ast.ConvView
				}
			}
		}
		fd.Params = append(fd.Params, pd)
		ft.Params = append(ft.Params, FuncParam{Conv: pd.Conv, Type: pd.Type})
	}
	for _, rt := range d.Ret {
		t := r.resolveType(m, file, sc, rt)
		if ContainsClosure(t) {
			r.errorf("ACC_ESCAPE_RETURN", file, rt.Span(), "a closure cannot be returned")
		}
		fd.Ret = append(fd.Ret, t)
	}
	if len(d.Needs) > 0 {
		if selfT != nil {
			r.errorf("TYPE_MISMATCH", file, d.Needs[0].Pos, "interface method %s cannot declare a needs clause", d.Name)
		} else {
			seenCap := map[*CapDecl]bool{}
			seenCapName := map[string]bool{}
			for _, p := range fd.Params {
				seenCapName[p.Name] = true
			}
			for _, ref := range d.Needs {
				cd := r.lookupCap(m, file, ref)
				if cd == nil {
					continue
				}
				if seenCap[cd] || seenCapName[cd.Name] {
					r.errorf("NAME_DUPLICATE", file, ref.Pos, "capability %s is already bound in %s", cd.Name, d.Name)
					continue
				}
				seenCap[cd] = true
				seenCapName[cd.Name] = true
				tp := &TypeParamType{
					Name:        "$cap_" + cd.Name,
					Owner:       d.Name,
					Constraints: []*Constraint{{Iface: cd.Iface, Args: cd.Args}},
				}
				fd.TypeParams = append(fd.TypeParams, tp)
				conv := ast.ConvView
				if cd.Edit {
					conv = ast.ConvEdit
				}
				accTy := &Access{Edit: cd.Edit, Elem: tp}
				pd := &ParamDecl{
					Name:    cd.Name,
					Conv:    conv,
					Type:    accTy,
					Pos:     ref.Pos,
					NamePos: ref.NamePos,
				}
				fd.Params = append(fd.Params, pd)
				ft.Params = append(ft.Params, FuncParam{Conv: conv, Type: accTy})
				fd.Needs = append(fd.Needs, cd)
			}
		}
	}
	ft.Ret = fd.Ret
	fd.Type = ft
	if d.Body == nil && d.Extern == "" {
		fd.Intrinsic = true
	}
	if d.Extern != "" {
		r.pendingFFI = append(r.pendingFFI, pendingFFI{file, fd})
	}
	return fd
}

// budgetKinds are the items a budget block may name (spec §7.6).
var budgetKinds = map[string]bool{"bounds_checks": true, "copies": true, "allocations": true}

// budgetMax is the largest budget value, 2^31 - 1.
const budgetMax = 1<<31 - 1

// checkBudget reports one BUDGET_INVALID per offending item of d's budget
// block (spec §7.6): an unknown name, a name already given, then a value
// with a type suffix or above budgetMax, the first of these that applies.
func (r *resolver) checkBudget(file string, d *ast.FuncDecl) {
	if d.Budget == nil {
		return
	}
	seen := map[string]bool{}
	for _, it := range d.Budget.Items {
		valuePos := ast.Pos{Start: it.End - len(it.Value), End: it.End}
		digits := it.Value[:len(it.Value)-len(strings.TrimLeft(it.Value, "0123456789_"))]
		v, err := strconv.ParseUint(strings.ReplaceAll(digits, "_", ""), 10, 64)
		switch {
		case !budgetKinds[it.Name]:
			r.errorf("BUDGET_INVALID", file, it.NamePos, "unknown budget item %s: a budget names bounds_checks, copies or allocations", it.Name)
		case seen[it.Name]:
			r.errorf("BUDGET_INVALID", file, it.NamePos, "budget item %s is given twice for function %s", it.Name, d.Name)
		case digits != it.Value:
			r.errorf("BUDGET_INVALID", file, valuePos, "budget value %s has a type suffix: write a plain integer", it.Value)
		case err != nil || v > budgetMax:
			r.errorf("BUDGET_INVALID", file, valuePos, "budget value %s exceeds %d", it.Value, budgetMax)
		}
		seen[it.Name] = true
	}
}

func (r *resolver) checkFFI(file string, fd *FuncDecl) {
	for _, p := range fd.Params {
		if p.Conv != ast.ConvValue || !ffiType(p.Type) {
			r.errorf("FFI_UNSUPPORTED_TYPE", file, p.Pos, "parameter %s has a type not permitted in extern \"C\"", p.Name)
		}
	}
	if len(fd.Ret) > 1 {
		r.errorf("FFI_UNSUPPORTED_TYPE", file, fd.Pos, `extern "C" functions cannot return multiple values`)
		return
	}
	for _, rt := range fd.Ret {
		if !ffiType(rt) {
			r.errorf("FFI_UNSUPPORTED_TYPE", file, fd.Pos, "return type %s is not permitted in extern \"C\"", rt)
		}
	}
}

func ffiType(t Type) bool {
	switch x := t.(type) {
	case *Prim, *RawPtr, *Unit:
		return true
	case *Named:
		if x.Decl.Kind != KindStruct || !IsCopy(t) {
			return false
		}
		for _, f := range x.Decl.Fields {
			if !ffiType(Subst(f.Type, typeArgs(x))) {
				return false
			}
		}
		return true
	}
	return false
}

// typeArgs maps a Named's declaration parameters to its arguments.
func typeArgs(n *Named) map[string]Type {
	return bindTypeArgs(n.Decl.TypeParams, n.Args)
}

func bindTypeArgs(params []*TypeParamType, args []Type) map[string]Type {
	if len(params) == 0 || len(args) == 0 {
		return nil
	}
	m := make(map[string]Type, len(params))
	for i, tp := range params {
		if i < len(args) {
			m[tp.Name] = args[i]
		}
	}
	return m
}

// FieldType returns the instantiated type of a struct field or nil.
func FieldType(n *Named, name string) (*FieldDecl, Type) {
	for _, f := range n.Decl.Fields {
		if f.Name == name {
			return f, Subst(f.Type, typeArgs(n))
		}
	}
	return nil, nil
}

// VariantFieldTypes returns the instantiated field types of a variant.
func VariantFieldTypes(n *Named, v *VariantDecl) []Type {
	var out []Type
	for _, f := range v.Fields {
		out = append(out, Subst(f.Type, typeArgs(n)))
	}
	return out
}

// constraintsSubset reports whether every constraint in sub is already
// required by sup.
func constraintsSubset(sub, sup []*Constraint, bindings map[string]Type) bool {
	for _, c := range sub {
		found := false
		for _, s := range sup {
			if c.Marker != "" && c.Marker == s.Marker {
				found = true
				break
			}
			if c.Iface != nil && c.Iface == s.Iface && sameArgs(c.Args, nil, s.Args, bindings) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (r *resolver) collectImpl(m *Module, file string, d *ast.ImplDecl) {
	tps := newTypeParams(d.TypeParams, "impl")
	sc := r.typeScope(m, tps)
	// Allow `impl Box[T] { }` to introduce T implicitly when it is not declared.
	if tn, ok := d.Target.(*ast.TypeName); ok {
		for _, a := range tn.Args {
			if an, ok := a.(*ast.TypeName); ok && len(an.Args) == 0 && an.Pkg == "" {
				if sc.lookup(an.Name) == nil {
					if _, isType := m.Types[an.Name]; !isType {
						tp := &TypeParamType{Name: an.Name, Owner: "impl"}
						tps = append(tps, tp)
						sc.vars[an.Name] = &Symbol{Kind: SymTypeParam, Name: an.Name, TParam: tp}
					}
				}
			}
		}
	}
	r.bindConstraints(m, file, sc, d.TypeParams, tps)
	target := r.resolveType(m, file, sc, d.Target)
	var td *TypeDecl
	switch tt := target.(type) {
	case *Named:
		td = tt.Decl
		ownerArgs := typeArgs(tt)
		seenParam := map[string]bool{}
		ordered := make([]*TypeParamType, 0, len(tt.Args))
		for i, arg := range tt.Args {
			tp, isParam := arg.(*TypeParamType)
			if !isParam || seenParam[tp.Name] {
				r.errorf("TYPE_MISMATCH", file, d.Target.Span(), "impl targets must be fully generic with distinct type parameters (impl ... for %s[T]); specialized implementations are not supported", td.Name)
				return
			}
			seenParam[tp.Name] = true
			if i < len(td.TypeParams) && !constraintsSubset(tp.Constraints, td.TypeParams[i].Constraints, ownerArgs) {
				r.errorf("TYPE_MISMATCH", file, d.Target.Span(), "conditional implementations are not supported: %s has constraints beyond those of %s's declaration", tp.Name, td.Name)
				return
			}
			ordered = append(ordered, tp)
		}
		tps = ordered
	case *Prim:
		name := "prim_" + tt.Name
		if _, ok := r.core.Types[name]; !ok {
			r.core.Types[name] = &TypeDecl{Kind: KindStruct, Name: tt.Name, Module: "core", Methods: map[string]*FuncDecl{}, Impls: map[*InterfaceDecl]bool{}}
		}
		td = r.core.Types[name]
	default:
		r.errorf("TYPE_MISMATCH", file, d.Target.Span(), "impl target must be a struct, union or primitive type")
		return
	}
	if td.Module != m.Name && m != r.core {
		if d.Iface == nil {
			r.errorf("NAME_PRIVATE", file, d.Target.Span(), "inherent impl of a type from another module")
			return
		}
	}
	var iface *InterfaceDecl
	ifaceArgs := map[string]Type{}
	if d.Iface != nil {
		iface = r.lookupIface(m, file, d.Iface)
		if iface == nil {
			return
		}
		if td.Impls[iface] {
			r.errorf("NAME_DUPLICATE", file, d.Iface.Pos, "%s already implements %s", td.Name, iface.Name)
			return
		}
		args := r.interfaceArgs(m, file, sc, d.Iface, iface)
		if len(d.Iface.Args) != len(iface.TypeParams) {
			return
		}
		ifaceArgs = bindTypeArgs(iface.TypeParams, args)
		// Express implementation arguments in the declaration's parameters.
		// impl I[X] for Box[X] may use a different name than struct Box[T].
		if len(args) > 0 && len(td.TypeParams) > 0 {
			owners := make(map[string]Type, len(td.TypeParams))
			for i, tp := range td.TypeParams {
				owners[tps[i].Name] = tp
			}
			for i, arg := range args {
				args[i] = Subst(arg, owners)
			}
		}
		td.Impls[iface] = true
		if len(args) > 0 {
			if td.implArgs == nil {
				td.implArgs = make(map[*InterfaceDecl][]Type)
			}
			td.implArgs[iface] = args
		}
	}
	if d.Destructor != nil {
		if td.Destructor != nil && td.AST != nil {
			r.errorf("NAME_DUPLICATE", file, d.Destructor.Pos, "type %s already has a destructor", td.Name)
		}
		td.Destructor = d.Destructor
		td.DestructorFile = file
	}
	var selfT *TypeParamType
	if iface != nil {
		selfT = &TypeParamType{Name: "Self", Owner: iface.Name}
	}
	seen := map[string]bool{}
	for _, fn := range d.Funcs {
		fd := r.funcSig(m, file, sc, fn, target, selfT, tps)
		fd.Receiver = td
		fd.RecvIface = iface
		r.prog.Info.Funcs[fn] = fd
		seen[fn.Name] = true
		if iface != nil {
			im, ok := iface.Methods[fn.Name]
			if !ok {
				r.errorf("IMPL_SIGNATURE_MISMATCH", file, fn.Pos, "%s is not a method of %s", fn.Name, iface.Name)
				continue
			}
			if !sigMatches(im, fd, target, ifaceArgs) {
				r.errorf("IMPL_SIGNATURE_MISMATCH", file, fn.Pos, "signature of %s differs from %s.%s", fn.Name, iface.Name, fn.Name)
			}
		}
		if prev, dup := td.Methods[fn.Name]; dup && prev.AST != fn {
			// inherent and interface methods share one namespace (spec/types.md §4)
			r.errorf("NAME_DUPLICATE", file, fn.Pos, "method %s declared twice for %s", fn.Name, td.Name)
			continue
		}
		td.Methods[fn.Name] = fd
	}
	if iface != nil {
		for _, name := range iface.Order {
			if !seen[name] {
				r.errorf("IMPL_INCOMPLETE", file, d.Pos, "impl %s for %s lacks method %s", iface.Name, td.Name, name)
			}
		}
	}
}

// sigMatches compares an interface method with an impl method, replacing Self
// by the target type.
func sigMatches(im, fd *FuncDecl, target Type, ifaceArgs map[string]Type) bool {
	if len(im.Params) != len(fd.Params) || len(im.Ret) != len(fd.Ret) || len(im.TypeParams) != len(fd.TypeParams) {
		return false
	}
	m := map[string]Type{"Self": target}
	for k, v := range ifaceArgs {
		m[k] = v
	}
	for i, tp := range im.TypeParams {
		m[tp.Name] = fd.TypeParams[i]
	}
	for i, tp := range im.TypeParams {
		// method type parameters are matched positionally
		if len(tp.Constraints) != len(fd.TypeParams[i].Constraints) {
			return false
		}
		for j, c := range tp.Constraints {
			d := fd.TypeParams[i].Constraints[j]
			if c.Marker != d.Marker || c.Iface != d.Iface || !sameArgs(c.Args, m, d.Args, nil) {
				return false
			}
		}
	}
	for i := range im.Params {
		a, b := im.Params[i], fd.Params[i]
		if a.Conv != b.Conv || a.Self != b.Self {
			return false
		}
		if a.Self {
			continue
		}
		if !Identical(Subst(a.Type, m), b.Type) {
			return false
		}
	}
	for i := range im.Ret {
		if !Identical(Subst(im.Ret[i], m), fd.Ret[i]) {
			return false
		}
	}
	return true
}
