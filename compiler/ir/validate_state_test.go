package ir

import (
	"testing"

	"github.com/dshills/kern/compiler/resolve"
)

func TestValidatePlaceRoots(t *testing.T) {
	local := &Local{Type: u64Type()}
	global := &Global{Type: u64Type()}
	access := &Value{Type: &resolve.Access{Elem: u64Type()}}
	for _, p := range []Place{
		{Path: []PathElem{{Kind: PathField}, {Kind: PathVariant}}},
		{Local: local, Access: access},
		{Local: local, Global: global},
		{Global: global, Access: access},
		{Global: global, Access: access, Local: local},
	} {
		for _, in := range []Instr{
			&Load{Place: p}, &Store{Place: p}, &Move{Src: p}, &Drop{Place: p},
			&AccessBegin{Place: p}, &Len{Place: p}, &Tag{Place: p}, &Init{Place: p},
		} {
			m, _, b := makeFunc("m.bad")
			b.Instrs, b.Term = []Instr{in}, &Ret{}
			assertHasErr(t, Validate(m), "exactly one place root")
		}
	}
	m, f, b := makeFunc("m.projection")
	b.Term = &Ret{}
	b.Instrs = []Instr{&Load{Place: Place{Global: global}, Dst: &Value{Type: global.Type}}}
	m.Globals = []*Global{global}
	if errs := Validate(m); len(errs) != 0 {
		t.Fatal(errs)
	}
	f.Blocks = append(f.Blocks, &Block{ID: 1, Instrs: []Instr{&Load{}}, Term: &Ret{}})
	assertHasErr(t, Validate(m), "exactly one place root")
}

func TestAccessStateAcrossBranches(t *testing.T) {
	m, f, entry := makeFunc("m.fork")
	x := &Local{Type: u64Type()}
	f.Locals = []*Local{x}
	a := &Value{ID: 1, Type: &resolve.Access{Edit: true, Elem: x.Type}}
	left, right := &Block{ID: 1}, &Block{ID: 2}
	merge := &Block{ID: 3, Term: &Ret{}}
	f.Blocks = append(f.Blocks, left, right, merge)
	entry.Instrs = []Instr{
		&Store{Place: Place{Local: x}, Src: &Value{Type: x.Type}},
		&AccessBegin{Place: Place{Local: x}, Dst: a, Edit: true},
	}
	entry.Term = &CondBr{Cond: &Value{ID: 2, Type: &resolve.Prim{Name: "bool"}}, Then: left, Else: right}
	for _, b := range []*Block{left, right} {
		b.Instrs = []Instr{&AccessEnd{Access: a}}
		b.Term = &Br{Target: merge}
	}
	// Ending an access along one edge cannot close it on the other.
	if errs := Validate(m); len(errs) != 0 {
		t.Fatal(errs)
	}
	right.Instrs = nil
	assertHasErr(t, Validate(m), "open on one path and closed on another")
	left.Instrs, right.Instrs = right.Instrs, left.Instrs
	assertHasErr(t, Validate(m), "closed on one path and open on another")
}

func TestValidatorLoopSnapshot(t *testing.T) {
	m, f, entry := makeFunc("m.loop")
	x := &Local{Name: "x", Type: nocopyStruct("Resource")}
	f.Locals = []*Local{x}
	entry.Instrs = []Instr{&Store{Place: Place{Local: x}, Src: &Value{Type: x.Type}}}
	header := &Block{ID: 1, Name: "header"}
	back := &Block{ID: 2}
	f.Blocks = append(f.Blocks, header, back)
	entry.Term = &Br{Target: header}
	header.Instrs = []Instr{&Drop{Place: Place{Local: x}}}
	header.Term = &Br{Target: back}
	back.Term = &Br{Target: header}
	// The loop must join against the input to the header, before its drop.
	assertHasErr(t, Validate(m), "moved on one path and owned on another")
	back.Instrs = []Instr{&Store{Place: Place{Local: x}, Src: &Value{Type: x.Type}}}
	if errs := Validate(m); len(errs) != 0 {
		t.Fatal(errs)
	}
}

func TestValidatorIndexOverlap(t *testing.T) {
	a, b := &Value{ID: 1}, &Value{ID: 2}
	left := []PathElem{{Kind: PathIndex, Index: a}}
	right := []PathElem{{Kind: PathIndex, Index: b}}
	for _, tc := range []struct {
		name string
		def  Instr
		want bool
	}{
		{"different literals", &Const{Dst: b, Int: 1}, false},
		{"same literal", &Const{Dst: b, Int: 0}, true},
		{"unknown", &Call{Dsts: []*Value{b}}, true},
	} {
		f := &Func{Blocks: []*Block{{Instrs: []Instr{&Const{Dst: a}}}, {Instrs: []Instr{tc.def}}}}
		v := validator{f: f}
		if got := v.overlap(left, right); got != tc.want {
			t.Errorf("%s: overlap=%v", tc.name, got)
		}
	}
}
