package ir

import (
	"fmt"
	"sort"
)

// Copier remaps instructions when the inliner or output lowering splits a
// control flow graph. With a destination function, missing values receive
// fresh IDs. Without one, unmapped values keep their IDs. A nil Locals
// table preserves local identity within a function.
type Copier struct {
	Func   *Func
	Values map[*Value]*Value
	Locals map[*Local]*Local
	Blocks map[*Block]*Block
}

func (m *Copier) Value(x *Value) *Value {
	if x == nil {
		return nil
	}
	if y, ok := m.Values[x]; ok {
		return y
	}
	if m.Func == nil {
		return x
	}
	y := &Value{ID: m.Func.NumValues, Type: x.Type}
	m.Func.NumValues++
	m.Values[x] = y
	return y
}

func (m *Copier) ValueList(xs []*Value) []*Value {
	if xs == nil {
		return nil
	}
	out := make([]*Value, len(xs))
	for i, x := range xs {
		out[i] = m.Value(x)
	}
	return out
}

func (m *Copier) place(p Place) Place {
	q := Place{Global: p.Global}
	if p.Local != nil {
		q.Local = p.Local
		if m.Locals != nil {
			q.Local = m.Locals[p.Local]
		}
	}
	if p.Access != nil {
		q.Access = m.Value(p.Access)
	}
	for _, e := range p.Path {
		q.Path = append(q.Path, PathElem{Kind: e.Kind, Field: e.Field, Name: e.Name, Tag: e.Tag, Index: m.Value(e.Index), Lo: m.Value(e.Lo), Hi: m.Value(e.Hi)})
	}
	return q
}

// Instr copies one instruction with every reference remapped; positions
// are kept verbatim (offsets in the callee's file, which the copied block
// names when it is not the caller's).
func (m *Copier) Instr(in Instr) Instr {
	switch i := in.(type) {
	case *Const:
		return &Const{Dst: m.Value(i.Dst), Int: i.Int, Neg: i.Neg, Float: i.Float, Bool: i.Bool, Bytes: i.Bytes, Unit: i.Unit}
	case *Load:
		return &Load{Dst: m.Value(i.Dst), Place: m.place(i.Place), Pos: i.Pos}
	case *Store:
		return &Store{Place: m.place(i.Place), Src: m.Value(i.Src)}
	case *Move:
		return &Move{Dst: m.Value(i.Dst), Src: m.place(i.Src)}
	case *Drop:
		return &Drop{Place: m.place(i.Place), Type: i.Type, Pos: i.Pos}
	case *AccessBegin:
		return &AccessBegin{Dst: m.Value(i.Dst), Edit: i.Edit, Place: m.place(i.Place), Pos: i.Pos}
	case *AccessEnd:
		return &AccessEnd{Access: m.Value(i.Access), Release: i.Release, Recv: m.Value(i.Recv)}
	case *Call:
		return &Call{Dsts: m.ValueList(i.Dsts), Callee: i.Callee, Fn: m.Value(i.Fn), Args: m.ValueList(i.Args), Intrinsic: i.Intrinsic, Pos: i.Pos, Release: i.Release, TypeArgs: i.TypeArgs}
	case *Binary:
		return &Binary{Dst: m.Value(i.Dst), Op: i.Op, L: m.Value(i.L), R: m.Value(i.R), Mode: i.Mode}
	case *Unary:
		return &Unary{Dst: m.Value(i.Dst), Op: i.Op, X: m.Value(i.X)}
	case *Conv:
		return &Conv{Dst: m.Value(i.Dst), To: i.To, X: m.Value(i.X), Truncate: i.Truncate, Saturate: i.Saturate}
	case *CheckOverflow:
		return &CheckOverflow{Op: i.Op, L: m.Value(i.L), R: m.Value(i.R), Type: i.Type, Prov: i.Prov, Pos: i.Pos}
	case *CheckBounds:
		return &CheckBounds{Index: m.Value(i.Index), Lo: m.Value(i.Lo), Hi: m.Value(i.Hi), Len: m.Value(i.Len), Prov: i.Prov, Pos: i.Pos, HighProven: i.HighProven, HighNegative: i.HighNegative}
	case *CheckConv:
		return &CheckConv{X: m.Value(i.X), To: i.To, Prov: i.Prov, Pos: i.Pos}
	case *Len:
		return &Len{Dst: m.Value(i.Dst), Place: m.place(i.Place)}
	case *MakeStruct:
		return &MakeStruct{Dst: m.Value(i.Dst), Fields: m.ValueList(i.Fields)}
	case *MakeUnion:
		return &MakeUnion{Dst: m.Value(i.Dst), Tag: i.Tag, Fields: m.ValueList(i.Fields)}
	case *MakeArray:
		return &MakeArray{Dst: m.Value(i.Dst), Elems: m.ValueList(i.Elems)}
	case *Zero:
		return &Zero{Dst: m.Value(i.Dst)}
	case *Tag:
		return &Tag{Dst: m.Value(i.Dst), Place: m.place(i.Place)}
	case *FuncRef:
		return &FuncRef{Dst: m.Value(i.Dst), Name: i.Name, Pos: i.Pos}
	case *MakeClosure:
		return &MakeClosure{Dst: m.Value(i.Dst), Name: i.Name, Captures: m.ValueList(i.Captures), Pos: i.Pos}
	case *Trap:
		return &Trap{Kind: i.Kind, Pos: i.Pos}
	case *UnsafeBegin:
		return &UnsafeBegin{}
	case *UnsafeEnd:
		return &UnsafeEnd{}
	case *Copy:
		return &Copy{Dst: m.Value(i.Dst), Src: m.Value(i.Src)}
	case *Init:
		return &Init{Place: m.place(i.Place)}
	}
	panic(fmt.Sprintf("ir: copy: unknown instruction %T", in))
}

func (m *Copier) Term(t Term) Term {
	switch x := t.(type) {
	case *Br:
		return &Br{Target: m.Blocks[x.Target]}
	case *CondBr:
		return &CondBr{Cond: m.Value(x.Cond), Then: m.Blocks[x.Then], Else: m.Blocks[x.Else]}
	case *Switch:
		cases := map[int]*Block{}
		for k, b := range x.Cases {
			cases[k] = m.Blocks[b]
		}
		var def *Block
		if x.Default != nil {
			def = m.Blocks[x.Default]
		}
		return &Switch{Tag: m.Value(x.Tag), Cases: cases, Default: def}
	case *Ret:
		return &Ret{Vals: m.ValueList(x.Vals)}
	case *Unreachable:
		return &Unreachable{}
	}
	panic(fmt.Sprintf("ir: copy: unexpected terminator %T", t))
}

// Defs lists the SSA values defined by an instruction.
func Defs(in Instr) []*Value {
	switch i := in.(type) {
	case *Const:
		return []*Value{i.Dst}
	case *Load:
		return []*Value{i.Dst}
	case *Move:
		return []*Value{i.Dst}
	case *AccessBegin:
		return []*Value{i.Dst}
	case *Call:
		return i.Dsts
	case *Binary:
		return []*Value{i.Dst}
	case *Unary:
		return []*Value{i.Dst}
	case *Conv:
		return []*Value{i.Dst}
	case *Len:
		return []*Value{i.Dst}
	case *MakeStruct:
		return []*Value{i.Dst}
	case *MakeUnion:
		return []*Value{i.Dst}
	case *MakeArray:
		return []*Value{i.Dst}
	case *Zero:
		return []*Value{i.Dst}
	case *Tag:
		return []*Value{i.Dst}
	case *FuncRef:
		return []*Value{i.Dst}
	case *MakeClosure:
		return []*Value{i.Dst}
	case *Copy:
		return []*Value{i.Dst}
	}
	return nil
}

// Uses lists the values in reads, place operands included.
func Uses(in Instr) []*Value {
	var out []*Value
	add := func(xs ...*Value) {
		for _, x := range xs {
			if x != nil {
				out = append(out, x)
			}
		}
	}
	place := func(p Place) {
		add(p.Access)
		for _, e := range p.Path {
			add(e.Index, e.Lo, e.Hi)
		}
	}
	switch i := in.(type) {
	case *Load:
		place(i.Place)
	case *Store:
		place(i.Place)
		add(i.Src)
	case *Move:
		place(i.Src)
	case *Drop:
		place(i.Place)
	case *AccessBegin:
		place(i.Place)
	case *AccessEnd:
		add(i.Access, i.Recv)
	case *Call:
		add(i.Fn)
		add(i.Args...)
	case *Binary:
		add(i.L, i.R)
	case *Unary:
		add(i.X)
	case *Conv:
		add(i.X)
	case *CheckOverflow:
		add(i.L, i.R)
	case *CheckBounds:
		add(i.Index, i.Lo, i.Hi, i.Len)
	case *CheckConv:
		add(i.X)
	case *Len:
		place(i.Place)
	case *MakeStruct:
		add(i.Fields...)
	case *MakeUnion:
		add(i.Fields...)
	case *MakeArray:
		add(i.Elems...)
	case *Tag:
		place(i.Place)
	case *MakeClosure:
		add(i.Captures...)
	case *Copy:
		add(i.Src)
	case *Init:
		place(i.Place)
	}
	return out
}

// LiveInputs reports the values needed on entry to each block, including
// values only used by a successor. This IR carries joins in locals, not phis.
func LiveInputs(f *Func) map[*Block]map[*Value]bool {
	live := map[*Block]map[*Value]bool{}
	defined := map[*Block]map[*Value]bool{}
	for _, b := range f.Blocks {
		seen, need := map[*Value]bool{}, map[*Value]bool{}
		read := func(v *Value) {
			if !seen[v] {
				need[v] = true
			}
		}
		for _, in := range b.Instrs {
			for _, v := range Uses(in) {
				read(v)
			}
			for _, v := range Defs(in) {
				seen[v] = true
			}
		}
		switch t := b.Term.(type) {
		case *Ret:
			for _, v := range t.Vals {
				read(v)
			}
		case *CondBr:
			read(t.Cond)
		case *Switch:
			read(t.Tag)
		}
		live[b], defined[b] = need, seen
	}
	for changed := true; changed; {
		changed = false
		for i := len(f.Blocks) - 1; i >= 0; i-- {
			b := f.Blocks[i]
			for _, next := range successors(b) {
				for v := range live[next] {
					if !defined[b][v] && !live[b][v] {
						live[b][v] = true
						changed = true
					}
				}
			}
		}
	}
	return live
}

// Successors returns outgoing edges in deterministic block order.
func (b *Block) Successors() []*Block {
	out := successors(b)
	if _, ok := b.Term.(*Switch); ok {
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	}
	return out
}
