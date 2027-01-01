package tests

import (
	"bufio"
	"bytes"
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

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/testrun"
)

type devReply struct {
	OK          bool
	Schema      string `json:"schema_version"`
	Diagnostics []diag.Diagnostic
	Result      *struct {
		Action                  string
		Sequence, Modules, Hits int
		Trees                   int `json:"trees_reused"`
		Rechecked               []string
		Function                string
		Functions               []string
		Initializers            []string
		Selection               *testrun.Selection
		Omitted                 int
		Tests                   *struct{ Pass, Fail, Skipped int }
		Reused                  bool `json:"binary_reused"`
		ImageReused             bool `json:"image_reused"`
		Objects                 *struct {
			Planned        bool `json:"planned_link"`
			LinkPlanReused bool `json:"link_plan_reused"`
			FastLink       bool `json:"fast_link"`
			Units, Hits    int
		}
		Failures []struct {
			Name, Status string
			Prop         *testrun.PropResult
			Runs         []struct {
				backtraceRecord
				Engine, Outcome, Stdout string
				Status                  int
				Trap                    any
				Truncated               bool `json:"stdout_truncated"`
			}
		}
		Cases       int `json:"property_cases"`
		Retries     int `json:"property_retries"`
		Regressions int `json:"regression_cases"`
		Captured    []string
		Coverage    map[string]*testrun.GuideStats
		Output      string
		Run         *struct {
			backtraceRecord
			trapLine
			Engine, Outcome, Stdout, Stderr string
			Status                          int
			StderrTruncated                 bool `json:"stderr_truncated"`
		}
	}
}

func (r devReply) checkedFunctions() []string {
	if r.Result.Function != "" {
		return []string{r.Result.Function}
	}
	return r.Result.Functions
}

// Keep stdin open until the last response. Reading all input before
// responding would deadlock a real editor even if a shell pipeline works.
func nativeDev(t *testing.T, dir string, args ...string) func(string) devReply {
	t.Helper()
	// Two live sessions may share a project. Check only this session at EOF.
	return nativeDevWithScratch(t, dir, t.TempDir(), args...)
}

func nativeDevWithScratch(t *testing.T, dir, scratch string, args ...string) func(string) devReply {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	// Build a debug compiler by default. An explicit KERN_FRONT may point
	// at a packaged release, which never emits allocation reports.
	supplied := os.Getenv("KERN_FRONT") != ""
	bin := frontBinaryAt(t, "debug")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	cmd := exec.CommandContext(ctx, bin, append([]string{"dev"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "TMPDIR="+scratch, "KERN_ALLOC_REPORT=1")
	input, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	stdio := strings.Contains(strings.Join(args, " "), "--stdio")
	t.Cleanup(func() {
		defer cancel()
		if err := input.Close(); err != nil {
			t.Errorf("close dev input: %v", err)
		}
		if !stdio {
			_ = cmd.Process.Signal(os.Interrupt)
		}
		err := cmd.Wait()
		if paths, _ := filepath.Glob(filepath.Join(scratch, "kern-dev-*")); len(paths) > 0 {
			t.Errorf("leaked scratch %v", paths)
		}
		if err == nil && supplied && stderr.Len() == 0 {
			// Confirm that this compiler also omits the report on a clean
			// exit outside dev. A missing debug report is still a failure.
			probe := exec.CommandContext(ctx, bin, "--version")
			probe.Dir, probe.Env, probe.Stderr = dir, cmd.Env, &stderr
			if err := probe.Run(); err == nil && stderr.Len() == 0 {
				return
			}
			t.Fatalf("dev omitted the allocation report, version probe: %s", stderr.String())
		}
		if err != nil || !strings.Contains(stderr.String(), `"live":0,"live_bytes":0`) {
			t.Errorf("dev at EOF: %v %.480s", err, stderr.String())
		}
	})
	lines := bufio.NewReader(output)
	seq := 0
	return func(action string) devReply {
		t.Helper()
		if stdio {
			if _, err := fmt.Fprintln(input, action); err != nil {
				t.Fatal(err)
			}
		}
		line, err := lines.ReadBytes('\n')
		var r devReply
		if err != nil || json.Unmarshal(line, &r) != nil || r.Schema != "0.6" || r.Diagnostics == nil {
			t.Fatalf("%q response %v %.500s", action, err, line)
		}
		if r.Result != nil {
			seq++
			if r.Result.Sequence != seq || r.Result.Action != strings.Fields(action)[0] || r.Result.Rechecked == nil {
				t.Fatalf("bad result: %.500s", line)
			}
		}
		return r
	}
}

func TestSelfhostDevChecks(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	const lib = "module lib\nstruct Cell { n: u64 }\nimpl Cell { func Score(view self) -> u64 { return self.n } }\nfunc Identity[T: Copy](x: T) -> T { return x }\n"
	const app = "module app\nimport \"lib\"\nfunc read(c: view[lib.Cell]) -> u64 { return lib.Identity(c.Score()) }\nfunc other() -> u64 { return 1u64 }\n"
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", app)
	write("lib/lib.kern", lib)
	dev := nativeDev(t, dir, "--stdio")
	check := func(status int, hits int, functions ...string) {
		t.Helper()
		r := dev("check")
		ref := run(status, &diag.CheckResult{}, "check")
		if r.OK != (status == 0) || r.Result == nil || !reflect.DeepEqual(r.Diagnostics, ref) {
			t.Fatalf("session %+v, clean %+v", r.Diagnostics, ref)
		}
		x := r.Result
		if hits >= 0 && (x.Modules != 2 || x.Hits != hits) {
			t.Fatalf("want %d hits got %+v", hits, x)
		}
		if names := r.checkedFunctions(); !reflect.DeepEqual(names, functions) {
			t.Fatalf("checked %v want %v", names, functions)
		}
	}
	check(0, 0)
	check(0, 2)
	info, _ := os.Stat(filepath.Join(dir, "app.kern"))
	write("app.kern", strings.Replace(app, "1u64", "2u64", 1))
	if err := os.Chtimes(filepath.Join(dir, "app.kern"), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	check(0, 1, "app.other")
	edit := strings.Replace(lib, "return self.n", "return self.n + 5u64", 1)
	edit = strings.Replace(edit, "return x", "y := x; return y", 1)
	write("lib/lib.kern", edit)
	check(0, 1, "lib.Cell.Score", "lib.Identity")
	write("lib/lib.kern", strings.Replace(edit, "self.n + 5u64", "false", 1))
	check(2, 1, "lib.Cell.Score")
	check(2, 1, "lib.Cell.Score")
	// Editing the caller must not hide the outstanding error in the callee.
	write("app.kern", app)
	check(2, 0, "app.other", "lib.Cell.Score")
	write("lib/lib.kern", lib)
	check(0, 0, "app.other", "lib.Cell.Score", "lib.Identity")
	write("lib/lib.kern", strings.Replace(lib, "Score", "renamed", 1))
	check(2, 0)
	write("lib/lib.kern", lib)
	check(0, 2)
	write("extra_test.kern", "module app\nfunc test_oops(){ expect(false) }\n")
	check(0, 0)
	write("extra_test.kern", "module app\nfunc test_oops(){ invalid() }\n")
	check(2, 1, "app.test_oops")
	write("extra_test.kern", "module app\nfunc broken(\n")
	check(2, -1)
	if err := os.Remove(filepath.Join(dir, "extra_test.kern")); err != nil {
		t.Fatal(err)
	}
	check(0, 0)
	write("kern.mod", "{")
	r := dev("check")
	if r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "PROJECT_INVALID" {
		t.Fatal(r)
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	check(0, 2)
	write("kern.mod", `{"entry":"app.kern","opt":"release"}`)
	check(0, 0)
	if bad := dev("nonsense"); bad.OK || bad.Result != nil || bad.Diagnostics[0].Code != "API_UNKNOWN_COMMAND" {
		t.Fatal(bad)
	}
	check(0, 2)
}

func TestSelfhostDevCheckRecovery(t *testing.T) {
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			dir, write, clean := selfhostJSONProject(t)
			opt := "--opt=" + mode
			dev := nativeDev(t, dir, "--stdio", opt, "main.kern")
			check := func(status, hits int, function string) {
				t.Helper()
				r := dev("check")
				want := clean(status, &diag.CheckResult{}, "check", opt, "main.kern")
				if r.OK != (status == 0) || !reflect.DeepEqual(r.Diagnostics, want) {
					t.Fatalf("session %+v, clean %+v", r.Diagnostics, want)
				}
				if x := r.Result; x == nil || x.Hits != hits || x.Function != function || len(x.Functions) != 0 {
					t.Fatalf("want %d hits, function %q, got %+v", hits, function, x)
				}
			}
			const main = "module app\nfunc f() -> u64 { return 1u64 }\n"
			const second = "module app\nfunc test_b() {}\n"
			write("a_test.kern", "module app\nfunc test_a() {}\n")
			write("b_test.kern", second)
			write("main.kern", strings.Replace(main, "1u64", "false", 1))
			check(2, 0, "")
			check(2, 0, "")
			write("main.kern", main)
			check(0, 0, "")
			// Skip the unrelated first sibling and load a broken second
			// into its slot. Rollback must retain both originals.
			write("main.kern", strings.Replace(main, "app", "changed", 1))
			write("b_test.kern", "module changed\nfunc test_b() { expect(1u64) }\n")
			check(2, 0, "")
			write("main.kern", main)
			write("b_test.kern", second)
			check(0, 1, "")
			write("main.kern", "module app\nfunc f(")
			check(2, 0, "")
			write("main.kern", strings.Replace(main, "1u64", "2u64", 1))
			check(0, 0, "app.f")
		})
	}
}

func TestSelfhostDevValueEdits(t *testing.T) {
	const src = `module app
const step: u64 = 1u64
thread_local total: i32 = -2i32
struct Item nocopy { n: u64 }
impl Item {
    func first(view self) -> u64 { return self.n }
    destructor(edit self) { self.n = step }
    func last(view self) -> u64 { return step }
}
func f() -> u64 { return step }
`
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			dir, write, clean := selfhostJSONProject(t)
			opt := "--opt=" + mode
			dev := nativeDev(t, dir, "--stdio", opt, "app.kern")
			check := func(source string, code diag.Code, functions, values string) {
				t.Helper()
				write("app.kern", source)
				status := 0
				if code != "" {
					status = 2
				}
				r := dev("check")
				want := clean(status, &diag.CheckResult{}, "check", opt, "app.kern")
				if r.OK != (status == 0) || !reflect.DeepEqual(r.Diagnostics, want) ||
					(code != "" && (len(want) == 0 || want[0].Code != code)) {
					t.Fatalf("want %s, session %+v, clean %+v", code, r.Diagnostics, want)
				}
				if x := r.Result; x == nil || strings.Join(r.checkedFunctions(), " ") != functions || strings.Join(x.Initializers, " ") != values {
					t.Fatalf("want functions %q values %q, got %+v", functions, values, x)
				}
			}
			check(src, "", "", "")
			check(strings.Replace(src, "1u64", "false", 1), "TYPE_MISMATCH", "", "app.step")
			check(strings.Replace(src, "-2i32", "true", 1), "TLS_INVALID_DECL", "", "app.total")
			both := strings.NewReplacer("1u64", "1u64 + 3u64", "-2i32", "zero()", "return step", "return step + 1u64").Replace(src)
			check(both, "", "app.Item.last app.f", "app.step app.total")
			const dtor = "app.Item.destructor"
			edit := func(body string) string { return strings.Replace(both, "self.n = step", body, 1) }
			check(edit("self.n = false"), "TYPE_MISMATCH", dtor, "")
			check(edit("v := Vec[u64].new(); moved := v; v.push(1u64)"), "OWN_USE_AFTER_MOVE", dtor, "")
			check(edit("self.n = 0u64"), "", dtor, "")
			check(strings.Replace(src, "i32 = -2i32", "u64 = 0u64", 1), "", "", "")
			budget := "module app\nconst n: u64 = 1u64\nbudget { bounds_checks 0 }\nfunc f() -> u64 { return n }\n"
			check(budget, "", "", "")
			check(strings.Replace(budget, "1u64", "2u64", 1), "", "", "")
		})
	}
}

func TestSelfhostDevCaptureEdits(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	dev := nativeDev(t, dir, "--stdio", "main.kern")
	const prefix = "module app\nfunc run(fn: closure()) { fn() }\nfunc f(c: bool) { v := Vec[u8].new(); "
	const suffix = "run(|| { v = Vec[u8].new() }) }\n"
	for _, tc := range []struct {
		body, function string
		code           diag.Code
	}{
		{"", "", ""},
		{"drop(v); ", "app.f", "OWN_USE_AFTER_MOVE"},
		{"if c { drop(v) } else { return }; ", "app.f", "OWN_USE_AFTER_MOVE"},
		{"drop(v); v = Vec[u8].new(); ", "app.f", ""},
		{"while true { drop(v); break }; ", "app.f", "OWN_USE_AFTER_MOVE"},
		{"", "app.f", ""},
	} {
		write("main.kern", prefix+tc.body+suffix)
		status := 0
		if tc.code != "" {
			status = 2
		}
		got := dev("check")
		want := clean(status, &diag.CheckResult{}, "check", "main.kern")
		if got.OK != (status == 0) || got.Result == nil || got.Result.Function != tc.function ||
			!reflect.DeepEqual(got.Diagnostics, want) || (tc.code != "" && (len(want) != 1 || want[0].Code != tc.code)) {
			t.Fatalf("%q: result %+v diagnostics %+v, clean %+v", tc.body, got.Result, got.Diagnostics, want)
		}
	}
}

func TestSelfhostDevWorkerEdits(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	dev := nativeDev(t, dir, "--stdio", "main.kern")
	const prefix = `module app
func read(x: view[u8]) {}
func alias(s: edit[Scope]) -> edit[Scope] { return s }
func twice(fn: closure()) { fn(); fn() }
func work(c: bool) {
    x := 0u8
    with s := thread.scope() {
        twice(|| { if c { with t := alias(s) { j := t.spawn(read, x); return } } })
`
	const suffix = "\n    }\n}\n"
	for i, edit := range []struct {
		body   string
		status int
	}{{"n := x", 0}, {"x = 1", 2}, {"y := x", 0}, {"x = 2", 2}, {"n := x", 0}} {
		body, status := edit.body, edit.status
		write("main.kern", prefix+body+suffix)
		r := dev("check")
		want := clean(status, &diag.CheckResult{}, "check", "main.kern")
		if status == 2 && (len(want) != 1 || want[0].Code != "ACC_CONFLICT") {
			t.Fatalf("%s: expected a worker conflict, got %v", body, want)
		}
		if r.OK != (status == 0) || r.Result == nil || !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("%s: session %+v, clean %+v", body, r.Diagnostics, want)
		}
		if i > 0 && r.Result.Function != "app.work" {
			t.Fatalf("expected incremental check of app.work, got %+v", r.Result)
		}
	}
}

func TestSelfhostDevTests(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("app.kern", "module app\nfunc value() -> u64 { return 42u64 }\n")
	write("app_test.kern", "module app\nfunc test_answer(){expect(value()==42u64)}\nfunc test_other(){}\n")
	session := nativeDev(t, dir, "--stdio", "--run=answer", "app.kern")
	test := func(ok, cached bool) {
		t.Helper()
		r := session("test")
		if r.OK != ok || r.Result == nil || r.Result.Tests == nil || r.Result.Reused != cached || r.Result.Tests.Pass+r.Result.Tests.Fail != 1 {
			t.Fatalf("want ok=%v cached=%v, got %+v diagnostics=%+v", ok, cached, r.Result, r.Diagnostics)
		}
		if !ok && (len(r.Result.Failures) != 1 || r.Result.Failures[0].Name != "app.test_answer") {
			t.Fatal(r.Result.Failures)
		}
	}
	test(true, false)
	test(true, true)
	write("app.kern", "module app\nfunc value() -> u64 { return 41u64 }\n")
	if r := session("check"); !r.OK || r.Result.Function != "app.value" {
		t.Fatal(r)
	}
	test(false, false)
	test(false, true)
	write("app.kern", "module app\nfunc value() -> u64 { return 42u64 }\n")
	test(true, false)
	write("app_test.kern", "module app\nfunc test_answer(){expect(true)}\n")
	test(true, false)
	if err := os.Remove(filepath.Join(dir, "app_test.kern")); err != nil {
		t.Fatal(err)
	}
	r := session("test")
	if !r.OK || r.Result.Tests == nil || r.Result.Tests.Pass != 0 || r.Result.Reused {
		t.Fatal(r)
	}
}

// A truncate followed by a delayed write is two observable saves.
// Publish each snapshot atomically so the test can assert exact sequence numbers.
func watchSave(t *testing.T, dir, name, src string) {
	t.Helper()
	tmp := filepath.Join(dir, ".pending")
	if err := os.WriteFile(tmp, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
}

func TestSelfhostDevWatch(t *testing.T) {
	dir, _, _ := selfhostJSONProject(t)
	write := func(name, src string) { watchSave(t, dir, name, src) }
	const init = "module app\nfunc f() -> u64 { return 1u64 }\n"
	write("a.kern", init)
	read := nativeDev(t, dir, "--json", "--check-only", "a.kern")
	if r := read("check"); !r.OK {
		t.Fatal(r)
	}
	write("a.kern", strings.Replace(init, "1u64", "false", 1))
	if r := read("check"); r.OK || r.Result.Function != "app.f" || len(r.Diagnostics) == 0 {
		t.Fatal(r)
	}
	write("a.kern", "")
	if r := read("check"); r.OK || len(r.Diagnostics) == 0 || r.Diagnostics[0].Code != "SYNTAX" {
		t.Fatal(r)
	}
	write("a.kern", init)
	if r := read("check"); !r.OK || r.Result.Hits != 1 {
		t.Fatal(r)
	}
	write("a.kern", strings.Replace(init, "1u64", "2u64", 1))
	if r := read("check"); !r.OK || r.Result.Function != "app.f" {
		t.Fatal(r)
	}
}

func TestSelfhostDevApplication(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const app = `module app
import "std/io"
func main() -> i32 {
    args := io.args()
    if args.len() > 1usize { print_str(args.get(1usize).as_view()) }
    match io.read_stdin() {
        Ok(text) => print_str(text.as_view())
        Err(e) => return 2i32
    }
    return 0i32
}
`
	write("app.kern", app)
	write("bad_test.kern", "module app\nfunc broken(\n")
	session := nativeDev(t, dir, "--stdio", "-o", "demo", "app.kern")
	if r := session("check"); r.OK || len(r.Diagnostics) == 0 {
		t.Fatal("check missed invalid test")
	}
	if r := session(`run {"args":["hello "],"stdin":"there\n"}`); !r.OK || r.Result.Run == nil || r.Result.Run.Stdout != "hello there\n" || r.Result.Run.Engine != "native" || r.Result.Reused {
		t.Fatalf("run %+v, diagnostics %+v", r.Result, r.Diagnostics)
	}
	if r := session("run"); !r.OK || r.Result.Run.Stdout != "" || !r.Result.Reused {
		t.Fatalf("stale arguments: %+v", r.Result)
	}
	for _, cmd := range []string{`run {"other":true}`, `run {"args":[3]}`, `run {"stdin":2}`, `run {"args":["\u0000"]}`} {
		if r := session(cmd); r.OK || r.Result != nil || r.Diagnostics[0].Code != "API_MALFORMED_REQUEST" {
			t.Fatal(r)
		}
	}
	if r := session("build"); !r.OK || r.Result.Output != "demo" || !r.Result.Reused {
		t.Fatalf("build %+v", r)
	}
	exe := filepath.Join(dir, "demo")
	if got, err := exec.Command(exe, "yes").Output(); err != nil || string(got) != "yes" {
		t.Fatalf("binary %q %v", got, err)
	}
	old, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	write("app.kern", strings.Replace(app, "return 0i32", "return false", 1))
	if r := session("build"); r.OK || r.Diagnostics[0].Code != "TYPE_MISMATCH" {
		t.Fatal(r)
	}
	after, err := os.ReadFile(exe)
	if err != nil || !bytes.Equal(old, after) {
		t.Fatal("failed rebuild overwrote output")
	}
	write("app.kern", strings.Replace(app, "return 0i32", "return 7i32", 1))
	if r := session("run"); r.OK || r.Result.Run.Status != 7 || r.Result.Reused {
		t.Fatalf("exit %+v", r)
	}
}

func TestSelfhostDevCapture(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const bad = "module app\n//! prop: cases=4\nfunc test_small(x: u16) { expect(x < 19u16) }\n"
	write("p_test.kern", bad)
	dev := nativeDev(t, dir, "--stdio", "--run=small", "--replay=13", "p_test.kern")
	r := dev("test")
	if r.OK || r.Result == nil || r.Result.Cases != 1 || r.Result.Tests.Fail != 1 {
		t.Fatalf("%+v", r)
	}
	write("p_test.kern", strings.Replace(bad, "x < 19u16", "true", 1))
	r = dev("capture")
	if !r.OK || len(r.Result.Captured) != 1 {
		t.Fatalf("capture %+v", r)
	}
	path := filepath.Join(dir, r.Result.Captured[0])
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte("13")) {
		t.Fatal(string(data), err)
	}
	if r := dev("capture"); r.OK || r.Result != nil {
		t.Fatal(r)
	}
	session := nativeDev(t, dir, "--stdio", "p_test.kern")
	if r := session("test"); !r.OK || r.Result.Cases != 4 || r.Result.Regressions != 1 {
		t.Fatalf("saved %+v", r)
	}
	write(r.Result.Captured[0], "{")
	if r := session("test"); r.OK || r.Diagnostics[0].Code != "TEST_REGRESSION" {
		t.Fatal(r)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if r := session("test"); !r.OK || r.Result.Regressions != 0 || !r.Result.Reused {
		t.Fatal(r)
	}
}

func TestSelfhostDevOnce(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const src = "module app\nfunc main() -> i32 { return 0i32 }\n"
	write("app.kern", src)
	for _, args := range [][]string{{"--once", "--check-only"}, {"--once", "--build", "-o", "result"}, {"--once"}} {
		data := sourceCommand(t, dir, nil, 0, append(append([]string{"dev", "--json"}, args...), "app.kern")...)
		var r devReply
		if json.Unmarshal(data, &r) != nil || !r.OK || r.Result.Sequence != 1 {
			t.Fatal(string(data))
		}
	}
	for _, args := range [][]string{{"--once", "--affected"}, {"--stdio", "--explain"}, {"--affected", "--check-only"}, {"--stdio", "--once"}, {"--stdio", "--check-only"}, {"--build"}, {"--once", "--build", "-o", "app.kern"}, {"--once", "--check-only", "--run=f"}} {
		data := sourceCommand(t, dir, nil, 2, append(append([]string{"dev", "--json"}, args...), "app.kern")...)
		var r devReply
		if json.Unmarshal(data, &r) != nil || r.OK || len(r.Diagnostics) == 0 || r.Diagnostics[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatal(string(data))
		}
	}
	after, err := os.ReadFile(filepath.Join(dir, "app.kern"))
	if err != nil || string(after) != src {
		t.Fatal("modified input")
	}
}

func TestSelfhostDevDependencies(t *testing.T) {
	dir, write, check := selfhostJSONProject(t)
	const original = "module app\nfunc sink(b: own Box[u64]) {}\nfunc f() -> u64 { b := Box.new(1u64); sink(b); return 0u64 }\n"
	write("app.kern", original)
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	expect := func(code diag.Code, partial string) {
		t.Helper()
		status := 0
		if code != "" {
			status = 2
		}
		r := dev("check")
		ref := check(status, &diag.CheckResult{}, "check", "app.kern")
		if r.OK != (code == "") || r.Result == nil || r.Result.Function != partial || !reflect.DeepEqual(r.Diagnostics, ref) ||
			(code != "" && (len(ref) == 0 || ref[0].Code != code)) {
			t.Fatalf("want %s on %q, result %+v session %+v clean %+v", code, partial, r.Result, r.Diagnostics, ref)
		}
	}
	expect("", "")
	write("app.kern", strings.Replace(original, "return 0u64", "return b.get()", 1))
	expect("OWN_USE_AFTER_MOVE", "app.f")
	const budget = "module app\nbudget { bounds_checks 0 }\nfunc pick(xs: view[]u64, i: usize) -> u64 { if i < len(xs) { return xs[i] }; return 0 }\n"
	write("app.kern", budget)
	expect("", "")
	write("app.kern", strings.Replace(budget, "if i < len(xs) { return xs[i] }; return 0", "return xs[i]", 1))
	expect("BUDGET_EXCEEDED", "")
	const constant = "module app\nconst value: u64 = 1u64\nfunc f() -> u64 { return value }\n"
	write("app.kern", constant)
	expect("", "")
	write("app.kern", strings.Replace(constant, "1u64", "false", 1))
	expect("TYPE_MISMATCH", "")
}

func TestSelfhostDevRuntimeInputs(t *testing.T) {
	testDevRuntimeInputs(t, "native")
}

func TestSelfhostJITRuntimeInputs(t *testing.T) {
	jitRunner(t)
	t.Setenv("KERN_DEV_JIT_PREWARM", "1")
	testDevRuntimeInputs(t, "jit")
}

func testDevRuntimeInputs(t *testing.T, engine string) {
	dir, write, _ := selfhostJSONProject(t)
	root := t.TempDir()
	runtime := filepath.Join(root, "runtime/hosted/src")
	if err := os.MkdirAll(runtime, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(runtime, os.DirFS("../runtime/hosted/src")); err != nil {
		t.Fatal(err)
	}
	helper, err := os.ReadFile("../selfhost/test_runner.c")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "selfhost"), 0700); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(root, "selfhost/test_runner.c")
	if err := os.WriteFile(runner, helper, 0600); err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	write("a_test.kern", "module app\nimport \"std/io\"\nfunc test_marker() { expect(io.exists(\"marker\")) }\n")
	session := nativeDev(t, dir, "--stdio", "--engine="+engine, "--root", root, "--std", std, "a_test.kern")
	test := func(ok, cached bool) {
		t.Helper()
		r := session("test")
		if r.OK != ok || r.Result == nil || r.Result.Reused != cached || r.Result.Tests == nil || r.Result.Tests.Pass+r.Result.Tests.Fail != 1 {
			t.Fatalf("expected ok=%t reused=%t, result %+v diagnostics %+v", ok, cached, r.Result, r.Diagnostics)
		}
	}
	test(false, false)
	write("marker", "exists")
	test(true, true)
	if err := os.WriteFile(runner, append(helper, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	test(true, false)
	path := filepath.Join(runtime, "kern_rt.h")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, "\n// A\n"...), 0600); err != nil {
		t.Fatal(err)
	}
	test(true, false)
	test(true, true)
	// A warm session still checks bytes when both size and mtime match.
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, "\n// B\n"...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	test(true, false)
	test(true, true)
	if engine == "jit" {
		// Change a verdict without changing the project. A stale bundle
		// could still pass even if the reply claimed a cache miss.
		changed := bytes.Replace(helper, []byte("selected();\n    return 0;"), []byte("selected();\n    return 1;"), 1)
		if bytes.Equal(changed, helper) {
			t.Fatal("normal test entry not found")
		}
		if err := os.WriteFile(runner, changed, 0600); err != nil {
			t.Fatal(err)
		}
		test(false, false)
		test(false, true)
		if err := os.WriteFile(runner, helper, 0600); err != nil {
			t.Fatal(err)
		}
		test(true, false)
		test(true, true)
	}
}

func TestSelfhostDevInterpretedApplication(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const app = `module app
import "std/io"
func main() -> i32 {
    args := io.args()
    print_str(args.get(0usize).as_view())
    if args.len() > 1usize { print_str(args.get(1usize).as_view()) }
    match io.read_stdin() {
        Ok(text) => print_str(text.as_view())
        Err(e) => return 2i32
    }
    return 0i32
}
`
	write("app.kern", app)
	write("app_test.kern", "module app\nfunc test_ok() { expect(true) }\n")
	const run = `run {"engine":"interp"}`
	t.Run("without-clang", func(t *testing.T) {
		t.Setenv("KERN_FRONT", frontBinaryAt(t, "debug"))
		t.Setenv("PATH", t.TempDir())
		session := nativeDev(t, dir, "--stdio", "--engine=interp", "--backtrace", "--trim-paths", "--timeout=2", "app.kern")
		for _, bad := range []string{`run {"engine":"typo"}`, `run {"engine":true}`} {
			if r := session(bad); r.OK || r.Result != nil || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "API_MALFORMED_REQUEST" {
				t.Fatal(r)
			}
		}
		if r := session(`run {"engine":"interp","args":["--help"],"stdin":"hello\u0000\n"}`); !r.OK || r.Result == nil || r.Result.Run == nil ||
			r.Result.Run.Engine != "interp" || r.Result.Run.Stdout != "app.kern--helphello\x00\n" || r.Result.Run.Stderr != "" || r.Result.Reused {
			t.Fatalf("first run %+v %v", r.Result, r.Diagnostics)
		}
		for range 2 {
			if r := session("test"); !r.OK || r.Result.Tests.Pass != 1 {
				t.Fatalf("test %+v %v", r.Result, r.Diagnostics)
			}
			if r := session(run); !r.OK || !r.Result.Reused || r.Result.Run.Stdout != "app.kern" {
				t.Fatalf("warm run %+v %v", r.Result, r.Diagnostics)
			}
		}
		write("app.kern", "module app\nfunc main(\n")
		if r := session(run); r.OK || len(r.Diagnostics) == 0 || r.Result.Run != nil {
			t.Fatalf("invalid edit %+v", r)
		}
		write("app.kern", "module app\nfunc fail() { trap() }\nfunc main() { eprint_str(\"prefix\"); fail() }\n")
		if r := session(run); r.OK || r.Result.Run == nil || r.Result.Run.Outcome != "trap" || r.Result.Run.Status != 134 ||
			r.Result.Run.Trap.File != "app.kern" || functions(r.Result.Run.backtraceRecord) != "app.fail app.main" || !strings.HasPrefix(r.Result.Run.Stderr, "prefix{") {
			t.Fatalf("trap %+v %v", r.Result, r.Diagnostics)
		}
		write("app.kern", `module app
func main() -> i32 { eprint_str("{\"trap\":{\"kind\":\"explicit\"}}\n"); return 134i32 }
`)
		if r := session(run); r.OK || r.Result.Run.Outcome != "exit" || r.Result.Run.Status != 134 || r.Result.Run.Stderr != "{\"trap\":{\"kind\":\"explicit\"}}\n" {
			t.Fatalf("exit %+v", r.Result.Run)
		}
		write("app.kern", "module app\nfunc main() { while true {} }\n")
		if r := session(run); r.OK || r.Result.Run == nil || r.Result.Run.Outcome != "timeout" {
			t.Fatalf("timeout %+v %v", r.Result, r.Diagnostics)
		}
		write("app.kern", app)
		if r := session(run); !r.OK || r.Result.Run.Stdout != "app.kern" || r.Result.Reused {
			t.Fatalf("after timeout %+v %v", r.Result, r.Diagnostics)
		}
	})
	t.Run("switch", func(t *testing.T) {
		write("app.kern", app)
		write("kern.mod", `{"entry":"app.kern"}`)
		session := nativeDev(t, dir, "--stdio", "--opt=release", "-o", "demo")
		if r := session(run); !r.OK || r.Result.Run.Engine != "interp" {
			t.Fatalf("release %+v %v", r.Result, r.Diagnostics)
		}
		if r := session("build"); !r.OK || r.Result.Reused || r.Result.Output != "demo" {
			t.Fatalf("build %+v %v", r.Result, r.Diagnostics)
		}
		for _, cmd := range []string{"run", `run {"engine":"native"}`} {
			if r := session(cmd); !r.OK || r.Result.Run.Engine != "native" || !r.Result.Reused {
				t.Fatalf("native %+v %v", r.Result, r.Diagnostics)
			}
		}
		if r := session(run); !r.OK || r.Result.Run.Engine != "interp" || r.Result.Run.Stdout != "app.kern" {
			t.Fatalf("switch back %+v %v", r.Result, r.Diagnostics)
		}
	})
}

func TestSelfhostDevIncrementalCache(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	const lib = `module lib
interface Score { func Points(view self) -> u64 }
struct Wrap[T] { Val: T }
impl Wrap[T] {
    func Get(view self) -> T where T: Copy { return self.Val }
    func Measure(view self) -> u64 where T: Score { return self.Val.Points() }
}
struct Counter nocopy { N: u64 }
impl Score for Counter {
    func Points(view self) -> u64 { return self.N }
}
impl Counter {
    func Bump(edit self, delta: u64) -> u64 { return self.N + delta }
    destructor(edit self) { self.N = 0u64 }
}
`
	const app = `module app
import "lib"
import "std/time"

union Shape { Empty; Dot(u64) }
union Other { Empty }

const label: view[]u8 = "ok"
thread_local count: u64 = 1u64

func head(x: u64) -> u64 {
    return x + 1u64
}

func keeper() -> u64 {
    acquire := 7u64
    return acquire
}

func use_all(v: u64) -> u64 needs { time.clock } {
    var a: Shape = Empty
    var b: Other = Empty
    w := lib.Wrap[u64] { Val: v }
    c := lib.Counter { N: v }
    wc := lib.Wrap[lib.Counter] { Val: c }
    n := clock.now_ns()
    return w.Get() + wc.Measure() + n + count
}

func atomic_probe(a: view[Atomic[u64]]) -> u64 {
    return a.load(relaxed)
}
`
	write("kern.mod", `{"entry":"app.kern"}`)
	write("lib/lib.kern", lib)
	write("app.kern", app)

	dev := nativeDev(t, dir, "--stdio")
	check := func(status int, hits int, functions []string, initializers []string) {
		t.Helper()
		r := dev("check")
		want := clean(status, &diag.CheckResult{}, "check")
		if r.OK != (status == 0) || r.Result == nil || !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("status=%d session=%+v clean=%+v", status, r.Diagnostics, want)
		}
		if hits >= 0 && (r.Result.Modules != 2 || r.Result.Hits != hits) {
			t.Fatalf("want %d hits got %+v", hits, r.Result)
		}
		gotFns := r.checkedFunctions()
		if len(gotFns) == 0 {
			gotFns = nil
		}
		if !reflect.DeepEqual(gotFns, functions) {
			t.Fatalf("functions got %v want %v", gotFns, functions)
		}
		gotInits := r.Result.Initializers
		if len(gotInits) == 0 {
			gotInits = nil
		}
		if !reflect.DeepEqual(gotInits, initializers) {
			t.Fatalf("initializers got %v want %v", gotInits, initializers)
		}
	}

	// Cold check + unchanged fast-path check.
	check(0, 0, nil, nil)
	check(0, 2, nil, nil)

	// Grow the first function so every subsequent AST node ID in app.kern shifts.
	grown := strings.Replace(app, "return x + 1u64", "a := x + 1u64\n    b := a + 2u64\n    c := b + 3u64\n    return c", 1)
	write("app.kern", grown)
	check(0, 1, []string{"app.head"}, nil)
	check(0, 2, nil, nil)

	// Edit a later function after shifted node IDs: parameter shadowing error.
	shadowErr := strings.Replace(grown, "n := clock.now_ns()", "v := clock.now_ns()", 1)
	write("app.kern", shadowErr)
	check(2, 1, []string{"app.use_all"}, nil)

	// Edit a later function with unsatisfied where bound on Wrap[u64].Measure.
	whereErr := strings.Replace(grown, "return w.Get() + wc.Measure() + n + count", "return w.Measure() + n", 1)
	write("app.kern", whereErr)
	check(2, 1, []string{"app.use_all"}, nil)

	// Fix app.kern and edit lib/lib.kern simultaneously (multi-file body edit).
	app2 := strings.Replace(grown, "return w.Get() + wc.Measure() + n + count", "return w.Get() + wc.Measure() + n + count + 1u64", 1)
	lib2 := strings.Replace(lib, "return self.N + delta", "step := delta + 1u64\n        return self.N + step", 1)
	write("app.kern", app2)
	write("lib/lib.kern", lib2)
	check(0, 0, []string{"app.use_all", "lib.Counter.Bump"}, nil)

	// ATOMIC_INVALID_ORDERING fix suppression must still see acquire in unchanged keeper().
	atomicErr := strings.Replace(app2, "a.load(relaxed)", "a.load(release)", 1)
	write("app.kern", atomicErr)
	check(2, 1, []string{"app.atomic_probe"}, nil)
	write("app.kern", app2)
	check(0, 2, nil, nil)

	// Destructor body edit + string access constant + thread_local edit.
	libDtorErr := strings.Replace(lib2, "self.N = 0u64", "self.N = false", 1)
	write("lib/lib.kern", libDtorErr)
	check(2, 1, []string{"lib.Counter.destructor"}, nil)
	write("lib/lib.kern", lib2)
	check(0, 2, nil, nil)

	appInits := strings.Replace(app2, `const label: view[]u8 = "ok"`, `const label: view[]u8 = "updated"`, 1)
	appInits = strings.Replace(appInits, "thread_local count: u64 = 1u64", "thread_local count: u64 = 2u64", 1)
	write("app.kern", appInits)
	check(0, 1, nil, []string{"app.label", "app.count"})

	// Signature change invalidates cache; subsequent body edit uses rebuilt cache.
	libSig := strings.Replace(lib2, "func Bump(edit self, delta: u64) -> u64", "func Bump(edit self, delta: u64, extra: u64) -> u64", 1)
	write("lib/lib.kern", libSig)
	check(0, 0, nil, nil)
	libSigBody := strings.Replace(libSig, "step := delta + 1u64", "step := delta + extra", 1)
	write("lib/lib.kern", libSigBody)
	check(0, 1, []string{"lib.Counter.Bump"}, nil)

	// Directory scan invalidation: add and remove a test sibling, then edit body.
	write("extra_test.kern", "module app\nfunc test_ok() { expect(head(1u64) == 7u64) }\n")
	check(0, 0, nil, nil)
	write("extra_test.kern", "module app\nfunc test_ok() { expect(head(1u64) == false) }\n")
	check(2, 1, []string{"app.test_ok"}, nil)
	if err := os.Remove(filepath.Join(dir, "extra_test.kern")); err != nil {
		t.Fatal(err)
	}
	check(0, 0, nil, nil)
	write("app.kern", strings.Replace(appInits, "return c", "return c + 1u64", 1))
	check(0, 1, []string{"app.head"}, nil)
}

func TestSelfhostDevLargeParallelCheck(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "parts"), 0700); err != nil {
		t.Fatal(err)
	}
	const count = 60
	var sumExpr strings.Builder
	for i := 0; i < count; i++ {
		if i > 0 {
			sumExpr.WriteString(" + ")
		}
		fmt.Fprintf(&sumExpr, "parts.F%02d()", i)
		write(fmt.Sprintf("parts/p%02d.kern", i), fmt.Sprintf("module parts\nfunc F%02d() -> u64 { return %du64 }\n", i, i+1))
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", fmt.Sprintf("module app\nimport \"parts\"\nfunc Total() -> u64 { return %s }\n", sumExpr.String()))

	dev := nativeDev(t, dir, "--stdio")
	check := func(status int, hits int, functions ...string) {
		t.Helper()
		r := dev("check")
		want := clean(status, &diag.CheckResult{}, "check")
		if r.OK != (status == 0) || r.Result == nil || !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("status=%d session=%+v clean=%+v", status, r.Diagnostics, want)
		}
		if hits >= 0 && (r.Result.Modules != 2 || r.Result.Hits != hits) {
			t.Fatalf("want %d hits got %+v", hits, r.Result)
		}
		got := r.checkedFunctions()
		if len(got) == 0 {
			got = nil
		}
		if !reflect.DeepEqual(got, functions) {
			t.Fatalf("functions got %v want %v", got, functions)
		}
	}

	check(0, 0)
	check(0, 2)

	// Same-length, same-mtime edit must still be detected by the 4-thread scanner.
	p15 := filepath.Join(dir, "parts/p15.kern")
	info, err := os.Stat(p15)
	if err != nil {
		t.Fatal(err)
	}
	write("parts/p15.kern", "module parts\nfunc F15() -> u64 { return 96u64 }\n")
	if err := os.Chtimes(p15, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	check(0, 1, "parts.F15")
	check(0, 2)

	// Simultaneous edits across all four parallel scan partitions preserve discovery order.
	write("parts/p01.kern", "module parts\nfunc F01() -> u64 { return 101u64 }\n")
	write("parts/p20.kern", "module parts\nfunc F20() -> u64 { return 120u64 }\n")
	write("parts/p40.kern", "module parts\nfunc F40() -> u64 { return 140u64 }\n")
	write("parts/p59.kern", "module parts\nfunc F59() -> u64 { return 159u64 }\n")
	check(0, 1, "parts.F01", "parts.F20", "parts.F40", "parts.F59")

	// Type error in one chunk followed by repair.
	write("parts/p40.kern", "module parts\nfunc F40() -> u64 { return false }\n")
	check(2, 1, "parts.F40")
	write("parts/p40.kern", "module parts\nfunc F40() -> u64 { return 41u64 }\n")
	check(0, 1, "parts.F40")
}

func TestSelfhostDevPrimitiveOwners(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	const src = `module app
import "std/map"
interface Score { func Points(view self) -> u64 }
impl Score for u32 { func Points(view self) -> u64 { return 7u64 } }
func total[T: Score](x: view[T]) -> u64 { return x.Points() }
func f() -> u64 { %s }
func main() -> i32 { return 0i32 }
`
	write("app.kern", fmt.Sprintf(src, "return 1u64"))
	dev := nativeDev(t, dir, "--stdio")
	for i, step := range []struct {
		body   string
		status int
	}{
		{"return 1u64", 0},
		{"a := 4u16\n return total(a)", 2},
		{"a := 4u16\n return total(a)", 2},
		{"a := 4u32\n return total(a)", 0},
		{"m := map.Map[u64, u64].new()\n k := 3u64\n v := 4u64\n old := m.insert(k, v)\n return u64(m.len())", 0},
		{"a := 4u64\n b := a\n c := b\n d := c\n e := d\n return e.foo", 2},
		{"a := 4u32\n return total(a)", 0},
	} {
		write("app.kern", fmt.Sprintf(src, step.body))
		r := dev("check")
		want := clean(step.status, &diag.CheckResult{}, "check")
		if r.OK != (step.status == 0) || r.Result == nil || !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("step %d session=%+v clean=%+v", i, r.Diagnostics, want)
		}
	}
}

func TestSelfhostDevLargeImportRerun(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "parts"), 0700); err != nil {
		t.Fatal(err)
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", "module app\nimport \"parts\"\nfunc total() -> u64 { return parts.F00()+parts.F13()+parts.F26()+parts.F52() }\n")
	write("app_test.kern", "module app\nfunc test_sum() { expect(total() == 4u64) }\nfunc test_other() {}\n")
	part := func(i int, module, value string) {
		t.Helper()
		write(fmt.Sprintf("parts/p%02d.kern", i), fmt.Sprintf("module %s\nfunc F%02d() -> u64 { return %s }\n", module, i, value))
	}
	for i := 0; i < 53; i++ {
		part(i, "parts", "1u64")
	}
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain")
	expectSelection(t, dev("test"), "full_compile", 2, 0, 0)
	expectSelection(t, dev("test"), "unchanged", 2, 0, 0)
	// Different bytes in each quarter, with no size or mtime change.
	for _, i := range []int{0, 13, 26, 52} {
		path := filepath.Join(dir, fmt.Sprintf("parts/p%02d.kern", i))
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		part(i, "parts", "2u64")
		if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	expectSelection(t, dev("test"), "affected", 0, 1, 1, "sum")
	// A rejected module leaves its discovery slot open. Later diagnostics
	// must match a fresh load, and a repair must recover the old snapshot.
	part(13, "other", "2u64")
	part(52, "parts", ")")
	want := clean(2, nil, "test")
	if r := dev("test"); r.OK || len(want) < 2 || !reflect.DeepEqual(r.Diagnostics, want) {
		t.Fatalf("warm diagnostics %+v, clean %+v", r.Diagnostics, want)
	}
	for _, i := range []int{0, 13, 26, 52} {
		part(i, "parts", "1u64")
	}
	expectSelection(t, dev("test"), "affected", 1, 0, 1, "sum")
	part(53, "parts", "1u64")
	expectSelection(t, dev("test"), "full_compile", 2, 0, 0)
}

func TestSelfhostDevFunctionChanges(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	const tail = "func Tail() -> u64 { return 1u64 }\n"
	const helper = "func Helper() -> u64 { return Tail() }\n"
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	const caller = "module app\nimport \"lib\"\nfunc caller() -> u64 { return lib.Tail() }\n"
	write("app.kern", caller)
	dev := nativeDev(t, dir, "--stdio")
	check := func(source string, status int) {
		t.Helper()
		write("lib/lib.kern", "module lib\n"+source)
		r := dev("check")
		ref := run(status, &diag.CheckResult{}, "check")
		if r.OK != (status == 0) || !reflect.DeepEqual(r.Diagnostics, ref) {
			t.Fatalf("session %+v, clean %+v", r.Diagnostics, ref)
		}
	}
	check(tail, 0)
	check("func Helper() { missing() }\n"+tail, 2)
	check(helper+tail, 0)
	check(helper+strings.Replace(tail, "1u64", "false", 1), 2)
	check(tail, 0)
	check(helper+tail, 0)
	write("app.kern", strings.Replace(caller, "Tail()", "Helper()", 1))
	check(helper+tail, 0)
	check(tail, 2)
	check(helper+tail, 0)
	check(strings.Replace(helper, "Tail()", "false", 1)+tail, 2)

	// Inline and extract across files, then edit the caller again while
	// retaining the new declaration index. Neither file can be skipped.
	write("app.kern", caller)
	check(tail, 0)
	write("app.kern", strings.Replace(caller, "Tail()", "Helper(true)", 1))
	check(helper+tail, 2)
	write("app.kern", strings.Replace(caller, "Tail()", "Helper()", 1))
	check(helper+tail, 0)
	write("app.kern", strings.Replace(caller, "Tail()", "Helper(false)", 1))
	check(helper+tail, 2)
	write("app.kern", caller)
	check(tail, 0)
	check("func Helper() -> u64 { return 9u64 }\nfunc Tail() -> u64 { return Helper() }\n", 0)
	check(tail, 0)
}

func TestSelfhostDevScanFallback(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "parts"), 0700); err != nil {
		t.Fatal(err)
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	const app = "module app\nimport \"parts\"\nfunc value() -> u64 { return parts.F52() }\n"
	write("app.kern", app)
	part := func(i int, module, value string) {
		t.Helper()
		write(fmt.Sprintf("parts/p%02d.kern", i), fmt.Sprintf("module %s\nfunc F%02d() -> u64 { return %s }\n", module, i, value))
	}
	for i := 0; i < 53; i++ {
		part(i, "parts", "1u64")
	}
	dev := nativeDev(t, dir, "--stdio")
	check := func(status int) {
		t.Helper()
		r := dev("check")
		want := clean(status, &diag.CheckResult{}, "check")
		if r.OK != (status == 0) || !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("warm diagnostics %+v, clean %+v", r.Diagnostics, want)
		}
	}
	check(0)
	// The first edit invalidates the declaration index. The last edit
	// must still invalidate its file even though comparison stopped early.
	write("app.kern", app+"func added() {}\n")
	part(52, "parts", "true")
	check(2)
	part(52, "parts", "2u64")
	check(0)
	// A rejected module leaves its slot open. A different path in the
	// same position must never inherit that slot's verified bytes.
	part(13, "other", "1u64")
	part(51, "parts", ")")
	check(2)
	part(13, "parts", "1u64")
	part(51, "parts", "1u64")
	check(0)
	write("app.kern", app)
	check(0)
}

func TestSelfhostDevStackManifest(t *testing.T) {
	t.Setenv("KERN_STACK_BYTES", "")
	dir, write, _ := selfhostJSONProject(t)
	write("app.kern", "module m\nfunc main() {}\n")
	write("app_test.kern", "module m\nfunc test_limit() { expect(thread.stack_bytes() == 2097152usize) }\n")
	for _, engine := range []string{"native", "interp"} {
		dev := nativeDev(t, dir, "--stdio", "--engine="+engine, "--affected")
		for _, size := range []int{2097152, 3145728, 2097152, 0} {
			manifest := `{"entry":"app.kern"}`
			if size != 0 {
				manifest = fmt.Sprintf(`{"entry":"app.kern","stack_bytes":%d}`, size)
			}
			write("kern.mod", manifest)
			for _, repeat := range []bool{false, true} {
				r := dev("test")
				want := size == 2097152
				if r.Result == nil || r.Result.Tests == nil || r.Result.Reused != repeat || r.OK != want ||
					r.Result.Tests.Pass+r.Result.Tests.Fail != 1 || (r.Result.Tests.Pass == 1) != want {
					t.Fatalf("%s stack %d repeat %t: %+v %+v", engine, size, repeat, r.Result, r.Diagnostics)
				}
			}
		}
	}
}
