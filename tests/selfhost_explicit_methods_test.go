package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func TestSelfhostDevExplicitMethods(t *testing.T) {
	const app = `module app
struct S {}
impl S { func width[T](view self) -> usize { return size_of[T]() } }
func small() -> usize { s := S {}; return s.width[u16]() }
func large() -> usize { s := S {}; return s.width[u64]() }
`
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			write("app.kern", app)
			write("app_test.kern", `module app
func test_small() { expect(small() == 2usize) }
func test_large() { expect(large() == 8usize) }
func test_unrelated() {}
`)
			dev := nativeDev(t, dir, "--stdio", "--opt="+mode, "--affected", "--explain", "app.kern")
			expectSelection(t, dev("test"), "full_compile", 3, 0, 0)
			// Only the explicit argument changes. No change in the
			// method's runtime parameter or result types can reveal it.
			write("app.kern", strings.Replace(app, "width[u16]", "width[u32]", 1))
			expectSelection(t, dev("test"), "affected", 0, 1, 2, "small")
			write("app.kern", app)
			expectSelection(t, dev("test"), "affected", 1, 0, 2, "small")
			// Changing the method body affects both specializations.
			write("app.kern", strings.Replace(app, "size_of[T]()", "size_of[T]() + 1usize", 1))
			expectSelection(t, dev("test"), "affected", 0, 2, 1, "small", "large")
		})
	}
}

func TestSelfhostExplicitMethods(t *testing.T) {
	// The factory and add have no value argument or result from which
	// to infer U. The receiver of slot must still be an editable place.
	const edit = `module demo
struct Counter[T] { value: T; total: u64 }
impl Counter[T] {
    func make[U](value: own T) -> Counter[T] { return Counter[T] { value: value, total: u64(size_of[U]()) } }
    func add[U](edit self) { self.total = self.total + u64(size_of[U]()) }
    func slot[U](edit self) -> edit[T] { return self.value }
}
func main() {
    x := Counter[u64].make[u16](40u64)
    x.add[u32]()
    x.add[RawPtr[u8]]()
    with v := x.slot[u8]() { v = v + 2u64 }
    print_u64(x.value); println()
    print_u64(x.total)
}
`
	// Forward a type variable to a bound method and specialize a static
	// method through the same interface. Its impl renames both parameters.
	const dispatch = `module demo
interface A[T] { func get(view self) -> T }
interface B[T] {
    func read[U: A[T]](view self, x: view[U]) -> T
    func width[U]() -> u64
}
impl A[u32] for u16 { func get(view self) -> u32 { return 70000u32 } }
impl B[u32] for u8 {
    func read[X: A[u32]](view self, x: view[X]) -> u32 { return x.get() }
    func width[Y]() -> u64 { return u64(size_of[Y]()) }
}
func relay[V, W: B[V], Y: A[V]](b: view[W], a: view[Y]) -> V {
    print_u64(W.width[u64]()); println()
    return b.read[Y](a)
}
func main() { a := 1u16; b := 2u8; print_u64(u64(relay[u32, u8, u16](b, a))) }
`
	// The method argument E is explicit. The owner argument u64 is
	// inferred from the out parameter of the initializer.
	const inferredOwner = `module demo
union E { Bad }
func init(n: out u64) -> Result[(), E] { n = 79u64; return Ok(()) }
func main() {
    match Box.new_with[E](init) {
        Ok(b) => print_u64(b.get())
        Err(e) => print_str("failure")
    }
}
`
	const qualified = `module demo
import "std/map"
func main() {
    m := map.with_bits[u64, u32](3u32)
    m.insert(4u64, 70000u32)
    print_u64(u64(m.get(4u64)))
}
`
	// A field and method can share a name. The type argument selects the
	// method, while both indices must select callbacks and run pick once.
	const callbacks = `module demo
func add(x: u64) -> u64 { return x + 1u64 }
func twice(x: u64) -> u64 { return x * 2u64 }
struct Table { op: [2]func(u64) -> u64 }
impl Table { func op[T](view self, x: u64) -> u64 { return x + u64(size_of[T]()) } }
func pick() -> usize { print_u64(7u64); println(); return 1usize }
func main() {
    t := Table { op: [add, twice] }
    i := 1usize
    print_u64(t.op[[2]u32](21u64)); println()
    print_u64(t.op[i](21u64)); println()
    print_u64(t.op[pick()](11u64))
}
`
	for _, tc := range []struct{ name, src, want string }{
		{"static and edit", edit, "42\n14"},
		{"interface", dispatch, "8\n70000"},
		{"inferred owner", inferredOwner, "79"},
		{"qualified", qualified, "70000"},
		{"callback array", callbacks, "29\n42\n7\n22"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if out, stderr, err := ranEngine(t, tc.src, true); err != nil || out != tc.want {
				t.Fatalf("interpreter: %v, got %q, want %q, stderr %s", err, out, tc.want, stderr)
			}
			checkOutputTrace(t, tc.src, []byte(tc.want))
		})
	}
}

func TestSelfhostExplicitMethodErrors(t *testing.T) {
	const header = `module demo
struct Counter nocopy { n: u64 }
impl Counter {
    func add[T: Copy](edit self) { self.n = self.n + u64(size_of[T]()) }
    func merge[T](edit self, other: view[Counter]) { self.n = other.n }
    func consume[T](own self) {}
}
`
	for _, tc := range []struct {
		name, body, site string
		code             diag.Code
	}{
		{"arity", "func f(c: edit[Counter]) { c.add[u8, u16]() }", "c.add[u8, u16]()", "TYPE_ARITY"},
		{"bound", "func f(c: edit[Counter]) { c.add[Vec[u8]]() }", "c.add[Vec[u8]]", "CONSTRAINT_UNSATISFIED"},
		{"view", "func f(c: view[Counter]) { c.add[u8]() }", "c", "ACC_PERMISSION_ESCALATION"},
		{"overlap", "func f() { c := Counter { n: 1u64 }; c.merge[u8](c) }", "c", "ACC_CONFLICT"},
		{"moved", "func f() { c := Counter { n: 1u64 }; c.consume[u8](); print_u64(c.n) }", "c.n", "OWN_USE_AFTER_MOVE"},
		{"guard", "func f(cv: view[Condvar], c: edit[u64]) -> bool { return cv.wait_ns[u64](c, 1000u64) }", "c", "CONDVAR_NOT_GUARD"},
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
