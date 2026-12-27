package ir

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/resolve"
)

func u64Type() resolve.Type { return &resolve.Prim{Name: "u64"} }

func nocopyStruct(name string) *resolve.Named {
	return &resolve.Named{Decl: &resolve.TypeDecl{
		Name:   name,
		Module: "m",
		Kind:   resolve.KindStruct,
		NoCopy: true,
		Fields: []*resolve.FieldDecl{
			{Name: "a", Type: u64Type()},
			{Name: "b", Type: u64Type()},
		},
	}}
}

func makeFunc(name string, rets ...resolve.Type) (*Module, *Func, *Block) {
	b := &Block{ID: 0, Name: "entry"}
	f := &Func{Name: name, File: "m.kern", Rets: rets, Entry: b, Blocks: []*Block{b}}
	m := &Module{Name: "m", Entry: name}
	m.Add(f)
	return m, f, b
}

func assertHasErr(t *testing.T, errs []error, substr string) {
	t.Helper()
	for _, err := range errs {
		if strings.Contains(err.Error(), substr) {
			return
		}
	}
	t.Fatalf("expected error containing %q, got %v", substr, errs)
}

func TestLineStartsAndLineCol(t *testing.T) {
	src := []byte("module m\nfunc main() {\n}\n")
	m := &Module{
		Name: "m",
		Files: []SourceFile{{
			Name:       "m.kern",
			LineStarts: LineStartsOf(src),
			Size:       len(src),
		}},
	}
	for _, tc := range []struct {
		file       string
		start, end int
		line, col  int
	}{
		{"m.kern", 0, 0, 0, 0},
		{"m.kern", 0, 6, 1, 1},
		{"m.kern", 9, 13, 2, 1},
		{"m.kern", 14, 18, 2, 6},
		{"m.kern", 23, 24, 3, 1},
		{"m.kern", len(src), len(src), 4, 1},
		{"m.kern", len(src) + 1, len(src) + 2, 0, 0},
		{"m.kern", -1, 1, 0, 0},
		{"other.kern", 1, 2, 0, 0},
	} {
		line, col := m.LineCol(tc.file, tc.start, tc.end)
		if line != tc.line || col != tc.col {
			t.Errorf("LineCol(%q, %d, %d) = (%d, %d), want (%d, %d)", tc.file, tc.start, tc.end, line, col, tc.line, tc.col)
		}
	}
}

func TestValidateValidFunction(t *testing.T) {
	m, f, b := makeFunc("m.ok", u64Type())
	nc := nocopyStruct("Box")
	loc := &Local{ID: 0, Name: "x", Type: nc}
	f.Locals = []*Local{loc}
	v0 := &Value{ID: 0, Type: nc}
	v1 := &Value{ID: 1, Type: u64Type()}
	b.Instrs = []Instr{
		&Store{Place: Place{Local: loc}, Src: v0},
		&Drop{Place: Place{Local: loc}},
		&Const{Dst: v1, Int: 7},
	}
	b.Term = &Ret{Vals: []*Value{v1}}
	if errs := Validate(m); len(errs) > 0 {
		t.Fatalf("unexpected validation errors: %v", errs)
	}
}

func TestValidateOwnershipViolations(t *testing.T) {
	nc := nocopyStruct("Box")

	t.Run("missing terminator", func(t *testing.T) {
		m, _, _ := makeFunc("m.noterm")
		assertHasErr(t, Validate(m), "no terminator")
	})

	t.Run("undeclared block file", func(t *testing.T) {
		m, _, b := makeFunc("m.badfile")
		b.File = "ghost.kern"
		b.Term = &Ret{}
		assertHasErr(t, Validate(m), "not declared by any function")
	})

	t.Run("move of uninitialized local", func(t *testing.T) {
		m, f, b := makeFunc("m.moveuninit")
		loc := &Local{ID: 0, Name: "x", Type: nc}
		f.Locals = []*Local{loc}
		b.Instrs = []Instr{&Move{Dst: &Value{ID: 0, Type: nc}, Src: Place{Local: loc}}}
		b.Term = &Ret{}
		assertHasErr(t, Validate(m), "move of %x which is uninitialized")
	})

	t.Run("store over owned nocopy without drop", func(t *testing.T) {
		m, f, b := makeFunc("m.overwrite")
		loc := &Local{ID: 0, Name: "x", Type: nc}
		f.Locals = []*Local{loc}
		v := &Value{ID: 0, Type: nc}
		b.Instrs = []Instr{
			&Store{Place: Place{Local: loc}, Src: v},
			&Store{Place: Place{Local: loc}, Src: v},
			&Drop{Place: Place{Local: loc}},
		}
		b.Term = &Ret{}
		assertHasErr(t, Validate(m), "store over owned local %x without a drop")
	})

	t.Run("owned nocopy local leaked at return", func(t *testing.T) {
		m, f, b := makeFunc("m.leak")
		loc := &Local{ID: 0, Name: "x", Type: nc}
		f.Locals = []*Local{loc}
		b.Instrs = []Instr{&Store{Place: Place{Local: loc}, Src: &Value{ID: 0, Type: nc}}}
		b.Term = &Ret{}
		assertHasErr(t, Validate(m), "local %x is still owned at return")
	})

	t.Run("static move disagreement at join", func(t *testing.T) {
		m, f, entry := makeFunc("m.join")
		loc := &Local{ID: 0, Name: "x", Type: nc}
		f.Locals = []*Local{loc}
		bThen := &Block{ID: 1, Name: "then"}
		bElse := &Block{ID: 2, Name: "else"}
		bMerge := &Block{ID: 3, Name: "merge"}
		f.Blocks = append(f.Blocks, bThen, bElse, bMerge)
		cond := &Value{ID: 0, Type: &resolve.Prim{Name: "bool"}}
		entry.Instrs = []Instr{
			&Store{Place: Place{Local: loc}, Src: &Value{ID: 1, Type: nc}},
			&Const{Dst: cond, Bool: true},
		}
		entry.Term = &CondBr{Cond: cond, Then: bThen, Else: bElse}
		bThen.Instrs = []Instr{&Drop{Place: Place{Local: loc}}}
		bThen.Term = &Br{Target: bMerge}
		bElse.Term = &Br{Target: bMerge}
		bMerge.Term = &Ret{}
		assertHasErr(t, Validate(m), "owned on one path")
	})
}

func TestValidateAccessAndCheckViolations(t *testing.T) {
	nc := nocopyStruct("Pair")
	editAcc := &resolve.Access{Edit: true, Elem: nc}
	viewAcc := &resolve.Access{Edit: false, Elem: nc}
	editField := &resolve.Access{Edit: true, Elem: u64Type()}

	t.Run("conflicting overlapping accesses", func(t *testing.T) {
		m, f, b := makeFunc("m.conflict")
		loc := &Local{ID: 0, Name: "p", Type: nc}
		f.Locals = []*Local{loc}
		a1 := &Value{ID: 1, Type: editAcc}
		a2 := &Value{ID: 2, Type: viewAcc}
		b.Instrs = []Instr{
			&Store{Place: Place{Local: loc}, Src: &Value{ID: 0, Type: nc}},
			&AccessBegin{Dst: a1, Place: Place{Local: loc}, Edit: true},
			&AccessBegin{Dst: a2, Place: Place{Local: loc}, Edit: false},
			&AccessEnd{Access: a2},
			&AccessEnd{Access: a1},
			&Drop{Place: Place{Local: loc}},
		}
		b.Term = &Ret{}
		assertHasErr(t, Validate(m), "conflicts with open access")
	})

	t.Run("disjoint field edit accesses allowed", func(t *testing.T) {
		m, f, b := makeFunc("m.disjoint")
		loc := &Local{ID: 0, Name: "p", Type: nc}
		f.Locals = []*Local{loc}
		a1 := &Value{ID: 1, Type: editField}
		a2 := &Value{ID: 2, Type: editField}
		b.Instrs = []Instr{
			&Store{Place: Place{Local: loc}, Src: &Value{ID: 0, Type: nc}},
			&AccessBegin{Dst: a1, Place: Place{Local: loc, Path: []PathElem{{Kind: PathField, Field: 0}}}, Edit: true},
			&AccessBegin{Dst: a2, Place: Place{Local: loc, Path: []PathElem{{Kind: PathField, Field: 1}}}, Edit: true},
			&AccessEnd{Access: a2},
			&AccessEnd{Access: a1},
			&Drop{Place: Place{Local: loc}},
		}
		b.Term = &Ret{}
		if errs := Validate(m); len(errs) > 0 {
			t.Fatalf("disjoint field accesses should validate: %v", errs)
		}
	})

	t.Run("second-class value stored or leaked", func(t *testing.T) {
		m, f, b := makeFunc("m.escape")
		loc := &Local{ID: 0, Name: "p", Type: nc}
		slot := &Local{ID: 1, Name: "s", Type: viewAcc}
		f.Locals = []*Local{loc, slot}
		a1 := &Value{ID: 1, Type: viewAcc}
		b.Instrs = []Instr{
			&Store{Place: Place{Local: loc}, Src: &Value{ID: 0, Type: nc}},
			&AccessBegin{Dst: a1, Place: Place{Local: loc}},
			&Store{Place: Place{Local: slot}, Src: a1},
			&Drop{Place: Place{Local: loc}},
		}
		b.Term = &Ret{}
		errs := Validate(m)
		assertHasErr(t, errs, "second-class value")
		assertHasErr(t, errs, "still open at return")
	})

	t.Run("provenance and unsafe invariants", func(t *testing.T) {
		m, _, b := makeFunc("m.checks")
		v0 := &Value{ID: 0, Type: u64Type()}
		v1 := &Value{ID: 1, Type: u64Type()}
		b.Instrs = []Instr{
			&Const{Dst: v0, Int: 1},
			&Const{Dst: v1, Int: 2},
			&CheckBounds{Index: v0, Len: v1, Prov: Provenance{Label: "proven"}}, // missing ProvenBy
			&CheckOverflow{Op: "+", L: v0, R: v1},                              // missing Label
			&Call{Callee: "c_fn", Intrinsic: "extern c_fn"},                    // outside unsafe
			&UnsafeEnd{},                                                       // unmatched
		}
		b.Term = &Ret{}
		errs := Validate(m)
		assertHasErr(t, errs, "proven check without proven_by")
		assertHasErr(t, errs, "check_overflow without provenance")
		assertHasErr(t, errs, "extern call c_fn outside unsafe")
		assertHasErr(t, errs, "unsafe_end without unsafe_begin")
	})
}

func TestPrintModule(t *testing.T) {
	m, f, b := makeFunc("m.main", u64Type())
	m.Globals = []*Global{
		{Name: "G", Type: u64Type(), Init: uint64(5), ReadOnly: true},
		{Name: "T", Type: u64Type(), Init: uint64(0)},
	}
	m.Tests = []string{"m.test_one"}
	m.TestSetup = []string{"m.setup"}
	m.TestTeardown = []string{"m.teardown"}
	v0 := &Value{ID: 0, Type: u64Type()}
	b.File = "m.kern"
	b.Instrs = []Instr{&Const{Dst: v0, Int: 42}}
	b.Term = &Ret{Vals: []*Value{v0}}
	// inlined functions must be omitted from Print output
	m.Add(&Func{Name: "m.gone", Inlined: true})
	_ = f

	out := Print(m)
	for _, want := range []string{
		"module m",
		"entry m.main",
		"test m.test_one",
		"setup m.setup",
		"teardown m.teardown",
		"const @G: u64 = 5",
		"thread_local @T: u64 = 0",
		"bb0.entry [file m.kern]:",
		"ret %v0",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("Print output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "m.gone") {
		t.Errorf("inlined function appeared in Print output:\n%s", out)
	}
}
