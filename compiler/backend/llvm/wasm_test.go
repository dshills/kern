package llvm_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/target"
)

const wasmFixture = `module sample

struct Mark nocopy { address: RawPtr[u32] }
contract { requires "p addresses a writable counter" }
func count(p: RawPtr[u32]) {
    unsafe { ptr_store(p, ptr_load(p) + 1u32) }
}
impl Mark {
    destructor(edit self) { count(self.address) }
}
func apply(f: closure(i32) -> i32, n: i32) -> i32 { return f(n) }
extern "C" func run(p: RawPtr[u32], x: i32) -> i32 {
    marks := [Mark { address: p }, Mark { address: p }]
    a := [x, 2i32]
    b := [40i32, 2i32]
    if a == b { return apply(|k| x + k, 2i32) }
    return 0i32
}
extern "C" func frame(i: usize, j: usize) -> u32 {
    var bytes: [131072]u8 = zero()
    bytes[i] = 7u8
    return u32(bytes[j])
}
struct Packed packed { tag: u8; bits: u64 }
struct Record { slot: Option[u64]; pointers: [2]RawPtr[u8]; value: Packed }
contract { requires "p addresses an aligned 48-byte output buffer" }
func write_record(p: RawPtr[u8], bits: u64) {
    unsafe {
        ptr_store(ptr_cast[Record, u8](p), Record {
            slot: Some(bits), pointers: [p, ptr_offset(p, 1isize)],
            value: Packed { tag: 9u8, bits: bits }
        })
    }
}
extern "C" func layout_record(p: RawPtr[u8], bits: u64) -> usize {
    write_record(p, bits)
    return size_of[Record]()
}
extern "C" func times(x: i64, y: i64) -> i64 { return x * y }
extern "C" func modulo(x: f64, y: f64) -> f64 { return x % y }
extern "C" func add_size(x: usize, y: usize) -> usize { return x + y }
extern "C" func widen_size(x: usize) -> u64 { return u64(x) }
extern "C" func signed_size(x: isize) -> i64 { return i64(x) }
extern "C" func narrow_size(x: u64) -> usize { return usize(x) }
extern "C" func shift_size(x: usize, y: u32) -> usize { return x >> y }
contract { requires "p addresses n writable bytes" }
func mutate(p: RawPtr[u8], n: usize, end: usize) -> usize {
    unsafe {
        with data := ptr_edit_seq(p, n) {
            with tail := data[1usize:end] {
                swap_at(tail, 0usize, 1usize)
                store_le[usize](tail, 2usize, len(tail))
                return load_le[usize](tail, 2usize)
            }
        }
    }
}
contract { requires "no dereference, only compare and return addresses" }
func compare_addresses(p: RawPtr[u32], q: usize) -> usize {
    unsafe {
        other := ptr_from_addr[u32](q)
        if other == p { return 0usize }
        if other != p { return ptr_addr(ptr_offset(other, -1isize)) }
        return 1usize
    }
}
extern "C" func address(p: RawPtr[u32], q: usize) -> usize { return compare_addresses(p, q) }
extern "C" func change(p: RawPtr[u8], n: usize, end: usize) -> usize {
    return mutate(p, n, end)
}
`

func wasmEmit(t *testing.T, opts llvm.Options) string {
	t.Helper()
	level := "debug"
	if opts.Release {
		level = "release"
	}
	prog := resolve.ResolveForTarget([]*source.File{{Name: "sample.kern", Bytes: []byte(wasmFixture)}}, opts.Release, opts.Triple)
	if len(prog.Diags) > 0 {
		t.Fatal(prog.Diags)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatal(ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	if err := opt.Run(mod, opt.ExecOptionsFor(level)); err != nil {
		t.Fatal(err)
	}
	text, errs := llvm.EmitWith(mod, opts)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return text
}

func TestWasmPrologues(t *testing.T) {
	for _, tc := range []struct{ triple, word string }{{target.Wasm32, "i32"}, {target.Wasm64, "i64"}} {
		t.Run(tc.triple, func(t *testing.T) { checkWasmPrologues(t, tc.triple, tc.word) })
	}
}

func checkWasmPrologues(t *testing.T, triple, word string) {
	text := wasmEmit(t, llvm.Options{Triple: triple, Wasm: true})
	for _, forbidden := range []string{"@main(", "@kern_start", "@kern_stack_limit", "prefix {", "probe-stack", "frame-pointer", "thread_local"} {
		if strings.Contains(text, forbidden) {
			t.Errorf("found native artifact %q", forbidden)
		}
	}
	if strings.Contains(text, `"warn-stack-size"="2147483647"`) != (triple == target.Wasm32) {
		t.Error("incorrect frame wraparound guard")
	}
	for _, required := range []string{
		" noredzone", `"drop.`, `"eq.`, "icmp ugt " + word + " %wasm.offset, 1048576",
		"declare void @kern_trap(i32, i64, i64, ptr)", "icmp eq ptr ",
		"llvm.memset.p0." + word, "{ ptr, " + word + " }",
	} {
		if !strings.Contains(text, required) {
			t.Errorf("missing %q", required)
		}
	}
	for _, def := range strings.Split(text, "\ndefine ")[1:] {
		body, _, _ := strings.Cut(def, "\n}")
		before, _, ok := strings.Cut(body, "call ptr @llvm.stacksave.p0()")
		if !ok || !strings.Contains(before, " #0") || strings.Contains(before, "store ") || strings.Contains(before, "load ") {
			t.Errorf("unguarded definition: %s", body)
		}
	}
	for _, mod := range []*ir.Module{{Entry: "sample.main"}, {Tests: []string{"test"}}} {
		if _, errs := llvm.EmitWith(mod, llvm.Options{Triple: triple, Wasm: true}); len(errs) == 0 {
			t.Fatal("accepted an executable entry")
		}
	}
}

func TestWasmCheckedExecution(t *testing.T) {
	for _, triple := range []string{target.Wasm32, target.Wasm64} {
		t.Run(triple, func(t *testing.T) { checkWasmExecution(t, triple) })
	}
}

func checkWasmExecution(t *testing.T, triple string) {
	arch, _, _ := strings.Cut(triple, "-")
	missing := func(reason string) {
		t.Helper()
		if os.Getenv("KERN_REQUIRE_"+strings.ToUpper(arch)) == "1" {
			t.Fatal(reason)
		}
		t.Skip(reason)
	}
	if _, err := exec.LookPath("wasm-ld"); err != nil {
		missing(err.Error())
	}
	if targets, _ := exec.Command("clang", "--print-targets").Output(); !strings.Contains(string(targets), arch) {
		missing("need clang with the " + arch + " target")
	}
	if _, err := exec.LookPath("node"); err != nil {
		missing(err.Error())
	}
	if triple == target.Wasm64 {
		if err := exec.Command("node", "-e", `new WebAssembly.Module(Uint8Array.of(0,97,115,109,1,0,0,0,5,3,1,4,1))`).Run(); err != nil {
			missing("need Node with Memory64")
		}
	}
	dir := t.TempDir()
	run := func(cmd string, args ...string) {
		t.Helper()
		c := exec.Command(cmd, args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", cmd, args, err, out)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("support.c", string(llvm.WasmSupportC))
	write("imports", "kern_trap\n")
	run("clang", "--target="+triple, "-O2", "-ffreestanding", "-fno-builtin", "-c", "support.c", "-o", "support.o")
	for _, level := range []string{"-O0", "-O2"} {
		text := wasmEmit(t, llvm.Options{Triple: triple, Wasm: true, StackBytes: 65536, Release: level == "-O2"})
		write("module.ll", text)
		run("clang", "--target="+triple, level, "-c", "module.ll", "-o", "module.o")
		run("wasm-ld", "-m"+arch, "--no-entry", "--stack-first", "-z", "stack-size=65552",
			"--allow-undefined-file=imports", "--fatal-warnings",
			"--export=layout_record", "--export=frame", "--export=run", "--export=times",
			"--export=address", "--export=change", "--export=add_size", "--export=widen_size",
			"--export=signed_size", "--export=narrow_size", "--export=shift_size", "--export=modulo",
			"module.o", "support.o", "-o", "module.wasm")
		run("node", "-e", `
const assert = require("node:assert/strict");
const mod = new WebAssembly.Module(require("node:fs").readFileSync("module.wasm"));
const wide = process.argv[1] === "wasm64";
const word = wide ? BigInt : Number;
const load = () => new WebAssembly.Instance(mod, {env:{kern_trap(kind,start,end,file) {
    assert.equal(typeof start,"bigint");
    assert.equal(typeof end,"bigint");
    assert.equal(typeof file,wide ? "bigint" : "number");
    assert.ok(end > start && file > 0n);
    throw Error("kind " + kind);
}}}).exports;
const e = load();
const p = e.memory.buffer.byteLength;
e.memory.grow(word(2));
const data = new DataView(e.memory.buffer);
for (let i=0; i<4096; i++) {
    assert.equal(e.run(word(p),40),42);
    assert.equal(e.run(word(p),41),0);
    assert.equal(e.times(-3n,14n),-42n);
}
assert.equal(data.getUint32(p,true),16384);
// Option payload starts at 8, then a pointer pair and an unaligned u64.
const high = 0xfedcba9876543210n;
const scratch = p+8;
assert.equal(e.layout_record(word(scratch),high),word(wide ? 48 : 40));
assert.equal(data.getBigUint64(scratch+8,true),high);
const readWord = offset => wide ? data.getBigUint64(offset,true) : data.getUint32(offset,true);
const step = wide ? 8 : 4;
assert.equal(readWord(scratch+16), word(scratch));
assert.equal(readWord(scratch+16+step), word(scratch+1));
assert.equal(data.getUint8(scratch+16+2*step),9);
assert.equal(data.getBigUint64(scratch+17+2*step,true),high);
// Sequence access, slicing, swap, unaligned load/store and a failing upper bound.
data.setUint8(scratch+1,40);
data.setUint8(scratch+2,2);
assert.equal(e.change(word(scratch),word(32),word(18)),word(17));
assert.equal(data.getUint8(scratch+1),2);
assert.equal(data.getUint8(scratch+2),40);
assert.equal(readWord(scratch+3),word(17));
const bad = load();
bad.memory.grow(word(1));
assert.throws(() => bad.change(word(scratch),word(32),word(33)), /kind 0$/);
// Deliberately pass high-bit patterns. The fixed-width i64s remain BigInts.
const width = wide ? 64 : 32;
const max = (1n << BigInt(width)) - 1n;
assert.equal(BigInt.asUintN(64, e.widen_size(word(-1))), max);
assert.equal(e.signed_size(word(-1)), -1n);
assert.equal(e.narrow_size(max), word(-1));
if (!wide) assert.throws(() => load().narrow_size(max+1n), /kind 4$/);
assert.equal(e.address(word(scratch),word(scratch)),word(0));
assert.equal(e.address(word(scratch),word(-4)),word(-8));
assert.equal(e.shift_size(word(-1),width-1), word(1));
assert.throws(() => load().shift_size(word(1),width), /kind 3$/);
assert.throws(() => load().add_size(word(-1),word(1)), /kind 1$/);
assert.throws(() => load().times(-1n,-(1n<<63n)), /kind 1$/);
assert.throws(() => e.frame(word(0),word(1)), /kind 10$/);
assert.equal(data.getUint32(p,true),16384);
assert.deepEqual(new Uint8Array(e.memory.buffer,0,16),new Uint8Array(16));
// Generate arbitrary binary64 bit patterns, including subnormal inputs.
const f = load();
const temp = new DataView(new ArrayBuffer(8));
let seed = 1234;
const bits = () => seed = (Math.imul(seed,1664525)+1013904223)>>>0;
function number() {
  temp.setUint32(0,bits());
  temp.setUint32(4,bits());
  return temp.getFloat64(0);
}
for (let i=0; i<4096; ++i) {
  const x = number(), y = number();
  assert.equal(f.modulo(x,y), x % y);
}
`, arch)
	}
}
