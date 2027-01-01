package tests

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/diag"
)

// jitRunner is the built tools/kern-jit-runner, or a skip.
func jitRunner(t *testing.T) string {
	t.Helper()
	path := os.Getenv("KERN_DEV_JIT")
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" || !filepath.IsAbs(path) {
		t.Skip("set KERN_DEV_JIT to the built kern-jit-runner on macOS arm64")
	}
	return path
}

const (
	runJIT    = `run {"engine":"jit"}`
	runLinked = `run {"engine":"native"}`
)

func jitProject(t *testing.T, src string, args ...string) (string, func(string), func(string) devReply) {
	t.Helper()
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", src)
	return dir, func(s string) { write("app.kern", s) }, nativeDevWithScratch(t, dir, dir, append([]string{"--stdio"}, args...)...)
}

// Both engines run the same objects, and either reuses the other's.
func TestSelfhostJITSwitchesEngines(t *testing.T) {
	jitRunner(t)
	program := func(n int) string { return fmt.Sprintf("module app\nfunc main() { print_u64(%du64) }\n", n) }
	dir, edit, dev := jitProject(t, program(10), "-o", "product")
	run := func(cmd, engine string, n int, reused bool) {
		t.Helper()
		r := dev(cmd)
		if !r.OK || r.Result.Run == nil || r.Result.Run.Engine != engine || r.Result.Run.Stdout != fmt.Sprint(n) || r.Result.Reused != reused || r.Result.ImageReused && engine == "jit" {
			t.Fatalf("%s: want %s %d reused=%t, got %+v %v", cmd, engine, n, reused, r.Result, r.Diagnostics)
		}
		left, err := filepath.Glob(filepath.Join(dir, "kern-dev-*", "suite.*"))
		if err != nil || len(left) != 0 {
			t.Fatalf("runner inputs left behind: %v %v", left, err)
		}
	}
	run(runJIT, "jit", 10, false)
	run(runJIT, "jit", 10, true)
	run("run", "native", 10, false)
	run("run", "native", 10, true)
	run(runJIT, "jit", 10, true)
	edit(program(11))
	run(runJIT, "jit", 11, false)
	// The JIT never produced a file, so a build has to link one.
	if r := dev("build"); !r.OK {
		t.Fatalf("build %+v", r.Diagnostics)
	}
	if out, err := exec.Command(filepath.Join(dir, "product")).Output(); err != nil || string(out) != "11" {
		t.Fatalf("product: %q %v", out, err)
	}
	edit("module app\nfunc main() { print_u64(nope) }\n")
	if r := dev(runJIT); r.OK || len(r.Diagnostics) == 0 || r.Result.Run != nil {
		t.Fatalf("broken edit ran: %+v", r.Result)
	}
	edit(program(12))
	run(runJIT, "jit", 12, false)
	run(runLinked, "native", 12, false)
}

// Everything a program can observe about how it was started and ended.
func TestSelfhostJITMatchesNative(t *testing.T) {
	jitRunner(t)
	const src = `module app
import "std/io"
import "std/process"
import "std/str"

thread_local mark: u64 = 40u64

func pick(xs: view[]u64, i: usize) -> u64 { return xs[i] }
func deep(n: u64) -> u64 { if n == 0u64 { return 0u64 } return deep(n + 1u64) + n }
func bump(n: u64) -> u64 { mark = mark + n; return mark }
func child() -> i32 {
    args := io.args()
    cmd := process.Command.new(args.get(0usize).as_view())
    cmd.arg("status")
    match cmd.output("") {
        Ok(o) => { match o.status { Exited(code) => return code; Signaled(sig) => return -1i32 } }
        Err(e) => return -2i32
    }
}
func main() -> i32 {
    args := io.args()
    print_str("start ")
    if args.len() < 2usize { print_str("none"); return 0i32 }
    with mode := args.get(1usize) {
        if str.equal(mode.as_view(), "status") { return 125i32 }
        if str.equal(mode.as_view(), "exit") { exit(3i32) }
        if str.equal(mode.as_view(), "bounds") { var a: [2]u64 = [1u64, 2u64]; print_u64(pick(a[:], mode.len())) }
        if str.equal(mode.as_view(), "stack") { print_u64(deep(1u64)) }
        if str.equal(mode.as_view(), "again") { print_i64(i64(child())) }
        if str.equal(mode.as_view(), "threads") {
            seen := bump(1u64)
            match thread.spawn(bump, 2u64) { Ok(h) => print_u64(h.join()); Err(e) => print_str("spawn") }
            print_u64(seen)
        }
        if str.equal(mode.as_view(), "files") {
            match io.list_dir("/dev/fd") { Ok(names) => print_u64(u64(names.len())); Err(e) => print_str("error") }
        }
    }
    return 0i32
}
`
	_, _, dev := jitProject(t, src, "--backtrace")
	for mode, want := range map[string]struct {
		outcome string
		status  int
		stdout  string
	}{
		"status": {"exit", 125, "start "}, "exit": {"exit", 3, "start "}, "again": {"return", 0, "start 125"},
		"bounds": {"trap", 134, "start "}, "stack": {"trap", 134, "start "}, "threads": {"return", 0, "start 4241"},
		"files": {"return", 0, ""},
	} {
		ask := func(engine string) devReply {
			r := dev(fmt.Sprintf(`run {"engine":%q,"args":[%q]}`, engine, mode))
			if r.Result == nil || r.Result.Run == nil || r.Result.Run.Engine != engine {
				t.Fatalf("%s %s: %+v %v", mode, engine, r.Result, r.Diagnostics)
			}
			return r
		}
		jit, native := ask("jit").Result.Run, ask("native").Result.Run
		if jit.Outcome != want.outcome || jit.Status != want.status || want.stdout != "" && jit.Stdout != want.stdout {
			t.Errorf("%s: jit %+v", mode, jit)
		}
		if jit.Outcome != native.Outcome || jit.Status != native.Status || jit.Stdout != native.Stdout || jit.Stderr != native.Stderr {
			t.Errorf("%s: engines differ\njit    %+v\nnative %+v", mode, jit, native)
		}
		if want.outcome == "trap" && (!strings.Contains(jit.Stderr, `"line":`) || !strings.Contains(jit.Stderr, `{"backtrace":`)) {
			t.Errorf("%s: no location or backtrace in %q", mode, jit.Stderr)
		}
	}
}

// A helper that cannot start the program is an error. Kern must neither
// use another engine nor start a program twice.
func TestSelfhostJITNeverFallsBack(t *testing.T) {
	const src = "module app\nfunc main() { print_u64(5u64) }\n"
	helper := func(t *testing.T, script string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "helper")
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("KERN_DEV_JIT", path)
		return path
	}
	calls := func(t *testing.T, path string) string {
		t.Helper()
		b, err := os.ReadFile(path + ".calls")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(b)
	}
	refuse := func(t *testing.T, dev func(string) devReply, code diag.Code, text string) {
		t.Helper()
		r := dev(runJIT)
		if r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != code || !strings.Contains(r.Diagnostics[0].Message, text) {
			t.Fatalf("want %s %q, got %+v %v", code, text, r.Result, r.Diagnostics)
		}
		if r.Result != nil && r.Result.Run != nil {
			t.Fatalf("refused request ran: %+v", r.Result.Run)
		}
	}
	works := func(t *testing.T, dev func(string) devReply) {
		t.Helper()
		if r := dev("run"); !r.OK || r.Result.Run.Engine != "native" || r.Result.Run.Stdout != "5" {
			t.Fatalf("native after a refusal: %+v %v", r.Result, r.Diagnostics)
		}
	}
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Setenv("KERN_DEV_JIT", "/bin/sh")
		_, _, dev := jitProject(t, src)
		refuse(t, dev, "CLI_INVALID_FLAGS", "macOS on arm64")
		works(t, dev)
		return
	}
	for name, value := range map[string]string{"unset": "", "relative": "kern-jit-runner", "missing": "/nonexistent/kern-jit-runner"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("KERN_DEV_JIT", value)
			_, _, dev := jitProject(t, src)
			refuse(t, dev, "CLI_INVALID_FLAGS", "KERN_DEV_JIT")
			works(t, dev)
		})
	}
	t.Run("cannot-exec", func(t *testing.T) {
		path := helper(t, "")
		if err := os.WriteFile(path, []byte("#!/nonexistent/kern-interpreter\n"), 0700); err != nil {
			t.Fatal(err)
		}
		_, _, dev := jitProject(t, src)
		refuse(t, dev, "INTERNAL", "did not start")
		works(t, dev)
	})
	t.Run("release", func(t *testing.T) {
		helper(t, "exit 0\n")
		_, _, dev := jitProject(t, src, "--opt=release")
		refuse(t, dev, "CLI_INVALID_FLAGS", "debug")
	})
	// $0 is the private name. The log is kept beside the helper itself.
	for name, c := range map[string]struct{ script, text string }{
		"reason": {`echo 'cannot link: x' >&2; exit 125`, "cannot link: x"},
		"silent": {`exit 0`, "did not start"},
		"killed": {`kill -9 $$`, "did not start"},
	} {
		t.Run(name, func(t *testing.T) {
			path := helper(t, "")
			if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf X >> '"+path+".calls'\n"+c.script+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			_, _, dev := jitProject(t, src)
			refuse(t, dev, "INTERNAL", c.text)
			if got := calls(t, path); got != "X" {
				t.Fatalf("helper started %d times", len(got))
			}
			works(t, dev)
		})
	}
	t.Run("entered", func(t *testing.T) {
		path := helper(t, "")
		script := "#!/bin/sh\nprintf X >> '" + path + ".calls'\n: > \"$0.entered\"\nprintf partial\necho 'cannot link: x' >&2\nexit 9\n"
		if err := os.WriteFile(path, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		_, _, dev := jitProject(t, src)
		r := dev(runJIT)
		if r.OK || r.Result.Run == nil || r.Result.Run.Engine != "jit" || r.Result.Run.Status != 9 || r.Result.Run.Stdout != "partial" || len(r.Diagnostics) != 0 {
			t.Fatalf("entered program: %+v %v", r.Result, r.Diagnostics)
		}
		if got := calls(t, path); got != "X" {
			t.Fatalf("program started %d times", len(got))
		}
	})
}

// A test engine is chosen when the session starts.
func jitTests(t *testing.T, app, tests string, args ...string) (string, func(string, string), func(string) devReply) {
	t.Helper()
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", app)
	write("app_test.kern", tests)
	return dir, write, nativeDevWithScratch(t, dir, dir, append([]string{"--stdio"}, args...)...)
}

// Every verdict, and everything a test can observe about its process.
func TestSelfhostJITTestsMatchNative(t *testing.T) {
	jitRunner(t)
	const app = "module app\nfunc value() -> u64 { return 1u64 }\nfunc main() {}\n"
	const src = `module app
import "std/io"
import "std/process"

thread_local mark: u64 = 40u64

func pick(xs: view[]u64, i: usize) -> u64 { return xs[i] }
func past() { var a: [2]u64 = [1u64, 2u64]; print_u64(pick(a[:], 7usize)) }
func deep(n: u64) -> u64 { if n == 0u64 { return 0u64 } return deep(n + 1u64) + n }
func bump(n: u64) -> u64 { mark = mark + n; return mark }

func test_pass() { expect(value() == 1u64) }
func test_expect() { print_str("before"); expect(value() == 2u64) }
func test_bounds() { past() }
func test_stack() { print_u64(deep(1u64)) }
func test_exit() { exit(125i32) }
func test_signal() {
    args := io.args()
    expect(args.len() == 1usize)
    cmd := process.Command.new("/bin/sh")
    cmd.arg("-c")
    cmd.arg("kill -9 $PPID")
    match cmd.output("") { Ok(o) => {}; Err(e) => {} }
}
//! expect: trap bounds
func test_trap() { past() }
//! expect: trap overflow
func test_wrong_trap() { past() }
//! expect: trap bounds
func test_no_trap() { print_str("calm") }
// Only a fresh process starts from 40.
func test_fresh_a() { expect(bump(1u64) == 41u64) }
func test_fresh_b() { expect(bump(1u64) == 41u64) }
func test_thread() {
    match thread.spawn(bump, 2u64) { Ok(h) => expect(h.join() == 42u64); Err(e) => expect(false) }
}
func test_stdin() { match io.read_stdin() { Ok(data) => expect(data.len() == 0usize); Err(e) => expect(false) } }
// Fails on purpose, to report the descriptors a test starts with.
func test_files() { match io.list_dir("/dev/fd") { Ok(names) => print_u64(u64(names.len())); Err(e) => {} }; expect(false) }
func test_again() {
    args := io.args()
    cmd := process.Command.new(args.get(0usize).as_view())
    cmd.arg("0")
    match cmd.output("") { Ok(o) => expect(o.status.success()); Err(e) => expect(false) }
}
func test_long() { for i in 0usize..9000usize { print_str("0123456789") }; expect(false) }
//! prop: cases=5
func test_prop(x: u16) { expect(x < 60000u16) }
//! prop: cases=5
func test_holds(x: u16) { expect(u64(x) < 65536u64) }
`
	reports := map[string]string{}
	for _, engine := range []string{"native", "jit"} {
		dir, _, dev := jitTests(t, app, src, "--backtrace", "--engine="+engine)
		for i := range 2 {
			r := dev("test")
			if r.OK || len(r.Diagnostics) != 0 || r.Result.Reused != (i == 1) {
				t.Fatalf("%s: %+v %v", engine, r.Result, r.Diagnostics)
			}
			if i == 0 && (r.Result.Tests.Pass != 8 || r.Result.Tests.Fail != 10) {
				t.Errorf("%s: %+v", engine, r.Result.Tests)
			}
			var text strings.Builder
			for _, f := range r.Result.Failures {
				fmt.Fprintf(&text, "%s %s %+v\n", f.Name, f.Status, f.Prop)
				for _, run := range f.Runs {
					if run.Engine != engine {
						t.Errorf("%s ran on %s", f.Name, run.Engine)
					}
					run.Engine = ""
					fmt.Fprintf(&text, "  %+v\n", run)
				}
			}
			key := fmt.Sprint(i)
			if engine == "native" {
				reports[key] = text.String()
			} else if reports[key] != text.String() {
				t.Errorf("engines differ in cycle %d\nnative\n%s\njit\n%s", i, reports[key], text.String())
			}
		}
		if left, err := filepath.Glob(filepath.Join(dir, "kern-dev-*", "suite.*")); err != nil || len(left) != 0 {
			t.Errorf("%s: inputs left behind: %v %v", engine, left, err)
		}
	}
}

// The deadline ends the whole process group and still reports the output.
func TestSelfhostJITTestDeadline(t *testing.T) {
	jitRunner(t)
	const src = `module app
import "std/process"
import "std/time"
func test_slow() {
    print_str("waiting")
    cmd := process.Command.new("/bin/sh")
    cmd.arg("-c")
    cmd.arg("sleep 3; : > survived")
    match cmd.output("") { Ok(o) => {}; Err(e) => {} }
}
func test_quick() { expect(true) }
`
	dir, _, dev := jitTests(t, "module app\nfunc main() {}\n", src, "--timeout=1", "--engine=jit")
	started := time.Now()
	r := dev("test")
	if r.OK || len(r.Diagnostics) != 0 || r.Result.Tests.Pass != 1 || len(r.Result.Failures) != 1 {
		t.Fatalf("%+v %v", r.Result, r.Diagnostics)
	}
	f := r.Result.Failures[0]
	if f.Status != "timeout" || f.Runs[0].Outcome != "timeout" || f.Runs[0].Stdout != "waiting" {
		t.Errorf("%+v", f)
	}
	time.Sleep(time.Until(started.Add(4 * time.Second)))
	if _, err := os.Stat(filepath.Join(dir, "survived")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a child outlived its test: %v", err)
	}
}

// Many workers link at once, and edits, selection and saved inputs work
// as they do natively. The same session still runs applications natively.
func TestSelfhostJITTestSession(t *testing.T) {
	jitRunner(t)
	t.Setenv("KERN_DEV_JIT_PREWARM", "0")
	app := func(a, b int) string {
		return fmt.Sprintf("module app\nfunc one() -> u64 { return %du64 }\nfunc two() -> u64 { return %du64 }\nfunc main() { print_u64(two()) }\n", a, b)
	}
	var src strings.Builder
	src.WriteString("module app\nfunc test_one() { expect(one() == 1u64) }\n//! prop: cases=3\nfunc test_prop(x: u8) { expect(one() != 9u64) }\n")
	for i := range 64 {
		fmt.Fprintf(&src, "func test_two_%d() { expect(two() == 2u64) }\n", i)
	}
	for _, engine := range []string{"native", "jit"} {
		t.Run(engine, func(t *testing.T) { jitTestSession(t, engine, app, src.String()) })
	}
	t.Run("standby", func(t *testing.T) {
		t.Setenv("KERN_DEV_JIT_PREWARM", "1")
		jitTestSession(t, "jit", app, src.String())
	})
}

func jitTestSession(t *testing.T, engine string, app func(int, int) string, src string) {
	_, write, dev := jitTests(t, app(1, 2), src, "--affected", "--jobs=16", "--engine="+engine)
	step := func(name string, pass, fail, omitted int) devReply {
		t.Helper()
		r := dev("test")
		if len(r.Diagnostics) != 0 || r.Result.Tests.Pass != pass || r.Result.Tests.Fail != fail || r.Result.Omitted != omitted {
			t.Fatalf("%s: %+v %+v %v", name, r.Result, r.Result.Tests, r.Diagnostics)
		}
		return r
	}
	step("first", 66, 0, 0)
	if r := step("same", 66, 0, 0); !r.Result.Reused {
		t.Errorf("unchanged program linked again: %+v", r.Result)
	}
	write("app.kern", app(9, 2))
	step("fail", 0, 2, 64)
	if r := dev("capture"); !r.OK || len(r.Result.Captured) != 1 {
		t.Fatalf("capture: %+v %v", r.Result, r.Diagnostics)
	}
	write("app.kern", app(1, 2))
	if r := step("repair", 66, 0, 0); r.Result.Regressions != 1 {
		t.Errorf("saved case did not run: %+v", r.Result)
	}
	// A new case selects everything once. The next edit is narrow again.
	write("app.kern", app(1, 3))
	step("narrow", 0, 64, 2)
	write("app.kern", app(1, 2))
	step("narrow repair", 64, 0, 2)
	if r := dev("run"); !r.OK || r.Result.Run.Engine != "native" || r.Result.Run.Stdout != "2" {
		t.Errorf("run: %+v %v", r.Result, r.Diagnostics)
	}
	if r := dev(runJIT); !r.OK || r.Result.Run.Engine != "jit" || r.Result.Run.Stdout != "2" {
		t.Errorf("run: %+v %v", r.Result, r.Diagnostics)
	}
	write("app.kern", "module app\nfunc main() { nope() }\n")
	if r := dev("test"); r.OK || len(r.Diagnostics) == 0 || r.Result.Tests != nil {
		t.Errorf("broken edit: %+v", r.Result)
	}
	if r := dev("check"); r.OK || len(r.Diagnostics) == 0 {
		t.Errorf("broken check: %+v", r.Result)
	}
}

func TestSelfhostJITStandbyBudget(t *testing.T) {
	t.Setenv("REAL_JIT_RUNNER", jitRunner(t))
	t.Run("job limit", func(t *testing.T) { checkStandbyBudget(t, 5, 7, 5) })
	t.Run("idle limit", func(t *testing.T) { checkStandbyBudget(t, 20, 18, 16) })
}

func checkStandbyBudget(t *testing.T, jobs, count, warm int) {
	runner := filepath.Join(t.TempDir(), "runner")
	// Count only on-demand starts. Speculative starts for the next round
	// can race the reply, but every on-demand child has already exited.
	script := `#!/bin/sh
if [ "$1" = --kern-observed ]; then
    echo x >> observed
    echo kern-test-ready >&2
    exit 0
fi
echo x >> started
export KERN_DEV_JIT="$REAL_JIT_RUNNER"
exec "$REAL_JIT_RUNNER" "$@"
`
	if err := os.WriteFile(runner, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KERN_DEV_JIT", runner)
	t.Setenv("KERN_DEV_JIT_PREWARM", "1")
	var src strings.Builder
	src.WriteString("module app\nthread_local n: u64 = 0u64\n")
	for i := range count {
		fmt.Fprintf(&src, "func test_%d() { n = n + 1u64; expect(n == 1u64) }\n", i)
	}
	const app = "module app\nfunc main() {}\n"
	dir, write, dev := jitTests(t, app, src.String(), fmt.Sprintf("--jobs=%d", jobs), "--engine=jit")
	// The first request is cold. Each refill serves at most warm tests.
	for round := range 3 {
		want := count + round*(count-warm)
		if round == 2 {
			// A failed request must leave the outstanding refill intact.
			write("app.kern", "module app\nfunc main(\n")
			if r := dev("test"); r.OK || len(r.Diagnostics) == 0 {
				t.Fatalf("invalid source accepted: %+v", r)
			}
			write("app.kern", app)
			if r := dev("check"); !r.OK {
				t.Fatal(r.Diagnostics)
			}
		}
		// A fresh shell wrapper can take longer to launch than the
		// handshake timeout. Measure the pool size once it has started.
		if round > 0 {
			deadline := time.Now().Add(5 * time.Second)
			for {
				started, err := os.ReadFile(filepath.Join(dir, "started"))
				if err == nil && string(started) == strings.Repeat("x\n", round*warm) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("round %d: standby starts %q, want %d, err %v", round, started, round*warm, err)
				}
				time.Sleep(time.Millisecond)
			}
		}
		r := dev("test")
		if !r.OK || r.Result.Tests == nil || r.Result.Tests.Pass != count {
			t.Fatalf("round %d: %+v", round, r)
		}
		got, err := os.ReadFile(filepath.Join(dir, "observed"))
		if err != nil || string(got) != strings.Repeat("x\n", want) {
			t.Fatalf("round %d: observed %q, want %d starts, err %v", round, got, want, err)
		}
	}
}

// Before a full request, losing a spare is harmless. After it, retrying
// could repeat effects even if no result was returned.
func TestSelfhostJITStandbyLoss(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("macOS arm64 only")
	}
	for _, tc := range []struct {
		name, standby string
		submitted     bool
	}{
		{"unsupported", "exit 125", false},
		{"dead", "kill -9 $$", false},
		{"no-greeting", "cat >/dev/null; exit 125", false},
		{"submitted", "printf 1; cat >/dev/null; exit 125", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := filepath.Join(t.TempDir(), "runner")
			script := "#!/bin/sh\n" + `echo "$1" >> starts
if [ "$1" = --kern-standby ]; then
` + tc.standby + `
fi
echo kern-test-ready >&2
exit 0
`
			if err := os.WriteFile(runner, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("KERN_DEV_JIT", runner)
			t.Setenv("KERN_DEV_JIT_PREWARM", "1")
			dir, _, dev := jitTests(t, "module app\nfunc main() {}\n", "module app\nfunc test_one() { expect(true) }\n", "--engine=jit")
			if r := dev("test"); !r.OK {
				t.Fatal(r.Diagnostics)
			}
			r := dev("test")
			want := "--kern-observed\n--kern-standby\n"
			if tc.submitted {
				if r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "INTERNAL" || !strings.Contains(r.Diagnostics[0].Message, "BUILD_LINK") {
					t.Fatal(r)
				}
			} else {
				if !r.OK {
					t.Fatal(r.Diagnostics)
				}
				if r := dev("test"); !r.OK {
					t.Fatal(r.Diagnostics)
				}
				want += "--kern-observed\n--kern-observed\n"
			}
			starts, err := os.ReadFile(filepath.Join(dir, "starts"))
			if err != nil || string(starts) != want {
				t.Fatalf("starts %q, want %q, err %v", starts, want, err)
			}
		})
	}
}

// A helper that cannot start a test is an error, never a verdict. Fakes
// cover ends the real runner should not have.
func TestSelfhostJITTestsNeverGuess(t *testing.T) {
	const app = "module app\nfunc main() {}\n"
	const src = "module app\nfunc test_a() { expect(true) }\n//! expect: trap bounds\nfunc test_b() { trap_kind(bounds) }\n"
	refuse := func(t *testing.T, code diag.Code, text string, args ...string) {
		t.Helper()
		dir, _, dev := jitTests(t, app, src, append(args, "--engine=jit")...)
		r := dev("test")
		if r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != code || !strings.Contains(r.Diagnostics[0].Message, text) {
			t.Fatalf("want %s %q, got %+v %v", code, text, r.Result, r.Diagnostics)
		}
		if r.Result != nil && r.Result.Tests != nil {
			t.Fatalf("a refused request has results: %+v", r.Result.Tests)
		}
		if left, err := filepath.Glob(filepath.Join(dir, "kern-dev-*")); err != nil || len(left) != 0 {
			t.Fatalf("request files left behind: %v %v", left, err)
		}
		// Checking needs no engine.
		if r := dev("check"); !r.OK {
			t.Fatalf("check after a refusal: %v", r.Diagnostics)
		}
	}
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Setenv("KERN_DEV_JIT", "/bin/sh")
		refuse(t, "CLI_INVALID_FLAGS", "macOS on arm64")
		return
	}
	t.Run("unset", func(t *testing.T) {
		t.Setenv("KERN_DEV_JIT", "")
		refuse(t, "CLI_INVALID_FLAGS", "KERN_DEV_JIT")
	})
	t.Run("release", func(t *testing.T) {
		t.Setenv("KERN_DEV_JIT", "/bin/sh")
		refuse(t, "CLI_INVALID_FLAGS", "debug", "--opt=release")
	})
	const ready = "echo kern-test-ready >&2\n"
	for name, c := range map[string]struct{ script, text string }{
		"cannot-exec": {"", "KERN_DEV_JIT"},
		"reason":      {"echo 'cannot link: x' >&2; exit 125", "cannot link: x"},
		"passed":      {"exit 0", "did not start"},
		"killed":      {"kill -9 $$", "did not start"},
		"trapped":     {`echo '{"trap":{"kind":"bounds"}}' >&2; exit 134`, "did not start"},
		"hung":        {"exec sleep 20", "--timeout"},
		// The watched process ran but could not relaunch itself through argv[0].
		"nested": {ready + `echo 'kern-jit-runner: cannot link: y' > "$0.failed"; exit 0`, "cannot link: y"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "helper")
			text := "#!/bin/sh\nprintf X >> '" + path + ".calls'\n" + c.script + "\n"
			if name == "cannot-exec" {
				text = "#!/nonexistent/kern-interpreter\n"
			}
			if err := os.WriteFile(path, []byte(text), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("KERN_DEV_JIT", path)
			refuse(t, "INTERNAL", c.text, "--timeout=1")
			calls, err := os.ReadFile(path + ".calls")
			if name != "cannot-exec" && (err != nil || len(calls) > 2) {
				t.Fatalf("two tests started %d processes: %v", len(calls), err)
			}
		})
	}
}

// A failed link must not become a saved counterexample.
func TestSelfhostJITTestsCaptureNothing(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("macOS arm64 only")
	}
	path := filepath.Join(t.TempDir(), "helper")
	for _, broken := range []bool{false, true} {
		script := "#!/bin/sh\nif [ \"$1\" = --kern-jit-supervisor ]; then exit 2; fi\necho kern-test-ready >&2\n"
		if broken {
			script += "echo 'kern-jit-runner: cannot link: y' > \"$0.failed\"\n"
		}
		if err := os.WriteFile(path, []byte(script+"exit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("KERN_DEV_JIT", path)
		dir, _, dev := jitTests(t, "module app\nfunc main() {}\n", "module app\n//! prop: cases=2\nfunc test_p(x: u8) { expect(true) }\n", "--capture", "--engine=jit")
		r := dev("test")
		saved, err := filepath.Glob(filepath.Join(dir, "kern.regressions", "*"))
		if r.OK || err != nil || (len(saved) == 0) != broken || (len(r.Diagnostics) != 0) != broken {
			t.Errorf("broken=%t: saved %v %v, %+v %v", broken, saved, err, r.Result, r.Diagnostics)
		}
	}
}

// Watch mode names the engine too, and reuses objects between cycles.
func TestSelfhostJITTestWatch(t *testing.T) {
	jitRunner(t)
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", "module app\nfunc main() {}\n")
	write("app_test.kern", "module app\nfunc test_a() { expect(false) }\n")
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(frontBinary(t), "dev", "--engine=jit")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "KERN_ROOT="+root, "TMPDIR="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
	defer stop.Stop()
	lines := bufio.NewScanner(out)
	cycle := func(want ...string) {
		t.Helper()
		var text strings.Builder
		for lines.Scan() {
			text.WriteString(lines.Text() + "\n")
			if strings.HasPrefix(lines.Text(), "[") {
				break
			}
		}
		for _, w := range want {
			if !strings.Contains(text.String(), w) {
				t.Errorf("no %q in\n%s", w, text.String())
			}
		}
	}
	cycle("FAIL app.test_a: jit/debug trap explicit", "FAILED")
	write("app.kern", "module app\nfunc main() {}\n// later\n")
	cycle("jit/debug", "objects reused")
	write("app_test.kern", "module app\nfunc test_a() { expect(true) }\n")
	cycle("1 passed", "test OK")
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
}

// Options that need another engine or a session fail before any work.
func TestSelfhostJITTestFlags(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ args, text string }{
		{"dev --stdio --engine=jit --fuzz", "--fuzz"},
		{"dev --stdio --engine=jit --clock-ns=5", "interpreter"},
		{"dev --stdio --engine=jit --engine=native", ""},
		{"dev --once --engine=jit", "persistent"},
		{"dev --check-only --engine=jit", "test mode"},
		{"test --engine=jit", "kern dev"},
	} {
		cmd := exec.Command(bin, strings.Fields(c.args)...)
		cmd.Dir, cmd.Env = t.TempDir(), append(os.Environ(), "KERN_ROOT="+root)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), c.text) || !strings.Contains(string(out), "CLI_INVALID_FLAGS") && c.text != "" {
			t.Errorf("%s: %v %s", c.args, err, out)
		}
	}
}

// The runner alone, on objects the compiler would never give it.
func TestSelfhostJITRunner(t *testing.T) {
	runner := jitRunner(t)
	// Each source becomes one object of a bundle.
	stage := func(t *testing.T, sources ...string) (string, []string) {
		t.Helper()
		dir := t.TempDir()
		bundle := []byte("KERNJIT1\n")
		var objects []string
		for i, src := range sources {
			c, o := filepath.Join(dir, fmt.Sprintf("u%d.c", i)), filepath.Join(dir, fmt.Sprintf("u%d.o", i))
			if err := os.WriteFile(c, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("clang", "-target", "arm64-apple-macosx", "-O0", "-c", "-o", o, c).CombinedOutput(); err != nil {
				t.Fatalf("clang: %v %s", err, out)
			}
			data, err := os.ReadFile(o)
			if err != nil {
				t.Fatal(err)
			}
			bundle = append(binary.LittleEndian.AppendUint64(bundle, uint64(len(data))), data...)
			objects = append(objects, o)
		}
		path := filepath.Join(dir, "suite")
		if err := os.WriteFile(path+".objects", bundle, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(runner, path); err != nil {
			t.Fatal(err)
		}
		return path, objects
	}
	start := func(path string, args ...string) (string, string, int) {
		cmd := exec.Command(path, args...)
		var out, errs strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errs
		_ = cmd.Run()
		return out.String(), errs.String(), cmd.ProcessState.ExitCode()
	}
	t.Run("large zero fill", func(t *testing.T) {
		path, _ := stage(t, `static _Thread_local unsigned char data[70000000];
int main(void) {
    if (data[69999999]) return 1;
    data[69999999] = 7;
    return data[69999999];
}`)
		if out, errs, status := start(path); out != "" || errs != "" || status != 7 {
			t.Fatalf("large TLS: %q %q %d", out, errs, status)
		}
	})
	t.Run("multiple undefined", func(t *testing.T) {
		path, _ := stage(t, `int missing_left(void); int missing_right(void);
int main(void) { return missing_left() + missing_right(); }`)
		if _, errs, status := start(path); status != 125 || !strings.Contains(errs, "_missing_left") || !strings.Contains(errs, "_missing_right") {
			t.Fatalf("expected both undefined names: %q %d", errs, status)
		}
	})
	t.Run("common", func(t *testing.T) {
		// Force a tentative definition even on toolchains defaulting to -fno-common.
		path, _ := stage(t, `__attribute__((common, aligned(64))) int items[1024];`,
			`extern int items[1024];
int main(void) {
    if ((unsigned long)items % 64 || items[1023] != 0) return 1;
    items[1023] = 17;
    return items[1023];
}`)
		if out, errs, status := start(path); out != "" || errs != "" || status != 17 {
			t.Fatalf("common storage: %q %q %d", out, errs, status)
		}
	})
	// Every relocation and instruction form the runner patches, against ld.
	t.Run("relocations", func(t *testing.T) {
		const first = `#include <arm_neon.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
extern int far_data; extern __thread long far_local; int far_call(int); extern int (*const far_table[])(int);
int missing(void) __attribute__((weak_import));
int8_t a8 = 1; int16_t a16 = 2; int32_t a32 = 3; int64_t a64 = 4; __int128 a128 = 5; float f = 1.5f; double d = 2.5;
uint8x16_t q = {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16};
char pad[5]; int8_t b8[7] = {1, 2, 3, 4, 5, 6, 7}; const char *tail = &"long tail"[5];
static const char *const names[] = {"zero", "one", "two"};
static __thread double fraction = 1.25; static __thread int many[100];
// Differences between labels in other sections, as 4 and 8 bytes.
__asm__(".section __TEXT,__const\n.p2align 3\n.globl _apart\n_apart: .quad _far_data - _a32\n.long _a64 - _apart\n.long 0\n");
extern const int64_t apart[2];
// An addend that does not fit in the instruction.
__asm__(".text\n.p2align 2\n.globl _third\n_third: adrp x0, _row@PAGE+8\nadd x0, x0, _row@PAGEOFF+8\nldr w0, [x0]\nret\n"
        ".section __TEXT,__const\n.p2align 2\n_row: .long 31, 32, 33, 34\n");
int third(void);
static int compare(const void *x, const void *y) { return *(const int *)x - *(const int *)y; }
static int pick(int n) {
    switch (n) { case 0: return 7; case 1: return 11; case 2: return far_call(n); case 3: return far_data; case 4: return (int)far_local; case 5: puts("5"); return 2; }
    return -1;
}
int main(void) {
    q = vaddq_u8(q, q); a8++; a16++; a32++; a64++; a128 += a64; f *= 2; d *= f; b8[3] += a8; many[99] = 8;
    printf("%d %d %d %lld %lld %g %g %d %d\n", a8, a16, a32, a64, (long long)a128, f, d, b8[3], vgetq_lane_u8(q, 15));
    printf("%s %s %d %g %d\n", tail, names[a8], pad[4], fraction, many[99]);
    for (int i = -1; i < 7; i++) printf("%d ", pick(i));
    int v[] = {3, 1, 2}; qsort(v, 3, sizeof *v, compare);
    double (*wave)(double) = cos;
    printf("\n%d%d%d %d %d %.3f %d\n", v[0], v[1], v[2], far_table[1](5), missing == 0, wave(0.5), third());
    printf("%d %d\n", apart[0] == (char *)&far_data - (char *)&a32, (int32_t)apart[1] == (int32_t)((char *)&a64 - (char *)apart));
    fprintf(stderr, "done %.3f\n", sin(1.0));
    return 3;
}
`
		const second = `int far_data = 13; __thread long far_local = 77;
static int inc(int x) { return x + 1; }
static int twice(int x) { return x * 2 + far_data; }
int (*const far_table[])(int) = {inc, twice};
int far_call(int n) { static int seen; seen += n; return far_table[0](n) + seen; }
`
		for _, level := range []string{"-O0", "-O2"} {
			path, objects := stage(t, first, second)
			dir := filepath.Dir(path)
			bundle := []byte("KERNJIT1\n")
			for i, o := range objects {
				if out, err := exec.Command("clang", "-target", "arm64-apple-macosx", level, "-c", "-o", o, filepath.Join(dir, fmt.Sprintf("u%d.c", i))).CombinedOutput(); err != nil {
					t.Fatalf("clang: %v %s", err, out)
				}
				data, err := os.ReadFile(o)
				if err != nil {
					t.Fatal(err)
				}
				bundle = append(binary.LittleEndian.AppendUint64(bundle, uint64(len(data))), data...)
			}
			if err := os.WriteFile(path+".objects", bundle, 0600); err != nil {
				t.Fatal(err)
			}
			native := filepath.Join(dir, "native")
			if out, err := exec.Command("clang", append(objects, "-Wl,-undefined,dynamic_lookup", "-o", native)...).CombinedOutput(); err != nil {
				t.Fatalf("clang: %v %s", err, out)
			}
			out, errs, status := start(path)
			wantOut, wantErrs, wantStatus := start(native)
			if out != wantOut || errs != wantErrs || status != wantStatus || status != 3 {
				t.Errorf("%s: got %q %q %d, want %q %q %d", level, out, errs, status, wantOut, wantErrs, wantStatus)
			}
		}
	})
	t.Run("storage", func(t *testing.T) {
		const src = `#include <pthread.h>
#include <stdio.h>
static const int fixed[2] = {1, 2};
static int *const slot = (int *)fixed;
static int shared = 3;
static __thread int *target = &shared;
static __thread long row[5] = {5, 6, 7};
static __thread char big[70000];
static __thread _Alignas(64) int wide = 9;
static void *show(void *x) {
    row[1]++; big[69999]++;
    printf("%d %ld %ld %d %d %d\n", *target, row[1], row[4], big[69999], wide, (int)((unsigned long)&wide % 64));
    return x;
}
int main(int argc, char **argv) {
    pthread_t t; (void)argv;
    row[1] = 100; show(0);
    pthread_create(&t, 0, show, 0); pthread_join(t, 0); fflush(stdout);
    if (argc > 1) *(volatile int *)(argc > 2 ? (int *)&slot : slot) = 5;
    return 7;
}
`
		path, objects := stage(t, src)
		native := filepath.Join(t.TempDir(), "native")
		if out, err := exec.Command("clang", append(objects, "-o", native)...).CombinedOutput(); err != nil {
			t.Fatalf("clang: %v %s", err, out)
		}
		// With arguments the program writes to constant data and must fault.
		for i, args := range [][]string{nil, {"text"}, {"data", "const"}} {
			out, errs, status := start(path, args...)
			wantOut, _, wantStatus := start(native, args...)
			if out != wantOut || status != wantStatus || errs != "" || (i == 0) != (status == 7) {
				t.Errorf("%q: got %q %q %d, want %q %d", args, out, errs, status, wantOut, wantStatus)
			}
		}
	})
	for name, c := range map[string]struct {
		text    string
		sources []string
	}{
		"constructor": {"unsupported section __DATA,__mod_init_func", []string{"__attribute__((constructor)) static void f(void) {}\nint main(void) { return 0; }\n"}},
		"duplicate":   {"duplicate symbol _main", []string{"int main(void) { return 0; }\n", "int main(void) { return 1; }\n"}},
		"undefined":   {"_nowhere", []string{"void nowhere(void);\nint main(void) { nowhere(); return 0; }\n"}},
		"no-main":     {"_main", []string{"int other(void) { return 0; }\n"}},
		"section":     {"no section for section$start$__TEXT$__none", []string{"extern char lo __asm(\"section$start$__TEXT$__none\");\nint main(void) { return lo; }\n"}},
		// The runner's own names must stay invisible to a program.
		"private":  {"_kern_jit_tls_init", []string{"void kern_jit_tls_init(void);\nint main(void) { kern_jit_tls_init(); return 0; }\n"}},
		"absolute": {"unsupported absolute symbol", []string{"__asm__(\".globl _fixed\\n.set _fixed, 5\");\nint main(void) { return 0; }\n"}},
		"unwind":   {"ignored section", []string{"__asm__(\".section __DWARF,__debug_x\\n_note: .quad 1\\n.data\\n.p2align 3\\n.quad _note\");\nint main(void) { return 0; }\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			path, _ := stage(t, c.sources...)
			out, errs, status := start(path)
			if out != "" || status != 125 || !strings.Contains(errs, c.text) {
				t.Fatalf("got %q %q %d, want %q", out, errs, status, c.text)
			}
			if _, err := os.Stat(path + ".entered"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("recorded a start: %v", err)
			}
		})
	}
	t.Run("driver-exit", func(t *testing.T) {
		// The shell stands in for the driver. Its child inherits the
		// output pipe, so EOF proves it exited too. Bound the guest even
		// on a broken runner to leave no persistent test process.
		path, _ := stage(t, `#include <unistd.h>
int main(void) { write(1, "running", 7); sleep(5); write(1, "late", 4); return 1; }`)
		data, err := os.ReadFile(path + ".objects")
		if err != nil {
			t.Fatal(err)
		}
		copy(data, "KERNTST1\n")
		if err := os.WriteFile(path+".objects", data, 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/bin/sh", "-c", `"$1" --kern-observed 0 & read -r done`, "driver", path)
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = in.Close() }()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		cmd.Stdout = w
		if err := cmd.Start(); err != nil {
			_ = w.Close()
			t.Fatal(err)
		}
		defer func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}()
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := r.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		var buf [7]byte
		if _, err := io.ReadFull(r, buf[:]); err != nil || string(buf[:]) != "running" {
			t.Fatalf("guest startup: %q, %v", buf, err)
		}
		if _, err := fmt.Fprintln(in, "stop"); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		if n, err := r.Read(buf[:]); n != 0 || err != io.EOF {
			t.Fatalf("guest survived driver exit: %q, %v", buf[:n], err)
		}
	})
	t.Run("tests", func(t *testing.T) {
		const src = "#include <stdio.h>\n#include <unistd.h>\nint main(void) { printf(\"%d\", getpgrp() == getpid()); return 4; }\n"
		path, _ := stage(t, src)
		good, err := os.ReadFile(path + ".objects")
		if err != nil {
			t.Fatal(err)
		}
		data := append([]byte("KERNTST1\n"), good[9:]...)
		if err := os.WriteFile(path+".objects", data, 0600); err != nil {
			t.Fatal(err)
		}
		t.Run("standby", func(t *testing.T) {
			t.Setenv("KERN_DEV_JIT_PREWARM", "1")
			frame := func(path string) string {
				header := make([]byte, 16)
				binary.LittleEndian.PutUint64(header[8:], uint64(len(path)))
				return string(header) + path
			}
			prepare := func(path string) string {
				data := []byte(frame(path))
				data[15] |= 0x80
				return string(data)
			}
			// No request means the session closed before dispatch.
			for _, tc := range []struct {
				name, frame, stdout, stderr string
				status                      int
			}{
				{"idle", "", "", "", 0},
				{"cancel prepared", prepare(path), "P2", "", 0},
				{"prepared dispatch", prepare(path) + "G", "P21", "kern-test-ready\n", 4},
				{"invalid dispatch", prepare(path) + "X", "P2", "invalid test dispatch", 125},
				{"trailing dispatch", prepare(path) + "GG", "P2", "invalid test dispatch", 125},
				{"partial preparation", prepare(path)[:18], "", "invalid test request", 125},
				{"missing preparation", prepare(path + "-missing"), "P", "cannot open", 125},
				{"partial", frame(path)[:17], "", "invalid test request", 125},
				{"truncated", "short", "", "invalid test request", 125},
				{"relative", frame("relative"), "", "invalid test request", 125},
				{"nul", frame("/path\x00extra"), "", "invalid test request", 125},
				{"oversize", frame("/" + strings.Repeat("x", 4080)), "", "invalid test request", 125},
				{"dispatch", frame(path), "1", "kern-test-ready\n", 4},
			} {
				cmd := exec.Command(runner, "--kern-standby")
				cmd.Stdin = strings.NewReader(tc.frame)
				var stdout, stderr strings.Builder
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.status || stdout.String() != "1"+tc.stdout || (tc.status == 125 && !strings.Contains(stderr.String(), tc.stderr)) || (tc.status != 125 && stderr.String() != tc.stderr) {
					t.Errorf("%s: %v %q %q", tc.name, err, stdout.String(), stderr.String())
				}
			}
			for _, name := range []string{path, path + "-missing"} {
				if _, err := os.Stat(name + ".failed"); !os.IsNotExist(err) {
					t.Errorf("speculative failure escaped: %v", err)
				}
			}
		})
		// Only a watched process leads a group and reports its start.
		if out, errs, status := start(path, "--kern-observed", "0"); out != "1" || errs != "kern-test-ready\n" || status != 4 {
			t.Errorf("watched: %q %q %d", out, errs, status)
		}
		if out, errs, status := start(path, "--kern-trap-test", "0"); out != "0" || errs != "" || status != 4 {
			t.Errorf("nested: %q %q %d", out, errs, status)
		}
		for _, suffix := range []string{".entered", ".failed"} {
			if _, err := os.Stat(path + suffix); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s exists: %v", suffix, err)
			}
		}
		if err := os.WriteFile(path+".objects", data[:len(data)-1], 0600); err != nil {
			t.Fatal(err)
		}
		if _, errs, status := start(path, "--kern-trap-test", "0"); status != 125 || !strings.Contains(errs, "truncated bundle") {
			t.Errorf("nested failure: %q %d", errs, status)
		}
		if b, err := os.ReadFile(path + ".failed"); err != nil || !strings.Contains(string(b), "truncated bundle") {
			t.Errorf("recorded %q %v", b, err)
		}
	})
	t.Run("bundle", func(t *testing.T) {
		path, _ := stage(t, "int main(void) { return 0; }\n")
		good, err := os.ReadFile(path + ".objects")
		if err != nil {
			t.Fatal(err)
		}
		if _, errs, status := start(path); status != 0 || errs != "" {
			t.Fatalf("control: %q %d", errs, status)
		}
		if err := os.Remove(path + ".entered"); err != nil {
			t.Fatal(err)
		}
		patch := func(b []byte, at int, value byte) []byte {
			b = append([]byte{}, b...)
			b[at] = value
			return b
		}
		for name, data := range map[string][]byte{
			"empty": {}, "header": good[:5], "none": good[:9], "size": good[:12], "short": good[:len(good)-1],
			"foreign": append(append([]byte{}, good[:17]...), make([]byte, len(good)-17)...),
			"command": patch(good, 17+36, 0xff), "commands": patch(good, 17+16, 0xff), "symbols": patch(good, len(good)-1, 'x'),
		} {
			if err := os.WriteFile(path+".objects", data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, errs, status := start(path); status != 125 || !strings.Contains(errs, "kern-jit-runner: ") {
				t.Errorf("%s: %q %d", name, errs, status)
			}
		}
		if err := os.WriteFile(path+".objects", good, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path+".objects", 0666); err != nil {
			t.Fatal(err)
		}
		if _, errs, status := start(path); status != 125 || !strings.Contains(errs, "not a private file") {
			t.Errorf("writable: %q %d", errs, status)
		}
		if err := os.Remove(path + ".objects"); err != nil {
			t.Fatal(err)
		}
		if _, errs, status := start(path); status != 125 || !strings.Contains(errs, "cannot open") {
			t.Errorf("missing: %q %d", errs, status)
		}
		if _, err := os.Stat(path + ".entered"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("recorded a start: %v", err)
		}
	})
}

// Arrange a runtime change after the initial snapshot, or a staging error
// after object compilation. Neither request may start the edited test.
func TestSelfhostJITStageValidation(t *testing.T) {
	jitRunner(t)
	dir, write, _ := selfhostJSONProject(t)
	root, std, _ := privateRuntime(t, dir, write)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	const wrapper = `#!/bin/sh
for arg in "$@"; do
    case "$arg" in
        *.ll)
            if [ -f edit-header ]; then echo >> private/runtime/hosted/src/kern_rt.h; fi
            if [ -f block-stage ]; then touch "${arg%/*}/suite"; fi
            ;;
    esac
done
exec "$REAL_CLANG" "$@"
`
	if err := os.WriteFile(filepath.Join(tools, "clang"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REAL_CLANG", clang)
	t.Setenv("PATH", tools+":"+os.Getenv("PATH"))
	t.Setenv("KERN_LLVM_WORKER", "")
	t.Setenv("KERN_DEV_JIT_PREWARM", "1")
	write("a_test.kern", "module app\nfunc test_a() {}\n")
	dev := nativeDev(t, dir, "--stdio", "--engine=jit", "--root", root, "--std", std, "a_test.kern")
	if r := dev("test"); !r.OK {
		t.Fatal(r.Diagnostics)
	}
	write("a_test.kern", `module app
import "std/io"
func test_a() { result := io.write_file("ran", "yes") }
`)
	write("edit-header", "")
	r := dev("test")
	if r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "INTERNAL" || !strings.Contains(r.Diagnostics[0].Message, "BUILD_LINK") {
		t.Fatalf("runtime validation: %+v %+v", r.Diagnostics, r.Result)
	}
	if err := os.Remove(filepath.Join(dir, "edit-header")); err != nil {
		t.Fatal(err)
	}
	// Staging I/O errors terminate the session with status 3.
	write("block-stage", "")
	cmd := exec.Command(frontBinaryAt(t, "debug"), "dev", "--stdio", "--engine=jit", "--root", root, "--std", std, "a_test.kern")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader("test\n")
	out, err := cmd.Output()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 3 || !strings.Contains(string(out), "development cycle I/O failure") {
		t.Fatalf("staging failure: %s %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
		t.Fatalf("unexpected guest marker: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "block-stage")); err != nil {
		t.Fatal(err)
	}
	if r := dev("test"); !r.OK || r.Result.Tests.Pass != 1 {
		t.Fatalf("repair: %+v %+v", r.Diagnostics, r.Result)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "ran")); err != nil || string(data) != "yes" {
		t.Fatalf("missing marker: %q %v", data, err)
	}
}
