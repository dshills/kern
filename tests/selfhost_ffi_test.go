package tests

import (
	"context"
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
	for _, record := range []string{
		"struct S {}",
		"struct S packed { x: u8; y: u32 }",
		"struct F { n: f32 }\nstruct S { inner: F }",
	} {
		write("api.kern", "module demo\n"+record+"\nextern \"C\" func unsupported(v: S) -> S\n")
		ds := run(3, nil, "emit-asm", "api.kern")
		if len(ds) != 1 || ds[0].Code != "INTERNAL" || !strings.Contains(ds[0].Message, "IR_UNSUPPORTED") {
			t.Fatalf("%s: unexpected diagnostics %+v", record, ds)
		}
	}
}
