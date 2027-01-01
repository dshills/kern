package llvm_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func emit(t *testing.T, src string) string {
	t.Helper()
	f := &source.File{Name: "t.kern", Bytes: []byte(src)}
	prog := resolve.Resolve([]*source.File{f})
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %s", prog.Diags[0].Message)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %s", ds[0].Message)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %s", ds[0].Message)
	}
	if errs := ir.Validate(mod); len(errs) > 0 {
		t.Fatalf("validate: %v", errs[0])
	}
	text, errs := llvm.Emit(mod, "aarch64-apple-macosx")
	if len(errs) > 0 {
		t.Fatalf("emit: %v", errs[0])
	}
	return text
}

// emitWith lowers src and emits it with opts.
func emitWith(t *testing.T, src string, opts llvm.Options) string {
	t.Helper()
	f := &source.File{Name: "t.kern", Bytes: []byte(src)}
	prog := resolve.Resolve([]*source.File{f})
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %s", prog.Diags[0].Message)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %s", ds[0].Message)
	}
	text, errs := llvm.EmitWith(mod, opts)
	if len(errs) > 0 {
		t.Fatalf("emit: %v", errs[0])
	}
	return text
}

func TestLiteralIndexCheck(t *testing.T) {
	for _, tc := range []struct {
		index string
		check bool
	}{
		{"0usize", false},
		{"3usize", false},
		{"4usize", true},
		{"i", true},
	} {
		src := "module t\nfunc get(i: usize) -> u64 { var a: [4]u64 = zero(); return a[" + tc.index + "] }\n"
		body := emit(t, src)
		if strings.Contains(body, "icmp uge i64") != tc.check {
			t.Errorf("index %s: want runtime check = %v", tc.index, tc.check)
		}
	}
}

// Hosted builds keep frame pointers in every function, on x86-64 and
// arm64; freestanding builds carry no frame-pointer attribute
// (specs/x86-frame-pointers R1).
func TestEmitFramePointers(t *testing.T) {
	src := "module t\nfunc f(x: u64) -> u64 { return x + 1u64 }\nfunc main() -> i32 { return i32(f(1u64)) }\n"
	for _, tc := range []struct {
		opts  llvm.Options
		group string
	}{
		{llvm.Options{Triple: "x86_64-unknown-linux-gnu"}, "attributes #0 = { \"probe-stack\"=\"inline-asm\" \"frame-pointer\"=\"all\" }"},
		{llvm.Options{Triple: "x86_64-apple-macosx"}, "attributes #0 = { \"probe-stack\"=\"inline-asm\" \"frame-pointer\"=\"all\" }"},
		{llvm.Options{Triple: "aarch64-unknown-linux-gnu"}, "attributes #0 = { \"probe-stack\"=\"inline-asm\" \"frame-pointer\"=\"all\" }"},
		{llvm.Options{Triple: "aarch64-apple-macosx"}, "attributes #0 = { \"probe-stack\"=\"inline-asm\" \"frame-pointer\"=\"all\" }"},
		{llvm.Options{Triple: "x86_64-unknown-none-elf", Freestanding: true, StackCheck: true}, ""},
	} {
		text := emitWith(t, src, tc.opts)
		var got string
		for _, l := range strings.Split(text, "\n") {
			if strings.HasPrefix(l, "attributes #0") {
				got = l
			}
		}
		if got != tc.group {
			t.Errorf("%s (freestanding %v): attribute group %q, want %q", tc.opts.Triple, tc.opts.Freestanding, got, tc.group)
		}
	}
}

// TestEmitShapes checks the backend's contract-bearing output shapes: the
// aliasing attributes of §5.4, sequence accesses as two scalars, stack probes
// on every function, thread-local globals, strict floating point (no
// fast-math flags) and exported extern symbols.
func TestEmitShapes(t *testing.T) {
	text := emit(t, `module t
struct P { x: u64; y: u64 }
thread_local depth: u32 = 0u32
func sum(xs: view[[]u64], p: view[P], q: edit[P], m: view[Mutex[u64]]) -> u64 {
    total := p.x + q.y
    for x in xs { total = total + x }
    q.x = total
    return total
}
func fl(a: f64, b: f64) -> f64 { return a * b + 1.0f64 }
extern "C" func kern_entry(x: u64) -> u64 { depth = depth + 1u32; return x }
func main() -> i32 { return 0i32 }
`)
	for _, want := range []string{
		"ptr noalias readonly %p0.p, i64 %p0.n",                // sequence view: two scalars, no nonnull/dereferenceable
		"ptr noalias readonly nonnull dereferenceable(16) %p1", // view of a plain struct
		"ptr noalias nonnull dereferenceable(16) %p2",          // edit
		"ptr nonnull dereferenceable(8) %p3",                   // view of an Interior type: no aliasing attrs
		"attributes #0 = { \"probe-stack\"=\"inline-asm\" \"frame-pointer\"=\"all\" }",
		"thread_local global i32 0",
		"define i64 @kern_entry(i64 %p0) #0",
		"fmul double",
		"declare void @kern_trap(i32, i64, i64, ptr)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("emitted text lacks %q\n%s", want, text)
		}
	}
	for _, bad := range []string{"fast ", "nnan", "ninf", "contract "} {
		if strings.Contains(text, bad) {
			t.Errorf("emitted text carries fast-math flag %q", bad)
		}
	}
	if strings.Contains(text, "ptr noalias %p3") || strings.Contains(text, "readonly %p3") {
		t.Errorf("Interior view carries aliasing attributes")
	}
}

// TestEmitLargeAggregates keeps big arrays in memory: no aggregate register
// of a megabyte type, memset for zero and memcpy for copies.
func TestEmitLargeAggregates(t *testing.T) {
	text := emit(t, `module t
func f(n: u64) -> u8 {
    var buf: [1048576]u8 = zero()
    buf[usize(n)] = 1u8
    other := copy(buf)
    return other[0]
}
func main() -> i32 { return 0i32 }
`)
	if !strings.Contains(text, "llvm.memset.p0.i64(ptr %") || !strings.Contains(text, "llvm.memcpy.p0.p0.i64(ptr %") {
		t.Fatalf("expected memset and memcpy for a 1 MiB array:\n%s", text)
	}
	if strings.Contains(text, "store [1048576 x i8]") || strings.Contains(text, "load [1048576 x i8]") {
		t.Fatalf("1 MiB aggregate moved through a register:\n%s", text)
	}
}

// ---- cross-file inlining (specs/cross-file-inlining/SPEC.md R5, R7) ----

// emitFiles lowers a multi-file program, runs the passes of the given
// configuration and emits it, with debug sources when debug is set.
func emitFiles(t *testing.T, files map[string]string, optLevel string, debug bool) string {
	t.Helper()
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var srcs []*source.File
	for _, n := range names {
		srcs = append(srcs, &source.File{Name: n, Bytes: []byte(files[n])})
	}
	prog := resolve.ResolveFor(srcs, optLevel == "release")
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %s", prog.Diags[0].Message)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %s", ds[0].Message)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %s", ds[0].Message)
	}
	if err := opt.Run(mod, opt.OptionsFor(optLevel)); err != nil {
		t.Fatalf("opt: %v", err)
	}
	lo := llvm.Options{Triple: "aarch64-apple-macosx"}
	if debug {
		lo.Sources = map[string][]byte{"std/core.kern": resolve.Prelude(optLevel == "release")}
		for _, f := range srcs {
			lo.Sources[f.Name] = f.Bytes
		}
	}
	text, errs := llvm.EmitWith(mod, lo)
	if len(errs) > 0 {
		t.Fatalf("emit: %v", errs[0])
	}
	return text
}

// crossFileProgram is a two-file program whose imported helper has a
// bounds check on line 12 of lib/lib.kern, a line app.kern does not have.
var crossFileProgram = map[string]string{
	"app.kern": `module app
import "lib"
func main() -> i32 {
    xs := [1u64, 2u64, 3u64]
    print_u64(lib.Pick(xs[0usize:3usize], 1usize))
    println()
    return 0i32
}
`,
	"lib/lib.kern": "module lib\n\n\n\n\n\n\n\n\n\nfunc Pick(xs: view[[]u64], i: usize) -> u64 {\n    return xs[i]\n}\n",
}

func TestEmitCrossFileTrapFile(t *testing.T) {
	text := emitFiles(t, crossFileProgram, "release", false)
	if strings.Contains(text, "call i64 @lib.Pick(") || strings.Contains(text, "define i64 @lib.Pick(") {
		t.Fatalf("lib.Pick must be inlined and not emitted\n%s", text)
	}
	// main's own check (the slice bounds) is proven, so the copied check
	// is the only trap edge, and it is in another file than main's: the
	// landing block takes the file by phi, naming lib's constant
	lib := regexp.MustCompile(`(@kern\.file\.\d+) = private constant \[13 x i8\] c"lib/lib\.kern\\00"`).FindStringSubmatch(text)
	if lib == nil {
		t.Fatalf("no file constant for lib/lib.kern\n%s", text)
	}
	phi := regexp.MustCompile(`%trap\.file = phi ptr (.*)`).FindStringSubmatch(text)
	if phi == nil {
		t.Fatalf("the trap landing block of main must take the file by phi\n%s", text)
	}
	if !strings.Contains(phi[1], lib[1]+",") {
		t.Fatalf("the phi must name lib's file: %s", phi[0])
	}
	if !strings.Contains(text, `c"app.kern\00"`) {
		t.Fatalf("missing file constant for app.kern\n%s", text)
	}
	if n := strings.Count(text, "%trap.file = phi"); n != 1 {
		t.Fatalf("expected one file phi (main's), got %d\n%s", n, text)
	}
	// a one-file program's landing blocks are as before: no phi for the
	// file, and a library function (Vec.get, with its own checks)
	// reports the file its caller passed
	one := emit(t, `module t
func pick(xs: view[[]u64], i: usize) -> u64 { return xs[i] }
func main() -> i32 {
    xs := [1u64, 2u64, 3u64]
    print_u64(pick(xs[0usize:3usize], 1usize))
    println()
    v := Vec[u64].new()
    v.push(4u64)
    print_u64(v.get(0usize))
    println()
    return 0i32
}
`)
	if strings.Contains(one, "%trap.file") {
		t.Fatalf("a one-file program takes no file phi\n%s", one)
	}
	if !strings.Contains(one, "i64 %trap.end, ptr %span.f)") {
		t.Fatalf("a library function's landing block must report its caller's file\n%s", one)
	}
}

func TestEmitCrossFileDebugScope(t *testing.T) {
	text := emitFiles(t, crossFileProgram, "release", true)
	file := regexp.MustCompile(`!(\d+) = !DIFile\(filename: "lib\.kern", directory: "lib"\)`).FindStringSubmatch(text)
	if file == nil {
		t.Fatalf("no DIFile for lib/lib.kern\n%s", text)
	}
	lex := regexp.MustCompile(`!(\d+) = !DILexicalBlockFile\(scope: !\d+, file: !` + file[1] + `, discriminator: 0\)`).FindStringSubmatch(text)
	if lex == nil {
		t.Fatalf("no DILexicalBlockFile for lib/lib.kern\n%s", text)
	}
	if !regexp.MustCompile(`!DILocation\(line: 12, column: \d+, scope: !` + lex[1] + `\)`).MatchString(text) {
		t.Fatalf("the copied check's location must be line 12 of lib/lib.kern in that scope\n%s", text)
	}
	one := emitFiles(t, map[string]string{"t.kern": `module t
func pick(xs: view[[]u64], i: usize) -> u64 { return xs[i] }
func main() -> i32 {
    xs := [1u64, 2u64, 3u64]
    print_u64(pick(xs[0usize:3usize], 1usize))
    println()
    return 0i32
}
`}, "release", true)
	if strings.Contains(one, "DILexicalBlockFile") {
		t.Fatalf("a one-file program has no lexical block file\n%s", one)
	}
	// the toolchain accepts the module (compiled to an object, no link)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang not found")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "app.ll")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(clang, "-x", "ir", "-c", "-Wno-override-module", "-o", filepath.Join(dir, "app.o"), path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clang rejected the module: %v\n%s\n%s", err, out, text)
	}
}

// Runtime-raised traps take the user-level call's location
// (specs/runtime-trap-file/SPEC.md R2): in an imported module's function
// the module's file constant and the call's span; inside a library
// function the location its caller passed.
func TestEmitRuntimeTrapLocation(t *testing.T) {
	lib := "module lib\nfunc Locked() -> u64 {\n    m := Mutex[u64].new(3u64)\n    with g := m.lock() { return g }\n}\n"
	files := map[string]string{
		"app.kern":     "module app\nimport \"lib\"\nfunc main() -> i32 {\n    v := Vec[u64].new()\n    v.push(lib.Locked())\n    print_u64(v.get(0usize))\n    return 0i32\n}\n",
		"lib/lib.kern": lib,
	}
	text := emitFiles(t, files, "debug", false)
	sym := regexp.MustCompile(`(@kern\.file\.\d+) = private constant \[13 x i8\] c"lib/lib\.kern\\00"`).FindStringSubmatch(text)
	if sym == nil {
		t.Fatalf("no file constant for lib/lib.kern\n%s", text)
	}
	body := text[strings.Index(text, `define internal i64 @"lib.Locked"(`):]
	body = body[:strings.Index(body, "\n}\n")]
	newAt := strings.Index(lib, "Mutex[u64].new(3u64)")
	lockAt := strings.Index(lib, "m.lock()")
	// each call passes one pointer to a constant record of its span in
	// lib/lib.kern and that file's constant
	for name, span := range map[string][2]int{
		"kern_mutex_new":  {newAt, newAt + len("Mutex[u64].new(3u64)")},
		"kern_mutex_lock": {lockAt, lockAt + len("m.lock()")},
	} {
		m := regexp.MustCompile(`@` + name + `\([^)]*, ptr (@kern\.loc\.\d+)\)`).FindStringSubmatch(body)
		if m == nil {
			t.Errorf("lib.Locked's call to %s passes no location record\n%s", name, body)
			continue
		}
		want := fmt.Sprintf("%s = private constant { i64, i64, ptr } { i64 %d, i64 %d, ptr %s }", m[1], span[0], span[1], sym[1])
		if !strings.Contains(text, want) {
			t.Errorf("%s's record: want %q\n%s", name, want, text)
		}
	}
	// a library function passes on the location it was given, in a slot
	// filled from its span and file parameters
	if !strings.Contains(text, "store ptr %span.f, ptr") || !regexp.MustCompile(`call void @kern_sysalloc_alloc\([^)]*, ptr %a\d+\)`).MatchString(text) {
		t.Errorf("heap_try_alloc's allocator call must pass its caller's location\n%s", text)
	}
}

// Hosted functions carry the location marker the fault handler reads
// (specs/native-trap-loc/SPEC.md): the kern text section, the magic word
// and the index of the function's declaration in the table the entry
// hands the runtime; -1 for a library function. The entry wrapper carries
// main's index. A freestanding build has neither.
func TestEmitFunctionMarkers(t *testing.T) {
	src := "module t\nfunc f(n: u64) -> u64 { return n + 1u64 }\nfunc main() -> i32 {\n    v := Vec[u64].new()\n    v.push(f(1u64))\n    return 0i32\n}\n"
	lowerSrc := func() *ir.Module {
		f := &source.File{Name: "t.kern", Bytes: []byte(src)}
		prog := resolve.Resolve([]*source.File{f})
		if ds := check.Check(prog); len(prog.Diags)+len(ds) > 0 {
			t.Fatalf("check failed")
		}
		mod, ds := lower.Lower(prog)
		if len(ds) > 0 {
			t.Fatalf("lower: %s", ds[0].Message)
		}
		return mod
	}
	text := emit(t, src)
	const sec = `section "__TEXT,__kern_text,regular,pure_instructions" prefix { i64, i64 } { i64 2396846615841359179, i64 `
	fm := regexp.MustCompile(`define internal i64 @"t\.f"\([^)]*\) #0 ` + regexp.QuoteMeta(sec) + `(\d+) \}`).FindStringSubmatch(text)
	mm := regexp.MustCompile(`define internal i32 @"t\.main"\(\) #0 ` + regexp.QuoteMeta(sec) + `(\d+) \}`).FindStringSubmatch(text)
	if fm == nil || mm == nil {
		t.Fatalf("user functions carry no marker\n%s", text)
	}
	if !strings.Contains(text, sec+"-1 }") {
		t.Errorf("no library function carries the marker -1\n%s", text)
	}
	// the thunk kern_run_main calls may have main inlined into it, so it
	// carries a marker with an entry of its own, the third, and its call
	// is an ordinary one; the C-level entry hands over the table and
	// follows the startup contract (specs/runtime/PLAN.md)
	if !strings.Contains(text, "define internal i32 @kern.entry() #0 "+sec+"2 } {\nentry:\n  %r = call i32 @\"t.main\"()\n") || !strings.Contains(text, "call void @kern_set_fn_locs(ptr @kern.fn_locs, i64 3)") {
		t.Errorf("the entry thunk must carry the third marker and call main, and the entry hand over the table\n%s", text)
	}
	// the line table of the one source file: its seven line starts, the
	// last at the file's length (specs/runtime RE1)
	if !strings.Contains(text, "call void @kern_set_lines(ptr @kern.files, i64 1)") || !regexp.MustCompile(`@kern\.lines\.0 = private constant \[8 x i32\] \[i32 0, i32 9, `).MatchString(text) || !strings.Contains(text, fmt.Sprintf("i64 8, i64 %d }", len(src))) {
		t.Errorf("no line table for the source file\n%s", text)
	}
	if !strings.Contains(text, "define i32 @main(i32 %argc, ptr %argv) #0 {") || !strings.Contains(text, "call void @kern_start(ptr @kern_rt_abi_3)\n  %s = call i32 @kern_run_main(ptr @kern.entry)\n  ret i32 %s") {
		t.Errorf("the entry does not follow the startup contract\n%s", text)
	}
	table := regexp.MustCompile(`@kern\.fn_locs = private constant \[3 x \{ i64, i64, ptr, ptr \}\] \[(.*)\]`).FindStringSubmatch(text)
	if table == nil {
		t.Fatalf("no location table\n%s", text)
	}
	entries := strings.Split(table[1], "}, {")
	fAt := strings.Index(src, "func f")
	fEnd := strings.Index(src, "}\n") + 1
	i, _ := strconv.Atoi(fm[1])
	if !strings.Contains(entries[i], fmt.Sprintf("i64 %d, i64 %d, ptr @kern.file.", fAt, fEnd)) {
		t.Errorf("f's entry %q, want its declaration %d-%d", entries[i], fAt, fEnd)
	}
	// each entry names its function, for the backtrace (RE2)
	if !strings.Contains(text, `c"t.f\00"`) || !strings.Contains(text, `c"t.main\00"`) || !strings.Contains(entries[i], "ptr @kern.fn.") {
		t.Errorf("the location table does not name its functions\n%s", text)
	}
	if elf, errs := llvm.Emit(lowerSrc(), "x86_64-unknown-linux-gnu"); len(errs) > 0 || !strings.Contains(elf, `section "kern_text" prefix`) {
		t.Errorf("an ELF target uses the kern_text section (errs %v)", errs)
	}
	free, errs := llvm.EmitWith(lowerSrc(), llvm.Options{Triple: "x86_64-unknown-none", Freestanding: true, StackCheck: true})
	if len(errs) > 0 || strings.Contains(free, "prefix") || strings.Contains(free, "kern_set_fn_locs") || !strings.Contains(free, "call void @kern_set_lines(ptr @kern.files, i64 1)") {
		t.Errorf("a freestanding build carries no marker (errs %v)", errs)
	}
}

// Every hosted function definition—entry thunks, @main, spawn thunks,
// equality glue, drop glue, function-value adapters and extern wrappers—must
// carry attribute group #0 so frame pointers, stack probes and sanitizer
// attributes apply everywhere (including an inlined main).
func TestAllDefinesCarryAttrGroup(t *testing.T) {
	src := `module t
struct Big {
    a0: u64; a1: u64; a2: u64; a3: u64; a4: u64; a5: u64; a6: u64; a7: u64
    a8: u64; a9: u64; a10: u64; a11: u64; a12: u64; a13: u64; a14: u64; a15: u64
    a16: u64
}
struct Boxed nocopy { v: Vec[u64] }
extern "C" func c_id(b: Big) -> Big
func worker(n: u64) -> u64 { return n + 1u64 }
func apply(f: func(Big) -> Big, b: Big) -> Big { return f(b) }
func run_check(f: func(bool), v: bool) { f(v) }
contract { requires "c_id is linked" }
func use_extern(b: Big) -> Big {
    unsafe {
        fn := c_id
        return apply(fn, b)
    }
}
func spawn_it(n: u64) -> Result[u64, SpawnErr] {
    th := thread.spawn(worker, n)?
    return Ok(th.join())
}
func main() -> i32 {
    a := Big { a0: 0u64, a1: 0u64, a2: 0u64, a3: 0u64, a4: 0u64, a5: 0u64, a6: 0u64, a7: 0u64, a8: 0u64, a9: 0u64, a10: 0u64, a11: 0u64, a12: 0u64, a13: 0u64, a14: 0u64, a15: 0u64, a16: 0u64 }
    b := a
    same := a == b
    bx := Boxed { v: Vec[u64].new() }
    bx.v.push(1u64)
    run_check(expect, same)
    c := use_extern(a)
    match spawn_it(c.a0) {
        Ok(r) => { if r == 0u64 { return 2i32 } }
        Err(e) => { }
    }
    if same { return 0i32 }
    return 1i32
}
`
	text := emit(t, src)
	seen := 0
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "define ") {
			continue
		}
		seen++
		if !strings.Contains(line, " #0") {
			t.Errorf("definition lacks #0 attribute group: %s", line)
		}
	}
	if seen < 8 {
		t.Fatalf("expected synthetic and user definitions, saw only %d", seen)
	}
	for _, want := range []string{"@kern.entry()", "@main(", "@kern.thunk", `"drop.`, `"eq.`, `"core.expect.fnptr"`, `"t.c_id.fnptr"`} {
		if !strings.Contains(text, want) {
			t.Errorf("expected %s definition in emitted IR", want)
		}
	}
	// test-mode definitions (@main and @kern.test0) must carry #0 too
	tf := &source.File{Name: "t_test.kern", Bytes: []byte("module t\nfunc test_ok() { expect(true) }\n")}
	tprog := resolve.Resolve([]*source.File{tf})
	if ds := check.Check(tprog); len(tprog.Diags)+len(ds) > 0 {
		t.Fatalf("test-mode check failed")
	}
	tmod, tds := lower.LowerWith(tprog, lower.Options{Tests: []*ast.FuncDecl{tprog.Main.Funcs["test_ok"].AST}})
	if len(tds) > 0 {
		t.Fatalf("test-mode lower: %s", tds[0].Message)
	}
	ttext, terrs := llvm.Emit(tmod, "aarch64-apple-macosx")
	if len(terrs) > 0 {
		t.Fatalf("test-mode emit: %v", terrs)
	}
	for _, line := range strings.Split(ttext, "\n") {
		if strings.HasPrefix(line, "define ") && !strings.Contains(line, " #0") {
			t.Errorf("test-mode definition lacks #0 attribute group: %s", line)
		}
	}
	if !strings.Contains(ttext, "define internal i32 @kern.test0() #0") || !strings.Contains(ttext, "define i32 @main(i32 %argc, ptr %argv) #0") {
		t.Errorf("expected @main and @kern.test0 with #0 in test-mode IR")
	}
	// The hosted stack probe must see a static frame even when the
	// dispatcher can exit early for missing or malformed arguments.
	_, mainIR, _ := strings.Cut(ttext, "define i32 @main(")
	entry, _, _ := strings.Cut(mainIR, "  br ")
	if !strings.Contains(entry, "%endp = alloca ptr") {
		t.Error("test dispatcher must allocate strtol's end pointer in the entry block")
	}
}

// Debug builds emit !DILocalVariable and type metadata for parameters and
// named locals across primitives, structs, unions, arrays, tuples, accesses,
// out parameters, closures and recursive containers, and clang compiles the
// IR to an object file with valid DWARF entries.
func TestEmitDebugVariables(t *testing.T) {
	src := `module t
struct Point { x: f64; y: f64 }
union Val { Num(i64); Empty }
struct Node nocopy { val: i64; kids: Vec[Node] }

func init_point(dst: out Point, x: f64, y: f64) {
    dst.x = x
    dst.y = y
}

func apply(f: closure(i64) -> i64, x: i64) -> i64 { return f(x) }

func inspect(p: view[Point], tag: Val, xs: view[]u8, arr: [2]u32, flag: bool) -> i64 {
    scale := 2i64
    acc := apply(|k| k + scale, i64(len(xs)) + i64(arr[0]) + i64(p.x))
    if !flag { return 0i64 }
    match tag {
        Num(v) => { return v + acc }
        Empty => { return acc }
    }
}

func make_tree(v: i64) -> Node {
    n := Node { val: v, kids: Vec[Node].new() }
    return n
}

func main() -> i32 {
    var pt: Point
    init_point(out pt, 1.0f64, 2.0f64)
    n := make_tree(10i64)
    res := inspect(pt, Num(n.val), "hi", [3u32, 4u32], true)
    if res > 0i64 { return 0i32 }
    return 1i32
}
`
	text := emitFiles(t, map[string]string{"t.kern": src}, "debug", true)
	for _, want := range []string{
		"declare void @llvm.dbg.declare(metadata, metadata, metadata)",
		"call void @llvm.dbg.declare(metadata ptr %l",
		`!DIBasicType(name: "f64", size: 64, encoding: DW_ATE_float)`,
		`!DIBasicType(name: "i64", size: 64, encoding: DW_ATE_signed)`,
		`!DIBasicType(name: "bool", size: 8, encoding: DW_ATE_boolean)`,
		`!DICompositeType(tag: DW_TAG_structure_type, name: "Point"`,
		`!DICompositeType(tag: DW_TAG_structure_type, name: "Node"`,
		`!DICompositeType(tag: DW_TAG_array_type,`,
		`!DILocalVariable(name: "dst", arg: 1,`,
		`!DILocalVariable(name: "p", arg: 1,`,
		`!DILocalVariable(name: "xs", arg: 3,`,
		`!DILocalVariable(name: "scale", scope:`,
		`!DILocalVariable(name: "k", arg: 1,`,
		`!DILocalVariable(name: "pt", scope:`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("debug IR missing %q", want)
		}
	}
	// Release/non-debug builds must not emit debug variable metadata.
	plain := emit(t, src)
	if strings.Contains(plain, "llvm.dbg.declare") || strings.Contains(plain, "DILocalVariable") {
		t.Fatalf("non-debug IR should not emit DWARF variable metadata")
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang not found")
	}
	dir := t.TempDir()
	ll := filepath.Join(dir, "t.ll")
	obj := filepath.Join(dir, "t.o")
	if err := os.WriteFile(ll, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(clang, "-x", "ir", "-O0", "-g", "-c", "-Wno-override-module", "-o", obj, ll)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clang rejected debug IR: %v\n%s", err, out)
	}
	if dd, err := exec.LookPath("dwarfdump"); err == nil {
		out, err := exec.Command(dd, obj).CombinedOutput()
		if err != nil {
			t.Fatalf("dwarfdump failed: %v\n%s", err, out)
		}
		dump := string(out)
		for _, want := range []string{"DW_TAG_formal_parameter", "DW_TAG_variable", `DW_AT_name	("scale")`, `DW_AT_name	("xs")`, `DW_AT_name	("Point")`, `DW_AT_name	("Node")`} {
			if !strings.Contains(dump, want) {
				t.Errorf("dwarfdump missing %q", want)
			}
		}
	}
}

func TestWave2BackendFixes(t *testing.T) {
	// 1. Empty struct must have zero-size LLVM type `{}` matching layout.Of.
	emptySrc := `module t
struct Empty {}
struct S { x: i64; e: Empty }
union U { A(i64, Empty); B }
func main() -> i32 {
    e := Empty {}
    s := S { x: 7i64, e: e }
    u := A(s.x, Empty {})
    b := Box[S].new(s)
    match u {
        A(v, e2) => { if v == b.get().x { return 0i32 } }
        B => {}
    }
    return 1i32
}
`
	emptyIR := emit(t, emptySrc)
	if !strings.Contains(emptyIR, `%"T.Empty" = type {}`) {
		t.Fatalf("expected empty struct to emit type {}:\n%s", emptyIR)
	}

	// 2. Packed struct equality and access through packed with-binding emit align 1.
	packedSrc := `module t
struct Inner { v: u64 }
struct P packed { a: u8; b: u64; arr: [2]u64; inner: Inner }
contract { requires "demo" }
func cmp(x: view[P], y: view[P]) -> bool {
    var ok: bool = false
    unsafe {
        with s := x.arr[0usize:2usize] {
            ok = s[0usize] == y.arr[0usize]
        }
        ok = ok && x == y
    }
    return ok
}
func main() -> i32 {
    p := P { a: 1u8, b: 2u64, arr: [3u64, 4u64], inner: Inner { v: 5u64 } }
    if cmp(p, p) { return 0i32 }
    return 1i32
}
`
	packedIR := emit(t, packedSrc)
	if !strings.Contains(packedIR, ", align 1") {
		t.Fatalf("expected align 1 loads for packed struct:\n%s", packedIR)
	}

	// 3. exit() followed by a checked op in the same block must update curLabel
	// so PHI edges in %trap match actual predecessors.
	exitSrc := `module t
func f(xs: view[]u64, i: usize) -> u64 {
    exit(0i32)
    return xs[i]
}
func main() -> i32 {
    a := [1u64, 2u64]
    r := f(a[0usize:2usize], 0usize)
    return i32(r)
}
`
	exitIR := emit(t, exitSrc)

	// 4. Unsigned small-int main return widens with zext (not sext).
	u8IR := emit(t, "module t\nfunc main() -> u8 { return 200u8 }\n")
	if !strings.Contains(u8IR, "zext i8 %r to i32") {
		t.Fatalf("expected zext for u8 main return:\n%s", u8IR)
	}

	// 5. Non-integer main return must produce a backend error, not invalid bitcast.
	f := &source.File{Name: "bad_main.kern", Bytes: []byte("module t\nfunc main() -> f64 { return 1.0f64 }\n")}
	prog := resolve.Resolve([]*source.File{f})
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %v", prog.Diags)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %v", ds)
	}
	if _, errs := llvm.Emit(mod, "aarch64-apple-macosx"); len(errs) == 0 {
		t.Fatalf("expected error for non-integer main return")
	}

	// Verify clang compiles emptyIR, packedIR, and exitIR cleanly.
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang not found")
	}
	dir := t.TempDir()
	for name, irText := range map[string]string{"empty": emptyIR, "packed": packedIR, "exit": exitIR, "u8": u8IR} {
		ll := filepath.Join(dir, name+".ll")
		obj := filepath.Join(dir, name+".o")
		if err := os.WriteFile(ll, []byte(irText), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(clang, "-x", "ir", "-O2", "-c", "-Wno-override-module", "-o", obj, ll).CombinedOutput(); err != nil {
			t.Fatalf("clang rejected %s IR: %v\n%s", name, err, out)
		}
	}
}

// A pointer load duplicates the handle without retaining its payload.
// Check the native call even if the interpreter gets the count right.
func TestExplicitSharedCopyRetainsPayload(t *testing.T) {
	src := `module t
struct Item[T] { token: Shared[T] }
func main() {
    a := Item[u64] { token: Shared[u64].new(7u64) }
    b := copy(a)
    drop(a)
    print_u64(b.token.get())
}
`
	for _, release := range []bool{false, true} {
		text := emitWith(t, src, llvm.Options{Triple: "x86_64-unknown-linux-gnu", Release: release})
		if calls := strings.Count(text, "call ptr @kern_shared_clone("); calls != 1 {
			t.Fatalf("release=%t: got %d shared retains, want one", release, calls)
		}
	}
}

func TestEmitInlineSync(t *testing.T) {
	src := `module t
func bump(sh: view[Shared[Mutex[u64]]], delta: u64) -> u64 {
    var acc: u64 = 0u64
    with m := sh.get() {
        with g := m.lock() {
            g = g + delta
            acc = g
        }
        acc = acc + 1u64
        if m.try_with(|v: edit[u64]| { v = v + 1u64 }) {
            acc = acc + 1u64
        }
    }
    return acc
}
func main() -> i32 {
    sh := Shared[Mutex[u64]].new(Mutex[u64].new(1u64))
    if bump(sh, 2u64) == 5u64 { return 0i32 }
    return 1i32
}
`
	relIR := emitWith(t, src, llvm.Options{Triple: "aarch64-apple-macosx", Release: true})
	for _, want := range []string{
		"declare i64 @pthread_self() nounwind memory(none)",
		"getelementptr inbounds i8, ptr ", // Shared.get (+16) and Mutex.held (+24)
		", i64 16",
		", i64 24",
		"cmpxchg ptr ",
		"call ptr @kern_mutex_lock(ptr ",
		") cold",
		"atomicrmw xchg ptr ",
		"call void @kern_unpark_one(ptr ",
	} {
		if !strings.Contains(relIR, want) {
			t.Fatalf("release IR missing %q:\n%s", want, relIR)
		}
	}
	for _, forbid := range []string{"@kern_shared_get", "@kern_mutex_unlock", "@kern_mutex_try_lock", "@kern_mutex_data"} {
		if strings.Contains(relIR, forbid) {
			t.Fatalf("release IR unexpectedly calls %s:\n%s", forbid, relIR)
		}
	}

	// Debug mode keeps every runtime entry call (ABI coverage and debug frames).
	dbgIR := emitWith(t, src, llvm.Options{Triple: "aarch64-apple-macosx", Release: false})
	for _, want := range []string{"@kern_shared_get", "@kern_mutex_lock", "@kern_mutex_unlock", "@kern_mutex_try_lock", "@kern_mutex_data"} {
		if !strings.Contains(dbgIR, want) {
			t.Fatalf("debug IR missing %s:\n%s", want, dbgIR)
		}
	}
	if strings.Contains(dbgIR, "@pthread_self") {
		t.Fatalf("debug IR unexpectedly declares @pthread_self:\n%s", dbgIR)
	}

	// Verify clang accepts the release IR with curLabel updates across trap PHIs.
	if clang, err := exec.LookPath("clang"); err == nil {
		dir := t.TempDir()
		ll := filepath.Join(dir, "sync.ll")
		obj := filepath.Join(dir, "sync.o")
		if err := os.WriteFile(ll, []byte(relIR), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(clang, "-x", "ir", "-O2", "-c", "-Wno-override-module", "-o", obj, ll).CombinedOutput(); err != nil {
			t.Fatalf("clang rejected release sync IR: %v\n%s", err, out)
		}
	}
}

// TestEmitColdAndParamFacts checks that cold growth paths (opt.Inline) emit
// `noinline cold`, single-object view/edit/out/large-by-ptr parameters carry
// `nonnull dereferenceable(N)`, and zero-sized/sequence parameters do not.
func TestEmitColdAndParamFacts(t *testing.T) {
	src := `module t
struct Empty {}
struct Table { data: Vec[u64]; cap: usize; len: usize }
func new_table(cap: usize) -> Table {
    v := Vec[u64].new()
    v.resize(cap, 0u64)
    return Table { data: move v, cap: cap, len: 0usize }
}
impl Table {
    func grow(edit self) {
        bigger := new_table(self.cap * 2usize)
        for i in 0usize..self.len { bigger.insert(self.data.get(i)) }
        self = bigger
    }
    func insert(edit self, x: u64) {
        if self.len >= self.cap { self.grow() }
        with slot := self.data.at(self.len) { slot = x }
        self.len = self.len + 1usize
    }
}
func touch(e: view[Empty], xs: view[[]u64], dst: out u64) {
    dst = u64(len(xs))
}
func main() -> i32 {
    tb := new_table(4usize)
    for i in 0u64..16u64 { tb.insert(i) }
    var d: u64
    e := Empty {}
    with v := tb.data.as_view() { touch(e, v, out d) }
    return i32(d)
}
`
	f := &source.File{Name: "t.kern", Bytes: []byte(src)}
	prog := resolve.ResolveFor([]*source.File{f}, true)
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %v", prog.Diags)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %v", ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %v", ds)
	}
	if err := opt.Run(mod, opt.ExecOptionsFor("release")); err != nil {
		t.Fatalf("opt: %v", err)
	}
	relIR, errs := llvm.EmitWith(mod, llvm.Options{Triple: "aarch64-apple-macosx", Release: true})
	if len(errs) > 0 {
		t.Fatalf("emit: %v", errs)
	}
	if !strings.Contains(relIR, `define internal void @"Table.grow"(ptr noalias nonnull dereferenceable(40) %p0) noinline cold #0`) {
		t.Fatalf("expected Table.grow to be noinline cold with dereferenceable(40):\n%s", relIR)
	}
	// Empty struct (size 0) must not get dereferenceable; sequence view must not get nonnull/dereferenceable.
	dbgIR := emit(t, src)
	if !strings.Contains(dbgIR, `define internal void @"t.touch"(ptr noalias readonly %p0, ptr noalias readonly %p1.p, i64 %p1.n, ptr noalias nonnull dereferenceable(8) %p2)`) {
		t.Fatalf("unexpected touch parameter attrs:\n%s", dbgIR)
	}
	if clang, err := exec.LookPath("clang"); err == nil {
		dir := t.TempDir()
		ll := filepath.Join(dir, "cold.ll")
		obj := filepath.Join(dir, "cold.o")
		if err := os.WriteFile(ll, []byte(relIR), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(clang, "-x", "ir", "-O2", "-c", "-Wno-override-module", "-o", obj, ll).CombinedOutput(); err != nil {
			t.Fatalf("clang rejected cold/param-facts IR: %v\n%s", err, out)
		}
	}
}

// TestEmitSingleExitAggregateReturn verifies that in release mode, functions
// returning a by-value aggregate from multiple return sites route through a
// single %ret.slot / %ret.exit block so LLVM SROA splits the return into
// scalar PHIs and eliminates aggregate PHIs on inlined Result/Option matches.
func TestEmitSingleExitAggregateReturn(t *testing.T) {
	src := `module t
union ErrKind { Empty; Missing }
struct Bag { xs: [8]u64; n: usize }
func pop_one(b: edit[Bag]) -> Result[u64, ErrKind] {
    if b.n == 0usize { return Err(Empty) }
    for i in 0usize..8usize {
        if b.xs[i] != 0u64 {
            v := b.xs[i]
            b.xs[i] = 0u64
            b.n = b.n - 1usize
            return Ok(v)
        }
    }
    return Err(Missing)
}
func main() -> i32 {
    var b: Bag = zero()
    b.xs[2] = 42u64
    b.n = 1usize
    var total: u64 = 0u64
    for step in 0u64..4u64 {
        match pop_one(b) {
            Ok(v) => total = wrapping_add(total, v)
            Err(e) => total = wrapping_add(total, 1u64)
        }
    }
    return i32(total)
}
`
	f := &source.File{Name: "t.kern", Bytes: []byte(src)}
	prog := resolve.ResolveFor([]*source.File{f}, true)
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %v", prog.Diags)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %v", ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %v", ds)
	}
	if err := opt.Run(mod, opt.ExecOptionsFor("release")); err != nil {
		t.Fatalf("opt: %v", err)
	}
	relIR, errs := llvm.EmitWith(mod, llvm.Options{Triple: "aarch64-apple-macosx", Release: true})
	if len(errs) > 0 {
		t.Fatalf("emit release: %v", errs)
	}
	if !strings.Contains(relIR, "%ret.slot = alloca %\"T.Result[u64, ErrKind]\"") || !strings.Contains(relIR, "ret.exit:") {
		t.Fatalf("expected single-exit %%ret.slot and ret.exit in release IR:\n%s", relIR)
	}
	dbgIR := emit(t, src)
	if strings.Contains(dbgIR, "ret.exit:") {
		t.Fatalf("debug IR should not emit ret.exit:\n%s", dbgIR)
	}
	if clang, err := exec.LookPath("clang"); err == nil {
		dir := t.TempDir()
		ll := filepath.Join(dir, "aggret.ll")
		optLL := filepath.Join(dir, "aggret_opt.ll")
		if err := os.WriteFile(ll, []byte(relIR), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(clang, "-x", "ir", "-O2", "-S", "-emit-llvm", "-Wno-override-module", "-o", optLL, ll).CombinedOutput(); err != nil {
			t.Fatalf("clang rejected single-exit aggregate return IR: %v\n%s", err, out)
		}
		optBytes, err := os.ReadFile(optLL)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(optBytes), "phi %\"T.Result") {
			t.Fatalf("expected LLVM -O2 to eliminate aggregate Result PHI:\n%s", string(optBytes))
		}
	}
}

func TestDebugEmptyAccessSlots(t *testing.T) {
	const src = `module t
struct Empty {}
func forward(a: view[Empty], b: edit[Empty], c: out Empty) {
    b = a
    c = a
}
func main() {
    a := Empty {}
    b := Empty {}
    var c: Empty
    forward(a, b, out c)
}
`
	text := emitFiles(t, map[string]string{"t.kern": src}, "debug", true)
	for i := 0; i < 3; i++ {
		if !strings.Contains(text, fmt.Sprintf("store ptr %%p%d, ptr %%l%d\n", i, i)) {
			t.Errorf("missing pointer store for empty parameter %d", i)
		}
	}
}

// Cleanup must not reserve two 5.6 MB stack copies for an empty drop.
// Keep the allocation free, real destruction and a take whose value escapes.
func TestLargeTrivialContainerCleanup(t *testing.T) {
	const src = `module t
struct Big { data: [700000]u64 }
union E { Fail }
func clear(x: out Big) -> Result[(), E] { x.data = zero(); return Ok(()) }
struct Item nocopy { data: [128]u64 }
impl Item { destructor(edit self) { print_u64(self.data[0usize]) } }
struct Used { data: [128]u64 }
func main() {
    match Box[Big].new_with(clear) {
        Ok(b) => print_u64(b.get().data[699999usize])
        Err(e) => trap()
    }
    v := Vec[Big].new()
    v.clear()
    q := Vec[Item].new()
    q.push(Item { data: zero() })
    q.clear()
    b := Box[Used].new(zero())
    u := b.into()
    print_u64(u.data[0usize])
}`
	for _, dwarf := range []bool{false, true} {
		opts := llvm.Options{Triple: "aarch64-apple-macosx"}
		if dwarf {
			opts.Sources = map[string][]byte{"t.kern": []byte(src)}
		}
		text := emitWith(t, src, opts)
		if strings.Contains(text, `alloca %"T.Big"`) {
			t.Errorf("DWARF %t: cleanup materialized Big", dwarf)
		}
		for _, check := range []struct{ fn, want string }{
			{"Vec.clear[T=Big]", "store i64 0"},
			{"Box.release[T=Big]", `call void @"core.heap_free"`},
			{"Vec.clear[T=Item]", `call void @"drop.Item"`},
			{"Box.into[T=Used]", `call void @llvm.memcpy.p0.p0.i64(ptr %ret.out`},
		} {
			_, tail, found := strings.Cut(text, `define internal void @"`+check.fn+`"(`)
			body, _, _ := strings.Cut(tail, "\n}")
			if !found || !strings.Contains(body, check.want) {
				t.Errorf("DWARF %t: %s missing %q", dwarf, check.fn, check.want)
			}
		}
	}
}

func TestLargePushForwardsPrivateArgument(t *testing.T) {
	const src = `module t
struct Big { data: [700000]u64 }
func main() {
    v := Vec[Big].new()
    v.push(zero[Big]())
    print_u64(v.get(0usize).data[699999usize])
}`
	for _, dwarf := range []bool{false, true} {
		opts := llvm.Options{Triple: "aarch64-apple-macosx"}
		if dwarf {
			opts.Sources = map[string][]byte{"t.kern": []byte(src)}
		}
		text := emitWith(t, src, opts)
		_, tail, found := strings.Cut(text, `define internal void @"Vec.push[T=Big]"(`)
		body, _, _ := strings.Cut(tail, "\n}")
		if !found || strings.Contains(body, `alloca %"T.Big"`) || !strings.Contains(body, `call void @"Vec.grow[T=Big]"`) ||
			!strings.Contains(body, `, ptr %p1, i64 5600000, i1 false)`) {
			t.Fatalf("DWARF %t: expected growth and a direct copy from the caller; got %s", dwarf, body)
		}
		if dwarf && !strings.Contains(body, "@llvm.dbg.declare(metadata ptr %p1,") {
			t.Fatal("missing debug home for forwarded parameter")
		}
	}
}

func TestZeroArgumentScratch(t *testing.T) {
	text := emit(t, `module m
struct Big { data: [700000]u64 }
func both(x: Big, y: Big) { print_u64(x.data[0usize] + y.data[0usize]) }
func main() {
    v := Vec[Big].new()
    v.push(zero[Big]())
    v.push(zero[Big]())
    both(zero[Big](), zero[Big]())
}`)
	_, tail, found := strings.Cut(text, `define internal void @"m.main"(`)
	body, _, _ := strings.Cut(tail, "\n}")
	if !found || strings.Count(body, `alloca %"T.Big"`) != 2 || strings.Count(body, "call void @llvm.memset.") != 4 {
		t.Fatalf("expected two distinct slots initialized at each use: %s", body)
	}
	args := regexp.MustCompile(`call void @"m.both"\(ptr (%\w+), ptr (%\w+)\)`).FindStringSubmatch(body)
	if len(args) != 3 || args[1] == args[2] {
		t.Fatalf("zero arguments aliased: %s", body)
	}
}
