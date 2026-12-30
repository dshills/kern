package tests

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/diag"
)

// Clang calls the exports and implements the imports. Two Kern wrappers
// making the same mistake would otherwise appear to round-trip correctly.
func TestSelfhostCRecords(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("api.kern", `module demo
struct Tiny { a: u8; b: u8; c: u8 }
struct Pair { x: u32; y: u32 }
struct Trio { pair: Pair; z: u32 }
struct Ref { tag: u8; p: RawPtr[u8] }
struct Big { x: u64; y: u64; z: u64 }

extern "C" func reverse(t: Tiny) -> Tiny { return Tiny { a: t.c, b: t.b, c: t.a } }
extern "C" func swap(t: Pair) -> Pair { return Pair { x: t.y, y: t.x } }
extern "C" func echo_ref(t: Ref) -> Ref { return t }
extern "C" func c_mix(a: u64, b: u64, c: u64, d: u64, e: u64, t: Trio, f: u64) -> Trio
extern "C" func c_big(t: Big, p: Pair) -> Big
contract { requires "c_mix is provided by caller.c" }
func mix_impl(a: u64, b: u64, c: u64, d: u64, e: u64, t: Trio, f: u64) -> Trio {
    unsafe { return c_mix(f, e, d, c, b, t, a) }
}
contract { requires "c_big is provided by caller.c" }
func big_impl(t: Big, p: Pair) -> Big {
    unsafe { return c_big(t, p) }
}
extern "C" func mix(a: u64, b: u64, c: u64, d: u64, e: u64, t: Trio, f: u64) -> Trio {
    return mix_impl(a, b, c, d, e, t, f)
}
extern "C" func big(t: Big, p: Pair) -> Big { return big_impl(t, p) }
extern "C" func expand(a: u64, b: u64, c: u64, d: u64, t: Trio, f: u64) -> Big {
    return Big { x: a + b + u64(t.pair.x), y: c + d + u64(t.pair.y), z: f + u64(t.z) }
}
`)
	write("caller.c", `#include <stdint.h>
typedef struct { uint8_t a,b,c; } Tiny;
typedef struct { uint32_t x,y; } Pair;
typedef struct { Pair pair; uint32_t z; } Trio;
typedef struct { uint8_t tag; uint8_t *p; } Ref;
typedef struct { uint64_t x,y,z; } Big;
extern Tiny reverse(Tiny);
extern Pair swap(Pair);
extern Ref echo_ref(Ref);
extern Trio mix(uint64_t,uint64_t,uint64_t,uint64_t,uint64_t,Trio,uint64_t);
extern Big big(Big,Pair);
extern Big expand(uint64_t,uint64_t,uint64_t,uint64_t,Trio,uint64_t);
Trio c_mix(uint64_t a,uint64_t b,uint64_t c,uint64_t d,uint64_t e,Trio t,uint64_t f) {
    return (Trio){{t.z+a+b,t.pair.x+c+d},t.pair.y+e+f};
}
Big c_big(Big t,Pair p) { return (Big){t.z+p.x,t.x+p.y,t.y}; }
int main(void) {
    Tiny t = reverse((Tiny){201,9,33});
    if (t.a != 33 || t.b != 9 || t.c != 201) return 1;
    Pair p = swap((Pair){4000000000u,31});
    if (p.x != 31 || p.y != 4000000000u) return 2;
    Ref r = echo_ref((Ref){203,&t.b});
    if (r.tag != 203 || r.p != &t.b) return 3;
    Trio s = mix(1,2,3,4,5,(Trio){{10,20},30},6);
    if (s.pair.x != 41 || s.pair.y != 17 || s.z != 23) return 4;
    Big v = big((Big){11,22,33},p);
    if (v.x != 64 || v.y != 4000000011u || v.z != 22) return 5;
    // On SysV the hidden Big result pointer leaves just one free register
    // after four integers. Trio goes on the stack and f gets the register.
    v = expand(1,2,3,4,(Trio){{10,20},30},6);
    if (v.x != 13 || v.y != 27 || v.z != 36) return 6;
    return 0;
}
`)
	runCRecordLibrary(t, dir, write, run)
}

func runCRecordLibrary(t *testing.T, dir string, write func(string, string), run func(int, any, ...string) []diag.Diagnostic) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, mode := range []string{"debug", "release"} {
		var asm diag.EmitAsmResult
		run(0, &asm, "emit-asm", "--opt="+mode, "api.kern")
		write("api.s", asm.Asm)
		bin := filepath.Join(dir, "caller")
		cc := exec.CommandContext(ctx, "clang", "-O2", filepath.Join(dir, "caller.c"), filepath.Join(dir, "api.s"), "../runtime/hosted/src/kern_rt.c", "-lpthread", "-lm", "-o", bin)
		if out, err := cc.CombinedOutput(); err != nil {
			t.Fatalf("%s link: %v %.500s", mode, err, out)
		}
		if out, err := exec.CommandContext(ctx, bin).CombinedOutput(); err != nil {
			t.Fatalf("%s execute: %v %.500s", mode, err, out)
		}
	}
}

// The C function checks the incoming values and changes the result. An
// identity round trip could pass with two mutually cancelling mistakes.
func TestSelfhostCRecordsFloatAndPacked(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	var k, c, body strings.Builder
	k.WriteString(`module demo
struct Duo { a: f64; b: f64 }
struct Floats { a: f32; b: f32; c: f32 }
struct Quad { lo: Duo; hi: Duo }
struct Large { lo: Quad; extra: f64 }
struct Mixed { x: f64; y: i32 }
struct Both { x: f32; y: f64 }
struct SameWord { x: u32; y: f32 }
struct Wire packed { tag: u8; value: f64 }
struct PackedPair packed { x: f32; y: f32 }
struct Offset packed { tag: u8; pair: PackedPair }
struct Empty {}
`)
	c.WriteString(`#include <stdint.h>
#include <stdlib.h>
typedef struct { double a,b; } Duo;
typedef struct { float a,b,c; } Floats;
typedef struct { Duo lo,hi; } Quad;
typedef struct { Quad lo; double extra; } Large;
typedef struct { double x; int32_t y; } Mixed;
typedef struct { float x; double y; } Both;
typedef struct { uint32_t x; float y; } SameWord;
typedef struct __attribute__((packed)) { uint8_t tag; double value; } Wire;
typedef struct __attribute__((packed)) { float x,y; } PackedPair;
typedef struct __attribute__((packed)) { uint8_t tag; PackedPair pair; } Offset;
typedef struct {} Empty;
`)
	for i, tc := range []struct {
		ty, init, check, field string
		fp, ints               int
	}{
		{"Floats", "1.5f,-2.25f,7.5f", "s.a == 1.5 && s.b == -2.25 && s.c == 7.5", "b", 0, 0},
		{"Floats", "1.5f,-2.25f,7.5f", "s.a == 1.5 && s.b == -2.25 && s.c == 7.5", "c", 7, 0},
		{"Quad", "{1,2},{3,4}", "s.lo.a == 1 && s.lo.b == 2 && s.hi.a == 3 && s.hi.b == 4", "hi.b", 0, 0},
		{"Quad", "{1,2},{3,4}", "s.lo.a == 1 && s.lo.b == 2 && s.hi.a == 3 && s.hi.b == 4", "lo.a", 5, 0},
		{"Large", "{{1,2},{3,4}},5", "s.lo.hi.b == 4 && s.extra == 5", "extra", 0, 0},
		{"Mixed", "-1.25,-44", "s.x == -1.25 && s.y == -44", "y", 0, 0},
		{"Mixed", "-1.25,-44", "s.x == -1.25 && s.y == -44", "x", 8, 0},
		{"Mixed", "-1.25,-44", "s.x == -1.25 && s.y == -44", "y", 0, 6},
		{"Both", "1.25f,-9.5", "s.x == 1.25 && s.y == -9.5", "x", 0, 0},
		{"SameWord", "15,6.25f", "s.x == 15 && s.y == 6.25", "y", 0, 0},
		{"Wire", "223,77.25", "s.tag == 223 && s.value == 77.25", "value", 0, 0},
		{"PackedPair", "5.25f,-9.5f", "s.x == 5.25 && s.y == -9.5", "x", 0, 0},
		{"Offset", "175,{6.5f,4.5f}", "s.tag == 175 && s.pair.x == 6.5 && s.pair.y == 4.5", "pair.y", 0, 0},
	} {
		var kp, cp, args, values strings.Builder
		for n := 0; n < tc.fp+tc.ints; n++ {
			kt, ct := "f64", "double"
			if n >= tc.fp {
				kt, ct = "u64", "uint64_t"
			}
			fmt.Fprintf(&kp, "p%d: %s, ", n, kt)
			fmt.Fprintf(&cp, "%s p%d, ", ct, n)
			fmt.Fprintf(&args, "p%d, ", n)
			fmt.Fprintf(&values, "%d, ", n+1)
		}
		fmt.Fprintf(&kp, "s: %s, tag: u64, scale: f64", tc.ty)
		fmt.Fprintf(&cp, "%s s, uint64_t tag, double scale", tc.ty)
		args.WriteString("s, tag, scale")
		fmt.Fprintf(&k, `extern "C" func from_c_%[1]d(%[2]s) -> %[3]s
contract { requires "caller.c linked" }
func call_%[1]d(%[2]s) -> %[3]s { unsafe { return from_c_%[1]d(%[4]s) } }
extern "C" func from_kern_%[1]d(%[2]s) -> %[3]s { return call_%[1]d(%[4]s) }
`, i, kp.String(), tc.ty, args.String())
		fmt.Fprintf(&c, `extern %[1]s from_kern_%[2]d(%[3]s);
%[1]s from_c_%[2]d(%[3]s) {
    if (!(%[4]s) || tag != 93 || scale != 8.25) exit(%[2]d+101);
    s.%[5]s = 42;
    return s;
}
`, tc.ty, i, cp.String(), tc.check, tc.field)
		fmt.Fprintf(&body, "if (from_kern_%d(%s(%s){%s},93,8.25).%s != 42) return %d;\n", i, values.String(), tc.ty, tc.init, tc.field, i+1)
	}
	k.WriteString(`extern "C" func noop(a: Empty, n: u64, b: Empty) -> Empty
contract { requires "noop is linked" }
func call_noop(a: Empty, n: u64, b: Empty) -> Empty { unsafe { return noop(a,n,b) } }
extern "C" func empty(a: Empty, n: u64, b: Empty) -> Empty { return call_noop(a,n,b) }
`)
	c.WriteString(`extern Empty empty(Empty, uint64_t, Empty);
static int called;
Empty noop(Empty a, uint64_t n, Empty b) { called = n == 58; return a; }
int main(void) {
    empty((Empty){},58,(Empty){});
    if (!called) return 90;
`)
	write("api.kern", k.String())
	write("caller.c", c.String()+body.String()+"return 0;\n}\n")
	runCRecordLibrary(t, dir, write, run)
}

func TestSelfhostExternDeclarations(t *testing.T) {
	for _, tc := range []struct {
		name, decl, token string
		code              diag.Code
	}{
		{"empty ABI", `extern "" func f()`, `""`, "SYNTAX"},
		{"unknown ABI", `extern "Rust" func f() {}`, `"Rust"`, "SYNTAX"},
		{"extra byte", `extern "C\0" func f()`, `"C\0"`, "SYNTAX"},
		{"multiple results", `extern "C" func f() -> (u64, u32)`, `extern "C" func f() -> (u64, u32)`, "FFI_UNSUPPORTED_TYPE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "module demo\nimport \"lib\"\n" + tc.decl + "\nfunc main() {}\n"
			start := strings.Index(src, tc.token)
			checkPlaceRejection(t, "module lib\n", src, tc.code, diag.Span{Start: start, End: start + len(tc.token)})
		})
	}
	checkFlowFindings(t, `module demo
extern "\x43" func f() -> u64 { return 42u64 }
`, nil)
}
