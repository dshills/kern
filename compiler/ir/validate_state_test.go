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
		name                 string
		def                  Instr
		want, separateFields bool
	}{
		{"different literals", &Const{Dst: b, Int: 1}, false, false},
		{"same literal", &Const{Dst: b, Int: 0}, true, false},
		{"unknown", &Call{Dsts: []*Value{b}}, true, true},
	} {
		f := &Func{Blocks: []*Block{{Instrs: []Instr{&Const{Dst: a}}}, {Instrs: []Instr{tc.def}}}}
		v := validator{f: f}
		if got := v.overlap(left, right); got != tc.want {
			t.Errorf("%s: overlap=%v", tc.name, got)
		}
		x := append(left, PathElem{Kind: PathField, Field: 0})
		y := append(right, PathElem{Kind: PathField, Field: 1})
		if got := v.overlap(x, y); got != tc.separateFields {
			t.Errorf("%s, different fields: overlap=%v", tc.name, got)
		}
	}
}

func TestValidatorSliceOverlap(t *testing.T) {
	zero, one, two, max, unknown := &Value{}, &Value{}, &Value{}, &Value{}, &Value{}
	v := validator{consts: map[*Value]*Const{
		zero: {}, one: {Int: 1}, two: {Int: 2}, max: {Int: ^uint64(0)},
	}}
	first := PathElem{Kind: PathSlice, Lo: zero, Hi: one}
	for _, tc := range []struct {
		name    string
		path    PathElem
		overlap bool
	}{
		{"same", first, true},
		{"adjacent", PathElem{Kind: PathSlice, Lo: one, Hi: two}, false},
		{"larger", PathElem{Kind: PathSlice, Lo: zero, Hi: two}, true},
		{"dynamic", PathElem{Kind: PathSlice, Lo: one, Hi: unknown}, true},
		{"open", PathElem{Kind: PathSlice, Lo: one}, true},
		{"reversed", PathElem{Kind: PathSlice, Lo: two, Hi: one}, true},
		{"inside", PathElem{Kind: PathIndex, Index: zero}, true},
		{"end", PathElem{Kind: PathIndex, Index: one}, false},
		{"unknown index", PathElem{Kind: PathIndex, Index: unknown}, true},
		{"overflow", PathElem{Kind: PathIndex, Index: max}, true},
	} {
		a, b := []PathElem{first}, []PathElem{tc.path}
		if v.overlap(a, b) != tc.overlap || v.overlap(b, a) != tc.overlap {
			t.Errorf("%s: expected overlap=%v in both directions", tc.name, tc.overlap)
		}
	}
}

// A guard may be reborrowed while a scoped worker views the lock, and only
// then: not beside a view nobody lent to a worker, not beside a worker's
// edit, not beside a worker inside the lock, and not without the release
// that makes the edit a guard.
func TestGuardBesideWorkerView(t *testing.T) {
	lock := &resolve.Named{Decl: &resolve.TypeDecl{
		Name: "Lock", NoCopy: true, AssertInterior: true,
		Fields: []*resolve.FieldDecl{{Name: "n", Type: u64Type()}},
	}}
	plain := nocopyStruct("Plain")
	for _, tc := range []struct {
		name    string
		owner   resolve.Type
		lent    resolve.Type
		edit    bool // the worker's access
		spawned bool
		release string
		ok      bool
	}{
		{"shared lock", lock, lock, false, true, "unlock", true},
		{"no worker", lock, lock, false, false, "unlock", false},
		{"worker edit", lock, lock, true, true, "unlock", false},
		{"worker inside the lock", lock, u64Type(), false, true, "unlock", false},
		{"no release", lock, lock, false, true, "", false},
		{"not interior", plain, plain, false, true, "unlock", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, f, b := makeFunc("m.guard")
			x := &Local{Name: "x", Type: tc.owner, Conv: 1}
			f.Params, f.Locals = []*Local{x}, []*Local{x}
			lent := &Value{ID: 1, Type: &resolve.Access{Edit: tc.edit, Elem: tc.lent}}
			recv := &Value{ID: 2, Type: &resolve.Access{Elem: tc.owner}}
			guard := &Value{ID: 3, Type: &resolve.Access{Edit: true, Elem: u64Type()}}
			arg := &Value{ID: 4, Type: &resolve.Access{Edit: true, Elem: u64Type()}}
			// the path keeps x's accesses from counting as the parameter's own
			field := Place{Local: x, Path: []PathElem{{Kind: PathField}}}
			b.Instrs = []Instr{&AccessBegin{Dst: lent, Edit: tc.edit, Place: field}}
			if tc.spawned {
				b.Instrs = append(b.Instrs, &Call{Intrinsic: "scope.spawn", Args: []*Value{lent}})
			}
			b.Instrs = append(b.Instrs,
				&AccessBegin{Dst: recv, Place: field},
				&Call{Callee: "lock", Dsts: []*Value{guard}, Args: []*Value{recv}, Release: tc.release},
				&AccessBegin{Dst: arg, Edit: true, Place: Place{Access: guard}},
				&AccessEnd{Access: arg}, &AccessEnd{Access: guard}, &AccessEnd{Access: recv}, &AccessEnd{Access: lent},
			)
			b.Term = &Ret{}
			errs := Validate(m)
			if tc.ok {
				if len(errs) != 0 {
					t.Fatal(errs)
				}
				return
			}
			// the reborrow itself is refused, whatever else is
			assertHasErr(t, errs, "access to *%v3 conflicts with open access %v1")
		})
	}
}
