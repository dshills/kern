package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// Use two specializations with different widths. Reusing the first bound's
// result type would lose the upper bits of the second result.
func TestSelfhostInterfaceArgs(t *testing.T) {
	const dispatch = `module demo
interface A[T] {
    func get(view self) -> T
    func seed() -> T
}
impl A[u8] for u16 {
    func get(view self) -> u8 { return u8(self) }
    func seed() -> u8 { return 5u8 }
}
impl A[u32] for u64 {
    func get(view self) -> u32 { return u32(self) }
    func seed() -> u32 { return 70000u32 }
}
func fixed[U: A[u8]](x: view[U]) -> u8 { return x.get() + U.seed() }
func read[T, U: A[T]](x: view[U]) -> T { return x.get() }
func forward[T, U: A[T]](x: view[U]) -> T { return read[T, U](x) }
func seed[T, U: A[T]]() -> T { return U.seed() }
struct Holder[C] { v: C }
impl Holder[C] {
    func narrow(view self) -> u8 where C: A[u8] { return self.v.get() + C.seed() }
}
struct Pair[V, C] { v: V; c: C }
impl Pair[V, C] {
    func wide(view self) -> V where C: A[V] { return forward[V, C](self.c) }
}
func main() {
    a := 37u16
    b := 65537u64
    print_u64(u64(fixed(a))); println()
    print_u64(u64(forward[u8, u16](a))); println()
    print_u64(u64(forward[u32, u64](b))); println()
    print_u64(u64(seed[u32, u64]())); println()
    h := Holder[u16] { v: 2u16 }
    print_u64(u64(h.narrow())); println()
    q := Pair[u32,u64] { v: 0u32, c: 65539u64 }
    print_u64(u64(q.wide()))
}
`
	// The implementation and owner use different parameter names. Infer
	// both types at the call and substitute into the argument and result.
	const renamed = `module demo
interface A[T] {
    func take_value(view self, rhs: view[T]) -> T
}
struct Holder[E] { v: E }
impl A[X] for Holder[X] {
    func take_value(view self, rhs: view[X]) -> X { return copy(rhs) }
}
func run[T, U: A[T]](x: view[U], y: view[T]) -> T { return x.take_value(y) }
func main() {
    x := Holder[u32] { v: 65538u32 }
    y := 70001u32
    print_u64(u64(run(x, y)))
}
`
	const receiver = `module demo
interface Get[T] { func get(view self) -> T }
impl Get[u8] for u16 { func get(view self) -> u8 { return u8(self) } }
struct S[V] { n: V }
impl S[V] {
    func read[C: Get[V]](view self, x: view[C]) -> V { return x.get() }
}
func main() { s := S[u8] { n: 0u8 }; x := 7u16; print_u64(u64(s.read(x))) }
`
	// A method's own bound depends on the enclosing interface. The
	// implementation uses a different spelling for the method parameter.
	const chained = `module demo
interface A[T] { func get(view self) -> T }
interface B[T] { func read[U: A[T]](view self, x: view[U]) -> T }
impl A[u32] for u16 { func get(view self) -> u32 { return 70000u32 } }
impl B[u32] for u8 { func read[X: A[u32]](view self, x: view[X]) -> u32 { return x.get() } }
func relay[V, W: B[V], Y: A[V]](b: view[W], a: view[Y]) -> V { return b.read(a) }
func main() { a := 1u16; b := 2u8; print_u64(u64(relay[u32, u8, u16](b, a))) }
`
	const provider = `module demo
interface A[T] { func get(view self) -> T }
capability sample: A[u16]
impl A[u16] for u32 { func get(view self) -> u16 { return u16(self) } }
func read() -> u16 needs { sample } { return sample.get() }
func main() {
    x := 1025u32
    provide { sample = x } { print_u64(u64(read())) }
}
`
	for _, tc := range []struct{ name, src, want string }{
		{"method owner", receiver, "7"},
		{"generic interface method", chained, "70000"},
		{"provider", provider, "1025"},
		{"dispatch", dispatch, "42\n37\n65537\n70000\n7\n65539"},
		{"renamed", renamed, "70001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if out, stderr, err := ranEngine(t, tc.src, true); err != nil || out != tc.want {
				t.Fatalf("interpreter: %v, got %q, want %q, stderr %s", err, out, tc.want, stderr)
			}
			checkOutputTrace(t, tc.src, []byte(tc.want))
		})
	}
}

// The bound itself must reject a different instantiation even if nobody
// calls get. A check that waits for a method call would miss these cases.
func TestSelfhostInterfaceArgErrors(t *testing.T) {
	const header = "module demo\ninterface A[T] { func get(view self) -> T }\n"
	const wide = "impl A[u32] for u16 { func get(view self) -> u32 { return 42u32 } }\n"
	const need = "func need[U: A[u8]](x: view[U]) {}\n"
	const badMethod = "func get(view self) -> u32 { return 42u32 }"
	for _, tc := range []struct {
		name, body, site string
		code             diag.Code
	}{
		{"inferred", wide + need + "func use(x: u16) { need(x) }", "need(x)", "CONSTRAINT_UNSATISFIED"},
		{"explicit", wide + need + "func use(x: u16) { need[u16](x) }", "need[u16]", "CONSTRAINT_UNSATISFIED"},
		{"forwarded", need + "func use[V: A[u32]](x: view[V]) { need(x) }", "need(x)", "CONSTRAINT_UNSATISFIED"},
		{"method bound", `interface B[T] { func read[U: A[T]](view self, x: view[U]) -> T }
func relay[V, W: B[V], Y: A[u8]](b: view[W], a: view[Y]) -> V { return b.read(a) }`, "b.read(a)", "CONSTRAINT_UNSATISFIED"},
		{"inferred where argument", wide + `struct S[T] { v: T }
impl S[T] { func f[U](view self, x: view[U]) where T: A[U] {} }
func use(x: view[S[u16]]) { y := 1u8; x.f(y) }`, "x.f(y)", "CONSTRAINT_UNSATISFIED"},
		{"generic implementation", need + `struct Holder[E] { v: E }
impl A[X] for Holder[X] { func get(view self) -> X { return copy(self.v) } }
func use(x: view[Holder[u16]]) { need(x) }`, "need(x)", "CONSTRAINT_UNSATISFIED"},
		{"where", wide + `struct Holder[T] { v: T }
impl Holder[T] { func require(view self) where T: A[u8] {} }
func use(x: Holder[u16]) { x.require() }`, "x.require()", "CONSTRAINT_UNSATISFIED"},
		{"later bound uses first argument", wide + `struct Pair[X, Y: A[X]] { first: X; second: Y }
func use(x: Pair[u8, u16]) {}`, "u16", "CONSTRAINT_UNSATISFIED"},
		{"unconstrained second argument", `struct Pair[X, Y] { first: X; second: Y }
struct S { v: Pair[u8, view[]u8] }`, "view[]u8", "ACC_ESCAPE_STORE"},
		{"nominal", wide + `struct Holder[T: A[u8]] { v: T }
func use(x: Holder[u16]) {}`, "u16", "CONSTRAINT_UNSATISFIED"},
		{"provider", wide + `capability sample: A[u8]
func use(x: u16) { provide { sample = x } {} }`, "x", "CONSTRAINT_UNSATISFIED"},
		{"nested bound", `interface B[T: Copy] {}
func use[X: B[Vec[u8]]](x: view[X]) {}`, "Vec[u8]", "CONSTRAINT_UNSATISFIED"},
		{"missing argument", "func f[T: A](x: view[T]) {}", "A", "TYPE_ARITY"},
		{"extra argument", "func f[T: A[u8, u16]](x: view[T]) {}", "A[u8, u16]", "TYPE_ARITY"},
		{"where arity", "func f[T](x: view[T]) where T: A {}", "A", "TYPE_ARITY"},
		{"implementation signature", "impl A[u8] for u16 { " + badMethod + " }", badMethod, "IMPL_SIGNATURE_MISMATCH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := header + tc.body + "\n"
			at := strings.LastIndex(src, tc.site)
			if at < 0 {
				t.Fatalf("missing diagnostic site %q", tc.site)
			}
			checkFlowFindings(t, src, []flowFinding{{tc.code, diag.Span{Start: at, End: at + len(tc.site)}}})
		})
	}
}

// An unconstrained argument still gets both storage checks. The self-hosted
// JSON driver reports the enclosing field first in source order.
func TestSelfhostInterfaceUnboundedClosure(t *testing.T) {
	const src = `module demo
struct Pair[X, Y] { first: X; second: Y }
struct S { v: Pair[u8, closure()] }
`
	_, write, run := selfhostJSONProject(t)
	write("main.kern", src)
	want := []string{"v: Pair[u8, closure()]", "closure()"}
	for _, mode := range []string{"debug", "release"} {
		ds := run(2, &diag.CheckResult{}, "check", "--opt="+mode, "main.kern")
		if len(ds) != len(want) {
			t.Fatalf("%s: expected both storage diagnostics, got %v", mode, ds)
		}
		for i, site := range want {
			at := strings.Index(src, site)
			span := diag.Span{Start: at, End: at + len(site)}
			if ds[i].Code != "ACC_ESCAPE_STORE" || ds[i].Span != span {
				t.Errorf("%s: expected storage error on %q, got %v", mode, site, ds[i])
			}
		}
	}
}

// A changed impl can invalidate the application and its tests independently.
// Keep both snapshots warm and repair the project one file at a time.
func TestSelfhostDevInterfaceArgs(t *testing.T) {
	const impl = `module demo
interface A[T] { func get(view self) -> T }
impl A[u16] for u64 { func get(view self) -> u16 { return 42u16 } }
`
	const caller = `func read[U: A[u16]](x: view[U]) -> u16 { return x.get() }
func main() { x := 8u64; print_u64(u64(read(x))) }
`
	const test = "module demo\nfunc test_value() { x := 2u64; expect(read(x) == 42u16) }\n"
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			write("main.kern", impl+caller)
			write("main_test.kern", test)
			dev := nativeDev(t, dir, "--stdio", "--affected", "--opt="+mode, "main.kern")
			run := func(want string, reused bool) {
				t.Helper()
				r := dev("run")
				if !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != want || r.Result.Reused != reused {
					t.Fatalf("want output %q, reused %t, got %+v %v", want, reused, r.Result, r.Diagnostics)
				}
			}
			pass := func() {
				t.Helper()
				r := dev("test")
				if !r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Pass != 1 {
					t.Fatalf("expected one passing test, got %+v %v", r.Result, r.Diagnostics)
				}
			}
			reject := func(action string, code diag.Code, files ...string) {
				t.Helper()
				r := dev(action)
				if r.OK || len(r.Diagnostics) != len(files) {
					t.Fatalf("%s: expected %s in %v, got %v", action, code, files, r.Diagnostics)
				}
				for i, file := range files {
					if d := r.Diagnostics[i]; d.Code != code || d.File != file {
						t.Fatalf("%s: expected %s in %s, got %+v", action, code, file, d)
					}
				}
			}
			pass()
			run("42", false)
			run("42", true)
			widen := strings.NewReplacer("42u16", "70123u32", "u16", "u32")
			write("main.kern", widen.Replace(impl)+caller)
			reject("check", "CONSTRAINT_UNSATISFIED", "main.kern", "main_test.kern")
			reject("test", "CONSTRAINT_UNSATISFIED", "main.kern", "main_test.kern")
			reject("run", "CONSTRAINT_UNSATISFIED", "main.kern")
			write("main.kern", widen.Replace(impl+caller))
			reject("check", "TYPE_MISMATCH", "main_test.kern")
			run("70123", false)
			write("main_test.kern", widen.Replace(test))
			pass()
			run("70123", true)
		})
	}
}
