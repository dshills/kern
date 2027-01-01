package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func TestSelfhostDevQualifiedValues(t *testing.T) {
	const lib = `module lib
struct Size[T] {}
impl Size[X] {
    func Both[Y]() -> usize { return size_of[X]() + size_of[Y]() }
}
func Width[T]() -> usize { return size_of[T]() }
`
	const app = `module app
import "lib"
func apply(f: func() -> usize) -> usize { return f() }
func left() -> usize { return apply(lib.Size[u8].Both[u16]) }
func right() -> usize { return apply(lib.Size[u16].Both[u64]) }
func third() -> usize { return apply(lib.Width[u32]) }
`
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
				t.Fatal(err)
			}
			write("lib/lib.kern", lib)
			write("app.kern", app)
			write("app_test.kern", `module app
func test_left() { expect(left() == 3usize) }
func test_right() { expect(right() == 10usize) }
func test_third() { expect(third() == 4usize) }
`)
			dev := nativeDev(t, dir, "--stdio", "--opt="+mode, "--affected", "--explain", "app.kern")
			expectSelection(t, dev("test"), "full_compile", 3, 0, 0)
			// All three callbacks keep the same runtime signature.
			write("app.kern", strings.Replace(app, "Both[u16]", "Both[u32]", 1))
			expectSelection(t, dev("test"), "affected", 0, 1, 2, "left")
			write("app.kern", app)
			expectSelection(t, dev("test"), "affected", 1, 0, 2, "left")
			write("lib/lib.kern", strings.Replace(lib, "size_of[Y]()", "size_of[Y]() + 1usize", 1))
			expectSelection(t, dev("test"), "affected", 0, 2, 1, "left", "right")
		})
	}
}

func TestSelfhostQualifiedValues(t *testing.T) {
	// The first two callbacks have the same function type but use
	// different method arguments. The last one depends on both type
	// arguments of forward. The impl names the owner's T differently.
	const static = `module demo
struct S[T] { value: T; width: u64 }
impl S[X] {
    func make[U: Copy](v: own X) -> S[X] {
        return S[X] { value: v, width: u64(size_of[U]()) }
    }
}
func apply[T](f: func(own T) -> S[T], v: own T) -> S[T] { return f(v) }
func forward[X, Y: Copy](v: own X) -> S[X] { return apply(S[X].make[Y], v) }
func main() {
    narrow := S[u8].make[u16]
    a := narrow(7u8)
    b := apply(S[u8].make[u64], 9u8)
    c := forward[u32, u8](70000u32)
    print_u64(u64(a.value) + a.width); println()
    print_u64(u64(b.value) + b.width); println()
    print_u64(u64(c.value) + c.width)
}
`
	// Exercise a qualified function through a callback returning an owner.
	const qualified = `module demo
import "std/map"
func apply(f: func(u32) -> map.Map[u64, u32]) -> u64 {
    m := f(3u32)
    m.insert(9u64, 70000u32)
    return u64(m.get(9u64))
}
func main() {
    factory := map.with_bits[u64, u32]
    print_u64(apply(factory))
}
`
	// Direct Box and Vec constructors use dedicated IR. Their callable
	// versions must honor the same ownership and context conventions.
	// The failed initializer drops its Token exactly once before Err.
	const constructors = `module demo
struct Token nocopy { value: u64 }
impl Token { destructor(edit self) { print_u64(self.value); println() } }
func init(x: out u64) -> Result[(), u8] { x = 42u64; return Ok(()) }
func load(x: out Token, ctx: view[u64]) -> Result[(), u8] {
    x = Token { value: ctx }
    if ctx == 7u64 { return Err(1u8) }
    return Ok(())
}
func main() {
    empty := Vec[u32].new
    reserve := Vec[u32].with_capacity
    a := empty()
    b := reserve(4usize)
    print_u64(u64(a.len())); println()
    expect(b.capacity() >= 4usize)
    wrap := Box[Token].new
    c := wrap(Token { value: 1u64 })
    drop(c)
    wrap_try := Box[Token].try_new
    d := wrap_try(Token { value: 2u64 })
    drop(d)
    f := Box[u64].new_with[u8]
    match f(init) {
        Ok(v) => { print_u64(v.get()); println() }
        Err(e) => { trap() }
    }
    g := Box[u64].try_new_with[u8]
    match g(init) {
        Ok(v) => { print_u64(v.get()); println() }
        Err(e) => { trap() }
    }
    h := Box[Token].new_with_ctx[u64, u8]
    six := 6u64
    r := h(load, six)
    drop(r)
    i := Box[Token].try_new_with_ctx[u64, u8]
    seven := 7u64
    match i(load, seven) {
        Ok(v) => { trap() }
        Err(e) => { print_u64(8u64) }
    }
}
`
	for _, tc := range []struct{ name, src, want string }{
		{"static", static, "9\n17\n70001"},
		{"qualified", qualified, "70000"},
		{"constructors", constructors, "0\n1\n2\n42\n42\n6\n7\n8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if out, stderr, err := ranEngine(t, tc.src, true); err != nil || out != tc.want {
				t.Fatalf("interpreter: %v, got %q, want %q, stderr %s", err, out, tc.want, stderr)
			}
			checkOutputTrace(t, tc.src, []byte(tc.want))
		})
	}
}

func TestSelfhostQualifiedValueErrors(t *testing.T) {
	const header = `module demo
interface Clock { func now(view self) -> u64 }
capability clock: Clock
interface Read[T] { func read(view self) -> T }
impl Read[u8] for u32 { func read(view self) -> u8 { return 1u8 } }
struct S[T] { value: T }
impl S[X] {
    func make[U: Copy](v: own X) -> S[X] { return S[X] { value: v } }
    func read[U](view self) -> u64 { return u64(size_of[U]()) }
    func constrained[U]() where X: Copy {}
    func dependent[U: Read[X]]() {}
    func owner[U]() where X: Read[U] {}
    func guard[U]() -> u64 needs { clock } { return clock.now() }
}
`
	// A function value must stand alone. No call can supply a missing
	// receiver, check a delayed bound or provide hidden arguments.
	for _, tc := range []struct {
		name, src, site string
		code            diag.Code
	}{
		{"bare trap", "module demo\nfunc main() { trap }", "trap", "TYPE_MISMATCH"},
		{"bare struct", header + "func f() { x := S }", "S", "TYPE_MISMATCH"},
		{"bare interface", header + "func f() { Clock }", "Clock", "TYPE_MISMATCH"},
		{"bare union", "module demo\nunion Color { Red }\nfunc f() { Color }", "Color", "TYPE_MISMATCH"},
		{"bare type parameter", header + "func f[T]() { T }", "T", "TYPE_MISMATCH"},
		{"bare module", "module demo\nimport \"std/io\"\nfunc f() { io }", "io", "NAME_UNRESOLVED"},
		{"owner arity", header + "func f() { g := S[u8, u16].make[u32] }", "S[u8, u16]", "TYPE_ARITY"},
		{"unknown owner argument", header + "func f() { g := S[Missing].dependent[u32] }", "Missing", "NAME_UNRESOLVED"},
		{"dependent argument", header + "func f() { g := S[u16].dependent[u32] }", "u32", "CONSTRAINT_UNSATISFIED"},
		{"dependent owner", header + "func f() { g := S[u32].owner[u16] }", "S[u32].owner[u16]", "CONSTRAINT_UNSATISFIED"},
		{"method arity", header + "func f() { g := S[u8].make[u16, u32] }", "S[u8].make[u16, u32]", "TYPE_ARITY"},
		{"module arity", "module demo\nimport \"std/map\"\nfunc f() { g := map.with_bits[u64] }", "map.with_bits[u64]", "TYPE_ARITY"},
		{"method bound", header + "func f() { g := S[u8].make[Vec[u8]] }", "Vec[u8]", "CONSTRAINT_UNSATISFIED"},
		{"module bound", "module demo\nimport \"std/io\"\nfunc f() { g := io.write_to[u64] }", "u64", "CONSTRAINT_UNSATISFIED"},
		{"owner bound", header + "func f() { g := S[Vec[u8]].constrained[u16] }", "S[Vec[u8]].constrained[u16]", "CONSTRAINT_UNSATISFIED"},
		{"missing owner", header + "func f() { g := S.make[u16] }", "S.make[u16]", "TYPE_INFER_FAILED"},
		{"unbound receiver", header + "func f() { g := S[u8].read[u16] }", "S[u8].read[u16]", "TYPE_MISMATCH"},
		{"bound receiver", header + "func f(s: view[S[u8]]) { g := s.read[u16] }", "s.read[u16]", "TYPE_MISMATCH"},
		{"capability", header + "func f() { g := S[u8].guard[u16] }", "S[u8].guard[u16]", "TYPE_MISMATCH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.src + "\n"
			at := strings.LastIndex(src, tc.site)
			if at < 0 {
				t.Fatalf("missing diagnostic site %q", tc.site)
			}
			checkFlowFindings(t, src, []flowFinding{{tc.code, diag.Span{Start: at, End: at + len(tc.site)}}})
		})
	}
}
