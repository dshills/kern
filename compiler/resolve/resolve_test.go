package resolve

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/source"
)

func resolveSrc(t *testing.T, src string) *Program {
	t.Helper()
	return Resolve([]*source.File{{Name: "t.kern", Bytes: []byte(src)}})
}

func codes(p *Program) string {
	var out []string
	for _, d := range p.Diags {
		out = append(out, string(d.Code)+"@"+d.Message)
	}
	return strings.Join(out, "\n")
}

func TestOrderingRequiresNumbers(t *testing.T) {
	for _, expr := range []string{"true < false", "[1, 2] >= [2, 1]", "false <= true", "[1] > [0]"} {
		src := "module m\nfunc f() -> bool { return " + expr + " }"
		if p := resolveSrc(t, src); len(p.Diags) != 1 || p.Diags[0].Code != "TYPE_MISMATCH" {
			t.Errorf("%s: expected TYPE_MISMATCH, got %s", expr, codes(p))
		}
	}
	for _, expr := range []string{"true != false", "[1, 2] == [2, 1]", "2u32 <= 3u32", "1.0f32 > 2.0f32"} {
		src := "module m\nfunc f() -> bool { return " + expr + " }"
		if p := resolveSrc(t, src); len(p.Diags) != 0 {
			t.Errorf("%s: %s", expr, codes(p))
		}
	}
}

func TestResolveBasics(t *testing.T) {
	p := resolveSrc(t, `module m
struct Page { id: u64; data: [8]u8 }
struct Node { keys: [4]u64; count: u32 }

func checksum(data: view[]u8) -> u64 {
    total := 0u64
    for b in data { total = total + u64(b) }
    return total
}

func sum_page(p: view[Page]) -> u64 {
    return checksum(p.data) + p.id
}

func make(id: u64) -> Page {
    return Page { id: id, data: buf() }
}

func buf() -> [8]u8 { var b: [8]u8; return b }

func split(pool: edit[Pool[Node]], a: PoolId[Node], b: PoolId[Node]) -> Result[u32, AllocErr] {
    with l, r := pool.get2(a, b) {
        r.count = l.count
        l.count = 0u32
    }
    n := Node { keys: pool.get(a).keys, count: 1u32 }
    id := pool.alloc(n)?
    match pool.alloc(Node { keys: pool.get(id).keys, count: 2u32 }) {
        Ok(x) => return Ok(x.index)
        Err(e) => return Err(e)
    }
}

func go_thread(v: own Vec[u64]) -> usize { return v.len() }

func spawn_it(v: own Vec[u64]) -> Result[usize, SpawnErr] {
    t := thread.spawn(go_thread, v)?
    return Ok(t.join())
}
`)
	if len(p.Diags) != 0 {
		t.Fatalf("unexpected diagnostics:\n%s", codes(p))
	}
}

func TestResolveErrors(t *testing.T) {
	cases := map[string]string{
		"TYPE_MISMATCH":            "module m\nfunc f() -> u64 { return true }\n",
		"NAME_UNRESOLVED":          "module m\nfunc f() -> u64 { return zz }\n",
		"PARAM_OWN_REQUIRED":       "module m\nfunc f(v: Vec[u64]) { }\n",
		"ACC_UNBOUND_PROJECTION":   "module m\nfunc f(v: edit[Vec[Box[u64]]]) { x := v.at(0usize) }\n",
		"MATCH_NOT_EXHAUSTIVE":     "module m\nfunc f(r: view[Result[u64, u8]]) { match r { Ok(v) => {} } }\n",
		"CONSTRAINT_UNSATISFIED":   "module m\nfunc g[T: Copy](x: T) { }\nfunc f(v: own Vec[u64]) { g[Vec[u64]](v) }\n",
		"FFI_UNSUPPORTED_TYPE":     "module m\nextern \"C\" func p(v: view[u8]) -> i32\n",
		"UNSAFE_OP_OUTSIDE_UNSAFE": "module m\nextern \"C\" func p(v: i32) -> i32\nfunc f() -> i32 { return p(1i32) }\n",
		"SEND_NOT_SEND":            "module m\nfunc w(p: own RawPtr[u8]) -> u64 { return 0u64 }\nfunc f(p: RawPtr[u8]) { r := thread.spawn(w, p) }\n",
		"TYPE_QUESTION_MISMATCH":   "module m\nfunc g() -> Result[u64, u8] { return Ok(1u64) }\nfunc f() -> u64 { return g()? }\n",
	}
	for want, src := range cases {
		p := resolveSrc(t, src)
		found := false
		for _, d := range p.Diags {
			if string(d.Code) == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: expected %s, got:\n%s", want, want, codes(p))
		}
	}
}

func TestWave1ResolveSafety(t *testing.T) {
	cases := []struct {
		name string
		code string
		src  string
	}{
		{
			name: "renamed_impl_param_type_confusion",
			code: "TYPE_MISMATCH",
			src: `module m
struct Wrap[T] { val: T }
impl Wrap[U] {
    func get(view self) -> U { return self.val }
}
func bad() -> f64 {
    w := Wrap[i64] { val: 42i64 }
    return w.get()
}
`,
		},
		{
			name: "permuted_impl_params_type_safety",
			code: "TYPE_MISMATCH",
			src: `module m
struct Pair[A, B] { a: A; b: B }
impl Pair[B, A] {
    func first(view self) -> B { return self.a }
}
func bad() -> bool {
    p := Pair[i64, bool] { a: 1i64, b: true }
    return p.first()
}
`,
		},
		{
			name: "method_type_param_shadows_owner",
			code: "NAME_DUPLICATE",
			src: `module m
struct Wrap[T] { val: T }
impl Wrap[T] {
    func id[T](view self, x: T) -> T { return x }
}
`,
		},
		{
			name: "conditional_impl_different_constraint",
			code: "TYPE_MISMATCH",
			src: `module m
interface Tag { func tag(view self) -> u64 }
struct Wrap[T: Copy] { val: T }
impl[T: Send] Tag for Wrap[T] {
    func tag(view self) -> u64 { return 1u64 }
}
`,
		},
		{
			name: "duplicate_thread_local",
			code: "NAME_DUPLICATE",
			src: `module m
thread_local g: u32 = 0u32
thread_local g: u32 = 1u32
`,
		},
		{
			name: "atomic_non_copy_struct",
			code: "TYPE_MISMATCH",
			src: `module m
func bad() {
    a := Atomic[Vec[i64]].new(Vec[i64].new())
    v := a.load(seq_cst)
    drop(v)
}
`,
		},
		{
			name: "atomic_float",
			code: "TYPE_MISMATCH",
			src: `module m
func bad(a: view[Atomic[f64]]) -> f64 {
    return a.load(seq_cst)
}
`,
		},
		{
			name: "atomic_bool_fetch_add",
			code: "TYPE_MISMATCH",
			src: `module m
func bad(a: view[Atomic[bool]]) -> bool {
    return a.fetch_add(true, seq_cst)
}
`,
		},
		{
			name: "unknown_release_function",
			code: "NAME_UNRESOLVED",
			src: `module m
struct Boxed { x: i64 }
impl Boxed {
    func get(view self) -> view[i64] release nonexistent {
        return self.x
    }
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := resolveSrc(t, tc.src)
			found := false
			for _, d := range p.Diags {
				if string(d.Code) == tc.code {
					found = true
				}
			}
			if !found {
				t.Errorf("expected %s, got:\n%s", tc.code, codes(p))
			}
		})
	}

	// Valid renamed impl param must still resolve and type-check cleanly.
	ok := resolveSrc(t, `module m
struct Wrap[T] { val: T }
impl Wrap[U] {
    func get(view self) -> U { return self.val }
}
func good() -> i64 {
    w := Wrap[i64] { val: 42i64 }
    return w.get()
}
`)
	if len(ok.Diags) != 0 {
		t.Fatalf("expected clean resolve for renamed impl param, got:\n%s", codes(ok))
	}
}

// A variant missing its payload has no usable value. Continuing to infer
// the union or call that value used to bury the constructor error.
func TestIncompleteVariantDiagnostics(t *testing.T) {
	for _, expr := range []string{"(Err)(1u8)", "(Result.Err)(1u8)", "(Result[(), u8].Err)(1u8)", "Err()", "Err(1u8, 2u8)"} {
		src := "module m\nfunc f() -> Result[(), u8] { return " + expr + " }"
		if p := resolveSrc(t, src); len(p.Diags) != 1 || p.Diags[0].Code != "CALL_ARITY" {
			t.Errorf("%s: expected a single CALL_ARITY, got %s", expr, codes(p))
		}
	}
	// Still visit supplied payload fields even when another is missing.
	p := resolveSrc(t, "module m\nunion Pair { Both(u8, u8) }\nfunc f() -> Pair { return Both(false) }")
	if len(p.Diags) != 2 || !strings.Contains(codes(p), "CALL_ARITY") || !strings.Contains(codes(p), "TYPE_MISMATCH") {
		t.Fatalf("missing payload diagnostics: %s", codes(p))
	}
}
