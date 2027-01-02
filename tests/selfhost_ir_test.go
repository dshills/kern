package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
)

func TestSelfhostIR(t *testing.T) {
	bin := frontBinary(t)
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	write := func(t *testing.T, path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	emit := func(t *testing.T, dir, command, failure string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{command, "--std", std}, args...)...)
		cmd.Dir = dir
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		if failure != "" {
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || out.Len() != 0 || !strings.Contains(diag.String(), failure+" ") {
				t.Fatalf("%s: expected only %s on stderr, got %v stdout %.200q stderr %.400q", command, failure, err, out.String(), diag.String())
			}
		} else if err != nil || diag.Len() != 0 || out.Len() == 0 {
			t.Fatalf("%s: %v: %.600s", command, err, diag.String())
		}
		return out.String()
	}
	// Every concurrency fixture runs natively, except those that race
	// deliberately for ThreadSanitizer, whose execution is undefined.
	var concurrent, racing []string
	for _, path := range fixtures(t) {
		if !strings.HasPrefix(path, "concurrency"+string(filepath.Separator)) {
			continue
		}
		src, _, err := readFixture(path)
		if err != nil {
			t.Fatal(err)
		}
		if parseHeader(t, src).tsan == "race" {
			racing = append(racing, path)
		} else {
			concurrent = append(concurrent, path)
		}
	}
	if len(concurrent) == 0 || len(racing) == 0 {
		t.Fatalf("found %d concurrency fixtures to run and %d to compile only", len(concurrent), len(racing))
	}
	// Marker assertions constrain type checking but have no runtime body.
	// The ThreadSanitizer fixtures deliberately race, so only compile them.
	t.Run("marker assertions", func(t *testing.T) {
		for _, command := range []string{"emit-ir", "emit-llvm"} {
			for _, path := range racing {
				dir, files := selfhostFixtureFiles(t, path)
				emit(t, dir, command, "", files...)
			}
			for _, tc := range []struct{ kind, code string }{{"send", "SEND_NOT_SEND"}, {"share", "SHARE_NOT_SHARE"}} {
				dir := t.TempDir()
				for _, suffix := range []string{"_ok", ""} {
					src, err := os.ReadFile(filepath.Join("negative", "assert_where_"+tc.kind+suffix+".kern"))
					if err != nil {
						t.Fatal(err)
					}
					write(t, filepath.Join(dir, "main.kern"), string(src)+"\nfunc main() {}\n")
					failure := ""
					if suffix == "" {
						failure = tc.code
					}
					emit(t, dir, command, failure, "main.kern")
				}
			}
		}
	})
	// Each pair is fully initialized at the join. The order of writes
	// across parameters has no bearing on destruction within a parameter.
	t.Run("output joins", func(t *testing.T) {
		const pairs = 5
		var params, body, locals, args strings.Builder
		for i := 0; i < pairs; i++ {
			for _, name := range []string{"a", "b"} {
				fmt.Fprintf(&params, ", %s%d: out Item", name, i)
				fmt.Fprintf(&locals, "    var %s%d: Item\n", name, i)
				fmt.Fprintf(&args, ", out %s%d", name, i)
			}
			fmt.Fprintf(&body, `    if flag { a%[1]d = Item { id: 1u64 }; b%[1]d = Item { id: 2u64 } } else { b%[1]d = Item { id: 3u64 }; a%[1]d = Item { id: 4u64 } }
`, i)
		}
		src := fmt.Sprintf(`module demo
struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
func fill(flag: bool%s) {
%s}
func main() {
%s    fill(true%s)
}
`, params.String(), body.String(), locals.String(), args.String())
		dir := t.TempDir()
		write(t, filepath.Join(dir, "main.kern"), src)
		ir := emit(t, dir, "emit-ir", "", "main.kern")
		if n := strings.Count(ir, "  branch "); n != pairs {
			t.Fatalf("got %d branches for %d independent pairs", n, pairs)
		}
	})
	for _, tc := range []struct{ name, code, src string }{
		{"missing entry", "IR_ENTRY", "func other() {}"},
		{"entry parameter", "IR_ENTRY", "func main(x: i32) -> i32 { return x }"},
		{"stray break", "TYPE_MISMATCH", "func main() { break }"},
		{"closure continue", "TYPE_MISMATCH", "func run(f: closure()) { f() }\nfunc main() { while true { run(|| { continue }) } }"},
		{"closure moved capture", "OWN_USE_AFTER_MOVE", "func run(f: closure()) { f() }\nfunc main() { v := Vec[u8].new(); drop(v); run(|| { v = Vec[u8].new() }) }"},
		{"closure uninitialized capture", "INIT_UNINITIALIZED_READ", "func run(f: closure()) { f() }\nfunc main() { var x: u8; run(|| { x = 1 }) }"},
		{"fallthrough", "TYPE_MISMATCH", "func main() -> i32 { if false { return 1 } }"},
		{"types first", "TYPE_MISMATCH", "func main() -> i32 { return true }"},
		{"boolean ordering", "TYPE_MISMATCH", "func main() { print_bool(true < false) }"},
		{"array ordering", "TYPE_MISMATCH", "func main() { print_bool([1, 2] >= [2, 1]) }"},
		{"ownership first", "OWN_USE_AFTER_MOVE", "func main() { x := Vec[u8].new(); drop(x); drop(x) }"},
		{"raw pointer outside unsafe", "UNSAFE_OP_OUTSIDE_UNSAFE", "func main() { p := ptr_null[u64]() }"},
		{"system allocator outside unsafe", "UNSAFE_OP_OUTSIDE_UNSAFE", "func main() { a := SystemAllocator.new(); r := a.alloc(8usize, 8usize) }"},
		{"uninitialized", "INIT_UNINITIALIZED_READ", "func main() -> i32 { var x: i32; return x }"},
		{"assembly outside unsafe", "UNSAFE_OP_OUTSIDE_UNSAFE", "func main() { asm(\"nop\") }"},
		{"dynamic assembly", "IR_UNSUPPORTED", "contract { requires \"valid template\" }\nfunc use(s: view[]u8) { unsafe { asm(s) } }\nfunc main() { use(\"nop\") }"},
		{"packed owner unsafe", "UNSAFE_OP_OUTSIDE_UNSAFE", "struct S packed { x: Box[u64] }\nfunc main() { s := S { x: Box[u64].new(7u64) }; print_u64(s.x.get()) }"},
		{"callback pair escape", "ACC_ESCAPE_RETURN", `func leak(f: func(view[u64]) -> (view[u64], view[u64])) -> view[u64] {
    x := 8u64
    with a, b := f(x) { return a }
}
func main() {}`},
		{"callback pair permission", "ASSIGN_IMMUTABLE", `func use(f: func(edit[u64]) -> (view[u64], edit[u64]), x: edit[u64]) {
    with a, b := f(x) { a = b }
}
func main() {}`},
		{"callback pair no source", "IR_UNSUPPORTED", "func main() { var f: func() -> (view[u64], edit[u64]) }"},
		{"borrow temporary value", "PLACE_REQUIRED", "struct T { x: i32 }\nfunc read(t: view[T]) {}\nfunc main() { read(T { x: 1 }) }"},
		{"constant cycle", "IR_UNSUPPORTED", "const A: u64 = B\nconst B: u64 = A\nfunc main() { print_u64(A) }"},
		{"mutex copy", "CONSTRAINT_UNSATISFIED", "func main() { b := Mutex[u64].new(1u64); c := copy(b) }"},
		{"take literal", "PLACE_REQUIRED", "func main() { x := take(3u64) }"},
		{"replace view result", "ACC_PERMISSION_ESCALATION", "func main() { v := Vec[u64].new(); v.push(1u64); x := replace(v.get(0usize),2u64) }"},
		{"vector header edit", "NAME_PRIVATE", "func main() { v := Vec[u64].new(); v.size = 100usize }"},
		{"incomplete match", "MATCH_NOT_EXHAUSTIVE", "func main() { var x: Option[u8] = None; match x { Some(a) => {} } }"},
		{"wrong error type", "TYPE_QUESTION_MISMATCH", "func f(x: Result[u64, u8]) -> Result[u64, u16] { return Ok(x?) }\nfunc main() {}"},
		{"partial literal", "INIT_UNINITIALIZED_READ", "struct S { x: i32; y: i32 }\nfunc main() { x := S { x: 1 } }"},
		{"duplicate literal", "NAME_DUPLICATE", "struct S { x: i32; y: i32 }\nfunc main() { x := S { x: 1, x: 2 } }"},
		{"escaping slice", "ACC_ESCAPE_RETURN", "func f() -> view[]i32 { a := [1i32]; return a[:] }\nfunc main() {}"},
		{"borrow write", "ASSIGN_IMMUTABLE", "func f(s: view[]i32) { s[0] = 1 }\nfunc main() {}"},
		{"slice edit", "ACC_PERMISSION_ESCALATION", "func set(s: edit[]i32) { s[0] = 1 }\nfunc f(s: view[]i32) { set(s[:]) }\nfunc main() {}"},
		{"borrow local", "ACC_ESCAPE_RETURN", "func f(x: view[i32]) -> view[i32] { y := 1i32; return y }\nfunc main() {}"},
		{"expanding recursion", "IR_UNSUPPORTED", "func expand[T: Copy](v: T) { expand([v]) }\nfunc main() { expand(1i32) }"},
		{"callback release hook", "TYPE_MISMATCH", `func finish(x: edit[u64]) { x = x + 1u64 }
func open(x: edit[u64]) -> edit[u64] release finish { return x }
func main() { x := 1u64; f := open; with y := f(x) { print_u64(y) }; print_u64(x) }`},
		{"callback escape", "ACC_ESCAPE_RETURN", `func f(fn: func(view[u64]) -> view[u64]) -> view[u64] { x := 1u64; return fn(x) }
func main() {}`},
		{"callback intrinsic", "TYPE_MISMATCH", `func call(f: func(u8, u8) -> u8) -> u8 { return f(1u8, 2u8) }
func main() { print_u64(u64(call(wrapping_add[u8]))) }`},
		{"callback no source", "IR_UNSUPPORTED", "func main() { var cb: func() -> view[u64] }"},
		{"generic entry", "IR_ENTRY", "func main[T: Copy]() {}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "main.kern"), "module demo\n"+tc.src+"\n")
			for _, command := range []string{"emit-ir", "emit-llvm"} {
				emit(t, dir, command, tc.code, "main.kern")
			}
		})
	}
	// Every hosted C entry owns its symbol even when the current program
	// has no calls to it. Include test hooks and the versioned ABI global.
	t.Run("wide array copy", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "main.kern")
		write(t, path, `module demo
func duplicate(a: view[[8192]Box[u64]]) -> [8192]Box[u64] { return copy(a) }
func main() {}`)
		dump := emit(t, dir, "emit-ir", "", path)
		if strings.Count(dump, "array.clone ") != 1 || strings.Count(dump, "call @core.Box[u64].clone(") != 1 {
			t.Fatalf("expected one clone loop and one element clone site: %.1200s", dump)
		}
	})
	t.Run("reserved runtime symbols", func(t *testing.T) {
		header, err := os.ReadFile("../runtime/hosted/src/kern_rt.h")
		if err != nil {
			t.Fatal(err)
		}
		decl := regexp.MustCompile(`(?m)^(?:[a-zA-Z0-9_]+[ *]+)+(kern_\w+)\(`)
		names := decl.FindAllSubmatch(header, -1)
		version := regexp.MustCompile(`(?m)^#define KERN_RT_ABI_SYMBOL (kern_\w+)`).FindSubmatch(header)
		if len(names) == 0 || version == nil {
			t.Fatal("missing runtime declarations or ABI symbol")
		}
		dir := t.TempDir()
		for _, match := range append(names, version) {
			code := fmt.Sprintf("module demo\nextern \"C\" func %s()\nfunc main() {}\n", match[1])
			write(t, filepath.Join(dir, "main.kern"), code)
			emit(t, dir, "emit-llvm", "IR_UNSUPPORTED external symbol is reserved", "main.kern")
		}
		t.Logf("checked %d runtime symbols", len(names)+1)
	})
	t.Run("external symbols", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "kern.mod"), `{"entry":"main.kern"}`)
		write(t, filepath.Join(dir, "lib", "a.kern"), "module lib\nextern \"C\" func f0(a: u32) -> u32\n")
		for _, tc := range []struct{ decl, want string }{
			{"extern \"C\" func f0(n: u32) -> u32", "declare i32 @\"f0\"("},
			{"extern \"C\" func f0(n: u32) -> u32 { return n }", "define i32 @\"f0\"("},
			{"extern \"C\" func f0(n: u64) -> u32", ""},
			{"extern \"C\" func kern_set_file() -> i32", ""},
			{"extern \"C\" func kern_thread_spawn() -> i32", ""},
			{"extern \"C\" func kern_io_read() -> i32", ""},
		} {
			write(t, filepath.Join(dir, "main.kern"), "module demo\nimport \"lib\"\n"+tc.decl+"\nfunc main() {}\n")
			if tc.want == "" {
				for _, command := range []string{"emit-ir", "emit-llvm"} {
					emit(t, dir, command, "IR_UNSUPPORTED", "main.kern")
				}
				continue
			}
			llvm := emit(t, dir, "emit-llvm", "", "main.kern")
			if strings.Count(llvm, tc.want) != 1 || (strings.HasPrefix(tc.want, "define") && strings.Contains(llvm, "declare i32 @\"f0\"")) {
				t.Fatalf("expected one C symbol for %s", tc.decl)
			}
			if native.Available() {
				cmd := exec.Command("clang", "-Wno-override-module", "-x", "ir", "-c", "-", "-o", filepath.Join(dir, "main.o"))
				cmd.Stdin = strings.NewReader(llvm)
				if log, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("clang: %v: %s", err, log)
				}
			}
		}
	})
	t.Run("bounded loop successors", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "main.kern"), `module demo
func main() {
    for i in 253u8..255u8 { print_u64(u64(i + 1u8)) }
    for i in 125i8..127i8 { print_i64(i64(i + 1i8)) }
}
`)
		for _, mode := range [][]string{{"main.kern"}, {"--release", "main.kern"}} {
			llvm := emit(t, dir, "emit-llvm", "", mode...)
			// Only the compiler's private increments are proven. Both
			// explicit additions still need their source overflow traps.
			if strings.Count(llvm, " = add nuw i8 ") != 1 || strings.Count(llvm, " = add nsw i8 ") != 1 ||
				strings.Count(llvm, "call void @kern_trap(i32 1,") != 2 {
				t.Fatalf("unexpected successor or overflow checks in %v", mode)
			}
		}
	})
	t.Run("assembly template", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "main.kern"), `module demo
contract { requires "valid for the selected assembler" }
func main() { unsafe { asm(("nop\nnop")) } }
`)
		for _, mode := range [][]string{{"main.kern"}, {"--release", "main.kern"}} {
			llvm := emit(t, dir, "emit-llvm", "", mode...)
			if strings.Count(llvm, `call void asm sideeffect "nop\0anop", "~{memory}"()`) != 1 {
				t.Fatal("expected one side-effecting assembly template with a memory clobber")
			}
		}
	})
	t.Run("allocation budgets", func(t *testing.T) {
		for _, tc := range []struct{ name, body, excess string }{
			{"direct", "budget { allocations 2 }\nfunc main(){ b := Box.new(7u64); v := Vec[u64].new(); v.push(1u64); v.push(2u64) }", "v.push(2u64)"},
			{"nested", "budget { allocations 0 }\nfunc main(){ b := Box.new(Box.new(0u64)) }", "Box.new(Box.new(0u64))"},
			{"library", "import \"std/str\"\nbudget { allocations 0 }\nfunc main(){ x := str.String.from(\"test\") }", "str.String.from(\"test\")"},
			{"fallible", "budget { allocations 0 }\nfunc main(){ v := Vec[u64].new(); v.try_push(2u64) }", "v.try_push(2u64)"},
			{"closure", "func apply(f: closure() -> u64) -> u64 { return f() }\nbudget { allocations 0 }\nfunc main(){ print_u64(apply(|| { x := Box.new(1u64); return 3u64 })) }", "Box.new(1u64)"},
			{"specializations", "budget { allocations 1 }\nfunc make[T: Copy](x:T) { b := Box.new(x) }\nfunc main(){ make(4u64); make(true) }", ""},
			{"user callee", "budget { allocations 0 }\nfunc main(){ helper() }\nfunc helper(){ b := Box.new(7u64) }", ""},
			{"lazy", "budget { allocations 0 }\nfunc main(){ v := Vec[u64].new() }", ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				src := "module demo\n" + tc.body + "\n"
				write(t, filepath.Join(dir, "main.kern"), src)
				for _, level := range []string{"debug", "release"} {
					checkBudgetCommand(t, bin, dir, "check", level, src, tc.excess, "main.kern")
					if tc.excess != "" {
						checkBudgetCommand(t, bin, dir, "build", level, src, tc.excess, "main.kern")
					}
				}
				for _, command := range []string{"emit-ir", "emit-llvm"} {
					emit(t, dir, command, "", "main.kern")
					emit(t, dir, command, "", "--release", "main.kern")
				}
			})
		}
	})
	// A type error must not leave a partial module on stdout. Discover
	// rejection fixtures automatically, including parser errors.
	t.Run("rejection corpus", func(t *testing.T) {
		for _, path := range fixtures(t) {
			if filepath.Dir(path) != "negative" && filepath.Dir(path) != "adversarial" {
				continue
			}
			src, _ := loadFixture(t, path)
			h := parseHeader(t, src)
			if !h.rejectsHosted() {
				continue
			}
			t.Run(path, func(t *testing.T) {
				dir, files := selfhostFixtureFiles(t, path)
				if h.code == "BUDGET_EXCEEDED" {
					// This is a library. Inspecting IR does not enforce
					// budgets and executable emission would require main.
					for _, command := range []string{"check", "build"} {
						checkBudgetCommand(t, bin, dir, command, "debug", string(src.Bytes), "xs[mid]", files...)
					}
					return
				}
				for _, command := range []string{"emit-ir", "emit-llvm"} {
					emit(t, dir, command, h.code, files...)
				}
			})
		}
	})
	t.Run("native", func(t *testing.T) {
		if !native.Available() {
			t.Skip("clang not available")
		}
		obj := filepath.Join(t.TempDir(), "kern_rt.o")
		if log, err := exec.Command("clang", "-c", "-fno-omit-frame-pointer", "../runtime/hosted/src/kern_rt.c", "-o", obj).CombinedOutput(); err != nil {
			t.Fatalf("hosted runtime: %v: %s", err, log)
		}
		slots := newIRSlots(t)
		t.Run("unsigned addition", func(t *testing.T) {
			for _, width := range []int{8, 16, 32, 64} {
				t.Run(fmt.Sprint(width), func(t *testing.T) {
					dir := t.TempDir()
					path := filepath.Join(dir, "main.kern")
					ll, exe := filepath.Join(dir, "app.ll"), filepath.Join(dir, "app")
					ty := fmt.Sprintf("u%d", width)
					maximum := fmt.Sprintf("%d%s", ^uint64(0)>>(64-width), ty)
					// Exercise max+0 and 0+max before forcing a carry.
					src := fmt.Sprintf("module demo\nfunc add(x: %[1]s, y: %[1]s) -> %[1]s { return x + y }\n"+
						"func main() { m := %[2]s; if add(m, 0%[1]s) != m || add(0%[1]s, m) != m { trap() }; print_u64(u64(add(m, 1%[1]s))) }\n", ty, maximum)
					write(t, path, src)
					write(t, ll, emit(t, dir, "emit-llvm", "", "--release", path))
					if log, err := exec.Command("clang", "-Wno-override-module", "-O2", ll, obj, "-lpthread", "-lm", "-o", exe).CombinedOutput(); err != nil {
						t.Fatalf("clang: %v: %s", err, log)
					}
					start := strings.Index(src, "x + y")
					want := fmt.Sprintf(`{"trap":{"kind":"overflow","file":%q,"span":{"start":%d,"end":%d}}}`, path, start, start+len("x + y"))
					nativeCompare(t, exe, nil, nil, nil, []byte(want), 134)
				})
			}
		})
		t.Run("C scalar ABI", func(t *testing.T) {
			// Check the IR too. The optimizer may happen to ignore upper
			// register bits even with incorrect extension attributes.
			ll := emit(t, ".", "emit-llvm", "", "ffi/roundtrip.kern")
			for _, sig := range []string{
				`declare signext i8 @"c_increment"(i8 signext %p0)`,
				`call signext i8 @"c_increment"(i8 signext %p0)`,
				`define signext i16 @"adjust"(i16 signext %p0, i16 zeroext %p1)`,
				`define zeroext i1 @"answer"(i1 zeroext %p0)`,
			} {
				if runtime.GOOS == "linux" && runtime.GOARCH == "arm64" {
					sig = strings.NewReplacer(" signext", "", " zeroext", "").Replace(sig)
				}
				if !strings.Contains(ll, sig) {
					t.Errorf("missing C signature %q", sig)
				}
			}
		})
		t.Run("stack size", func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "main.kern"), "module demo\nfunc main() { print_u64(u64(thread.stack_bytes())) }\n")
			manifest := func(value string) {
				write(t, filepath.Join(dir, "kern.mod"), `{"entry":"main.kern","stack_bytes":`+value+"}")
			}
			for _, bad := range []string{"0", "65535", "1073741825", "-1", "1.5", "1e6", "null", `"65536"`, `65536,"stack_bytes":0`} {
				manifest(bad)
				emit(t, dir, "emit-llvm", "PROJECT_INVALID")
			}
			// Module discovery R21 validates only the last occurrence.
			manifest(`0,"stack_bytes":65536`)
			if !strings.Contains(emit(t, dir, "emit-llvm", ""), "call void @kern_set_stack_bytes(i64 65536)") {
				t.Fatal("expected the last stack_bytes value to take precedence")
			}
			for _, size := range []string{"65536", "1073741824"} {
				manifest(size)
				if !strings.Contains(emit(t, dir, "emit-llvm", "", "main.kern"), "call void @kern_set_stack_bytes(i64 "+size+")") {
					t.Fatalf("explicit file ignored stack size %s", size)
				}
			}
			manifest("1048576")
			for _, bad := range []string{"", "0", "65535", "1073741825", "-1", "+65536", "1e6"} {
				cmd := exec.Command(bin, "emit-llvm", "--std", std, "--stack-bytes="+bad)
				cmd.Dir = dir
				var diag bytes.Buffer
				cmd.Stderr = &diag
				out, err := cmd.Output()
				if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 2 || len(out) != 0 || !strings.Contains(diag.String(), "CLI_INVALID_FLAGS") {
					t.Fatalf("bad stack size %q: %v %s", bad, err, diag.String())
				}
			}
			for _, opt := range []string{"", "--stack-bytes=4194304"} {
				var args []string
				want := "1048576"
				if opt != "" {
					args = append(args, opt)
					want = "4194304"
				}
				ll, exe := filepath.Join(dir, "stack.ll"), filepath.Join(dir, "stack")
				write(t, ll, emit(t, dir, "emit-llvm", "", args...))
				if log, err := exec.Command("clang", "-Wno-override-module", ll, obj, "-lpthread", "-lm", "-o", exe).CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, log)
				}
				for _, env := range []string{"", "KERN_STACK_BYTES=524288"} {
					cmd := exec.Command(exe)
					cmd.Env = []string{}
					if env != "" {
						cmd.Env = append(cmd.Env, env)
						want = "524288"
					}
					out, err := cmd.CombinedOutput()
					if err != nil || string(out) != want {
						t.Fatalf("%s %s: %v got %q want %q", opt, env, err, out, want)
					}
				}
			}
		})
		t.Run("allocation failure", func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "main.kern")
			const expr = "Box[u64].new(3u64)"
			const src = "module demo\nfunc main() { b := " + expr + "; drop(b) }\n"
			write(t, path, src)
			ll := filepath.Join(dir, "module.ll")
			write(t, ll, emit(t, dir, "emit-llvm", "", path))
			// Use the runtime's one-shot hook without modifying generated IR.
			hook := filepath.Join(dir, "arm.c")
			write(t, hook, `extern void kern_test_fail_next_alloc(void);
__attribute__((constructor)) static void arm(void) { kern_test_fail_next_alloc(); }
`)
			exe := filepath.Join(dir, "app")
			if log, err := exec.Command("clang", "-Wno-override-module", "-DKERN_TEST_HOOKS", "-O2", ll, hook, "../runtime/hosted/src/kern_rt.c", "-lpthread", "-lm", "-o", exe).CombinedOutput(); err != nil {
				t.Fatalf("build with allocation hook: %v: %s", err, log)
			}
			start := strings.Index(src, expr)
			want := fmt.Sprintf(`{"trap":{"kind":"oom","file":%q,"span":{"start":%d,"end":%d}}}`, path, start, start+len(expr))
			nativeCompare(t, exe, nil, nil, nil, []byte(want), 134)

			// Inlining the reserve call on a loop back edge must preserve
			// the user's push location on allocation failure.
			const push = "v.push(i)"
			const vec = "module demo\nfunc main() { v := Vec[u64].new(); for i in 0u64..42u64 { " + push + " }; v.push(42u64) }\n"
			write(t, path, vec)
			ir := emit(t, dir, "emit-llvm", "", "--release", path)
			if !regexp.MustCompile(`call ptr @vec\.reserve\(.*\) alwaysinline`).MatchString(ir) {
				t.Fatal("release loop push did not request inlining")
			}
			if !regexp.MustCompile(`call ptr @vec\.reserve\(.*\) noinline`).MatchString(ir) {
				t.Fatal("one-off push did not keep growth out of line")
			}
			write(t, ll, ir)
			if log, err := exec.Command("clang", "-Wno-override-module", "-DKERN_TEST_HOOKS", "-O2", ll, hook, "../runtime/hosted/src/kern_rt.c", "-lpthread", "-lm", "-o", exe).CombinedOutput(); err != nil {
				t.Fatalf("build vector with allocation hook: %v: %s", err, log)
			}
			start = strings.Index(vec, push)
			want = fmt.Sprintf(`{"trap":{"kind":"oom","file":%q,"span":{"start":%d,"end":%d}}}`, path, start, start+len(push))
			nativeCompare(t, exe, nil, nil, nil, []byte(want), 134)
		})
		t.Run("runtime", func(t *testing.T) {
			hooks := filepath.Join(t.TempDir(), "runtime_hooks.o")
			if log, err := exec.Command("clang", "-DKERN_TEST_HOOKS", "-c", "../runtime/hosted/src/kern_rt.c", "-o", hooks).CombinedOutput(); err != nil {
				t.Fatalf("runtime hooks: %v: %s", err, log)
			}
			// Check the actual call site, even when the trap comes from C or
			// from the body of a library function.
			t.Run("library traps", func(t *testing.T) {
				for _, tc := range []struct{ name, expr string }{
					{"oom_shared_new", "Shared[u64].new(1u64)"},
					{"oom_mutex_new", "Mutex[u64].new(1u64)"},
					{"oom_condvar_new", "Condvar.new()"},
					{"mutex_recursive", "b.get().lock()"},
					{"condvar_mismatch", "p.cv.wait(h)"},
					{"condvar_wait_ns_mismatch", "x.cv.wait_ns(h, 1000000u64)"},
					{"ring_commit", "r.commit(b.hi - b.lo + 1usize)"},
				} {
					t.Run(tc.name, func(t *testing.T) {
						path, err := filepath.Abs(filepath.Join("trap", tc.name+".kern"))
						if err != nil {
							t.Fatal(err)
						}
						src, _, err := readFixture(path)
						if err != nil {
							t.Fatal(err)
						}
						h := parseHeader(t, src)
						body, err := os.ReadFile(path)
						if err != nil {
							t.Fatal(err)
						}
						// Without an output file, the program must print nothing.
						out, err := os.ReadFile(expectedOutput(path, tc.name))
						if err != nil && !os.IsNotExist(err) {
							t.Fatal(err)
						}
						start := bytes.Index(body, []byte(tc.expr))
						if start < 0 || bytes.Count(body, []byte(tc.expr)) != 1 || h.expect != "trap" {
							t.Fatal("expected a unique trap site")
						}
						want := fmt.Sprintf("{\"trap\":{\"kind\":%q,\"file\":%q,\"span\":{\"start\":%d,\"end\":%d}}}", h.code, path, start, start+len(tc.expr))
						dir := t.TempDir()
						ll, exe := filepath.Join(dir, "trap.ll"), filepath.Join(dir, "app")
						for _, level := range []string{"-O0", "-O2"} {
							args := []string{path}
							if level == "-O2" {
								args = []string{"--release", path}
							}
							write(t, ll, emit(t, ".", "emit-llvm", "", args...))
							if log, err := exec.Command("clang", "-Wno-override-module", level, ll, hooks, "-lpthread", "-lm", "-o", exe).CombinedOutput(); err != nil {
								t.Fatalf("clang %s: %v: %s", level, err, log)
							}
							nativeCompare(t, exe, nil, nil, out, []byte(want), 134)
						}
					})
				}
			})
			run := func(t *testing.T, group, src string) {
				name := strings.TrimSuffix(strings.TrimPrefix(src, group+string(filepath.Separator)), ".kern")
				t.Run(name, func(t *testing.T) {
					root, files := selfhostFixtureFiles(t, src)
					headerPath := src
					if group == filepath.Join("..", "examples") {
						manifestPath := filepath.Join(src, project.ManifestName)
						data, err := os.ReadFile(manifestPath)
						if err != nil {
							t.Fatal(err)
						}
						m, ds := project.ParseManifest(manifestPath, data)
						if len(ds) != 0 || len(m.Entry) == 0 {
							t.Fatalf("invalid manifest: %v", ds)
						}
						headerPath = filepath.Join(src, m.Entry[0])
						// Exercise native manifest discovery, including imported files.
						files = nil
					}
					fixture, all, err := readFixture(headerPath)
					if err != nil {
						t.Fatal(err)
					}
					// Each fixture owns its directory and only reads the shared
					// runtime objects. Those that touch the host stay serial.
					if group == "run" && hermeticFiles(all) {
						slots.parallel(t)
					}
					h := parseHeader(t, fixture)
					runtimeObj := obj
					if h.testHooks {
						runtimeObj = hooks
					}
					output := filepath.Base(name)
					if h.expect == "output" && h.code != "" {
						output = h.code
					}
					input := fixtureInput(t, src, h)
					want, err := os.ReadFile(expectedOutput(src, output))
					if err != nil {
						t.Fatal(err)
					}
					dir := t.TempDir()
					ll := filepath.Join(dir, "fixture.ll")
					exe := filepath.Join(dir, "app")
					for _, level := range []string{"-O0", "-O2"} {
						args := files
						if level == "-O2" {
							args = append([]string{"--release"}, files...)
						}
						write(t, ll, emit(t, root, "emit-llvm", "", args...))
						link := []string{"-Wno-override-module", level, ll, runtimeObj}
						if h.cfile != "" {
							link = append(link, filepath.Join(filepath.Dir(src), h.cfile))
						}
						link = append(link, "-lpthread", "-lm", "-o", exe)
						if log, err := exec.Command("clang", link...).CombinedOutput(); err != nil {
							t.Fatalf("clang %s: %v: %s", level, err, log)
						}
						if name == "kawk" && level == "-O2" {
							corpus, err := filepath.Abs(filepath.Join(src, "corpus"))
							if err != nil {
								t.Fatal(err)
							}
							runKawkCorpus(t, corpus, exe, kawkCases(t, corpus))
						}
						if name == "klisp" || name == "kawk" {
							arg, wantError := "missing.lisp", "klisp: cannot read missing.lisp\n"
							if name == "kawk" {
								arg, wantError = "-z", "kawk: unknown option -z\nusage: kawk "
							}
							ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
							cmd := exec.CommandContext(ctx, exe, arg)
							cmd.Dir = dir
							var stderr bytes.Buffer
							cmd.Stderr = &stderr
							out, err := cmd.Output()
							cancel()
							if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 2 || len(out) != 0 || !strings.HasPrefix(stderr.String(), wantError) {
								t.Fatalf("%s stderr case: %v, stdout %q, stderr %q", level, err, out, stderr.Bytes())
							}
						}
						if group != "run" || strings.HasPrefix(name, "net_") || strings.HasPrefix(name, "signal_") {
							// Bound blocking calls and check the heap on the very
							// execution whose output we compare.
							ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
							cmd := exec.CommandContext(ctx, exe)
							if input != nil {
								cmd.Stdin = bytes.NewReader(input)
							}
							cmd.Env = []string{"KERN_ALLOC_REPORT=1"}
							var diag bytes.Buffer
							cmd.Stderr = &diag
							got, err := cmd.Output()
							cancel()
							if err != nil || !bytes.Equal(got, want) {
								t.Fatalf("%s: %v, got %q, want %q, stderr %s", level, err, got, want, diag.Bytes())
							}
							report := parseReport(t, diag.String()).Alloc
							if report.Live != 0 || report.LiveBytes != 0 {
								t.Fatalf("%s: unbalanced allocations %+v", level, report)
							}
							continue
						}
						nativeCompare(t, exe, nil, nil, want, nil, 0)
						// exit deliberately bypasses all destruction and the allocation
						// report. Every normal return must leave the heap balanced.
						switch name {
						case "exit_code", "exit_runs_no_destructors", "vec_try_size", "vecin_guard":
							continue
						}
						stderr, code := runReport(t, exe, "KERN_ALLOC_REPORT=1")
						report := parseReport(t, stderr).Alloc
						if code != 0 || report.Live != 0 || report.LiveBytes != 0 {
							t.Fatalf("exit %d, unbalanced runtime allocations %+v", code, report)
						}
						// Keep the failure-hook and heap-use assertions independent
						// of leak checking. A missing allocation can be a bug too.
						switch name {
						case "const_owners", "const_owner_import":
							want := uint64(20)
							if name == "const_owner_import" {
								want = 4
							}
							if report.Total != want {
								t.Fatalf("expected %d fresh boxes, got %+v", want, report)
							}
						case "box_try_new_oom", "pool_alloc_with_oom", "pool_alloc_with_ctx_oom":
							if report.Total != 0 {
								t.Fatalf("allocation succeeded despite hook: %+v", report)
							}
						case "std_map", "held_values", "in_alloc_with", "for_binding_copy", "regex_noalloc", "io_line_scan":
							if report.Total == 0 {
								t.Fatal("expected a heap allocation")
							}
						default:
							for _, prefix := range []string{"box_", "raw_", "arena", "pool", "for_cursor", "map_", "vecin_", "string_try", "string_sso", "vec_try", "vec_reserved_append"} {
								if strings.HasPrefix(name, prefix) && report.Total == 0 {
									t.Fatal("expected a heap allocation")
								}
							}
						}
					}
				})
			}

			// Exercise the valid twins of the library traps above at both levels.
			for _, name := range []string{"mutex_recursive", "condvar_mismatch", "condvar_wait_ns_mismatch", "ring_commit"} {
				run(t, "trap", filepath.Join("trap", name+"_ok.kern"))
			}

			// Use the execution harness's entire inventory, including multi-file
			// projects. An unsupported program is a regression, never a skip.
			count := 0
			for _, path := range fixtures(t) {
				if filepath.Dir(path) == "run" {
					run(t, "run", path)
					count++
				}
			}
			if count == 0 {
				t.Fatal("no runtime fixtures found")
			}
			t.Logf("runtime inventory contains %d fixtures", count)
			for _, group := range []string{"ffi", filepath.Join("..", "examples")} {
				t.Run(filepath.Base(group), func(t *testing.T) {
					found := 0
					for _, path := range fixtures(t) {
						if filepath.Dir(path) != group {
							continue
						}
						if group != "ffi" {
							if _, err := os.Stat(filepath.Join(path, project.ManifestName)); err != nil {
								continue
							}
						}
						run(t, group, path)
						found++
					}
					if found == 0 {
						t.Fatalf("no fixtures found under %s", group)
					}
				})
			}
			t.Run("concurrency", func(t *testing.T) {
				for _, path := range concurrent {
					run(t, "concurrency", path)
				}
				t.Logf("concurrency inventory contains %d fixtures", len(concurrent))
			})
		})
		const token = `struct T { id: u64 }
impl T { destructor(edit self) { print_u64(self.id) } }
func make(id: u64) -> T { return T { id: id } }
`
		const cursorLoop = `func read(xs: view[[4]u64], start: usize) {
    k := start
    for i in 0usize..6usize { print_u64(xs[k]); k = (k + 1usize) & 3usize }
}
`
		const shiftLoop = `func shift(xs: edit[[3]u64], n: usize) {
    k := n
    while k > 0usize { xs[k] = xs[k - 1usize]; k = k - 1usize }
}
`
		for _, tc := range []struct{ name, src, want string }{
			{"exit", "func main() -> i32 { return 42 }", "const 42"},
			{"recursive", "func main() -> i32 { return fact(5) }\nfunc fact(x: i32) -> i32 { if x <= 1 { return 1 }; return x * fact(x - 1) }", "checked.smul"},
			{"loop", "func main() -> i32 { i := 0i32; sum := 0i32; while i < 12 { i = i + 1; if i == 3 { continue }; if i == 9 { break }; sum = sum + i }; return sum }", "branch"},
			{"literal loop exits", token + `func pick(flag: bool) -> u64 {
    var v: Vec[u64]
    while (true) {
        temp := make(9u64)
        if flag { v = Vec[u64].new(); v.push(5u64); break }
        v = Vec[u64].new()
        v.push(7u64)
        break
    }
    return v.as_view()[0usize]
}
func main() {
    a := make(3u64)
    while true { drop(a); break }
    print_u64(pick(true))
    print_u64(pick(false))
}`, "branch"},
			{"loop result", `func invoke(f: closure() -> u64) -> u64 { return f() }
func forever() -> i32 { while true { while true { break }; continue } }
func value(opt: Option[u64]) -> u64 {
    while true {
        match opt {
            Some(v) => return v
            None => (trap())
        }
    }
}
func main() { print_u64(invoke(|| { while true { return value(Some(42u64)) } })) }`, "call @demo.invoke"},
			{"exit result", "func stop() -> i32 { exit(17i32) }\nfunc main() -> i32 { return stop() }", "exit"},
			{"slots", "func main() -> i32 { var a: i32; if true { a = 17 } else { a = 42 }; if a > 10 { a := 1i32; print_i64(i64(a)) }; return a }", "store"},
			{"short circuit", "func touch() -> bool { print_str(\"t\"); return true }\nfunc main() { print_bool(false && touch()); print_bool(true || touch()); print_bool(!false && touch()); println() }", "branch"},
			{"arguments", "func first(a: i32, b: bool) -> i32 { if b { return a } else { return 9 } }\nfunc echo(x: i32) -> i32 { print_i64(i64(x)); return x }\nfunc main() -> i32 { return first(echo(6), echo(4) == 4 && echo(5) > 0) }", "call @demo.first"},
			{"literal bytes", "func main() { print_str(\"x\\x00π\\\"\\\\\\n\"); print_u64(18446744073709551615u64); print_i64(-9223372036854775808i64); println() }", "print_str"},
			{"import", "import \"lib\"\nfunc main() -> i32 { return lib.Double(21) }", "call @lib.Double"},
			{"record copies", `struct P { x: i32; flag: bool }
func point(x: i32) -> P { return P { flag: true, x: x } }
func bump(p: edit[P]) { if p.flag { p.x = p.x + 1 } }
func read(p: view[P]) -> i32 { return p.x }
func main() -> i32 {
    p := point(9)
    a := [p, point(4)]
    i := 1usize
    bump(a[i])
    a[0].x = a[i].x + 2
    return read(p) + read(a[0]) + point(3).x
}`, "checked.index"},
			{"literal evaluation", `struct P { a: u64; b: u64 }
func show(x: u64) -> u64 { print_u64(x); return x }
func index() -> usize { print_str("i"); return 0usize }
func main() {
    p := P { b: show(2u64), a: show(1u64) }
    var a: [2]P = zero()
    a[index()].b = show(p.a)
    print_u64(a[0].b)
    print_u64(a[1].a)
}`, "construct"},
			{"array take", `func main() -> i32 {
    a := [[3i32, 1i32], [4i32, 5i32]]
    row := take(a[1])
    i := 0usize
    while i < len(a) { a[i][0] = a[i][0] + row[i]; i = i + 1 }
    return a[0][0] + a[1][0]
}`, "replace %"},
			{"bounds", `func main() { var a: [4]u64 = zero(); i := 4usize; print_u64(a[i]) }`, "checked.index"},
			{"write bounds", `func main() { a := [1i32, 2i32]; i := 2usize; a[i] = 7 }`, "checked.index"},
			{"loop guard zero trips", `func read(xs: view[]u64, n: usize, index: usize) {
    i := 0usize
    while i < n { print_u64(xs[index]); i = i + 1usize }
}
func main() { a := [8u64]; read(a, 0usize, 99usize); read(a, 2usize, 0usize) }`, "checked.index"},
			{"loop guard descending", `func read(xs: view[]u64, n: usize) {
    k := n
    while k > 0usize { print_u64(xs[k - 1usize]); k = k - 1usize }
}
func main() { a := [1u64,2u64,3u64]; read(a, 3usize); read(a, 0usize) }`, "checked.index"},
			{"loop guard cursor", cursorLoop + `func main() { a := [1u64,2u64,3u64,4u64]; read(a, 3usize); read(a, 0usize) }`, "checked.index"},
			{"loop guard constant cursor", cursorLoop + `func main() { a := [1u64,2u64,3u64,4u64]; read(a, 3usize) }`, "checked.index"},
			{"proof loop first fault", shiftLoop + `func main() { a := [1u64,2u64,3u64]; shift(a, 4usize) }`, "checked.index"},
			{"proof loop second fault", shiftLoop + `func main() { a := [1u64,2u64,3u64]; shift(a, 0usize); shift(a, 3usize) }`, "checked.index"},
			{"proof loop constant second fault", shiftLoop + `func main() { a := [1u64,2u64,3u64]; shift(a, 3usize) }`, "checked.index"},
			{"proof loop effect", `func read(xs: view[]u64, n: usize) {
    k := n
    while k > 0usize { print_str("before"); print_u64(xs[k]); k = k - 1usize }
}
func main() { a := [1u64]; read(a, 1usize) }`, "checked.index"},
			{"proof loop growing path", `func read(xs: view[]u64, n: usize) {
    k := n
    while k > 0usize { print_u64(xs[k]); if k == 1usize { k = 2usize; continue }; k = k - 1usize }
}
func main() { a := [5u64,7u64]; read(a, 1usize) }`, "checked.index"},
			{"proof vector shrink", `func read(xs: edit[Vec[u64]], i: usize) {
    if i < xs.len() { print_u64(xs.get(i)); xs.clear(); print_u64(xs.get(i)) }
}
func main() { a := Vec[u64].new(); a.push(7u64); read(a, 0usize) }`, "checked.index"},
			{"proof later iteration", `func main() {
    a := [7u64]
    i := 0usize
    while i < 2usize { print_u64(a[i]); i = i + 1usize }
}`, "checked.index"},
			{"proof edited index", `func bump(i: edit[usize]) { i = i + 1usize }
func main() {
    a := [7u64]
    i := 0usize
    if i < len(a) { bump(i); print_u64(a[i]) }
}`, "checked.index"},
			{"proof branch join", `func read(xs: view[]u64, i: usize, b: bool) {
    if b || i < len(xs) { print_u64(xs[i]) }
}
func main() { a := [1u64]; read(a, 1usize, true) }`, "checked.index"},
			{"proof wide boundary", `func read(xs: view[]u8, i: usize) {
    if i + 6usize < len(xs) { print_u64(load_be[u64](xs, i)) }
}
func main() { a := zero[[7]u8](); read(a, 0usize) }`, "load.be"},
			{"owned scopes", token + `func consume(t: own T) { print_u64(t.id) }
func main() {
    a := make(1u64)
    b := make(2u64)
    consume(b)
    { c := make(3u64); print_str("inner") }
    a = make(4u64)
    print_str("end")
}`, "move $"},
			{"nested cleanup", token + `struct Group { first: T; members: [2]T }
impl Group { destructor(edit self) { print_str("group") } }
func main() {
    g := Group { first: make(1u64), members: [make(2u64), make(3u64)] }
    g.members[0] = make(4u64)
    old := replace(g.first, make(5u64))
    drop(g)
    print_str("old")
}`, "replace %"},
			{"early return", token + `func choose(flag: bool) -> T {
    a := make(1u64)
    b := make(2u64)
    if flag { return a }
    drop(a)
    return b
}
func main() { x := choose(true); y := choose(false); drop(y) }`, "drop $"},
			{"loop cleanup", token + `func main() {
    outer := make(9u64)
    i := 0u64
    while i < 6 {
        i = i + 1
        t := make(i)
        if i == 1 { continue }
        if i == 4 { break }
        with x := make(i + 4) { print_u64(x.id) }
    }
}`, "drop $"},
			{"borrow temporary", token + `func see(x: view[T]) { print_u64(x.id) }
func update(x: edit[T]) { x = make(8u64) }
func main() {
    see(Box[T].new(make(3u64)).get())
    x := make(4u64)
    update(x)
    see(x)
}`, "borrow "},
			{"box transfer", token + `func main() {
    b := Box[T].new(make(3u64))
    with v := b.at() { v.id = v.id + 1 }
    with v := b.get() { print_u64(v.id) }
    x := b.into()
    print_str("moved")
    drop(x)
}`, "box.into"},
			{"box nested", token + `struct Pair { flag: bool; items: [2]Box[T] }
func main() {
    p := Pair { flag: true, items: [Box[T].new(make(2u64)), Box[T].new(make(3u64))] }
    b := Box[Pair].new(p)
    with v := b.at() { v.items[1] = Box[T].new(make(7u64)) }
    with v := b.get() { if v.flag { print_str("ok") } }
}`, "box.new"},
			{"box early exits", `struct Batch { flag: bool; items: [2]Box[u64] }
func process(i: u64, skip: bool) -> u64 {
    b := Box[Batch].new(Batch { items: [Box[u64].new(i), Box[u64].new(i + 1)], flag: skip })
    with v := b.at() {
        old := replace(v.items[0], Box[u64].new(i + 1))
        if v.flag { return old.into() + 1 }
    }
    with v := b.get() { return copy(v.items[1].get()) }
}
func main() {
    i := 0u64
    while i < 100 { i = process(i, i < 50) }
    print_u64(i)
}`, "box.into"},
			{"box loop", `func main() {
    i := 0u64
    while i < 1000 {
        b := Box[u64].new(i)
        with x := b.at() { x = x + 1 }
        with x := b.get() { i = copy(x) }
    }
    print_u64(i)
}`, "box.ptr"},
			{"generic", `struct Pair[T: Copy] { a: T; b: T }
impl[T: Copy] Pair[T] {
    func make(x: T, y: T) -> Pair[T] { return Pair[T] { a: x, b: y } }
    func first(view self) -> T { return self.a }
    func set(edit self, v: T) { self.b = v }
    func choose[U: Copy](view self, x: U) -> U { return x }
}
func id[T: Copy](v: T) -> T { return v }
func pass[T: Copy](x: T) -> T { return id(x) }
func main() -> i32 {
    p := Pair[i32].make(id(5i32), 6i32)
    p.set(pass(p.first()))
    q := Pair[bool].make(true, false)
    print_bool(p.choose(id(q.first())))
    return id[i32](p.b)
}`, "@demo.Pair[i32].choose[bool]"},
			{"method", `struct S { n: u64 }
impl S {
    func get(view self) -> u64 { return self.n }
    func new(n: u64) -> S { return S { n: n } }
    func set(edit self, n: u64) { self.n = n }
    func eat(own self) -> u64 { return self.get() }
    destructor(edit self) { print_u64(self.n) }
}
func main() { s := S.new(12u64); s.set(3u64); print_u64(s.eat()) }`, "@demo.S.eat"},
			{"slices", `func sum(s: view[]i32) -> i32 {
    i := 0usize
    total := 0i32
    while i < len(s) { total = total + s[i]; i = i + 1 }
    return total
}
func fill[T: Copy](s: edit[]T, v: T) {
    i := 0usize
    while i < len(s) { s[i] = v; i = i + 1 }
}
func tail[T: Copy](s: view[]T) -> view[]T { return s[1usize:] }
func main() -> i32 {
    a := [1i32, 2i32, 3i32, 4i32]
    fill(a[1usize:3usize], 7i32)
    with t := tail(a) { print_i64(i64(sum(t[:2usize]))) }
    return sum(a)
}`, "checked.slice"},
			{"text", `func show(s: view[]u8) { print_str(s[1usize:]); println() }
func main() {
    show("hello")
    a := [65u8,66u8,67u8]
    a[0] = a[0] + 1u8
    print_str(a)
}`, "print_str %"},
			{"both", `struct Buffer[T: Copy] { data: [3]T }
impl[T: Copy] Buffer[T] {
   func window(edit self, i: usize) -> edit[]T { return self.data[i:] }
   func head(view self) -> T { return self.data[0] }
}
func set[T: Copy](a: edit[]T, x: T) { a[0] = x }
func main() -> i32 {
   b := Buffer[i32] { data: [1i32,2i32,3i32] }
   set(b.window(1usize), 9i32)
   return b.head() + b.data[1]
}`, "@demo.Buffer[i32].window"},
			{"borrowed element", `struct A[T: Copy] { data: [2]T }
impl[T: Copy] A[T] {
    func at(edit self, i: usize) -> edit[T] { return self.data[i] }
    func get(view self, i: usize) -> view[T] { return self.data[i] }
}
func first[T: Copy](s: edit[]T) -> edit[T] { return s[0] }
func main() -> i32 {
    a := A[i32] { data: [3i32, 6i32] }
    with x := a.at(1usize) { x = 8 }
    with x := first(a.data) { x = 1 }
    return copy(a.get(1usize)) + a.data[0]
}`, "ptr i32 = call"},
			{"temporary receiver", `struct S { id: u64 }
impl S {
    func me(view self) -> view[S] { return self }
    func peek(view self) -> u64 { return self.id }
    destructor(edit self) { print_str("drop"); print_u64(self.id) }
}
func make(x: u64) -> S { return S { id: x } }
func show(v: view[S]) { print_u64(v.id) }
func main() {
    show(make(1u64).me().me())
    with t := make(2u64).me() { print_u64(t.peek()) }
    print_u64(make(3u64).peek())
}`, "call @demo.S.me"},
			{"slice iteration", `func scale(s: edit[]i32) {
    for i, x in s {
        if i == 1 { continue }
        if i == 3 { break }
        x = x * 2
    }
}
func main() -> i32 {
    a := [1i32,2i32,3i32,4i32]
    scale(a)
    total := 0i32
    for x in a { total = total + x }
    for i in 0usize..len(a) { total = total + a[i] }
    return total
}`, "checked.index"},
			{"byte iteration", `func sum(s: view[]u8) -> u64 {
    result := 0u64
    for b in s { result = result + u64(b) }
    return result
}
func main() { print_u64(sum("Kernπ")) }`, "zext"},
			{"byte overflow", `func main() { b := [255u8]; b[0] = b[0] + 1u8 }`, "checked.uadd"},
			{"generic imports", `import "lib"
func identity[T: Copy](x: T) -> T { return x }
func main() -> i32 { return lib.Identity(identity(3i32)) }`, "call @lib.Identity[i32]"},
			{"inferred box", `func main() { b := Box.new(42u64); print_u64(b.into()) }`, "box.new"},
			{"slice reversed", `func main() { a := [1u8, 2u8]; print_str(a[2usize:1usize]) }`, "checked.slice"},
			{"slice overrun", `func main() { a := [1u8, 2u8]; print_str(a[:3usize]) }`, "checked.slice"},
			{"slice index", `func read(a: view[]u64, i: usize) { print_u64(a[i]) }
func main() { a := [7u64,8u64,9u64]; read(a[:1usize], 1usize) }`, "checked.index"},
			{"slice empty", `func main() { a := [1u8, 2u8]; print_str(a[2usize:]); print_str(a[:0usize]); print_str(a[:]) }`, "checked.slice"},
			{"slice nested", `func change(x: edit[]i32) { with y := x[1usize:] { y[0] = 9 } }
func main() -> i32 { a := [1i32,2i32,3i32,4i32]; change(a[1usize:]); return a[2] }`, "checked.slice"},
			{"slice owners", token + `func update(a: edit[]T) { a[0] = make(4u64) }
func main() { a := [make(2u64), make(3u64)]; update(a[1usize:]) }`, "checked.slice"},
			{"generic recursion", `func again[T: Copy](x: T, n: i32) -> T {
    if n == 0 { return x }
    return again(x, n - 1)
}
func main() -> i32 { print_bool(again(true, 3)); return again(8i32, 2) }`, "@demo.again[i32]"},
			{"generic owner", token + `struct Wrap[T] { item: T }
impl[T] Wrap[T] {
    func new(item: own T) -> Wrap[T] { return Wrap[T] { item: item } }
    destructor(edit self) { print_str("wrap") }
}
func identity[T](x: own T) -> T { return x }
func main() { x := Wrap[T].new(identity(make(5u64))); y := Wrap[i32].new(3i32) }`, "Wrap[T].destructor"},
			{"inferred owner", `struct Holder[T: Copy] { item: T }
impl[T: Copy] Holder[T] {
    func new(item: T) -> Holder[T] { return Holder[T] { item: item } }
}
func main() -> i32 { h := Holder.new(6i32); return h.item }`, "Holder[i32].new"},
			{"constant table", `const bits: u32 = 2u32
const table: [4]u32 = [512u32,645u32,682u32,685u32]
func main() {
    for i in 0usize..len(table) {
        print_u64(u64(table[i] >> bits))
        print_u64(u64(table[i] & 3u32))
    }
}`, "address @table."},
			{"import constant", "import \"lib\"\nfunc main() { print_u64(u64(lib.Mask | 16u32)) }", "const 7"},
			{"arith", `func main() {
    a := 235usize
    print_u64(u64(a / 4usize))
    print_u64(u64(a % 4usize))
    print_u64(u64((5u8 << 2u32) ^ 3u8))
    print_u64(u64(truncate[u8](511u32)))
    print_i64(-7i64 / 3i64)
    print_i64(-7i64 % 3i64)
}`, "checked.udiv"},
			{"signed divide overflow", "func main() { x := -9223372036854775808i64; print_i64(x / -1i64) }", "checked.sdiv"},
			{"division by zero", "func main() { x := 0u64; print_u64(8u64 / x) }", "checked.udiv"},
			{"shift overflow", "func main() { x := 128u8; print_u64(u64(x << 1u32)) }", "checked.shl"},
			{"shift count", "func main() { x := 32u32; print_u64(u64(10u32 >> x)) }", "checked.lshr"},
			{"checked narrowing", "func main() { x := 256usize; print_u64(u64(u8(x))) }", "checked.trunc"},
			{"vector growth", `struct Item { n: u64 }
impl Item { destructor(edit self) { print_u64(self.n) } }
func main() {
    v := Vec[u8].new()
    v.extend("Hello")
    v.push(33u8)
    v.resize(10usize, 65u8)
    with s := v.as_edit() { s[5] = 46u8 }
    print_str(v.as_view())
    println()
    v.resize(2usize, 0u8)
    print_u64(u64(v.len()))
    with x := v.at(1usize) { x = 70u8 }
    print_u64(u64(v.get(1usize)))
    println()
    a := Vec[Item].with_capacity(1usize)
    for i in 0u64..10u64 { a.push(Item { n: i }) }
    a.clear()
    a.push(Item {n: 7u64})
}`, "vec.resize"},
			{"vector capacity", `func main() {
    v := Vec[u64].new()
    print_u64(u64(v.capacity()))
    v.reserve(15usize)
    print_u64(u64(v.capacity()))
    v.reserve(0usize)
    v.push(45u64)
    print_u64(v.as_view()[0usize])
}`, "vec.reserve"},
			{"vector bounds", `func main() { v := Vec[u8].new(); print_u64(u64(v.get(0usize))) }`, "vec.view"},
			{"union bindings", `union Pair[T] { Empty; Two(T, T) }
func make(x: bool) -> Pair[Box[u64]] {
    if x { return Pair[Box[u64]].Two(Box[u64].new(42u64), Box[u64].new(7u64)) }
    return Pair[Box[u64]].Empty
}
func main() {
    for i in 0usize..2usize {
        x := make(i == 0usize)
        match x {
            Two(a, b) => print_u64(a.get())
            Empty => println()
        }
        match move x {
            Empty => println()
            Two(a, b) => print_u64(b.into())
        }
    }
    var opt: Option[u64] = Some(4u64)
    match opt { Some(n) => { n = n + 1u64 }
 None => trap() }
    match opt { Some(n) => print_u64(n)
 _ => trap() }
}`, "unpack"},
			{"string promotion", `import "std/str"
func main() {
    s := str.String.from("1234567890123456789012")
    s.push(65u8)
    print_str(s.as_view())
    println()
    s.push(66u8)
    s.push_str(" plus ")
    s.push_u64(1234567890u64)
    print_str(s.as_view())
    println()
    print_u64(u64(s.len()))
}`, "payload"},
			{"try cleanup", `func get(x: bool) -> Result[Box[u64], Box[u64]] {
    if x { return Ok(Box[u64].new(42u64)) }
    return Err(Box[u64].new(100u64))
}
func read(x: bool) -> Result[u64, Box[u64]] {
    y := Box[u64].new(5u64)
    b := get(x)?
    return Ok(b.into() + y.get())
}
func main() {
    for i in 0usize..2usize {
        match read(i == 0usize) {
            Ok(v) => print_u64(v)
            Err(e) => print_u64(e.into())
        }
    }
}`, "unpack"},
			{"checked options", `func main() {
    match checked_mul(18446744073709551615u64, 2u64) {
        Some(v) => trap()
        None => print_u64(wrapping_add(18446744073709551615u64, 2u64))
    }
    match checked_add(1u32, 99u32) {
        Some(v) => print_u64(u64(v))
        None => trap()
    }
}`, "optional."},
			{"recursive vector", `struct Node { n: u64; children: Vec[Node] }
func main() {
    x := Vec[Node].new()
    for i in 0u64..3u64 {
        x.push(Node { n: i, children: Vec[Node].new() })
    }
    for j in 0usize..4usize {
        match x.pop() {
            Some(node) => print_u64(node.n)
            None => println()
        }
    }
}`, "vec.pop"},
			{"host streams", `import "std/io"
import "std/str"
func main() {
    match io.write_stdout("Hello from Kern!\n") {
        Ok(u) => {}
        Err(e) => trap()
    }
    match str.parse_f64("1e1000") {
        Some(v) => trap()
        None => println()
    }
    match str.parse_f64("1.25") {
        Some(v) => print_bool(v == v)
        None => trap()
    }
}`, "kern_io_write"},
			{"load little endian", `func main() {
    print_u64(load_le[u64]("X12345678", 1usize))
    print_u64(u64(load_le[u32]("0000", 0usize)))
}`, "load.le"},
			{"load beyond end", `func main() { print_u64(load_le[u64]("12345678", 18446744073709551615usize)) }`, "load.le"},
			{"negative size", `func main() { x := -1i64; print_u64(u64(usize(x))) }`, "checked.trunc"},
			{"load short slice", `func main() { print_u64(load_le[u64]("12345678", 1usize)) }`, "load.le"},
			{"prefix bounds", `func main() { v := Vec[u64].new(); v.remove_prefix(1usize) }`, "vec.remove_prefix"},
			{"narrow signed", `func main() { x := -129i16; print_i64(i64(i8(x))) }`, "checked.trunc"},
			{"narrow unsigned", `func main() { x := 2147483648u32; print_i64(i64(i32(x))) }`, "checked.trunc"},
			{"stored past end", `func main() { b := [0u8,0u8]; store_be[u16](b,1usize,100u16) }`, "store.be"},
			{"integer conversions", `func main() {
    x := 7u64
    print_i64(i64(i32(x)))
    print_i64(i64(i8(-128i16)))
    print_i64(i64(i16(-32768i32)))
    print_u64(u64(u16(65535i64)))
    print_i64(i64(truncate[i8](255u8)))
    print_u64(u64(count_leading_zeros(0u16)))
}`, "ctlz"},
			{"out forward", `struct Pack { a: Box[u64]; b: u64 }
func write(p: out Pack, good: bool) -> Result[(), u8] {
    p.a = Box[u64].new(10u64)
    if !good { return Err(1u8) }
    p.b = 7u64
    return Ok(())
}
func forward(p: out Pack, good: bool, late: bool) -> Result[(), u8] {
    write(out p, good)?
    if late { return Err(2u8) }
    return Ok(())
}
func use(good: bool, late: bool) {
    var p: Pack
    match forward(out p, good, late) {
        Ok(u) => { print_u64(p.b) }
        Err(e) => { print_u64(u64(e)); return }
    }
}
func main() { use(false, false); use(true, true); use(true, false) }`, "out.ready"},
			{"out propagate", `struct Pack { a: Box[u64]; b: Box[u64]; c: u64 }
func check(ok: bool) -> Result[(), u8] { if !ok { return Err(3u8) }; return Ok(()) }
func init(p: out Pack, ok: bool) -> Result[(), u8] {
    p.a = Box[u64].new(1u64)
    p.b = Box[u64].new(2u64)
    check(ok)?
    p.c = 11u64
    return Ok(())
}
func run(ok: bool) {
    var p: Pack
    match init(out p, ok) {
        Ok(u) => { print_u64(p.c) }
        Err(e) => { print_u64(u64(e)); return }
    }
}
func main() { run(true); run(false) }`, "out.init"},
			{"out scope exit", `struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
struct Pair nocopy { a: Item; b: Item }
union E { Bad }
func later(fail: bool) -> Result[u64, E] {
    print_str("R")
    if fail { return Err(Bad) }
    return Ok(3u64)
}
func fill(p: out Pair, id: u64) {
    p = Pair { a: Item { id: id }, b: Item { id: 4u64 } }
}
func outcome() -> Result[(), E] { return Err(Bad) }
func relay(p: out Pair, test: usize) -> Result[(), E] {
    p.a = Item { id: 1u64 }
    local := Item { id: 2u64 }
    if test == 0usize { return Err(Bad) }
    if test == 1usize { p.b = Item { id: 5u64 }; return outcome() }
    fill(out p, later(test == 2usize)?)
    return Ok(())
}
func run(test: usize) {
    var p: Pair
    match relay(out p, test) { Ok(u) => drop(p); Err(e) => print_str("E") }
    print_str("|")
}
func main() { for i in 0usize..4usize { run(i) } }`, "out.init"},
			{"out paired", `struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
union E { Bad }
func make(a: out Item, b: out Item, fail: bool) -> Result[(), E] {
    a = Item { id: 1u64 }
    b = Item { id: 2u64 }
    if fail { return Err(Bad) }
    return Ok(())
}
func relay(a: out Item, b: out Item, fail: bool) -> Result[(), E] {
    make(out a, out b, fail)?
    return Ok(())
}
func run(fail: bool) {
    var a: Item
    var b: Item
    match relay(out a, out b, fail) {
        Err(e) => print_str("E")
        _ => { print_str("S"); drop(a); drop(b) }
    }
}
func main() { run(true); run(false) }`, "out.ready"},
			{"out overwrite", `struct T { id: u64 }
impl T { destructor(edit self) { print_u64(self.id) } }
struct P { a: T; b: T }
func make(p: out P) {
    p.a = T { id: 1u64 }
    p = P { a: T { id: 2u64 }, b: T { id: 3u64 } }
    p.b = T { id: 4u64 }
}
func main() { var p: P; make(out p); print_u64(p.a.id) }`, "out.addr"},
			{"callback view", `func first(xs: view[[1]u64]) -> view[u64] { return xs[0usize] }
func apply(f: func(view[[1]u64]) -> view[u64], xs: view[[1]u64]) -> u64 { return f(xs) }
func main() { xs := [42u64]; print_u64(apply(first, xs)) }`, "call %v"},
			{"callback edit", `func elem(xs: edit[]u64) -> edit[u64] { return xs[0usize] }
func apply(f: func(edit[]u64) -> edit[u64], xs: edit[]u64) -> edit[u64] { return f(xs) }
func main() { xs := [1u64]; with v := apply(elem, xs) { v = 7u64 }; print_u64(xs[0usize]) }`, "call %v"},
			{"callback slice", `func sub(xs: view[]u8) -> view[]u8 { return xs[1usize:] }
func apply(f: func(view[]u8) -> view[]u8, xs: view[]u8) -> view[]u8 { return f(xs) }
func main() { print_str(apply(sub, "Hello")) }`, "call %v"},
			{"callback generic field", `struct S { f: func(view[u64]) -> view[u64] }
func id[T: Copy](x: view[T]) -> view[T] { return x }
func main() { x := 42u64; s := S { f: id[u64] }; print_u64(s.f(x)) }`, "call %v"},
			{"callback borrowed box", `func id(x: view[Box[u64]]) -> view[Box[u64]] { return x }
func main() { x := Box[u64].new(42u64); f := id; with y := f(x) { print_u64(y.get()) }; print_u64(x.into()) }`, "call %v"},
			{"closure shared slice", `func alias(v: view[[2]u64], f: closure()) { f(); print_u64(v[1usize]) }
func main() { a := [4u64, 2u64]; alias(a, || { with s := a[:] { print_u64(s[0usize]) } }) }`, "call %v"},
			{"direct release accessor", `func finish(x: edit[u64]) { x = x + 1u64 }
func open(x: edit[u64]) -> edit[u64] release finish { return x }
func main() { x := 1u64; with y := open(x) { print_u64(y) }; print_u64(x) }`, "call @demo.open"},
			{"callback generic", `func identity[T: Copy](x: T) -> T { return x }
func invoke[T: Copy](f: func(T) -> T, x: T) -> T { return f(x) }
func relay[T: Copy](x: T) -> T { g := identity[T]; return invoke(g, x) }
func main() { print_u64(relay(9u64)); print_bool(relay(true)); print_u64(invoke(identity[u64], 42u64)) }`, "call %v"},
			{"callback output", `func fill(x: out Box[u64], id: view[u64]) { x = Box[u64].new(id) }
func run(f: func(out Box[u64], view[u64]), id: u64) -> u64 { var b: Box[u64]; f(out b, id); return b.into() }
func main() { print_u64(run(fill, 7u64)) }`, "out.ready"},
			{"raw copy overlap", `contract { requires "p names four initialized words while views are live" }
func main() {
    a := SystemAllocator.new()
    unsafe {
        match a.alloc_zeroed(32usize, 8usize) {
            Ok(raw) => {
                p := ptr_cast[u64,u8](raw)
                print_u64(ptr_load(p))
                xs := [7u64,8u64,9u64]
                ptr_store_seq(p, xs[:])
                ptr_copy(ptr_offset(p, 1isize), p, 3usize)
                with v := ptr_edit_seq(p, 4usize) { v[0usize] = 6u64 }
                with r := ptr_view_seq(p, 4usize) { for n in r { print_u64(n) } }
                last := ptr_offset(p, 3isize)
                q := ptr_from_addr[u64](ptr_addr(last))
                ptr_store_volatile(q, 11u64)
                print_u64(ptr_load_volatile(ptr_offset(q, -1isize)))
                print_u64(ptr_load_volatile(q))
                a.free(raw, 32usize, 8usize)
            }
            Err(e) => { trap() }
        }
    }
}`, "ptr_copy"},
			{"raw reallocate", `contract { requires "the old block is valid until a successful resize" }
func main() {
    a := SystemAllocator.new()
    unsafe {
        match a.alloc(8usize, 8usize) {
            Ok(p) => {
                ptr_store(p, 12u8)
                match a.realloc(p, 8usize, 32usize, 8usize) {
                    Ok(q) => { print_u64(u64(ptr_load(q))); a.free(q, 32usize, 8usize) }
                    Err(e) => { a.free(p, 8usize, 8usize); trap() }
                }
            }
            Err(e) => { trap() }
        }
    }
}`, "sys.realloc"},
			{"raw initialization", `struct Record { field: Box[u64]; tag: u64 }
func init(r: out Record, good: view[bool]) -> Result[(), u8] {
    r.field = Box[u64].new(5u64)
    if !good { return Err(42u8) }
    r.tag = 9u64
    return Ok(())
}
contract { requires "the block holds one Record only after successful initialization" }
func attempt(good: bool) {
    a := SystemAllocator.new()
    unsafe {
        match a.alloc(size_of[Record](), align_of[Record]()) {
            Ok(p) => {
                q := ptr_cast[Record,u8](p)
                match ptr_init_ctx(q, init, good) {
                    Ok(u) => {
                        with slot := ptr_edit(q) { slot.tag = 10u64 }
                        with r := ptr_view(q) { print_u64(r.tag) }
                        value := ptr_take(q)
                        drop(value)
                    }
                    Err(e) => { print_u64(u64(e)) }
                }
                a.free(p, size_of[Record](), align_of[Record]())
            }
            Err(e) => { trap() }
        }
    }
}
func main() { attempt(true); attempt(false) }`, "ptr_init"},
			{"raw union storage", `union Cell { Empty; Tiny(u8); Pair(u8, u64); Word(u32) }
struct Outer { tag: u8; cell: Cell; tail: u16 }
contract { requires "the block owns two cells until freed" }
func main() {
    print_u64(u64(size_of[Cell]())); println()
    print_u64(u64(align_of[Cell]())); println()
    print_u64(u64(size_of[Outer]())); println()
    print_u64(u64(size_of[Result[(), u8]]())); println()
    print_u64(u64(size_of[Option[u64]]())); println()
    a := SystemAllocator.new()
    unsafe {
        match a.alloc(48usize, 8usize) {
            Ok(p) => {
                x := ptr_cast[Cell, u8](p)
                ptr_store(x, Pair(9u8, 11u64))
                ptr_store(ptr_offset(x, 1isize), Tiny(42u8))
                print_u64(u64(ptr_load(p)))
                print_u64(u64(ptr_load(ptr_offset(p, 8isize))))
                print_u64(u64(ptr_load(ptr_offset(p, 16isize))))
                print_u64(u64(ptr_load(ptr_offset(p, 24isize))))
                print_u64(u64(ptr_load(ptr_offset(p, 32isize))))
                match ptr_load(x) {
                    Pair(b, v) => { print_u64(u64(b) + v) }
                    _ => { trap() }
                }
                a.free(p, 48usize, 8usize)
            }
            Err(e) => { trap() }
        }
    }
}`, "size_of"},
			{"raw recursive", `struct Node { link: RawPtr[Node]; data: u64 }
contract { requires "link is never dereferenced" }
func main() {
    unsafe {
        n := Node { link: ptr_null[Node](), data: 11u64 }
        print_u64(u64(size_of[Node]()))
        print_bool(ptr_addr(n.link) == 0usize)
        print_bool(n == n)
    }
}`, "ptr_null"},
			{"raw invalid allocation", `contract { requires "this invalid alignment must trap before allocating" }
func main() {
    a := SystemAllocator.new()
    unsafe {
        match a.alloc(16usize, 3usize) {
            Ok(p) => { }
            Err(e) => { }
        }
    }
}`, "sys.alloc"},
			{"swap bounds", `func main() {
    xs := [11u64, 22u64]
    swap_at(xs, 0usize, 2usize)
}`, "swap %v"},
			{"swap evaluation", `func index(v: usize) -> usize { print_u64(u64(v)); return v }
func main() {
    xs := [11u64, 22u64]
    swap_at(xs, index(2usize), index(0usize))
}`, "swap %v"},
			{"generic cursor", `struct Walk[T] { xs: [3]T }
impl Walk[T] {
    func cursor_first(view self) -> usize { return 0usize }
    func cursor_next(view self, i: usize) -> usize { return i + 1usize }
    func cursor_end(view self) -> usize { return 3usize }
    func cursor_get(view self, i: usize) -> view[T] { return self.xs[i] }
    func cursor_get_mut(edit self, i: usize) -> edit[T] { return self.xs[i] }
}
func fill[T: Copy](w: edit[Walk[T]], value: T) { for item in w { item = value } }
func main() {
    a := Walk[u64] { xs: [1u64, 2u64, 3u64] }
    b := Walk[u8] { xs: [1u8, 2u8, 3u8] }
    fill(a, 41u64)
    fill(b, 7u8)
    for x in a { print_u64(x) }
    for x in b { print_u64(u64(x)) }
}`, "Walk[u8].cursor_get_mut"},
			{"cursor access pair", `struct Pair { a: Vec[u64]; b: Vec[u8] }
impl Pair {
    func cursor_first(view self) -> usize { return 0usize }
    func cursor_next(view self, i: usize) -> usize { return i + 1usize }
    func cursor_end(view self) -> usize { return self.a.len() }
    contract { invariant "distinct buffers and checked indices" }
    func cursor_entry(view self, i: usize) -> (view[u64], view[u8]) {
        unsafe { return ptr_view2(self.a.ptr_at(i), self.b.ptr_at(i)) }
    }
    contract { invariant "distinct buffers and checked indices" }
    func cursor_entry_mut(edit self, i: usize) -> (view[u64], edit[u8]) {
        print_str("get")
        unsafe { return ptr_view_edit(self.a.ptr_at(i), self.b.ptr_at(i)) }
    }
}
func main() {
    p := Pair { a: Vec[u64].new(), b: Vec[u8].new() }
    p.a.push(11u64)
    p.b.push(15u8)
    for x, y in p { y = y + u8(x) }
    with x, y := p.cursor_entry_mut(0usize) { y = y + u8(x) }
    for x, y in p { print_u64(x); print_u64(u64(y)) }
}`, "ptr_borrow"},
			{"generic match borrow", `func select[T](x: view[Option[T]]) -> view[T] { match x {Some(a) => return a; None => trap()} }
func main() {var x: Option[u64] = Some(5u64); print_u64(select(x))}`, "select[u64]"},
			{"generic loop borrow", `func select[T](x: view[]T) -> view[T] {for a in x { return a }; trap() }
func main() { x := [4u8]; print_u64(u64(select(x))) }`, "select[u8]"},
			{"edit loop return", `func f(xs: edit[]u8) -> edit[u8] { for i,x in xs { return x };trap() }
func main() { xs := [1u8,2u8]; with v := f(xs) { v = 42u8 }; print_u64(u64(xs[0usize])) }`, "checked.index"},
			{"view nested match", `func f(x: view[Option[Box[u64]]]) -> view[u64] {
 match x { Some(b) => return b.get(); None => trap() }
}
func main() { var o: Option[Box[u64]] = Some(Box.new(42u64)); print_u64(f(o)) }`, "payload"},
			{"loop local drop", `func main() { xs := [11u64,12u64]; for i,x in xs {drop(i);print_u64(x)}; for i in 0u64..2u64 { drop(i) } }`, "checked.index"},
			{"output wildcard", `struct T { n: u64 }
impl T { destructor(edit self) { print_str("drop"); print_u64(self.n) } }
func fill(t: out T, ok: bool) -> Result[(), u8] {
    if !ok { return Err(2u8) }
    t = T { n: 7u64 }
    return Ok(())
}
func run(ok: bool) {
    var t: T
    match fill(out t, ok) {
        Err(e) => { print_u64(u64(e)); return }
        _ => { print_u64(t.n) }
    }
}
func main() { run(true); run(false) }
`, "call @demo.fill"},
			{"exchange through edit", `func main() { v := Vec[u64].new(); v.push(5u64); old := replace(v.at(0usize),42u64); print_u64(old); print_u64(take(v.at(0usize))); print_u64(v.get(0usize)) }`, "replace %v"},
			{"float width and rounding", `struct Pair { low: f32; high: f32 }
func id[T: Copy](v: T) -> T { return v }
func main() {
    p := Pair { low: id(0.1f32), high: 1.5f32 + 2.0f32 }
    print_bool(f64(p.low) == 0.10000000149011612f64 && p.high == 3.5f32)
    print_bool(f32(16777217u64) == 16777216.0f32 && f64(f32(0.1f64)) == f64(p.low))
    print_bool([p.low, p.high] == [0.1f32, 3.5f32])
    print_u64(u64(size_of[Pair]()))
    print_u64(u64(align_of[Pair]()))
}`, "fadd"},
			{"float cast bounds", `func main() {
    print_i64(i64(i8(-128.75f32)))
    print_u64(u64(u8(-0.75f64)))
    print_u64(u64(18446744073709549568.0f64))
    print_i64(i64(-9223372036854775808.0f64))
}`, "checked.from.float"},
			{"float cast nan", `func main() { print_u64(u64(sqrt(-1.0f32))) }`, "sqrt %v"},
			{"float cast overflow", `func main() { print_u64(u64(18446744073709551616.0f64)) }`, "checked.from.float"},
			{"float cast signed overflow", `func main() { print_i64(i64(i16(-32769.0f32))) }`, "checked.from.float"},
			{"SIMD matrix", simdMatrix(), "simd.reduce.add"},
			{"SIMD reduction", `func main() {
    print_i64(i64(simd_reduce_add([120i8, 125i8])))
    print_u64(u64(simd_reduce_add([251u8, 15u8])))
    print_bool(simd_reduce_add([16777216.0f32, 1.0f32, -16777216.0f32, 1.0f32]) == 1.0f32)
    print_bool(1.0f64 / simd_reduce_add([-0.0f64, -0.0f64]) < 0.0f64)
    print_u64(u64(simd_reduce_add([1u16,2u16,3u16,4u16,5u16,6u16,7u16,8u16,9u16,10u16,11u16,12u16,13u16,14u16,15u16,16u16])))
}`, "simd.reduce.add"},
			{"SIMD shuffle bounds", `func main() { a := [1u64,2u64]; b := simd_shuffle(a, a, [3u32,4u32]); print_u64(b[0]) }`, "simd.shuffle"},
			{"SIMD runtime shuffle", `func indices(i: u32) -> [4]u32 { print_u64(u64(i)); return [i,7u32,3u32,4u32] }
func main() {
    a := [1.25f32,2.0f32,3.0f32,4.0f32]
    b := simd_mul(a, a)
    x := simd_shuffle(a, b, indices(2u32))
    print_bool(x == [3.0f32,16.0f32,4.0f32,1.5625f32])
}`, "simd.shuffle"},
			{"SIMD loop", `func simd_reduce_add(x: u64) -> u64 { return x + 1u64 }
func main() {
    a := [0u32,1u32,2u32,3u32,4u32,5u32,6u32,7u32]
    for i in 0usize..1000usize {
        a = simd_add(a, [1u32,2u32,3u32,4u32,5u32,6u32,7u32,8u32])
    }
    print_u64(simd_reduce_add(u64(a[7])))
}`, "simd.add"},
			{"float constant", `const P: f32 = -0.1f32
const D: f64 = 3.75
func read(x: view[f32]) -> f32 { return x }
func main() {
    local := P
    print_bool(read(local) == -0.1f32)
    print_bool(D == 3.75f64)
}`, "decimal 0.1"},
			{"float cast single rounding", `func show(x: u64, y: i64) {
    print_u64(u64(f32(x)))
    println()
    print_i64(i64(f32(y)))
    println()
}
func main() { show(9223372586610589697u64, -4611686293305294849i64) }`, "to.float"},
			{"float remainder", `func main() {
    print_bool(-5.5f32 % 2.0f32 == -1.5f32)
    print_bool(5.5f64 % -2.0f64 == 1.5f64)
    nan := 1.0f64 % 0.0f64
    print_bool(nan != nan)
    print_bool(1.0f32 / (-6.0f32 % 2.0f32) < 0.0f32)
}`, "frem"},
			{"unsigned zero", `const Z: u8 = -0u8
const A: [2]u16 = [-0u16, 0u16]
func main() {
    print_bool(Z == 0u8 && A[0] == 0u16)
    print_bool(-0u32 == 0u32 && -0u64 == 0u64)
}`, "const 0"},
			{"worker failed spawn order", `struct Note nocopy { id: u64 }
impl Note { destructor(edit self) { print_u64(self.id) } }
func keep(a: own Note, b: own Note) -> u64 { return a.id + b.id }
func main() {
    testing.fail_next_spawn()
    t := thread.spawn(keep, Note {id: 1}, Note {id: 2})
    match t { Ok(th) => print_str("ok"); Err(e) => print_str("!") }
    with s := thread.scope() {
        testing.fail_next_spawn()
        j := s.spawn(keep, Note {id: 3}, Note {id: 4})
        match j { Ok(h) => print_str("ok"); Err(e) => print_str("!") }
    }
}`, "scope.spawn"},
			{"worker move result", `struct Note nocopy { id: u64 }
impl Note { destructor(edit self) { print_u64(self.id) } }
func build(x: u64) -> Note { return Note { id: x } }
func start() -> Result[Join[Note], SpawnErr] {
    with s := thread.scope() {
        earlier := s.spawn(build, 1u64)?
        later := s.spawn(build, 2u64)?
        drop(earlier)
        return Ok(later)
    }
}
func wait() -> Result[u64, SpawnErr] {
    j := start()?
    value := j.get()
    return Ok(value.id)
}
func main() {
    r := wait()
    match r { Ok(n) => print_u64(n); Err(e) => print_str("failed") }
}`, "scope.spawn"},
			{"worker callback scopes", `func alias(s: edit[Scope]) -> edit[Scope] { return s }
func twice(fn: closure()) { fn(); fn() }
func add(x: edit[u64]) { x = x + 1 }
func inspect(x: view[u64]) { if x != 42u64 { trap() } }
func main() {
    x := 40u64
    twice(|| {
        with s := thread.scope() {
            with t := alias(s) {
                match t.spawn(add, x) { Ok(j) => return; Err(e) => trap() }
            }
        }
    })
    with s := thread.scope() {
        twice(|| {
            with t := alias(s) {
                match t.spawn(inspect, x) { Ok(j) => return; Err(e) => trap() }
            }
        })
    }
    print_u64(x)
    println()
}`, "scope.spawn"},
			{"worker callback", `func increment(v: u64) -> u64 { return v + 1 }
func run(job: func(u64) -> u64) -> Result[u64, SpawnErr] {
    t := thread.spawn(job, 41u64)?
    return Ok(t.join())
}
func main() {
    match run(increment) { Ok(n) => print_u64(n); Err(e) => print_str("failed") }
}`, "thread.spawn"},
			{"worker unit value", `func worker() { print_str("done") }
func work() -> Result[(), SpawnErr] {
    t := thread.spawn(worker)?
    x := t.join()
    return Ok(x)
}
func main() { r := work() }`, "thread.spawn"},
			{"worker early return", `struct Note nocopy { id: u64 }
impl Note { destructor(edit self) { print_u64(self.id) } }
func consume(x: own Note, y: u64) -> u64 { return x.id + y }
func stop() -> Result[u64, SpawnErr] { return Err(ResourceExhausted) }
func run() -> Result[u64, SpawnErr] {
    t := thread.spawn(consume, Note { id: 3 }, stop()?)?
    return Ok(t.join())
}
func main() {
    match run() { Ok(n) => print_u64(n); Err(e) => print_str("!") }
}`, "thread.spawn"},
			{"atomic byte and fence", `func main() {
    a := Atomic.new(false)
    a.store(true, release)
    fence(acquire)
    match a.compare_exchange(false, true, acq_rel, acquire) {
        Ok(v) => trap()
        Err(v) => print_bool(v)
    }
    print_bool(a.swap(false, seq_cst))
    print_bool(a.load(relaxed))
}`, "atomic.cmpxchg"},
			{"shared clone drops once", `struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
func main() {
    a := Shared.new(Item { id: 7u64 })
    b := a.clone()
    c := b.clone()
    drop(b)
    drop(a)
    print_str("before")
    print_u64(c.get().id)
    drop(c)
    print_str("after")
}`, "shared.clone"},
			{"mutex exits", `func bump(v: edit[u64]) { v = v + 1u64 }
func early(m: view[Mutex[u64]]) -> u64 {
    with g := m.lock() { return copy(g) }
}
func fail() -> Result[u64,u64] { return Err(3u64) }
func ask(m: view[Mutex[u64]]) -> Result[u64,u64] {
    with g := m.lock() { g = g + fail()? }
    return Ok(0u64)
}
func main() {
    m := Mutex[u64].new(0u64)
    bump(m.lock())
    print_u64(early(m))
    match ask(m) { Ok(n) => trap(); Err(e) => print_u64(e) }
    while true {
        with g := m.lock() {
            g = g + 1u64
            if g < 4u64 { continue }
            break
        }
    }
    print_u64(early(m))
}`, "mutex.lock"},
			{"mutex assignment", `struct State { n: u64 }
contract { invariant "read held data only on successful acquisition and unlock once" }
func main() {
    m := Mutex[State].new(State { n: 3u64 })
    m.lock().n = 9u64
    unsafe {
        if m.try_acquire() {
            print_u64(m.held().n)
            m.unlock()
        } else { print_str("locked") }
    }
}`, "mutex.lock"},
			{"mutex exchange", `struct State { n: u64 }
contract { invariant "read held data only on successful acquisition and unlock once" }
func main() {
    m := Mutex[State].new(State { n: 3u64 })
    v := replace(m.lock().n, 4u64)
    print_u64(v)
    unsafe {
        if m.try_acquire() {
            print_u64(m.held().n)
            m.unlock()
        } else { print_str("locked") }
    }
}`, "mutex.lock"},
			{"closure nested slices", `func run(f: closure() -> u64) -> u64 { return f() }
func update(xs: edit[]u64) -> u64 {
    with tail := xs[1usize:] {
        return run(|| run(|| {
            tail[0usize] = tail[0usize] + 2u64
            return tail[0usize]
        }))
    }
}
func main() {
    v := [1u64, 7u64]
    print_u64(update(v))
    print_u64(v[1usize])
}`, "closure @demo."},
			{"closure generic", `func invoke[T: Copy](f: closure() -> T) -> T { return f() }
func get[T: Copy](v: T) -> T { return invoke[T](|| v) }
func main() { print_u64(get(42u64)); print_bool(get(true)) }`, "closure @demo."},
			{"closure owned argument", `struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
func run(f: closure(own Item)) { f(Item { id: 2u64 }) }
func main() {
    n := 3u64
    run(|it| { print_u64(n + it.id) })
    print_str("!")
}`, "closure @demo."},
			{"grouped local stores", `struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
func run(f: closure()) { f() }
func main() {
    var it: Item
    ((it)) = Item { id: 1u64 }
    drop(it)
    (it) = Item { id: 2u64 }
    run(|| { (it) = Item { id: 3u64 } })
    (it) = Item { id: 4u64 }
    print_str("!")
}`, "closure @demo."},
			{"closure restored capture", `struct Item nocopy { id: u64 }
func run(f: closure()) { f() }
impl Item {
    destructor(edit self) { run(|| { print_u64(self.id) }) }
}
func main() {
    it := Item { id: 1u64 }
    drop(it)
    it = Item { id: 2u64 }
    run(|| { it = Item { id: 3u64 } })
    print_str("!")
}`, "closure @demo."},
			{"closure shadow and loop", `func apply(x: u64, f: closure(u64) -> u64) -> u64 { return f(x) }
func main() {
    x := 20u64
    total := 0u64
    for i in 1u64..4u64 {
        total = total + apply(i, |x| apply(x, |y| x + y + i))
    }
    print_u64(total + x)
}`, "closure @demo."},
			{"closure stack", `func run(f: closure()) { f() }
func main() {
    n := 0u64
    for i in 0u64..10000u64 { run(|| { n = n + i }) }
    print_u64(n)
}`, "closure @demo."},
			{"release pair", `struct Pair { a: Vec[u64]; b: Vec[u64] }
impl Pair {
    contract { invariant "buffers remain live and initialized during both views" }
    func split(view self) -> (view[u64], view[u64]) release finish {
        unsafe { return ptr_view2(self.a.ptr_at(0usize), self.b.ptr_at(0usize)) }
    }
}
func finish(p: view[Pair]) { print_str("!") }
func main() {
    p := Pair { a: Vec[u64].new(), b: Vec[u64].new() }
    p.a.push(3u64)
    p.b.push(5u64)
    with x, y := p.split() { print_u64(x + y) }
    print_str(".")
}`, "defer @demo.finish"},
			{"release temporary", `struct Item nocopy { n: u64 }
impl Item {
    func open(view self) -> view[u64] release close { return self.n }
    func close(view self) { print_str("C") }
    destructor(edit self) { print_str("D") }
}
func make() -> Item { return Item { n: 7u64 } }
func main() {
    with a := make().open() { print_u64(a) }
    print_str(".")
}`, "defer @demo.Item.close"},
			{"release later argument error", `struct Gate { n: u64 }
impl Gate {
    func open(edit self) -> edit[u64] release close { return self.n }
    func close(edit self) { print_str("C") }
}
func fail() -> Result[u64,u8] { return Err(5u8) }
func add(x: edit[u64], y: u64) { x = x + y }
func run(g: edit[Gate]) -> Result[(),u8] {
    add(g.open(), fail()?)
    return Ok(())
}
func main() {
    g := Gate { n: 9u64 }
    match run(g) { Ok(u) => trap(); Err(e) => print_u64(u64(e)) }
    print_u64(g.n)
}`, "defer @demo.Gate.close"},
			{"take defaults", `func nine() -> u64 { return 9u64 }
func main() {
    var a: Option[func() -> u64] = Some(nine)
    prior := take(a)
    match prior { Some(f) => print_u64(f()); None => trap() }
    match a { None => print_str("N"); Some(f) => trap() }
    var b: Option[u64] = Some(5u64)
    old := take(b)
    match b { Some(v) => print_u64(v); None => trap() }
    v := Vec[u64].new()
    v.push(1u64)
    items := take(v)
    print_u64(u64(v.len()))
    print_u64(u64(items.len()))
}`, "replace %v"},
			{"copy box", `func main() {
    b := Box[u64].new(4u64)
    c := copy(b)
    with n := c.at() { n = 7u64 }
    print_u64(b.get())
    print_u64(c.get())
}`, "Box[u64].clone"},
			{"copy vectors", `func main() {
    row := Vec[u64].new()
    row.push(3u64)
    a := Vec[Vec[u64]].new()
    a.push(row)
    b := copy(a)
    with first := b.at(0usize) { first.push(5u64) }
    print_u64(u64(a.get(0usize).len()))
    print_u64(b.get(0usize).get(1usize))
}`, ".clone("},
			{"copy shared", `struct Token nocopy { id: u64 }
impl Token { destructor(edit self) { print_str("!") } }
func main() {
    a := Shared[Token].new(Token { id: 8u64 })
    b := copy(a)
    drop(a)
    print_u64(b.get().id)
}`, "shared.clone"},
			{"copy resize boxes", `func main() {
    xs := Vec[Box[u64]].new()
    xs.resize(3usize, Box[u64].new(7u64))
    with b := xs.at(1usize) { with n := b.at() { n = 9u64 } }
    for b in xs.as_view() { print_u64(b.get()) }
    xs.resize(0usize, Box[u64].new(1u64))
}`, ".resize("},
			{"copy generic record", `struct Item[T] { id: T }
impl[T] Item[T] { destructor(edit self) { print_str("!") } }
func main() {
    a := Item[u64] { id: 2u64 }
    b := copy(a)
    b.id = 6u64
    print_u64(a.id)
    print_u64(b.id)
}`, "construct"},
			{"copy borrowed box", `func duplicate(x: view[Box[u64]]) -> Box[u64] { return copy(x) }
func main() {
    a := Box[u64].new(7u64)
    b := duplicate(a)
    drop(a)
    print_u64(b.get())
}`, ".clone("},
			{"copy owned array", `struct Item { value: u64 }
impl Item { destructor(edit self) { print_u64(self.value) } }
func main() {
    a := [Item { value: 1u64 }, Item { value: 2u64 }]
    b := copy(a)
    b[0usize].value = 3u64
    print_u64(a[0usize].value)
    print_u64(b[0usize].value)
}`, "array.clone"},
			{"copy owned option", `struct Item { value: u64 }
impl Item { destructor(edit self) { print_u64(self.value) } }
func main() {
    a := Some(Item { value: 1u64 })
    b := copy(a)
    match b { Some(v) => { v.value = 2u64 }; None => trap() }
    match a { Some(v) => print_u64(v.value); None => trap() }
}`, "payload"},
			{"copy option array", `func main() {
    a := [Some(Box.new(4u64)), Some(Box.new(5u64))]
    b := copy(a)
    match b[0usize] { Some(v) => { with n := v.at() { n = 8u64 }; print_u64(v.get()) }; None => trap() }
    match a[0usize] { Some(v) => print_u64(v.get()); None => trap() }
    match b[1usize] { Some(v) => print_u64(v.get()); None => trap() }
}`, "Box[u64].clone"},
			{"copy generic union", `union Choice[T] { Empty; Single(x: T); Pair(x: T, y: T) }
func duplicate(x: view[Choice[Box[u64]]]) -> Choice[Box[u64]] { return copy(x) }
func main() {
    var a: Choice[Box[u64]] = Pair(Box.new(3u64), Box.new(5u64))
    b := duplicate(a)
    match b { Pair(x, y) => { with n := x.at() { n = 9u64 }; print_u64(x.get()); print_u64(y.get()) }; _ => trap() }
    match a { Pair(x, y) => print_u64(x.get()); _ => trap() }
    var empty: Choice[Box[u64]] = Empty
    other := duplicate(empty)
    match other { Empty => print_str("E"); _ => trap() }
}`, "Box[u64].clone"},
			{"copy nested arrays", `func main() {
    a := [[Some(Box.new(2u64))], [Some(Box.new(6u64))]]
    for i in 0usize..2usize {
        b := copy(a)
        match b[i][0usize] { Some(x) => { with n := x.at() { n = n + 1u64 }; print_u64(x.get()) }; None => trap() }
        match a[i][0usize] { Some(x) => print_u64(x.get()); None => trap() }
    }
}`, "array.clone"},
			{"copy string array", `import "std/str"
func main() {
    a := [str.String.from("tiny"), str.String.from("abcdefghijklmnopqrstuvwxyz")]
    b := copy(a)
    b[0usize].push_str("!")
    b[1usize].push_str("?")
    print_str(a[0usize].as_view())
    print_str(b[0usize].as_view())
    print_u64(u64(a[1usize].len()))
    print_str(b[1usize].as_view())
}`, "String.clone"},
			{"copy temporary", `struct Item { n: u64 }
impl Item { destructor(edit self) { print_u64(self.n) } }
func make() -> Item { print_str("M"); return Item { n: 4u64 } }
func main() {
    a := copy(make())
    a.n = 8u64
    print_str(".")
}`, "construct"},
			{"constant forward projections", `const A: [2]Item = [B,Item { other: 5u8, pair: [8u8,9u8] }]
const N: u8 = A[0usize].pair[1usize]
const B: Item = Item { other: 1u8, pair: [2u8,7u8] }
struct Item { pair: [2]u8; other: u8 }
func main() {
    tmp := A
    tmp[0usize].pair[1usize] = 4u8
    print_u64(u64(N))
    print_u64(u64(tmp[0usize].pair[1usize]))
    print_u64(u64(A[1usize].other))
}`, "const 7"},
			{"constant zero projection", `struct Base { xs: [2][2]u64 }
const ORIGIN: Base = zero()
const EMPTY: [2]u64 = ORIGIN.xs[0usize]
const VALUE: u64 = EMPTY[1usize]
func main() { print_u64(VALUE); print_u64(EMPTY[0usize]) }`, "zeroinitializer"},
			// Each of 128 workers starts at 10, adds its base 64 times
			// and sums the four deltas 16 times. The caller keeps its 999.
			{"capability worker isolation", `struct Step packed { tag: u8; delta: u32 }
const TABLE: [4]Step = [
    Step { tag: 0u8, delta: 1u32 },
    Step { tag: 1u8, delta: 2u32 },
    Step { tag: 2u8, delta: 3u32 },
    Step { tag: 3u8, delta: 4u32 }
]
thread_local total: u64 = 10u64
interface Accum { func apply(edit self, n: u64) }
struct Counter { base: u64 }
impl Accum for Counter {
    func apply(edit self, n: u64) { total = total + self.base + n }
}
capability accum: edit Accum
contract { requires "target supports unaligned packed fields" }
func delta(i: usize) -> u64 { unsafe { return u64(TABLE[i].delta) } }
func step(i: usize) needs { accum } { accum.apply(delta(i % 4usize)) }
func invoke(f: closure(usize), i: usize) { f(i) }
func many(n: usize) needs { accum } {
    if n == 0usize { return }
    invoke(|j: usize| { step(j) }, n)
    many(n - 1usize)
}
func worker(base: u64) -> u64 {
    counter := Counter { base: base }
    provide { accum = counter } { many(64usize) }
    return total
}
func pair(n: u64) -> Result[u64, SpawnErr] {
    a := thread.spawn(worker, n)?
    b := thread.spawn(worker, n + 1u64)?
    return Ok(a.join() + b.join())
}
func main() {
    total = 999u64
    sum := 0u64
    for k in 0u64..64u64 {
        match pair(k * 2u64) {
            Ok(n) => { sum = sum + n }
            Err(e) => { trap() }
        }
    }
    print_u64(sum); println(); print_u64(total); println()
}`, "thread_local"},
			{"capability implicit closure", `interface Source { func read(view self) -> u64 }
struct A { n: u64 }
struct B { n: u64 }
impl Source for A { func read(view self) -> u64 { return self.n } }
impl Source for B { func read(view self) -> u64 { return self.n + 1u64 } }
capability source: Source
func read() -> u64 needs { source } { return source.read() }
func invoke(f: closure() -> u64) -> u64 { return f() }
func run[T: Copy](v: T) -> u64 needs { source } {
    return invoke(|| { return invoke(|| { return read() }) })
}
func main() {
    provide { source = A { n: 4u64 } } { print_u64(run(1u64)) }
    provide { source = B { n: 4u64 } } { print_u64(run(1u64)) }
}`, "call"},
			{"capability temporary", `interface Source { func read(view self) -> u64 }
struct Meter { n: u64 }
impl Meter { destructor(edit self) { print_str("D") } }
impl Source for Meter { func read(view self) -> u64 { return self.n } }
capability source: Source
func make() -> Meter { print_str("M"); return Meter { n: 8u64 } }
func read() -> u64 needs { source } { return source.read() }
func run() -> u64 {
    provide { source = make() } {
        print_u64(read())
        return read()
    }
}
func main() { print_u64(run()) }`, "call"},
			{"capability indexed", `interface Counter { func bump(edit self) -> u64 }
struct Count { n: u64 }
impl Counter for Count {
    func bump(edit self) -> u64 { self.n = self.n + 1u64; return self.n }
}
capability count: edit Counter
func inc() -> u64 needs { count } { return count.bump() }
func choose(i: usize) -> usize { print_str("P"); return i }
func main() {
    xs := [Count { n: 0u64 }, Count { n: 8u64 }]
    i := 0usize
    provide { count = xs[choose(i)] } {}
    provide { count = xs[choose(i)] } {
        print_u64(inc())
        i = 1usize
        print_u64(count.bump())
        print_u64(inc())
    }
    print_u64(xs[0usize].n)
    print_u64(xs[1usize].n)
}`, "call"},
			{"capability field", `interface Counter { func bump(edit self) -> u64 }
struct Count { n: u64 }
impl Counter for Count {
    func bump(edit self) -> u64 { self.n = self.n + 1u64; return self.n }
}
struct Pair { left: Count; right: Count }
capability count: edit Counter
func inc() -> u64 needs { count } { return count.bump() }
func main() {
    p := Pair { left: Count { n: 5u64 }, right: Count { n: 0u64 } }
    provide { count = p.left } {
        print_u64(inc())
        provide { count = p.right } { print_u64(inc()) }
        print_u64(inc())
    }
    print_u64(p.left.n)
    print_u64(p.right.n)
}`, "call"},
			{"capability imported", `import "lib"
struct Env { clock: lib.ClockImpl }
func main() {
    env := Env { clock: lib.ClockImpl { N: 4u64 } }
    provide { lib.Timer = env.clock } {
        print_u64(lib.Read())
        print_u64(lib.Timer.Now())
    }
    provide { lib.Timer = lib.ClockImpl { N: 9u64 } } {
        print_u64(lib.Read())
        print_u64(lib.Timer.Now())
    }
}`, "call"},
			{"constant imported bytes", `import "lib"
const Message: view[]u8 = Alias
const Alias: view[]u8 = lib.Message
const Empty: view[]u8 = ""
func main() {
    print_str(Message[1usize:])
    print_u64(u64(len(Empty)))
    print_u64(u64(Alias[0usize]))
}`, "bytes"},
			{"constant single rounding", `const F: [5]f32 = [0.1f32, -0.0f32, -5.75f32, 0.0000000000000000000000000000000000000001f32, 16777217.0f32]
func main() {
    print_bool(F[0usize] == 0.1f32)
    print_bool(1.0f32 / F[1usize] < 0.0f32)
    print_bool(F[2usize] == -5.75f32)
    print_bool(F[3usize] > 0.0f32)
    print_bool(F[4usize] == 16777216.0f32)
}`, "address @table."},
			{"constant per use", `thread_local count: u64 = 0u64
func tick() -> u64 { count = count + 1u64; return count }
const CALLS: [2]u64 = [tick(), tick()]
func main() {
    print_u64(CALLS[0usize])
    print_u64(CALLS[1usize])
    print_u64(count)
}`, "call @demo.const.CALLS("},
			{"constant imported projection", `import "lib"
const PICK: u32 = lib.Data[1usize]
func main() { print_u64(u64(PICK)); print_u64(u64(lib.Data[0usize])) }`, "const 13"},
			{"constant imported call", `import "lib"
func main() { print_u64(u64(lib.Computed[0usize])) }`, "call @lib.const.Computed("},
			{"thread local aggregate", `struct Data { xs: [2]u64; n: usize }
thread_local data: Data = zero()
thread_local ratio: f32 = -0.1f32
func main() {
    data.xs[1usize] = 9u64
    data.n = 1usize
    print_u64(data.xs[data.n])
    print_bool(ratio == -0.1f32)
    prior := take(data)
    print_u64(prior.xs[prior.n])
    print_u64(data.xs[1usize])
}`, "thread_local"},
			{"packed nested", `struct Inner { value: u64 }
struct Wire packed { tag: u8; inner: Inner; xs: [2]u64 }
func plus(x: edit[u64]) { x = x + 1u64 }
func sum(xs: view[]u64) -> u64 { return xs[0usize] + xs[1usize] }
contract { requires "read and update packed fields" }
func main() {
    var w: Wire = zero()
    unsafe {
        w.inner.value = 8u64
        plus(w.inner.value)
        w.xs[0usize] = 2u64
        w.xs[1usize] = 3u64
        print_u64(w.inner.value)
        print_u64(sum(w.xs[0usize:2usize]))
        print_u64(u64(size_of[Wire]()))
        print_u64(u64(align_of[Wire]()))
    }
}`, "size_of"},
			{"packed owner", `struct Token { id: u64 }
impl Token { destructor(edit self) { print_u64(self.id) } }
struct Inner { box: Box[Token]; values: Vec[u64] }
struct Wire packed { tag: u8; item: Inner; last: Option[Box[Token]] }
func token(n: u64) -> Box[Token] { return Box[Token].new(Token { id: n }) }
func add(v: edit[Vec[u64]]) {
    v.reserve(3usize)
    v.push(8u64)
    v.push(9u64)
    print_u64(v.get(0usize))
    match v.pop() { Some(x) => print_u64(x); None => trap() }
}
contract { requires "packed fields may be unaligned" }
func main() {
    w := Wire { tag: 1u8, item: Inner { box: token(2u64), values: Vec[u64].new() }, last: Some(token(3u64)) }
    unsafe {
        print_u64(w.item.box.get().id)
        add(w.item.values)
        w.item.box = token(4u64)
        print_u64(u64(w.item.values.len()))
        print_u64(w.item.box.get().id)
    }
    print_str("|")
}`, "vec.reserve"},
			{"packed boxed atomic", `struct Wire packed { tag: u8; cell: Box[Atomic[u32]] }
contract { invariant "the box owns a separately aligned cell" }
func main() {
    p := Wire { tag: 1u8, cell: Box[Atomic[u32]].new(Atomic[u32].new(11u32)) }
    unsafe {
        old := p.cell.get().fetch_add(31u32, seq_cst)
        print_u64(u64(old))
        print_u64(u64(p.cell.get().load(relaxed)))
    }
}`, "atomic.add"},
			{"packed handles", `struct Cell { value: u64 }
impl Cell { destructor(edit self) { print_u64(self.value) } }
struct Handles packed { tag: u8; a: Shared[Cell]; b: Mutex[u64] }
contract { requires "packed fields may be unaligned" }
func main() {
    h := Handles { tag: 1u8, a: Shared[Cell].new(Cell { value: 7u64 }), b: Mutex[u64].new(6u64) }
    unsafe {
        s := h.a.clone()
        with x := h.b.lock() { x = x + s.get().value }
        with x := h.b.lock() { print_u64(x) }
        print_u64(u64(size_of[Handles]()))
    }
    print_str("|")
}`, "shared.clone"},
			{"packed copy", `struct Batch[T] packed { tag: u8; items: Vec[T]; id: Box[u64] }
contract { requires "packed fields may be unaligned" }
func main() {
    a := Batch[u64] { tag: 7u8, items: Vec[u64].new(), id: Box[u64].new(1u64) }
    unsafe {
        a.items.push(6u64)
        b := copy(a)
        with x := b.id.at() { x = 2u64 }
        b.items.resize(5usize, 9u64)
        b.items.remove_prefix(1usize)
        print_u64(a.items.get(0usize))
        print_u64(b.items.get(0usize))
        print_u64(a.id.get())
        print_u64(b.id.get())
        print_u64(u64(size_of[Batch[u64]]()))
        print_u64(u64(align_of[Batch[u64]]()))
    }
}`, "vec.resize"},
			{"callback pair", `struct Columns { a: Vec[u64]; b: Vec[u64] }
contract { invariant "the two vectors have independent storage and at least one item" }
func split(p: edit[Columns]) -> (view[u64], edit[u64]) {
    unsafe { return ptr_view_edit(p.a.ptr_at(0usize), p.b.ptr_at(0usize)) }
}
func update(p: edit[Columns], get: func(edit[Columns]) -> (view[u64], edit[u64])) {
    with x,y := get(p) { y = y + x }
}
func main() {
    p := Columns { a: Vec[u64].new(), b: Vec[u64].new() }
    p.a.push(12u64)
    p.b.push(30u64)
    update(p, split)
    print_u64(p.b.get(0usize))
}`, "access.part"},
			{"callback slice pair", `func consume(f: func(edit[[4]u8]) -> (view[]u8, edit[]u8), xs: edit[[4]u8]) {
    with left, right := f(xs) {
        right[0usize] = left[0usize]
        print_u64(u64(len(right)))
    }
}
func forward(f: func(edit[[4]u8]) -> (view[]u8, edit[]u8), xs: edit[[4]u8]) -> view[]u8 {
    with left, right := f(xs) { return left }
}
contract { invariant "disjoint slices" }
func split(xs: edit[[4]u8]) -> (view[]u8, edit[]u8) { unsafe { trap() } }
func main() {
    xs := [65u8,66u8,67u8,68u8]
    consume(split, xs)
    print_str(xs[:])
    with v := forward(split, xs) { print_str(v) }
}`, "access.part"},
			{"packed constant", `struct Pair[T] packed { tag: u8; value: T }
const P: Pair[u32] = Pair[u32] { value: 17u32, tag: 3u8 }
contract { requires "access packed data" }
func main() {
    p := P
    unsafe {
        old := replace(p.value, 21u32)
        print_u64(u64(old))
        print_u64(u64(p.value))
        print_bool(p == P)
    }
}`, "address @table."},
			{"overflow", "func main() -> i32 { return mul(65536, 65536) }\nfunc mul(a: i32, b: i32) -> i32 { return a * b }", "checked.smul"},
			{"underflow", "func main() { x := 0u64; print_u64(x - 1) }", "checked.usub"},
			{"negation", "func main() -> i32 { x := -2147483648i32; return -x }", "checked.ssub"},
			{"explicit", "func main() { trap() }", "trap explicit"},
			{"grouped trap", "func main() -> i32 { ((trap())) }", "trap explicit"},
			{"grouped trap kind", "func main() -> i32 { (trap_kind(overflow)) }", "trap "},
			{"skipped trap", "func fail() -> bool { trap() }\nfunc main() { print_bool(false && fail()); print_bool(true || fail()) }", "trap explicit"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if hermeticSource([]byte(tc.src)) {
					slots.parallel(t)
				}
				dir := t.TempDir()
				path := filepath.Join(dir, "main.kern")
				write(t, path, "module demo\n"+tc.src+"\n")
				write(t, filepath.Join(dir, "kern.mod"), "{\"entry\":\"main.kern\"}\n")
				if tc.name == "capability imported" {
					write(t, filepath.Join(dir, "lib", "clock.kern"), `module lib
interface Clock { func Now(view self) -> u64 }
struct ClockImpl { N: u64 }
impl Clock for ClockImpl { func Now(view self) -> u64 { return self.N } }
capability Timer: Clock
func Read() -> u64 needs { Timer } { return Timer.Now() }
`)
				}
				if strings.HasPrefix(tc.name, "constant imported") {
					write(t, filepath.Join(dir, "lib", "tables.kern"), "module lib\nconst Message: view[]u8 = \"Abcd\"\nconst Data: [2]u32 = [Mask,13u32]\nconst Computed: [1]u32 = [add()]\nfunc add() -> u32 { return Data[1usize] + 2u32 }\n")
				}
				write(t, filepath.Join(dir, "lib", "math.kern"), "module lib\nconst Mask: u32 = 7u32\nfunc Double(x: i32) -> i32 { return x + x }\nfunc Identity[T: Copy](x: T) -> T { return x }\n")
				pr := project.Load(dir, []string{path})
				if len(pr.Diags) != 0 {
					t.Fatal(pr.Diags)
				}
				prog := resolve.Resolve(pr.Files)
				if len(prog.Diags) > 0 {
					t.Fatal(render(prog.Diags))
				}
				if ds := check.Check(prog); len(ds) > 0 {
					t.Fatal(ds)
				}
				mod, ds := lower.Lower(prog)
				if len(ds) > 0 {
					t.Fatal(ds)
				}
				if err := opt.Run(mod, opt.Options{}); err != nil {
					t.Fatal(err)
				}
				var out, diag bytes.Buffer
				it := interp.New(mod, path, &out, &diag)
				it.TestHooks = tc.name == "worker failed spawn order"
				status := it.Run()
				if strings.HasPrefix(tc.name, "proof ") {
					var rec trapRecord
					if err := json.Unmarshal(diag.Bytes(), &rec); err != nil || status != 134 || rec.Trap.Kind != "bounds" {
						t.Fatalf("expected a bounds trap, got exit %d: %s", status, diag.String())
					}
					if tc.name == "proof later iteration" && out.String() != "7" {
						t.Fatalf("expected exactly one successful read, got %q", out.String())
					}
				}
				if strings.HasPrefix(tc.name, "grouped trap") {
					call, kind := "trap()", "explicit"
					if tc.name == "grouped trap kind" {
						call, kind = "trap_kind(overflow)", "overflow"
					}
					start := len("module demo\n") + strings.Index(tc.src, call)
					var rec trapRecord
					if err := json.Unmarshal(diag.Bytes(), &rec); err != nil || status != 134 ||
						rec.Trap.Kind != kind || rec.Trap.Span.Start != start || rec.Trap.Span.End != start+len(call) {
						t.Fatalf("expected %s trap at %d..%d, got exit %d: %s", kind, start, start+len(call), status, diag.String())
					}
				}
				if want, ok := map[string]string{
					"out paired":                   "21ES12",
					"out scope exit":               "21E|251E|R21E|R1243|",
					"worker failed spawn order":    "12!34!",
					"worker move result":           "122",
					"callback view":                "42",
					"callback edit":                "7",
					"callback slice":               "ello",
					"callback generic field":       "42",
					"callback borrowed box":        "4242",
					"closure shared slice":         "42",
					"direct release accessor":      "12",
					"worker callback":              "42",
					"worker unit value":            "done",
					"closure nested slices":        "99",
					"closure generic":              "42true",
					"closure owned argument":       "52!",
					"grouped local stores":         "123!4",
					"closure restored capture":     "12!3",
					"closure shadow and loop":      "38",
					"closure stack":                "49995000",
					"release pair":                 "8!.",
					"release temporary":            "7CD.",
					"release later argument error": "C59",
					"copy box":                     "47",
					"copy vectors":                 "15",
					"copy shared":                  "8!",
					"copy resize boxes":            "797",
					"copy generic record":          "26!!",
					"copy borrowed box":            "7",
					"copy owned array":             "132321",
					"copy owned option":            "121",
					"copy option array":            "845",
					"copy generic union":           "953E",
					"copy nested arrays":           "3276",
					"copy string array":            "tinytiny!26abcdefghijklmnopqrstuvwxyz?",
					"copy temporary":               "M4.8",
					"constant forward projections": "745",
					"constant zero projection":     "00",
					"capability worker isolation":  "541952\n999\n",
					"capability implicit closure":  "45",
					"capability temporary":         "M8D8",
					"capability field":             "61771",
					"capability indexed":           "PP12338",
					"capability imported":          "4499",
					"constant single rounding":     "truetruetruetruetrue",
					"constant per use":             "144",
					"constant imported bytes":      "bcd065",
					"constant imported projection": "137",
					"constant imported call":       "15",
					"thread local aggregate":       "9true90",
					"packed nested":                "95251",
					"packed boxed atomic":          "1142",
					"packed owner":                 "289214|34",
					"packed handles":               "1317|7",
					"packed copy":                  "6912331",
					"callback pair":                "42",
					"packed constant":              "1721false",
					"take defaults":                "9N001",
					"worker early return":          "3!",
					"worker callback scopes":       "42\n",
					"atomic byte and fence":        "truetruefalse",
					"shared clone drops once":      "before77after",
					"mutex exits":                  "134",
					"mutex assignment":             "9",
					"mutex exchange":               "34",
					"literal loop exits":           "39597",
					"loop result":                  "42",
				}[tc.name]; ok && (status != 0 || out.String() != want) {
					t.Fatalf("interpreter output %q (exit %d), want %q", out.String(), status, want)
				}
				runtimeObj := obj
				if it.TestHooks {
					runtimeObj = filepath.Join(dir, "runtime_hooks.o")
					if log, err := exec.Command("clang", "-DKERN_TEST_HOOKS", "-c", "../runtime/hosted/src/kern_rt.c", "-o", runtimeObj).CombinedOutput(); err != nil {
						t.Fatalf("runtime hooks: %v: %s", err, log)
					}
				}
				if tc.name == "exit result" && status != 17 {
					t.Fatalf("expected exit(17), got %d", status)
				}
				if tc.name == "SIMD matrix" && status != 0 {
					t.Fatalf("SIMD matrix failed: %s %s", out.Bytes(), diag.Bytes())
				}
				if tc.name == "float cast single rounding" && (status != 0 || out.String() != "9223373136366403584\n-4611686568183201792\n") {
					t.Fatalf("expected direct rounding to f32, got %q (exit %d)", out.String(), status)
				}
				if tc.name == "output wildcard" && (status != 0 || out.String() != "7drop72") {
					t.Fatalf("expected a single drop on success and none on error, got %q (exit %d)", out.String(), status)
				}
				dump := emit(t, dir, "emit-ir", "")
				if !strings.HasPrefix(dump, "entry @demo.main\n") || !strings.Contains(dump, tc.want) || dump != emit(t, dir, "emit-ir", "", path) {
					t.Fatalf("unstable or incomplete IR: %s", dump)
				}
				if strings.HasPrefix(tc.name, "loop guard ") || strings.HasPrefix(tc.name, "proof loop ") {
					// With two calls the loop needs entry guards. Inlining a
					// single call proves the constant cursor safe and, for
					// shift(a, 3), proves the first read but not the write.
					debug, proven, checked := 1, 1, 1
					switch tc.name {
					case "loop guard constant cursor":
						checked = 0
					case "proof loop first fault", "proof loop second fault":
						debug, proven, checked = 2, 2, 2
					case "proof loop constant second fault":
						debug, proven, checked = 2, 3, 1
					case "proof loop effect", "proof loop growing path":
						proven = 0
					}
					release := emit(t, dir, "emit-ir", "", "--release", path)
					if strings.Contains(dump, "proven.checked.index") || strings.Count(dump, "= checked.index") != debug {
						t.Fatalf("expected %d runtime indices in debug: %s", debug, dump)
					}
					if strings.Count(release, "proven.checked.index") != proven || strings.Count(release, "= checked.index") != checked {
						t.Fatalf("expected %d proven and %d runtime indices: %s", proven, checked, release)
					}
				}
				if tc.name == "constant per use" && strings.Count(dump, "call @demo.const.CALLS(") != 2 {
					t.Fatal("expected one initializer call per use")
				}
				if tc.name == "constant forward projections" && strings.Contains(dump, "@demo.const.") {
					t.Fatal("a fully static initializer was evaluated at runtime")
				}
				if tc.name == "generic" {
					for _, sig := range []string{"id[i32]", "id[bool]", "Pair[i32].choose[bool]"} {
						if strings.Count(dump, "func @demo."+sig+"(") != 1 {
							t.Fatalf("expected exactly one specialization of %s: %s", sig, dump)
						}
					}
				}
				for _, level := range []string{"-O0", "-O2"} {
					args := []string{path}
					if level == "-O2" {
						args = []string{"--release", path}
					}
					llvm := emit(t, dir, "emit-llvm", "", args...)
					if strings.HasPrefix(tc.name, "packed ") && (!strings.Contains(llvm, " = type <{ ") || !strings.Contains(llvm, ", align 1")) {
						t.Fatal("expected packed LLVM type and unaligned access")
					}
					if tc.name == "packed boxed atomic" {
						if !strings.Contains(llvm, " seq_cst, align 4") || !strings.Contains(llvm, " monotonic, align 4") {
							t.Fatal("atomic payload lost its natural alignment behind a packed box")
						}
					}
					switch tc.name {
					case "packed owner", "packed copy", "packed handles", "packed boxed atomic":
						// Check LLVM itself. Both test CPUs tolerate many misaligned
						// loads even when the instruction falsely promises alignment.
						header := regexp.MustCompile(`(?:load|store) (?:ptr|i64|%t[0-9]+)[^,]*, ptr %(?:v[0-9]*|size(?:ptr[0-9]+)?|capaddr|p)(?:,|$)`)
						hits := 0
						for _, line := range strings.Split(llvm, "\n") {
							if header.MatchString(line) {
								hits++
								if !strings.Contains(line, ", align 1") {
									t.Fatalf("overstated alignment: %s", line)
								}
							}
						}
						if hits == 0 {
							t.Fatal("missing packed storage operations")
						}
					}
					if tc.name == "callback pair" && (strings.Count(dump, "access.part ") != 2 || !strings.Contains(llvm, "extractvalue")) {
						t.Fatal("expected one extraction per access")
					}
					if tc.name == "packed nested" {
						if level == "-O0" {
							if !strings.Contains(llvm, "load i64, ptr %s0, align 1") {
								t.Fatal("borrowed packed field lost its alignment in the callee")
							}
						} else {
							// After expansion both the read and write must use
							// the same unaligned field address in the caller.
							ok := false
							for _, m := range regexp.MustCompile(`load i64, ptr (%v[0-9]+), align 1`).FindAllStringSubmatch(llvm, -1) {
								if regexp.MustCompile(`store i64 %v[0-9]+, ptr ` + m[1] + `, align 1`).MatchString(llvm) {
									ok = true
								}
							}
							if !ok {
								t.Fatal("inlined packed field update lost its alignment")
							}
						}
					}
					if tc.name == "constant table" && strings.Count(llvm, " = private constant %t") != 1 {
						t.Fatal("expected one read-only aggregate table")
					}
					if tc.name == "thread local aggregate" && strings.Count(llvm, " = internal thread_local global ") != 2 {
						t.Fatal("expected two independent thread-local globals")
					}
					if tc.name == "atomic byte and fence" {
						for _, want := range []string{"store atomic i8", " release, align 1", "fence acquire", "cmpxchg ptr", " acq_rel acquire, align 1", "atomicrmw xchg ptr", " seq_cst, align 1", "load atomic i8", " monotonic, align 1"} {
							if !strings.Contains(llvm, want) {
								t.Fatalf("missing LLVM atomic operation or order %q", want)
							}
						}
					}
					if tc.name == "SIMD loop" && !strings.Contains(llvm, "add <8 x i32>") {
						t.Fatal("expected vector addition in loop")
					}
					if tc.name == "SIMD runtime shuffle" && !strings.Contains(llvm, "shufflevector <4 x float>") {
						t.Fatal("expected vector shuffle")
					}
					ll := filepath.Join(dir, "module.ll")
					write(t, ll, llvm)
					exe := filepath.Join(dir, "app")
					if log, err := exec.Command("clang", "-Wno-override-module", level, ll, runtimeObj, "-lpthread", "-lm", "-o", exe).CombinedOutput(); err != nil {
						t.Fatalf("clang: %v: %s\n%s", err, log, llvm)
					}
					nativeCompare(t, exe, nil, nil, out.Bytes(), diag.Bytes(), status)
					if tc.name == "callback slice pair" {
						// Kern has no tuple literal for two slice descriptors. Replace only
						// the trapping provider and exercise both compiled consumers.
						write(t, ll, supplySlicePair(t, llvm))
						if log, err := exec.Command("clang", "-Wno-override-module", level, ll, runtimeObj, "-lpthread", "-lm", "-o", exe).CombinedOutput(); err != nil {
							t.Fatalf("slice pair: %v: %s", err, log)
						}
						nativeCompare(t, exe, nil, nil, []byte("3AACDA"), nil, 0)
					}
					if tc.name == "closure stack" {
						stderr, code := runReport(t, exe, "KERN_ALLOC_REPORT=1")
						r := parseReport(t, stderr).Alloc
						if code != 0 || r.Total != 0 || r.LiveBytes != 0 {
							t.Fatalf("exit %d, expected no closure allocations, got %+v", code, r)
						}
					}
					if tc.name == "packed handles" || tc.name == "callback pair" || tc.name == "literal loop exits" || tc.name == "copy vectors" || tc.name == "copy shared" || tc.name == "take defaults" || tc.name == "release pair" || strings.HasPrefix(tc.name, "mutex ") || tc.name == "shared clone drops once" || tc.name == "capability worker isolation" || tc.name == "worker callback" || tc.name == "worker move result" || tc.name == "worker unit value" || tc.name == "raw reallocate" || tc.name == "raw copy overlap" || tc.name == "raw union storage" ||
						tc.name == "worker callback scopes" || tc.name == "recursive vector" || tc.name == "string promotion" || tc.name == "copy string array" || tc.name == "vector growth" || tc.name == "vector capacity" || strings.Contains(tc.src, "Box[") || strings.Contains(tc.src, "Box.new(") {
						stderr, code := runReport(t, exe, "KERN_ALLOC_REPORT=1")
						r := parseReport(t, stderr).Alloc
						if code != 0 || r.Total == 0 || r.Live != 0 || r.LiveBytes != 0 {
							t.Fatalf("exit %d, expected balanced allocations, got %+v", code, r)
						}
						if tc.name == "box early exits" && (r.Total != 400 || r.PeakBytes != 48) {
							t.Fatalf("expected one batch and three payloads at peak, got %+v", r)
						}
						if tc.name == "box loop" && (r.Total != 1000 || r.PeakBytes != 8) {
							t.Fatalf("expected one live u64 per iteration, got %+v", r)
						}
					}
				}
			})
		}
	})
}

// The test entry point ignores main and discovers tests in each reachable
// project module once. A failed expectation must retain its source location.
// supplySlicePair splits a four-byte array after its first element. Different
// lengths let the test catch both swapped descriptors and incorrect forwarding.
func supplySlicePair(t *testing.T, llvm string) string {
	t.Helper()
	// Attributes and the function-location prefix precede the opening brace.
	provider := regexp.MustCompile(`(?ms)^define internal (%t[0-9]+) @f\.[0-9]+\(ptr (%s[0-9]+)\)[^\n]* \{\n(.*?)^\}`)
	m := provider.FindAllStringSubmatch(llvm, -1)
	if len(m) != 1 || !strings.Contains(m[0][3], "@kern_trap(") {
		t.Fatal("missing unique trapping slice provider")
	}
	body := fmt.Sprintf(`entry:
  %%tail = getelementptr i8, ptr %[2]s, i64 1
  %%a = insertvalue %[1]s poison, ptr %[2]s, 0, 0
  %%b = insertvalue %[1]s %%a, i64 1, 0, 1
  %%c = insertvalue %[1]s %%b, ptr %%tail, 1, 0
  %%d = insertvalue %[1]s %%c, i64 3, 1, 1
  ret %[1]s %%d
`, m[0][1], m[0][2])
	return strings.Replace(llvm, m[0][0], strings.Replace(m[0][0], m[0][3], body, 1), 1)
}

func TestSelfhostTestDriver(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := frontBinary(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("kern.mod", "{\"entry\":\"main.kern\"}\n")
	write("main.kern", "module app\nimport \"lib\"\nfunc main() { trap() }\nfunc test_ignore() { trap() }\n")
	write("lib/x.kern", "module lib\nfunc Value() -> i32 { return 42i32 }\n")
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	emit := func(reject string) {
		t.Helper()
		cmd := exec.Command(bin, "emit-tests", "--std", std)
		cmd.Dir = dir
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		if reject != "" {
			if err == nil || out.Len() != 0 || !strings.Contains(diag.String(), reject) {
				t.Fatalf("expected %s, got %v %s", reject, err, diag.String())
			}
			return
		}
		if err != nil {
			t.Fatalf("emit-tests failed: %v %s", err, diag.String())
		}
		write("tests.ll", out.String())
	}
	emit("IR_TEST no test functions")
	for _, body := range []string{"", " {}"} {
		write("main_test.kern", "module app\nextern \"C\" func test_external()"+body+"\n")
		emit("IR_TEST test requires a Kern function body")
	}
	write("main_test.kern", "module app\nfunc test_value(x: i32) {}\n")
	emit("IR_TEST expected a non-generic test")
	write("main_test.kern", "module app\nfunc test_value() { expect(lib.Value() == 42i32) }\n")
	write("lib/x_test.kern", "module lib\nfunc test_value() { expect(Value() == 42i32) }\n")
	exe := filepath.Join(dir, "tests")
	build := func() {
		t.Helper()
		emit("")
		if log, err := exec.Command("clang", "-Wno-override-module", "-O0", filepath.Join(dir, "tests.ll"), "../runtime/hosted/src/kern_rt.c", "../selfhost/test_runner.c", "-lpthread", "-lm", "-o", exe).CombinedOutput(); err != nil {
			t.Fatalf("clang: %v: %s", err, log)
		}
	}
	build()
	nativeCompare(t, exe, nil, nil, []byte("PASS app.test_value\nPASS lib.test_value\n"), nil, 0)
	const src = "module app\nfunc test_value() { expect(false) }\n"
	write("main_test.kern", src)
	build()
	start := strings.Index(src, "expect(false)")
	want := fmt.Sprintf("{\"trap\":{\"kind\":\"explicit\",\"file\":%q,\"span\":{\"start\":%d,\"end\":%d}}}", filepath.Join(dir, "main_test.kern"), start, start+len("expect(false)"))
	nativeCompare(t, exe, nil, nil, nil, []byte(want), 134)

	for _, decl := range []string{
		"//! expect: trap unknown\nfunc test_bad() {}",
		"//! expect: return\n//! expect: trap bounds\nfunc test_bad() {}",
		"//! expect: return\nfunc helper() {}",
	} {
		write("main_test.kern", "module app\n"+decl+"\n")
		emit("TEST_DIRECTIVE")
	}
	for _, directive := range []string{"prop: cases=4", "det_sched: runs=2"} {
		write("main_test.kern", "module app\n//! "+directive+"\nfunc test_bad() {}\n")
		emit("IR_TEST")
	}

	// A real trap must be isolated. The next test must still run. Cover
	// attached comments, CRLF, blank lines, and two independent children.
	write("main_test.kern", "module app\r\n  //! expect: trap\texplicit\r\n// comment\r\nfunc test_first() { trap() }\r\n"+
		"//! expect: trap overflow\n\nfunc test_gap() {}\n//! expect: return\nfunc test_return() {}\n")
	write("lib/x_test.kern", "module lib\n//! expect: trap bounds\nfunc test_last() { trap_kind(bounds) }\n")
	build()
	nativeCompare(t, exe, nil, nil, []byte("PASS app.test_first\nPASS app.test_gap\nPASS app.test_return\nPASS lib.test_last\n"), nil, 0)

	for _, tc := range []struct{ body, got string }{
		{"trap()", "explicit"}, {"", "no trap report"}, {"exit(0i32)", "no trap report"},
	} {
		write("main_test.kern", "module app\n//! expect: trap bounds\nfunc test_mismatch() { "+tc.body+" }\n")
		build()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := exec.CommandContext(ctx, exe)
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		cancel()
		want := "FAIL app.test_mismatch expected trap bounds, got " + tc.got + "\n"
		if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || out.Len() != 0 || diag.String() != want {
			t.Fatalf("test body %q: got %v, stdout %q, stderr %q", tc.body, err, out.String(), diag.String())
		}
	}

	// Check every runtime kind by name against the actual ABI tag.
	var cases, passes strings.Builder
	cases.WriteString("module app\n")
	for _, kind := range []string{"bounds", "overflow", "div_zero", "shift", "conversion", "generation", "vacant", "identity", "disjoint", "oom", "stack", "explicit", "unreachable"} {
		fmt.Fprintf(&cases, "//! expect: trap %[1]s\nfunc test_%[1]s() { trap_kind(%[1]s) }\n", kind)
		fmt.Fprintf(&passes, "PASS app.test_%s\n", kind)
	}
	write("main_test.kern", cases.String())
	build()
	passes.WriteString("PASS lib.test_last\n")
	nativeCompare(t, exe, nil, nil, []byte(passes.String()), nil, 0)

}

// Keep all shapes in one module. Signed and unsigned lanes with the same
// width must share a reduction declaration. Each lane has a known answer
// independent of the interpreter, including the runtime shuffle index.
func simdMatrix() string {
	var src, main strings.Builder
	main.WriteString("func main() {\n")
	for _, ty := range strings.Fields("u8 i8 u16 i16 u32 i32 u64 i64 usize isize f32 f64") {
		suffix := ty
		floating := ty[0] == 'f'
		if floating {
			suffix = ".0" + ty
		}
		for _, n := range []int{2, 4, 8, 16} {
			name := fmt.Sprintf("check_%s_%d", ty, n)
			fmt.Fprintf(&main, "    %s(%du32)\n", name, 2*n-1)
			fmt.Fprintf(&src, "func %s(i: u32) {\n", name)
			// Alternating small values make each result exact, even for i8.
			vector := func(even, odd int) string {
				lanes := make([]string, n)
				for i := range lanes {
					lanes[i] = fmt.Sprintf("%d%s", []int{even, odd}[i%2], suffix)
				}
				return "[" + strings.Join(lanes, ",") + "]"
			}
			fmt.Fprintf(&src, "    a := %s\n    b := %s\n", vector(5, 6), vector(3, 2))
			check := func(expr, want string) {
				fmt.Fprintf(&src, "    if %s != %s { print_str(%q); trap() }\n", expr, want, name+" "+expr)
			}
			check("simd_add(a,b)", vector(8, 8))
			check("simd_sub(a,b)", vector(2, 4))
			check("simd_mul(a,b)", vector(15, 12))
			if !floating {
				check("simd_and(a,b)", vector(1, 2))
				check("simd_or(a,b)", vector(7, 6))
				check("simd_xor(a,b)", vector(6, 4))
			}
			indices := strings.TrimSuffix(strings.Repeat("i,0u32,", n/2), ",")
			check("simd_shuffle(a,b,["+indices+"])", vector(2, 5))
			check("simd_reduce_add(a)", fmt.Sprintf("%d%s", 11*n/2, suffix))
			src.WriteString("}\n")
		}
	}
	return src.String() + main.String() + "}\n"
}
