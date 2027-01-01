package resolve

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dshills/kern/compiler/ast"
)

// ---- marker derivation (spec §5.1, §5.4, §5.5) ----

// IsCopy reports whether t is Copy.
func IsCopy(t Type) bool { return markerOf(t, markerCopy, nil) }

// CanDeepCopy reports whether an explicit copy can reconstruct t. Open
// type parameters are checked again when the caller specializes the body.
func CanDeepCopy(t Type) bool { return markerOf(t, markerDeepCopy, nil) }

// CopiesElement identifies prelude methods that duplicate their element
// even when the source never spells copy at the call site.
func CopiesElement(f *FuncDecl) bool {
	if f == nil || f.Module != "core" || f.Receiver == nil || !f.Receiver.Std {
		return false
	}
	switch f.Receiver.Name {
	case "Box":
		return f.Name == "clone"
	case "Vec":
		return f.Name == "clone" || f.Name == "resize"
	}
	return false
}

// NeedsDrop reports whether destroying a value of t does anything: t is
// neither Copy nor the unit type. It is what the needs_drop intrinsic
// answers in every engine.
func NeedsDrop(t Type) bool {
	_, unit := t.(*Unit)
	return !unit && !IsCopy(t)
}

// IsZeroable reports whether t has a valid all-zero value (spec/types.md §1):
// Copy, and containing no function type.
func IsZeroable(t Type) bool {
	if !IsCopy(t) {
		return false
	}
	return !containsFunc(t, nil)
}

// ZeroFuncMessage explains why zero rejects a type that can hold a
// function value, both in source and after specialization.
func ZeroFuncMessage(t Type) string {
	return typeString(t) + " is not zeroable (it contains a function type)"
}

// TakeDefault is the value left in a place by take. A zeroable Option
// starts at its first variant (Some), so prefer zero over None.
type TakeDefault uint8

const (
	TakeMissing TakeDefault = iota
	TakeZero
	TakeNone
	TakeEmptyVec
	TakeDeferred
)

// DefaultForTake is shared by resolution and specialization. Only the
// concrete instantiation can choose a default for an open type.
func DefaultForTake(t Type) TakeDefault {
	if _, slice := t.(*Slice); slice {
		return TakeMissing
	}
	if n, ok := t.(*Named); ok && n.Decl.Module == "core" {
		switch n.Decl.Name {
		case "Vec":
			return TakeEmptyVec
		case "Option":
			if IsZeroable(t) {
				return TakeZero
			}
			return TakeNone
		}
	}
	if mentionsUnbound(t, nil, nil) {
		return TakeDeferred
	}
	if IsZeroable(t) {
		return TakeZero
	}
	return TakeMissing
}

func containsFunc(t Type, visiting map[string]bool) bool {
	switch x := t.(type) {
	case *Func:
		return true
	case *Array:
		return containsFunc(x.Elem, visiting)
	case *Named:
		if len(x.Decl.Fields) == 0 && len(x.Decl.Variants) == 0 {
			return false
		}
		args := typeArgs(x)
		var key string
		if visiting != nil {
			key = x.String()
			if visiting[key] || expansionDepth(visiting, x.Decl) > maxExpansion {
				return false
			}
			visiting[key] = true
			defer delete(visiting, key)
		}
		checkField := func(ft Type) bool {
			if len(args) > 0 {
				ft = Subst(ft, args)
			}
			switch ft.(type) {
			case *Func:
				return true
			case *Prim, *Unit, *Bad, *RawPtr, *TypeParamType:
				return false
			}
			if visiting == nil {
				key = x.String()
				visiting = map[string]bool{key: true}
				defer delete(visiting, key)
			}
			return containsFunc(ft, visiting)
		}
		for _, f := range x.Decl.Fields {
			if checkField(f.Type) {
				return true
			}
		}
		for _, v := range x.Decl.Variants {
			for _, f := range v.Fields {
				if checkField(f.Type) {
					return true
				}
			}
		}
	}
	return false
}

// IsSend reports whether t is Send.
func IsSend(t Type) bool { return markerOf(t, markerSend, nil) }

// IsShare reports whether t is Share.
func IsShare(t Type) bool { return markerOf(t, markerShare, nil) }

// IsInterior reports whether t is Interior.
func IsInterior(t Type) bool { return markerOf(t, markerInterior, nil) }

// Escalates reports whether ret, which an accessor returns for a view of
// source, is a guard: the runtime-exclusive escalation of rule 5.3.6. It is
// an edit with a release function, and source is itself asserted Interior,
// so its synchronization makes writes through the edit race-free
// (rule 5.4.6). A type that only contains such a type asserts nothing.
func Escalates(source, ret Type, release bool) bool {
	a, ok := ret.(*Access)
	if !ok || !a.Edit || !release {
		return false
	}
	n, ok := source.(*Named)
	return ok && n.Decl.AssertInterior
}

// Contains reports whether part is t or is reached through t's elements,
// fields, variants, type arguments or pointers.
func Contains(t, part Type) bool { return contains(t, part, map[string]bool{}) }

func contains(t, part Type, visiting map[string]bool) bool {
	if Identical(t, part) {
		return true
	}
	switch x := t.(type) {
	case *Array:
		return contains(x.Elem, part, visiting)
	case *Slice:
		return contains(x.Elem, part, visiting)
	case *RawPtr:
		return contains(x.Elem, part, visiting)
	case *Named:
		key := x.String()
		if visiting[key] || expansionDepth(visiting, x.Decl) > maxExpansion {
			return false
		}
		visiting[key] = true
		defer delete(visiting, key)
		for _, a := range x.Args {
			if contains(a, part, visiting) {
				return true
			}
		}
		args := typeArgs(x)
		field := func(f *FieldDecl) bool { return contains(Subst(f.Type, args), part, visiting) }
		if slices.ContainsFunc(x.Decl.Fields, field) {
			return true
		}
		for _, v := range x.Decl.Variants {
			if slices.ContainsFunc(v.Fields, field) {
				return true
			}
		}
	}
	return false
}

// HasDestructor reports whether t or any field type has a destructor.
func HasDestructor(t Type) bool { return markerOf(t, markerDestructor, nil) }

type marker int

const (
	markerCopy marker = iota
	markerSend
	markerShare
	markerInterior
	markerDestructor
	markerDeepCopy
)

// maxExpansion bounds how many instantiations of one declaration may be
// nested on the marker traversal path.
const maxExpansion = 8

// expansionDepth counts the instantiations of decl currently on the path.
func expansionDepth(visiting map[string]bool, decl *TypeDecl) int {
	n := 0
	prefix := decl.Name + "["
	for k := range visiting {
		if k == decl.Name || strings.HasPrefix(k, prefix) {
			n++
		}
	}
	return n
}

// existential reports whether a marker is "true if any field has it"
// (Interior, destructor) rather than "true only if every field has it".
func (mk marker) existential() bool { return mk == markerInterior || mk == markerDestructor }

func hasMarker(tp *TypeParamType, m string) bool {
	for _, c := range tp.Constraints {
		if c.Marker == m {
			return true
		}
	}
	return false
}

// markerOf evaluates a marker with one traversal state shared across nested
// fields, so recursive type graphs terminate.
func markerOf(t Type, mk marker, visiting map[string]bool) bool {
	switch x := t.(type) {
	case *Func:
		if x.Closure {
			return false // second-class: not Copy, not Send, not Share
		}
		return !mk.existential()
	case *Prim, *Unit, *Bad:
		return !mk.existential()
	case *RawPtr:
		switch mk {
		case markerCopy, markerDeepCopy:
			return true
		case markerSend, markerShare:
			return false
		}
		return false
	case *Array:
		return markerOf(x.Elem, mk, visiting)
	case *Slice:
		return markerOf(x.Elem, mk, visiting)
	case *TypeParamType:
		switch mk {
		case markerDeepCopy:
			return true
		case markerCopy:
			return hasMarker(x, "Copy")
		case markerSend:
			return hasMarker(x, "Send")
		case markerShare:
			return hasMarker(x, "Share")
		}
		return false
	case *Named:
		return namedMarker(x, mk, visiting)
	}
	return false
}

func namedMarker(n *Named, mk marker, visiting map[string]bool) bool {
	d := n.Decl
	arg := func(i int) Type {
		if i < len(n.Args) {
			return n.Args[i]
		}
		return &Bad{}
	}
	if mk == markerDeepCopy && d.Std && d.Kind == KindStruct {
		// User records and union payloads are rebuilt field by field.
		// Owning library records require a real clone. Shared retains
		// its handle, whereas Vec and Box copy their elements.
		if d.Module == "core" && (d.Name == "Box" || d.Name == "Vec") {
			return markerOf(arg(0), mk, visiting)
		}
		return d.Methods["clone"] != nil || IsCopy(n)
	}
	// Special library rules (spec §5.5): Shared/Mutex/Atomic.
	if d.Module == "core" {
		switch d.Name {
		case "Shared":
			switch mk {
			case markerShare:
				return markerOf(arg(0), markerShare, visiting)
			case markerSend:
				return markerOf(arg(0), markerSend, visiting) && markerOf(arg(0), markerShare, visiting)
			case markerInterior:
				return true
			case markerCopy:
				return false
			}
		case "Mutex":
			switch mk {
			case markerShare, markerSend:
				return markerOf(arg(0), markerSend, visiting)
			case markerInterior:
				return true
			case markerCopy:
				return false
			}
		case "Atomic", "Condvar":
			switch mk {
			case markerShare, markerSend, markerInterior:
				return true
			case markerCopy:
				return false
			}
		case "Box", "Vec", "Pool", "Arena":
			// the containers own their elements through a raw pointer: their
			// Send, Share and Interior markers are the element's (a RawPtr field
			// alone would make them neither Send nor Share)
			switch mk {
			case markerSend, markerShare, markerInterior:
				return markerOf(arg(0), mk, visiting)
			case markerCopy:
				return false
			}
		case "BoxIn", "VecIn", "ArenaIn", "PoolIn":
			// the same, and they hold their allocator inline: Send and Share
			// hold iff both the element and the allocator have them, Interior
			// iff either has it, as for a field (specs/alloc-containers §2,
			// specs/alloc-containers-more)
			switch mk {
			case markerSend, markerShare:
				return markerOf(arg(0), mk, visiting) && markerOf(arg(1), mk, visiting)
			case markerInterior:
				return markerOf(arg(0), mk, visiting) || markerOf(arg(1), mk, visiting)
			case markerCopy:
				return false
			}
		}
	} else if d.Module == "map" && d.Name == "MapIn" {
		// keys and values out of line, the allocator inline: Send and Share
		// iff the key, the value and the allocator all have them, Interior
		// iff any has it (specs/map-in)
		switch mk {
		case markerSend, markerShare:
			return markerOf(arg(0), mk, visiting) && markerOf(arg(1), mk, visiting) && markerOf(arg(2), mk, visiting)
		case markerInterior:
			return markerOf(arg(0), mk, visiting) || markerOf(arg(1), mk, visiting) || markerOf(arg(2), mk, visiting)
		case markerCopy:
			return false
		}
	}
	switch mk {
	case markerCopy:
		if d.NoCopy || d.Destructor != nil {
			return false
		}
	case markerSend:
		if d.AssertSend && assertHolds(d.AssertSendIf, n, visiting) {
			return true
		}
	case markerShare:
		if d.AssertShare && assertHolds(d.AssertShareIf, n, visiting) {
			return true
		}
		if d.AssertInterior {
			return false
		}
	case markerInterior:
		if d.AssertInterior {
			return true
		}
	case markerDestructor:
		if d.Destructor != nil {
			return true
		}
	}
	if len(d.Fields) == 0 && len(d.Variants) == 0 {
		return !mk.existential()
	}
	var key string
	if visiting != nil {
		key = n.String()
		if visiting[key] || expansionDepth(visiting, d) > maxExpansion {
			// a cycle through this instantiation, or an expanding recursive
			// instantiation (A[T] containing A[Option[T]]): assume the universal
			// markers hold and the existential ones do not. Expanding recursion is
			// rejected at declaration time from Phase 1 (TYPE_RECURSIVE_EXPANSION).
			return !mk.existential()
		}
		visiting[key] = true
		defer delete(visiting, key)
	}
	args := typeArgs(n)
	exist := mk.existential()
	checkField := func(ft Type) bool {
		if len(args) > 0 {
			ft = Subst(ft, args)
		}
		switch ft.(type) {
		case *Named, *Array, *Slice:
			if visiting == nil {
				key = n.String()
				visiting = map[string]bool{key: true}
				defer delete(visiting, key)
			}
		}
		return markerOf(ft, mk, visiting)
	}
	for _, f := range d.Fields {
		r := checkField(f.Type)
		if exist && r {
			return true
		}
		if !exist && !r {
			return false
		}
	}
	for _, v := range d.Variants {
		for _, f := range v.Fields {
			r := checkField(f.Type)
			if exist && r {
				return true
			}
			if !exist && !r {
				return false
			}
		}
	}
	return !exist
}

// assertHolds reports whether an instantiation satisfies a marker
// assertion's conditions (none: always).
func assertHolds(conds []AssertCond, n *Named, visiting map[string]bool) bool {
	for _, c := range conds {
		if c.Param >= len(n.Args) {
			return false
		}
		var mk marker
		switch c.Marker {
		case "Copy":
			mk = markerCopy
		case "Send":
			mk = markerSend
		case "Share":
			mk = markerShare
		default:
			return false
		}
		if !markerOf(n.Args[c.Param], mk, visiting) {
			return false
		}
	}
	return true
}

// assertConds resolves the where clause of a marker assertion: each name
// must be a type parameter of the asserted type and each constraint one of
// the markers Copy, Send and Share.
func (r *resolver) assertConds(file string, td *TypeDecl, d *ast.AssertDecl) ([]AssertCond, bool) {
	var out []AssertCond
	ok := true
	for _, w := range d.Where {
		idx := -1
		for i, tp := range td.TypeParams {
			if tp.Name == w.Name {
				idx = i
			}
		}
		if idx < 0 {
			r.errorf("NAME_UNRESOLVED", file, w.Pos, "%s is not a type parameter of %s", w.Name, td.Name)
			ok = false
			continue
		}
		for _, c := range w.Constraints {
			if c.Pkg != "" || len(c.Args) > 0 || (c.Name != "Copy" && c.Name != "Send" && c.Name != "Share") {
				r.errorf("NAME_UNRESOLVED", file, c.Pos, "a marker assertion's condition is Copy, Send or Share, not %s", c.Name)
				ok = false
				continue
			}
			out = append(out, AssertCond{Param: idx, Marker: c.Name})
		}
	}
	return out, ok
}

// typeString is a helper for messages.
func typeString(t Type) string {
	if t == nil {
		return "<nil>"
	}
	return t.String()
}

var _ = fmt.Sprintf

// ContainsClosure reports whether t is or holds a closure type (an array
// or slice of closures, a function type is not a holder: its parameters
// may be closures).
func ContainsClosure(t Type) bool {
	switch x := t.(type) {
	case *Func:
		return x.Closure
	case *Array:
		return ContainsClosure(x.Elem)
	case *Slice:
		return ContainsClosure(x.Elem)
	case *Access:
		return ContainsClosure(x.Elem)
	case *RawPtr:
		return ContainsClosure(x.Elem)
	case *Tuple:
		for _, e := range x.Elems {
			if ContainsClosure(e) {
				return true
			}
		}
	case *Named:
		for _, a := range x.Args {
			if ContainsClosure(a) {
				return true
			}
		}
	}
	return false
}

// noClosure reports ACC_ESCAPE_STORE when t holds a closure type (a
// second-class value stored), and returns t.
func (r *resolver) noClosure(file string, pos ast.Pos, t Type, msg string) Type {
	if ContainsClosure(t) {
		r.errorf("ACC_ESCAPE_STORE", file, pos, "%s", msg)
	}
	return t
}

// StaticFunc is an imported function or static method named as a value.
type StaticFunc struct {
	Func  *FuncDecl
	Subst map[string]Type
}
