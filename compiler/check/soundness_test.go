package check_test

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func checkProgram(t *testing.T, src string) []diag.Diagnostic {
	t.Helper()
	prog := resolve.Resolve([]*source.File{{Name: "t.kern", Bytes: []byte(src)}})
	if len(prog.Diags) > 0 {
		t.Fatalf("unexpected resolve diagnostics: %v", prog.Diags)
	}
	return check.Check(prog)
}

func hasCode(ds []diag.Diagnostic, code diag.Code) bool {
	for _, d := range ds {
		if d.Code == code {
			return true
		}
	}
	return false
}

func diagSummary(ds []diag.Diagnostic) string {
	var out []string
	for _, d := range ds {
		out = append(out, string(d.Code)+": "+d.Message)
	}
	return strings.Join(out, "; ")
}

func TestWave1SoundnessRejections(t *testing.T) {
	cases := []struct {
		name string
		code diag.Code
		src  string
	}{
		{
			name: "match_move_view_param",
			code: "OWN_PARTIAL_MOVE",
			src: `module t
func steal(u: view[Option[Vec[i64]]]) {
    match move u {
        Some(v) => {}
        None => {}
    }
}
`,
		},
		{
			name: "match_move_edit_param",
			code: "OWN_PARTIAL_MOVE",
			src: `module t
func steal(u: edit[Option[Vec[i64]]]) {
    match move u {
        Some(v) => {}
        None => {}
    }
}
`,
		},
		{
			name: "match_move_with_binding",
			code: "OWN_PARTIAL_MOVE",
			src: `module t
func steal(v: edit[Vec[Option[Vec[i64]]]]) {
    with u := v.at(0usize) {
        match move u {
            Some(x) => {}
            None => {}
        }
    }
}
`,
		},
		{
			name: "match_move_closure_capture",
			code: "OWN_PARTIAL_MOVE",
			src: `module t
func run(f: closure()) { f() }
func steal() {
    u := Some(Vec[i64].new())
    run(|| {
        match move u {
            Some(v) => {}
            None => {}
        }
    })
}
`,
		},
		{
			name: "paren_closure_conflict",
			code: "ACC_CONFLICT",
			src: `module t
func both(x: edit[i64], f: closure()) { f() }
func bad() {
    x := 1i64
    both(x, (|| { x = 2i64 }))
}
`,
		},
		{
			name: "paren_closure_use_after_move",
			code: "OWN_USE_AFTER_MOVE",
			src: `module t
func run(f: closure()) { f() }
func bad() {
    v := Vec[i64].new()
    drop(v)
    run((|| { n := v.len(); if n > 0usize {} }))
}
`,
		},
		{
			name: "closure_capture_with_write",
			code: "ACC_CONFLICT",
			src: `module t
func alias(v: view[[4]i64], f: closure()) { f() }
func bad() {
    a := [1i64, 2i64, 3i64, 4i64]
    alias(a, || { with s := a[0usize:2usize] { s[0usize] = 99i64 } })
}
`,
		},
		{
			name: "closure_capture_match_write",
			code: "ACC_CONFLICT",
			src: `module t
func alias(v: view[Option[i64]], f: closure()) { f() }
func bad() {
    opt := Some(1i64)
    alias(opt, || {
        match opt {
            Some(x) => { x = 99i64 }
            None => {}
        }
    })
}
`,
		},
		{
			name: "scoped_spawn_nested_block_conflict",
			code: "ACC_CONFLICT",
			src: `module t
func worker(x: edit[i64]) { x = 1i64 }
func bad() -> Result[(), SpawnErr] {
    x := 0i64
    with s := thread.scope() {
        if true {
            j := s.spawn(worker, x)?
            drop(j)
        }
        x = 42i64
    }
    return Ok(())
}
`,
		},
		{
			name: "scoped_spawn_inner_mutex_guard",
			code: "ACC_LIVE_ACROSS_SPAWN",
			src: `module t
func worker(x: edit[i64]) { x = 1i64 }
func bad() -> Result[(), SpawnErr] {
    m := Mutex[i64].new(0i64)
    with s := thread.scope() {
        with g := m.lock() {
            j := s.spawn(worker, g)?
            drop(j)
        }
    }
    return Ok(())
}
`,
		},
		{
			name: "partial_out_field_replace_conflict",
			code: "ACC_CONFLICT",
			src: `module t
struct Pair nocopy { a: Vec[i64]; b: i64 }
func bad(x: out Pair) {
    x.a = Vec[i64].new()
    x.a.push(1i64)
    with s := x.a.as_view() {
        x.a = Vec[i64].new()
        n := s[0usize]
        if n > 0i64 {}
    }
    x.b = 0i64
}
`,
		},
		{
			name: "partial_out_whole_replace_conflict",
			code: "ACC_CONFLICT",
			src: `module t
struct Pair nocopy { a: Vec[i64]; b: i64 }
func bad(x: out Pair) {
    x.a = Vec[i64].new()
    x.a.push(1i64)
    with s := x.a.as_view() {
        x = Pair { a: Vec[i64].new(), b: 0i64 }
        n := s[0usize]
        if n > 0i64 {}
    }
}
`,
		},
		{
			name: "paren_fallible_out_unhandled",
			code: "INIT_OUT_RESULT_UNHANDLED",
			src: `module t
func init_x(x: out i64) -> Result[(), u8] { x = 1i64; return Ok(()) }
func bad() {
    var x: i64
    r := (init_x(out x))
    match r {
        Ok(u) => {}
        Err(e) => {}
    }
}
`,
		},
		{
			name: "nested_fallible_out_unhandled",
			code: "INIT_OUT_RESULT_UNHANDLED",
			src: `module t
func init_x(x: out i64) -> Result[(), u8] { x = 1i64; return Ok(()) }
func eat(r: Result[(), u8]) {}
func bad() {
    var x: i64
    eat(init_x(out x))
}
`,
		},
		{
			name: "wildcard_only_fallible_out",
			code: "INIT_OUT_RESULT_UNHANDLED",
			src: `module t
func init_x(x: out i64) -> Result[(), u8] { x = 1i64; return Ok(()) }
func bad() {
    var x: i64
    match init_x(out x) {
        _ => {}
    }
}
`,
		},
		{
			name: "atomic_ordering_local_variable",
			code: "ATOMIC_INVALID_ORDERING",
			src: `module t
func bad(a: view[Atomic[u32]], relaxed: Ordering) -> u32 {
    return a.load(relaxed)
}
`,
		},
		{
			name: "atomic_fetch_add_local_variable",
			code: "ATOMIC_INVALID_ORDERING",
			src: `module t
func bad(a: view[Atomic[u32]], seq_cst: Ordering) -> u32 {
    return a.fetch_add(1u32, seq_cst)
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds := checkProgram(t, tc.src)
			if !hasCode(ds, tc.code) {
				t.Errorf("expected %s, got: %s", tc.code, diagSummary(ds))
			}
		})
	}
}

func TestWave1SoundnessAccepted(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "closure_readonly_with_view_ok",
			src: `module t
func alias(v: view[[4]i64], f: closure()) { f() }
func ok() {
    a := [1i64, 2i64, 3i64, 4i64]
    alias(a, || { with s := a[0usize:2usize] { n := s[0usize]; if n > 0i64 {} } })
}
`,
		},
		{
			name: "partial_out_disjoint_field_ok",
			src: `module t
struct Pair nocopy { a: Vec[i64]; b: i64 }
func ok(x: out Pair) {
    x.a = Vec[i64].new()
    x.a.push(1i64)
    with s := x.a.as_view() {
        x.b = s[0usize]
    }
}
`,
		},
		{
			name: "fallible_out_err_then_wild_ok",
			src: `module t
func init_x(x: out Vec[i64]) -> Result[(), u8] { x = Vec[i64].new(); return Ok(()) }
func ok() -> usize {
    var x: Vec[i64]
    match init_x(out x) {
        Err(e) => { return 0usize }
        _ => { return x.len() }
    }
}
`,
		},
		{
			name: "match_move_owned_and_copy_ok",
			src: `module t
func ok(v: own Option[Vec[i64]]) -> u64 {
    match move v {
        Some(xs) => { n := xs.len(); if n > 0usize {} }
        None => {}
    }
    c := Some(7u64)
    match move c {
        Some(n) => { return n }
        None => { return 0u64 }
    }
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if ds := checkProgram(t, tc.src); len(ds) > 0 {
				t.Errorf("expected no diagnostics, got: %s", diagSummary(ds))
			}
		})
	}
}

func TestReturnedPlacePermissions(t *testing.T) {
	for _, stmt := range []string{
		"old := take(v.get(0usize))",
		"old := replace(v.get(0usize), 1u64)",
	} {
		t.Run(stmt, func(t *testing.T) {
			ds := checkProgram(t, "module t\nfunc f(v: edit[Vec[u64]]) { "+stmt+" }")
			if !hasCode(ds, "ACC_PERMISSION_ESCALATION") {
				t.Fatalf("expected a read-only projection diagnostic, got %s", diagSummary(ds))
			}
		})
	}
	ds := checkProgram(t, `module t
func f(v: edit[Vec[u64]]) {
    a := replace(v.at(0usize), 1u64)
    b := take(v.at(0usize))
    v.at(0usize) = a + b
}`)
	if len(ds) != 0 {
		t.Fatal(diagSummary(ds))
	}
}
