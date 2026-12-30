package analysis_test

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/target"
)

// Resolve at each opt level but run eligibility on the plain module,
// before any inline or dead-code simplifications.
func wasmProgram(t *testing.T, src string, lib ...string) (*ir.Module, []target.Export, []diag.Diagnostic) {
	t.Helper()
	return wasmProgramForTarget(t, target.Wasm64, src, lib...)
}

func wasmProgramForTarget(t *testing.T, triple, src string, lib ...string) (*ir.Module, []target.Export, []diag.Diagnostic) {
	t.Helper()
	files := []*source.File{{Name: "m.kern", Bytes: []byte("module m\n" + src + "\n")}}
	if len(lib) > 0 {
		files = append(files, &source.File{Name: "lib/lib.kern", Bytes: []byte("module lib\n" + lib[0] + "\n")})
	}
	var prev []diag.Diagnostic
	var prevExports []target.Export
	var mod *ir.Module
	for _, release := range []bool{false, true} {
		p := resolve.ResolveForTarget(files, release, triple)
		if len(p.Diags) > 0 {
			t.Fatalf("resolve: %v", p.Diags)
		}
		if ds := check.Check(p); len(ds) > 0 {
			t.Fatalf("check: %v", ds)
		}
		if err := analysis.SelectWasmEntry(p); err != nil {
			t.Fatal(err)
		}
		plain, ds := lower.Lower(p)
		if len(ds) > 0 {
			t.Fatalf("lower: %v", ds)
		}
		if errs := ir.Validate(plain); len(errs) > 0 {
			t.Fatal(errs)
		}
		m, ex, ds, err := analysis.WasmLibrary(p, plain)
		if err != nil {
			t.Fatal(err)
		}
		if release && (!reflect.DeepEqual(ex, prevExports) || !reflect.DeepEqual(ds, prev)) {
			t.Fatalf("changed with opt level: %v %v -> %v %v", prevExports, prev, ex, ds)
		}
		mod, prevExports, prev = m, ex, ds
	}
	return mod, prevExports, prev
}

func TestWasmExports(t *testing.T) {
	m, ex, ds := wasmProgram(t, `import "lib"
thread_local tls: u64 = 0u64
func unused() { println(); print_u64(tls); lib.Other() }
extern "C" func mix(n: i32, a: u32, p: RawPtr[u8], len: usize, i: isize, x: f32, y: f64) -> i64 { return lib.Helper() }
extern "C" func done() {}
`, `extern "C" func Other() { println() }
extern "C" func Helper() -> i64 { return 42i64 }`)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	if len(ex) != 2 || ex[0].Name != "mix" || ex[0].Function != "m.mix" || !bytes.Equal(ex[0].Params, []byte{0x7f, 0x7f, 0x7e, 0x7e, 0x7e, 0x7d, 0x7c}) || !bytes.Equal(ex[0].Results, []byte{0x7e}) || ex[1].Name != "done" || len(ex[1].Results) != 0 {
		t.Fatalf("wrong export list: %+v", ex)
	}
	if m.Func("lib.Helper") == nil || m.Func("lib.Other") != nil || m.Func("m.unused") != nil || len(m.Globals) != 0 {
		t.Fatalf("wrong closure: %v", m)
	}
}

func TestWasmShape(t *testing.T) {
	for _, tc := range []struct{ src, code, span string }{
		{`func helper() {}`, "WASM_ENTRY", ""},
		{`extern "C" func helper()`, "WASM_ENTRY", ""},
		{`func main[T](x: own T) {}`, "WASM_ENTRY", `func main[T](x: own T) {}`},
		{`extern "C" func memory(x: u8) { println() }`, "WASM_SYMBOL", "memory"},
		{`extern "C" func __a() {}`, "WASM_SYMBOL", "__a"},
		{`extern "C" func kern_trap() {}`, "WASM_SYMBOL", "kern_trap"},
		{`extern "C" func fmod() {}`, "WASM_SYMBOL", "fmod"},
		{`extern "C" func f(v: u8, y: bool) { println() }`, "WASM_ABI", "u8"},
		{`extern "C" func f() -> i16 { return 1i16 }`, "WASM_ABI", "i16"},
		{`struct Pair { a: i32; b: i32 }
extern "C" func f(v: Pair) {}`, "WASM_ABI", "Pair"},
	} {
		t.Run(tc.src, func(t *testing.T) {
			_, _, ds := wasmProgram(t, tc.src)
			if len(ds) != 1 || string(ds[0].Code) != tc.code || ds[0].File != "m.kern" || ("module m\n" + tc.src + "\n")[ds[0].Span.Start:ds[0].Span.End] != tc.span {
				t.Fatalf("want %s at %q, got %+v", tc.code, tc.span, ds)
			}
		})
	}
	_, _, ds := wasmProgram(t, `import "lib"
extern "C" func Same() { lib.Same() }`, `extern "C" func Same() {}`)
	if len(ds) != 1 || ds[0].Code != "WASM_SYMBOL" || ds[0].File != "m.kern" || !strings.Contains(ds[0].Message, "lib/lib.kern:") {
		t.Fatalf("cross-file duplicate: %+v", ds)
	}
}

func TestWasmUnavailable(t *testing.T) {
	for _, tc := range []struct{ name, src, span, cause string }{
		{"direct", `extern "C" func f() { println() }`, "println()", "println"},
		{"branch", `extern "C" func f() { if false { print_u64(1u64) } }`, "print_u64(1u64)", "print_u64"},
		{"standard", `import "std/time"
extern "C" func f() -> u64 { return time.wall_nanos() }`, "time.wall_nanos()", "kern_time_wall_ns"},
		{"tls", `thread_local hits: u64 = 0u64
extern "C" func f() -> u64 { return hits }`, "hits", "thread_local"},
		{"callback", `func use(fn: func()) { fn() }
func callback() { println() }
extern "C" func f() { use(callback) }`, "println()", "println"},
		{"closure", `func use(fn: closure() -> u64) -> u64 { return fn() }
extern "C" func f() -> u64 { return use(|| now_ns()) }`, "now_ns()", "kern_now_ns"},
		{"foreign", `extern "C" func host()
contract { requires "host" }
func call() { unsafe { host() } }
extern "C" func f() { call() }`, "host()", "m.host"},
		{"destructor", `struct Token nocopy { id: u64 }
impl Token { destructor(edit self) { println() } }
extern "C" func f() { t := Token { id: 1u64 } }`, "println()", "println"},
		{"simd", `extern "C" func f() { z := simd_add([1.5f64, 2.0f64], [0.25f64, 1.0f64]) }`, "simd_add([1.5f64, 2.0f64], [0.25f64, 1.0f64])", "simd_add"},
		{"atomic", `extern "C" func f() { a := Atomic[u64].new(0u64) }`, "Atomic[u64].new(0u64)", "Atomic.new"},
		{"asm", `contract { requires "host" }
func call() { unsafe { asm("nop") } }
extern "C" func f() { call() }`, `asm("nop")`, "asm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, ds := wasmProgram(t, tc.src)
			if len(ds) != 1 || ds[0].Code != "WASM_UNAVAILABLE" || !strings.Contains(ds[0].Message, tc.cause) || ds[0].File != "m.kern" || ("module m\n" + tc.src + "\n")[ds[0].Span.Start:ds[0].Span.End] != tc.span {
				t.Fatalf("want unavailable %s at %s, got %+v", tc.cause, tc.span, ds)
			}
		})
	}
}

// An imported function value need not be invoked to introduce an
// unsatisfied dependency. An entirely unused declaration is harmless.
func TestWasmForeignReference(t *testing.T) {
	src := `extern "C" func host() -> u64
contract { requires "host" }
func take_ref() { unsafe { value := host } }
extern "C" func f() { take_ref() }`
	_, _, ds := wasmProgram(t, src)
	if len(ds) != 1 || ds[0].Code != "WASM_UNAVAILABLE" || !strings.Contains(ds[0].Message, "m.host") {
		t.Fatalf("missing foreign reference: %+v", ds)
	}
	m, ex, ds := wasmProgram(t, strings.Replace(src, "{ take_ref() }", "{}", 1))
	if len(ds) != 0 || len(ex) != 1 || m.Func("m.host") != nil {
		t.Fatalf("unreachable reference affected exports: %v %v", ex, ds)
	}
}

func TestWasmImplicitLibraryDrop(t *testing.T) {
	_, _, ds := wasmProgram(t, `extern "C" func run() { v := Vec[u64].new() }`)
	if len(ds) == 0 {
		t.Fatal("Vec destruction must reach the allocator through library drop glue")
	}
	for _, d := range ds {
		if d.Code != "WASM_UNAVAILABLE" || d.File != "m.kern" || !strings.Contains(d.Message, "kern_sysalloc") {
			t.Fatalf("wrong implicit allocator attribution: %+v", ds)
		}
	}
}

func TestWasmIndirectClosure(t *testing.T) {
	// Rule 6.11 includes matching creations in otherwise unused code.
	_, _, ds := wasmProgram(t, `func use(f: func() -> u64) -> u64 { return f() }
func clean() -> u64 { return 0u64 }
func stamp() -> u64 { return now_ns() }
func spare() -> u64 { return use(stamp) }
extern "C" func run() -> u64 { return use(clean) }`)
	if len(ds) != 1 || ds[0].Code != "WASM_UNAVAILABLE" || !strings.Contains(ds[0].Message, "kern_now_ns") {
		t.Fatalf("signature closure missed dependency: %+v", ds)
	}
}

func TestWasmWidth(t *testing.T) {
	const src = `extern "C" func mix(p: RawPtr[u8], n: usize, i: isize, a: i64, b: u64) -> usize { return n }
extern "C" func ptr(p: RawPtr[u8]) -> RawPtr[u8] { return p }
extern "C" func signed(i: isize) -> isize { return i }`
	for _, tc := range []struct {
		triple string
		word   byte
	}{{target.Wasm32, 0x7f}, {target.Wasm64, 0x7e}} {
		t.Run(tc.triple, func(t *testing.T) {
			mod, ex, ds := wasmProgramForTarget(t, tc.triple, src)
			if mod == nil || mod.Target != tc.triple {
				t.Fatalf("lost target %s after reachability filter: %v", tc.triple, ds)
			}
			if len(ds) > 0 || len(ex) != 3 || !bytes.Equal(ex[0].Params, []byte{tc.word, tc.word, tc.word, 0x7e, 0x7e}) {
				t.Fatalf("unexpected signature: %+v %v", ex, ds)
			}
			for _, e := range ex {
				if !bytes.Equal(e.Results, []byte{tc.word}) {
					t.Fatalf("unexpected result: %+v", e)
				}
			}
			_, _, ds = wasmProgramForTarget(t, tc.triple, `extern "C" func f() { println() }`)
			if len(ds) != 1 || ds[0].Code != "WASM_UNAVAILABLE" || !strings.Contains(ds[0].Message, tc.triple) {
				t.Fatalf("wrong target diagnostic: %v", ds)
			}
		})
	}
}

func TestWasmLayoutLimit(t *testing.T) {
	const src = `struct Block[T] { contents: [1073741824]T }
extern "C" func bytes() -> usize { return size_of[Block[u32]]() }`
	_, _, ds := wasmProgramForTarget(t, target.Wasm32, src)
	if len(ds) != 1 || ds[0].Code != "WASM_ABI" || !strings.Contains(ds[0].Message, "4294967296") || !strings.Contains(ds[0].Message, "Block[u32]") ||
		("module m\n" + src + "\n")[ds[0].Span.Start:ds[0].Span.End] != "size_of[Block[u32]]()" {
		t.Fatalf("wrong oversized layout diagnostic: %+v", ds)
	}
	if _, _, ds := wasmProgramForTarget(t, target.Wasm64, src); len(ds) != 0 {
		t.Fatalf("wasm64 layout should fit: %+v", ds)
	}
}
