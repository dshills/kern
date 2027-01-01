package tests

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Count real compiler and linker jobs independently of the driver's counters.
// The wrapper also lets a test fail just the final link after compiling an edit.
func objectSession(t *testing.T, dir string, extra ...string) func(string, bool, int, int, int) {
	t.Helper()
	compiler := frontBinary(t)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	logPath := filepath.Join(tools, "jobs")
	wrapper := `#!/bin/sh
kind=link
for arg in "$@"; do
    case "$arg" in
        *.ll) kind=ir ;;
        *.c) kind=support ;;
    esac
done
echo "$kind" >> "$JOBS_LOG"
if [ "$kind" = ir ] && [ -f fail-ir ]; then exit 1; fi
if [ "$kind" = link ] && [ -f fail-link ]; then exit 1; fi
if [ "$kind" = link ] && [ -f edit-header ]; then echo >> private/runtime/hosted/src/kern_rt.h; fi
exec "$REAL_CLANG" "$@"
`
	if err := os.WriteFile(filepath.Join(tools, "clang"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, compiler, append([]string{"dev", "--stdio", "-o", "product"}, extra...)...)
	cmd.Dir = dir
	// These assertions count Clang jobs through the wrapper above. The
	// optional workers bypass it and have separate coverage.
	cmd.Env = append(os.Environ(), "KERN_LLVM_WORKER=", "KERN_DEV_LINKER=",
		"KERN_ROOT="+root, "PATH="+tools+":"+os.Getenv("PATH"), "JOBS_LOG="+logPath, "REAL_CLANG="+clang, "TMPDIR="+dir)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := in.Close(); err != nil {
			t.Error(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
		if files, _ := filepath.Glob(filepath.Join(dir, "kern-dev-*")); len(files) > 0 {
			t.Errorf("left %v", files)
		}
	})
	lines := bufio.NewReader(out)
	return func(action string, ok bool, units, hits, supportHits int) {
		t.Helper()
		if err := os.WriteFile(logPath, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintln(in, action); err != nil {
			t.Fatal(err)
		}
		line, err := lines.ReadBytes('\n')
		var r struct {
			OK     bool
			Result struct {
				Objects *struct {
					Units, Hits int
					Support     int `json:"support_units"`
					SupportHits int `json:"support_hits"`
				}
				Reused bool `json:"binary_reused"`
				Tests  struct{ Pass int }
				Run    struct{ Stdout string }
			}
		}
		if err != nil || json.Unmarshal(line, &r) != nil || r.OK != ok {
			t.Fatalf("%s %v %.460s", action, err, line)
		}
		if !ok && (!strings.Contains(string(line), "BUILD_LINK") || r.Result.Objects != nil) {
			t.Fatalf("expected failed link, got %.460s", line)
		}
		jobs, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		support := 1
		if action == "test" {
			support = 2
		}
		if units == 0 {
			if len(jobs) != 0 || r.Result.Objects != nil || !r.Result.Reused {
				t.Fatalf("expected no compiler jobs, got %q %.320s", jobs, line)
			}
		} else {
			stats := r.Result.Objects
			if ok && (stats == nil || stats.Units != units || stats.Hits != hits || stats.Support != support || stats.SupportHits != supportHits) {
				t.Fatalf("want %d units, %d hits, %d support hits, got %.430s", units, hits, supportHits, line)
			}
			// Compilation order is unconstrained. Only the link must come last.
			log := string(jobs)
			if _, err := os.Stat(filepath.Join(dir, "fail-ir")); os.IsNotExist(err) {
				if !strings.HasSuffix(log, "link\n") {
					t.Fatalf("missing final link in %q", log)
				}
				log = strings.TrimSuffix(log, "link\n")
			}
			if strings.Count(log, "support\n") != support-supportHits || strings.Count(log, "ir\n") != units-hits ||
				strings.Count(log, "\n") != support-supportHits+units-hits {
				t.Fatalf("want %d support and %d IR jobs, got %q", support-supportHits, units-hits, jobs)
			}
		}
		if ok && action == "test" && r.Result.Tests.Pass != 3 {
			t.Fatal(string(line))
		}
		if ok && action == "run" && r.Result.Run.Stdout != "42" {
			t.Fatal(string(line))
		}
	}
}

func TestSelfhostDevObjects(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	var padding strings.Builder
	for i := 0; i < 34; i++ {
		fmt.Fprintf(&padding, "func spare%d() {}\n", i)
	}
	src := `module app
thread_local count: u64 = 39u64
const values: [2]u64 = [1u64, 2u64]
func tick() { count = count + values[0usize] }
func read() -> u64 { return count + values[1usize] }
func call(f: closure(u64) -> u64) -> u64 { return f(0u64) }
func answer() -> u64 { tick(); x := read(); return call(|v| x + v) }
func main(){ print_u64(answer()) }
` + padding.String()
	write("app.kern", src)
	write("app_test.kern", `module app
func test_answer(){ expect(answer()==42u64) }
//! prop: cases=3
func test_prop(x:u16){ expect(answer()==42u64) }
//! expect: trap bounds
func test_bounds(){ print_u64(values[usize(answer())]) }
`)
	dev := objectSession(t, dir)
	dev("run", true, 2, 0, 0)
	dev("test", true, 2, 0, 0)
	dev("build", true, 0, 0, 0)
	dev("test", true, 0, 0, 0)
	// This edit changes only the initializer in the primary unit.
	edited := strings.Replace(src, "39u64", "38u64", 1)
	write("app.kern", edited)
	write("fail-ir", "")
	dev("build", false, 2, 1, 1)
	write("app.kern", src)
	dev("run", true, 0, 0, 0)
	if err := os.Remove(filepath.Join(dir, "fail-ir")); err != nil {
		t.Fatal(err)
	}
	write("app.kern", edited)
	write("fail-link", "")
	dev("build", false, 2, 1, 1)
	product := filepath.Join(dir, "product")
	if b, err := exec.Command(product).Output(); err != nil || string(b) != "42" {
		t.Fatal(string(b), err)
	}
	// A failed edit must leave the last successful binary available.
	// Keep the failing linker in place while restoring the original inputs.
	write("app.kern", src)
	dev("run", true, 0, 0, 0)
	write("app.kern", edited)
	if err := os.Remove(filepath.Join(dir, "fail-link")); err != nil {
		t.Fatal(err)
	}
	dev("build", true, 2, 1, 1)
	if b, err := exec.Command(product).Output(); err != nil || string(b) != "41" {
		t.Fatal(string(b), err)
	}
	write("app.kern", src)
	dev("run", true, 2, 1, 1)
	// Restore the original layout and edit a same-width expression.
	write("app.kern", strings.Replace(src, "return count + values", "return count - values", 1))
	dev("build", true, 2, 1, 1)
	if b, err := exec.Command(product).Output(); err != nil || string(b) != "38" {
		t.Fatal(string(b), err)
	}
	write("app.kern", src)
	dev("run", true, 2, 1, 1)
	dev("test", true, 0, 0, 0)
	// The test runner is separately cached and a source edit that
	// emits byte-identical LLVM should not run any compilation job.
	write("app.kern", strings.Replace(src, "func spare0()", "func spareX()", 1))
	dev("test", true, 0, 0, 0)
	write("app.kern", src)
	dev("test", true, 0, 0, 0)
	write("kern.mod", `{"entry":"app.kern","opt":"release"}`)
	dev("run", true, 1, 0, 0)
	write("app.kern", strings.Replace(src, "39u64", "38u64", 1))
	dev("build", true, 1, 0, 1)
}

func privateRuntime(t *testing.T, dir string, write func(string, string)) (string, string, string) {
	t.Helper()
	root := filepath.Join(dir, "private")
	runtime := filepath.Join(root, "runtime", "hosted", "src")
	if err := os.MkdirAll(runtime, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(runtime, os.DirFS("../runtime/hosted/src")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "selfhost"), 0700); err != nil {
		t.Fatal(err)
	}
	helper, err := os.ReadFile("../selfhost/test_runner.c")
	if err != nil {
		t.Fatal(err)
	}
	write("private/selfhost/test_runner.c", string(helper))
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	return root, std, string(helper)
}

func TestSelfhostDevObjectsRuntime(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	root, std, helper := privateRuntime(t, dir, write)
	write("a_test.kern", "module app\nfunc test_a() {}\nfunc test_b() {}\nfunc test_c() {}\n")
	dev := objectSession(t, dir, "--root", root, "--std", std, "a_test.kern")
	dev("test", true, 1, 0, 0)
	write("private/selfhost/test_runner.c", helper+"\n")
	dev("test", true, 1, 1, 0)
	// An edit during the final clang invocation must invalidate the
	// candidate and leave the previous generation intact.
	write("a_test.kern", "module app\nfunc test_a() {expect(true)}\nfunc test_b() {}\nfunc test_c() {}\n")
	write("edit-header", "")
	dev("test", false, 1, 0, 2)
	if err := os.Remove(filepath.Join(dir, "edit-header")); err != nil {
		t.Fatal(err)
	}
	dev("test", true, 1, 0, 0)
	dev("test", true, 0, 0, 0)
}

// A binary hit can follow a source edit. Observe a different verdict via
// an external file so a cached test result cannot masquerade as a rerun.
func TestSelfhostDevRevertedInputs(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const src = `module app
import "std/io"
func test_ready() { expect(io.exists("ready")) }
`
	write("a_test.kern", src+"// original\n")
	session := nativeDev(t, dir, "--stdio", "a_test.kern")
	if r := session("test"); r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Fail != 1 || r.Result.Reused {
		t.Fatalf("expected initial failure, got %+v", r.Result)
	}
	write("a_test.kern", src+"func broken() -> bool { return 1u64 }\n")
	if r := session("test"); r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "TYPE_MISMATCH" {
		t.Fatalf("invalid edit ran old tests: %+v", r)
	}
	write("a_test.kern", src+"// repaired\n")
	write("ready", "")
	if r := session("check"); !r.OK {
		t.Fatal(r.Diagnostics)
	}
	if r := session("test"); !r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Pass != 1 || !r.Result.Reused {
		t.Fatalf("expected a fresh pass from the previous executable, got %+v", r.Result)
	}
	// No emitted location can refer to this suffix. The executable is
	// reusable, but the test must still see the changed external input.
	if err := os.Remove(filepath.Join(dir, "ready")); err != nil {
		t.Fatal(err)
	}
	write("a_test.kern", src+"// longer trailing comment\n\n")
	if r := session("test"); r.OK || r.Result == nil || !r.Result.Reused || r.Result.Tests == nil || r.Result.Tests.Fail != 1 {
		t.Fatalf("expected a fresh failure from the reused executable, got %+v", r.Result)
	}
}

func TestSelfhostDevSourceLocations(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const prefix = "module app\n"
	const body = "func main() { trap() }\n"
	write("app.kern", prefix+body)
	session := nativeDev(t, dir, "--stdio", "--trim-paths", "app.kern")
	check := func(src string, line int, reuse bool) {
		t.Helper()
		write("app.kern", src)
		r := session("run")
		if r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Reused != reuse || r.Result.Run.Outcome != "trap" {
			t.Fatalf("unexpected run %+v diagnostics %+v", r.Result, r.Diagnostics)
		}
		trap := parseTrap(t, r.Result.Run.Stderr).Trap
		if trap.File != "app.kern" || trap.Line != line || trap.Span.Start != strings.Index(src, "trap()") {
			t.Fatalf("stale trap location %+v in %q", trap, src)
		}
	}
	check(prefix+body, 2, false)
	check(prefix+body+"// tail\n\n", 2, true)
	check(prefix+"\n"+body, 3, false)
	// Same byte offsets, different line table.
	check(prefix+" "+body, 2, false)
	check(prefix+" "+body+"\n", 2, true)
}

// Only the entry unit reads the TLS table. On ELF, a hidden declaration in
// the other unit used to create an undefined non-TLS symbol at -O0.
func TestSelfhostDevObjectsUnusedTLS(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	var src strings.Builder
	src.WriteString("module app\nthread_local value: u64 = 42u64\nfunc main(){ print_u64(value) }\n")
	for i := 0; i < 36; i++ {
		fmt.Fprintf(&src, "func spare%d() {}\n", i)
	}
	write("app.kern", src.String())
	dev := objectSession(t, dir)
	dev("run", true, 2, 0, 0)
	dev("run", true, 0, 0, 0)
}

// An equal-width source edit changes the LLVM signature and its caller,
// but leaves the file and location tables stable. Unrelated units should
// not inherit a changed declaration and lose their cached objects. The
// smallest functions share a unit with main, so answer must not be one.
func TestSelfhostDevObjectsSignature(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	var src strings.Builder
	src.WriteString(`module app
func main() { print_u64(u64(answer())) }
func answer() -> u32 { n := 40u32; return n + 2u32 }
`)
	for i := 0; i < 512; i++ {
		fmt.Fprintf(&src, "func spare%d() {}\n", i)
	}
	write("app.kern", src.String())
	dev := objectSession(t, dir)
	dev("run", true, 8, 0, 0)
	write("app.kern", strings.ReplaceAll(src.String(), "u32", "u16"))
	dev("run", true, 8, 6, 1)
}

func TestSelfhostDevDeadHelper(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	source := func(value, expr string) {
		write("app.kern", fmt.Sprintf(`module app
func main() { print_u64(%s) }
func apply(f: func() -> u64) -> u64 { return f() }
func helper() -> u64 { return %s }
`, expr, value))
	}
	run := func(value, expr, want string, reused bool) {
		t.Helper()
		source(value, expr)
		r := dev("run")
		if !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != want || r.Result.Reused != reused {
			t.Fatalf("%s %s: %+v %+v", value, expr, r.Result, r.Diagnostics)
		}
	}
	run("42u64", "1u64", "1", false)
	run("43u64", "1u64", "1", true)
	source("true", "1u64")
	r := dev("run")
	want := clean(2, &struct{}{}, "check", "app.kern")
	if r.OK || len(want) == 0 || !reflect.DeepEqual(r.Diagnostics, want) {
		t.Fatalf("invalid unused body: %+v, clean %+v", r.Diagnostics, want)
	}
	run("43u64", "apply(helper)", "43", false)
	run("44u64", "apply(helper)", "44", false)
	run("44u64", "1u64", "1", false)
	run("45u64", "1u64", "1", true)
}

// Keep the unused C caller and its argument helper linkable, but allow
// independent dead code to change without invalidating the executable.
func TestSelfhostDevDeadHelperWithImport(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	run := func(value, expr, want string, reused bool) {
		t.Helper()
		write("app.kern", fmt.Sprintf(`module app
extern "C" func abs(x: i32) -> i32
func argument() -> i32 { return -7i32 }
contract { requires "input fits in an absolute i32" }
func foreign_value() -> u64 { unsafe { return u64(abs(argument())) } }
func main() { print_u64(%s) }
func helper() -> u64 { return %s }
`, expr, value))
		r := dev("run")
		if !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != want || r.Result.Reused != reused {
			t.Fatalf("%s %s: %+v %+v", value, expr, r.Result, r.Diagnostics)
		}
	}
	run("42u64", "1u64", "1", false)
	run("43u64", "1u64", "1", true)
	run("43u64", "foreign_value() + helper()", "50", false)
	run("44u64", "foreign_value() + helper()", "51", false)
}

func TestSelfhostDevUnusedImportCaller(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("app.kern", `module app
extern "C" func kern_missing_dev_symbol()
contract { requires "a linked C implementation" }
func unused() { unsafe { kern_missing_dev_symbol() } }
func main() {}
`)
	objectSession(t, dir, "app.kern")("build", false, 1, 0, 0)
}

// A specialization referenced only from an unused helper shouldn't
// invalidate a dev executable. Once reached through a callback it must
// use the current library body, including later edits to that body.
func TestSelfhostDevLibraryReachability(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	std := filepath.Join(dir, "std")
	if err := os.CopyFS(std, os.DirFS("../std")); err != nil {
		t.Fatal(err)
	}
	dev := nativeDev(t, dir, "--stdio", "--std", std, "app.kern")
	run := func(value, expr, want string, reused bool) {
		t.Helper()
		write("std/probe.kern", "module probe\nfunc number[T](x: own T) -> u64 { return "+value+" }\n")
		write("app.kern", `module app
import "std/probe"
func helper() -> u64 { return probe.number(1u64) }
func use_fn(f: func() -> u64) -> u64 { return f() }
func main() { print_u64(`+expr+`) }
`)
		r := dev("run")
		if !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != want || r.Result.Reused != reused {
			t.Fatalf("%s %s: %+v %+v", value, expr, r.Result, r.Diagnostics)
		}
	}
	run("41u64", "1u64", "1", false)
	run("42u64", "1u64", "1", true)
	run("42u64", "use_fn(helper)", "42", false)
	run("43u64", "use_fn(helper)", "43", false)
	run("43u64", "1u64", "1", false)
	run("44u64", "1u64", "1", true)
}
