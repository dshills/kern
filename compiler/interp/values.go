// Package interp executes the semantic IR directly (PLAN.md 1.2): the
// behavioral oracle for spec §4.1 execution semantics, §5.7 destruction and
// §6 traps. The runtime-provided library objects (Shared, Mutex, threads)
// are Go intrinsics; an Atomic is a struct of its cell updated under a lock;
// the containers are the prelude's kern code, run over the interpreter's
// byte-addressed raw memory.
package interp

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/layout"
	"github.com/dshills/kern/compiler/resolve"
)

// Value is a runtime value. Primitives are immutable Go values; aggregates
// are pointers so that places into them can be written through refs.
type Value any

// Int is an integer value of a named width; bits holds the two's complement
// pattern masked to the width. It holds no pointer, so a boxed Int is a
// small allocation the collector never scans.
type Int struct {
	Bits uint64
	Ty   IntTy
}

// IntTy is one of the §4.1 integer types, as a one-byte code.
type IntTy uint8

// The integer types.
const (
	tyI8 IntTy = iota + 1
	tyI16
	tyI32
	tyI64
	tyIsize
	tyU8
	tyU16
	tyU32
	tyU64
	tyUsize
)

var intTyNames = [...]string{"", "i8", "i16", "i32", "i64", "isize", "u8", "u16", "u32", "u64", "usize"}
var intTyWidths = [...]uint{64, 8, 16, 32, 64, 64, 8, 16, 32, 64, 64}

func (t IntTy) String() string { return intTyNames[t] }

// tyOf is the code of an integer type's name.
func tyOf(name string) IntTy {
	switch name {
	case "i8":
		return tyI8
	case "i16":
		return tyI16
	case "i32":
		return tyI32
	case "i64":
		return tyI64
	case "isize":
		return tyIsize
	case "u8":
		return tyU8
	case "u16":
		return tyU16
	case "u32":
		return tyU32
	case "u64":
		return tyU64
	case "usize":
		return tyUsize
	}
	panic(fmt.Sprintf("interp: %q is not an integer type", name))
}

// Float is f32 or f64.
type Float struct {
	V  float64
	Ty string
}

// Bool is bool.
type Bool bool

// Unit is ().
type Unit struct{}

// Struct is a struct value.
type Struct struct{ Fields []Value }

// Union is a tagged union value.
type Union struct {
	Tag    int
	Fields []Value
}

// newStruct is a struct of n fields, all nil, and newUnion a union of tag
// with n fields. With at most four fields the value and its fields are one
// allocation, the field array sized exactly (copying and decoding small
// aggregates allocated twice per value). Fields' capacity is n, so it is
// never extended in place: a struct's field slots stay fixed once it is
// built, which slotRef relies on.
func newStruct(n int) *Struct {
	switch n {
	case 0:
		return &Struct{}
	case 1:
		p := &struct {
			s Struct
			f [1]Value
		}{}
		p.s.Fields = p.f[:]
		return &p.s
	case 2:
		p := &struct {
			s Struct
			f [2]Value
		}{}
		p.s.Fields = p.f[:]
		return &p.s
	case 3:
		p := &struct {
			s Struct
			f [3]Value
		}{}
		p.s.Fields = p.f[:]
		return &p.s
	case 4:
		p := &struct {
			s Struct
			f [4]Value
		}{}
		p.s.Fields = p.f[:]
		return &p.s
	}
	return &Struct{Fields: make([]Value, n)}
}

func newUnion(tag, n int) *Union {
	switch n {
	case 0:
		return &Union{Tag: tag}
	case 1:
		p := &struct {
			u Union
			f [1]Value
		}{}
		p.u.Tag, p.u.Fields = tag, p.f[:]
		return &p.u
	case 2:
		p := &struct {
			u Union
			f [2]Value
		}{}
		p.u.Tag, p.u.Fields = tag, p.f[:]
		return &p.u
	case 3:
		p := &struct {
			u Union
			f [3]Value
		}{}
		p.u.Tag, p.u.Fields = tag, p.f[:]
		return &p.u
	case 4:
		p := &struct {
			u Union
			f [4]Value
		}{}
		p.u.Tag, p.u.Fields = tag, p.f[:]
		return &p.u
	}
	return &Union{Tag: tag, Fields: make([]Value, n)}
}

// Array is a fixed array.
type Array struct{ Elems []Value }

// FuncVal is a function value.
type FuncVal struct{ Name string }

// ClosureVal is a closure value: its function and the captured accesses
// its first parameters receive at every call.
type ClosureVal struct {
	Name string
	Env  []Value
}

// Access is an open access: a ref to a place (scalar) or a sequence window.
type Access struct {
	Ref  ref
	Seq  *seqRef // non-nil for sequence accesses
	Edit bool
}

// ref is an lvalue: a readable and writable slot.
type ref interface {
	get() Value
	set(Value)
}

// slotRef points at a Go slot.
type slotRef struct{ p *Value }

func (r slotRef) get() Value  { return *r.p }
func (r slotRef) set(v Value) { *r.p = v }

// idxRef points at an element of a Go slice through its owner, so that
// reallocation by the owner stays visible.
type idxRef struct {
	elems func() []Value
	i     int
}

func (r idxRef) get() Value  { return r.elems()[r.i] }
func (r idxRef) set(v Value) { r.elems()[r.i] = v }

// seqRef is a window [lo, hi) over a sequence of slots: Go slots reached
// through their owner, or raw memory (an access opened by ptr_view_seq).
type seqRef struct {
	elems  func() []Value
	raw    *rawSeq
	lo, hi int
}

func (s *seqRef) length() int { return s.hi - s.lo }
func (s *seqRef) at(i int) ref {
	if s.raw != nil {
		return s.raw.at(s.lo + i)
	}
	return idxRef{elems: s.elems, i: s.lo + i}
}

// rawSeq is a run of elements of one type in the interpreter's raw memory.
type rawSeq struct {
	it       *Interp
	base     uint64
	elem     resolve.Type
	elemSize uint64
}

func newRawSeq(it *Interp, base uint64, elem resolve.Type) *rawSeq {
	return &rawSeq{it: it, base: base, elem: elem, elemSize: uint64(layout.Of(elem).Size)}
}

func (r *rawSeq) at(i int) ref { return r.elemAt(i) }

// elemAt is at without the ref around its result.
func (r *rawSeq) elemAt(i int) rawRef {
	return rawRef{it: r.it, addr: r.base + uint64(i)*r.elemSize, t: r.elem}
}

// readBytes copies n bytes from the start of s into dst.
func (s *seqRef) readBytes(dst []byte) {
	if len(dst) == 0 {
		return
	}
	if s.raw != nil && s.raw.elemSize == 1 {
		if raw, _ := s.raw.it.rawSpan(s.raw.base+uint64(s.lo), uint64(len(dst))); raw != nil {
			copy(dst, raw)
			return
		}
	}
	for i := range dst {
		dst[i] = byte(u64(s.at(i).get()))
	}
}

// writeBytes copies min(len(src), s.length()) bytes from src into s.
func (s *seqRef) writeBytes(src []byte) int {
	n := min(len(src), s.length())
	if n == 0 {
		return 0
	}
	if s.raw != nil && s.raw.elemSize == 1 {
		if raw, ro := s.raw.it.rawSpan(s.raw.base+uint64(s.lo), uint64(n)); raw != nil && !ro {
			copy(raw, src[:n])
			return n
		}
	}
	for i := 0; i < n; i++ {
		s.at(i).set(intVal(tyU8, uint64(src[i])))
	}
	return n
}

// writeString copies min(len(src), s.length()) bytes from src into s.
func (s *seqRef) writeString(src string) int {
	n := min(len(src), s.length())
	if n == 0 {
		return 0
	}
	if s.raw != nil && s.raw.elemSize == 1 {
		if raw, ro := s.raw.it.rawSpan(s.raw.base+uint64(s.lo), uint64(n)); raw != nil && !ro {
			copy(raw, src[:n])
			return n
		}
	}
	for i := 0; i < n; i++ {
		s.at(i).set(intVal(tyU8, uint64(src[i])))
	}
	return n
}

// rawRef is a place in raw memory: a value of type t at addr in its §4.1
// layout, decoded on read and encoded on write (ptr_view, ptr_edit and the
// kern containers' elements). Moving out leaves the bytes in place.
type rawRef struct {
	it   *Interp
	addr uint64
	t    resolve.Type
}

func (r rawRef) get() Value { return r.it.decode(r.it.rawAt(r.addr, r.t, ast.Pos{}), r.t) }
func (r rawRef) set(v Value) {
	if v == nil {
		return // a move or drop out of raw memory: the bytes are dead, nothing to write
	}
	r.it.encode(r.it.rawAtW(r.addr, r.t, ast.Pos{}), r.t, v)
}

// field returns the place of struct field i (or tuple element i) of a raw aggregate.
func (r rawRef) field(i int) ref {
	switch x := r.t.(type) {
	case *resolve.Named:
		li := layout.Of(x)
		return rawRef{it: r.it, addr: r.addr + uint64(li.Fields[i]), t: resolve.Subst(x.Decl.Fields[i].Type, typeArgs(x))}
	case *resolve.Tuple:
		li := layout.Of(x)
		return rawRef{it: r.it, addr: r.addr + uint64(li.Fields[i]), t: x.Elems[i]}
	}
	panic("interp: field of non-aggregate raw place")
}

// variantField returns the place of payload field i of variant tag.
func (r rawRef) variantField(tag, i int) ref {
	n := r.t.(*resolve.Named)
	vd := n.Decl.Variants[tag]
	offs := layout.VariantLayout(n, vd)
	fts := resolve.VariantFieldTypes(n, vd)
	return rawRef{it: r.it, addr: r.addr + uint64(offs[i]), t: fts[i]}
}

// elems returns the window over a raw array place.
func (r rawRef) elems() *seqRef {
	arr := r.t.(*resolve.Array)
	return &seqRef{raw: newRawSeq(r.it, r.addr, arr.Elem), lo: 0, hi: arr.Len}
}

// ---- library objects (runtime-provided) ----
//
// Each but the allocator has hid, its handle in the raw heap while it is
// alive and has been stored into raw memory, 0 otherwise (rawHeap.handle).

// Shared is an atomically reference-counted immutable value.
type Shared struct {
	Val   Value
	Count uint64
	hid   atomic.Uint64
}

// Mutex guards a value.
type Mutex struct {
	Val    Value
	Locked bool
	owner  uint64        // thread holding the lock (recursive acquisition traps)
	state  sync.Mutex    // guards Locked and owner
	lock   chan struct{} // the lock itself: one slot, full while held (acquire, release)
	hid    atomic.Uint64
}

// mutexRef is the slot of a Mutex's value: the ref behind the edit that
// lock returns, so that Condvar.wait can find the Mutex behind its guard.
type mutexRef struct{ m *Mutex }

func (r mutexRef) get() Value  { return r.m.Val }
func (r mutexRef) set(v Value) { r.m.Val = v }

// Condvar is a condition variable. Waiters block on the channel of the
// generation current when they released the lock; a notify closes it and
// opens the next one, so notify_one wakes every waiter, which the spurious
// wakeups the spec permits allow. mutex is the Mutex the first wait used:
// every later wait must use the same one (as the hosted runtime requires).
type Condvar struct {
	state sync.Mutex
	gen   chan struct{}
	mutex *Mutex
	hid   atomic.Uint64
}

// Scope is a thread scope.
type Scope struct {
	Joins []*Join
	hid   atomic.Uint64
}

// Thread is a spawned thread (Phase 1: run eagerly).
type Thread struct {
	Result Value
	Done   bool
	done   chan struct{} // closed when the thread's function returned or trapped
	trap   *Trap
	// mu orders the handle's destruction against the thread's end: the
	// result is destroyed exactly once, by whichever comes second
	// (Rule 5.5.2, specs/runtime RC1)
	mu       sync.Mutex
	detached bool
	elem     resolve.Type // the result's type, set when the handle is destroyed first
	hid      atomic.Uint64
}

// Join is a scoped thread handle. Its result is taken by get, destroyed
// with a handle that is destroyed after the scope has ended, or destroyed
// by the scope at its join when the handle was destroyed first (Rule
// 5.5.3): mu orders the handle's end against the scope's, so that it
// happens exactly once.
type Join struct {
	Result Value
	Done   bool
	done   chan struct{}
	trap   *Trap
	mu     sync.Mutex
	// handle is joinLive until the handle is consumed by get (joinTaken)
	// or destroyed while its scope is alive (joinDestroyed)
	handle   int
	released bool         // the scope has ended, and the thread with it
	elem     resolve.Type // the result's type, set when the handle is destroyed first
	hid      atomic.Uint64
}

const (
	joinLive = iota
	joinTaken
	joinDestroyed
)

// SysAlloc is the hosted allocator stand-in.
type SysAlloc struct{}

// ---- construction helpers ----

func mkInt(ty IntTy, v uint64) Int { return Int{Bits: mask(ty, v), Ty: ty} }

// intVal is mkInt(ty, v) as a Value: a result below 256 comes from a table
// of boxed values, so the commonest results cost no allocation.
func intVal(ty IntTy, v uint64) Value {
	i := mkInt(ty, v)
	if i.Bits < uint64(len(smallInts[0])) {
		return smallInts[ty][i.Bits]
	}
	return i
}

// smallInts are the boxed Ints below 256 of every type.
var smallInts = func() (t [len(intTyNames)][256]Value) {
	for ty := range t {
		for v := range t[ty] {
			t[ty][v] = Int{Bits: uint64(v), Ty: IntTy(ty)}
		}
	}
	return t
}()

// mkFloat builds a float, rounding f32 values to single precision.
func mkFloat(ty string, v float64) Float {
	if ty == "f32" {
		v = float64(float32(v))
	}
	return Float{V: v, Ty: ty}
}

func width(ty IntTy) uint { return intTyWidths[ty] }

func signed(ty IntTy) bool { return ty <= tyIsize }

func mask(ty IntTy, v uint64) uint64 {
	w := width(ty)
	if w == 64 {
		return v
	}
	return v & (1<<w - 1)
}

// signedOf interprets an Int's bits as a signed value.
func signedOf(i Int) int64 {
	w := width(i.Ty)
	if w == 64 {
		return int64(i.Bits)
	}
	v := int64(i.Bits)
	if i.Bits&(1<<(w-1)) != 0 {
		v -= 1 << w
	}
	return v
}

// zeroOf builds the all-zero value of a type.
func zeroOf(t resolve.Type) Value {
	switch x := t.(type) {
	case *resolve.Prim:
		switch x.Name {
		case "bool":
			return Bool(false)
		case "f32", "f64":
			return Float{Ty: x.Name}
		}
		return Int{Ty: tyOf(x.Name)}
	case *resolve.Unit:
		return Unit{}
	case *resolve.RawPtr:
		return Int{Ty: tyUsize}
	case *resolve.Func:
		return FuncVal{}
	case *resolve.Array:
		a := &Array{Elems: make([]Value, x.Len)}
		for i := range a.Elems {
			a.Elems[i] = zeroOf(x.Elem)
		}
		return a
	case *resolve.Named:
		args := typeArgs(x)
		switch x.Decl.Kind {
		case resolve.KindStruct:
			s := newStruct(len(x.Decl.Fields))
			for i, f := range x.Decl.Fields {
				s.Fields[i] = zeroOf(resolve.Subst(f.Type, args))
			}
			return s
		case resolve.KindUnion:
			if len(x.Decl.Variants) == 0 {
				return &Union{Tag: 0}
			}
			fs := x.Decl.Variants[0].Fields
			u := newUnion(0, len(fs))
			for i, f := range fs {
				u.Fields[i] = zeroOf(resolve.Subst(f.Type, args))
			}
			return u
		}
	}
	return Unit{}
}

func typeArgs(n *resolve.Named) map[string]resolve.Type {
	m := map[string]resolve.Type{}
	for i, tp := range n.Decl.TypeParams {
		if i < len(n.Args) {
			m[tp.Name] = n.Args[i]
		}
	}
	return m
}

// copyValue duplicates a Copy value (aggregates are cloned so that value
// semantics hold); move-only values are returned as is (moved).
func copyValue(v Value) Value {
	switch x := v.(type) {
	case *Struct:
		n := newStruct(len(x.Fields))
		for i, f := range x.Fields {
			n.Fields[i] = copyValue(f)
		}
		return n
	case *Union:
		n := newUnion(x.Tag, len(x.Fields))
		for i, f := range x.Fields {
			n.Fields[i] = copyValue(f)
		}
		return n
	case *Array:
		n := &Array{Elems: make([]Value, len(x.Elems))}
		for i, e := range x.Elems {
			n.Elems[i] = copyValue(e)
		}
		return n
	}
	return v
}

func fmtValue(v Value) string {
	switch x := v.(type) {
	case Int:
		if signed(x.Ty) {
			return fmt.Sprintf("%d", signedOf(x))
		}
		return fmt.Sprintf("%d", x.Bits)
	case Float:
		return fmt.Sprintf("%g", x.V)
	case Bool:
		if x {
			return "true"
		}
		return "false"
	case Unit:
		return "()"
	}
	return fmt.Sprintf("%T", v)
}
