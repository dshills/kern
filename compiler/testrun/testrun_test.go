package testrun

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func srcs(files map[string]string) []*source.File {
	var out []*source.File
	for _, n := range []string{"a.kern", "a_test.kern", "b_test.kern"} {
		if s, ok := files[n]; ok {
			out = append(out, &source.File{Name: n, Bytes: []byte(s)})
		}
	}
	return out
}

func find(t *testing.T, files map[string]string) ([]Test, []diag.Diagnostic) {
	t.Helper()
	ss := srcs(files)
	prog := resolve.Resolve(ss)
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %v", prog.Diags[0].Message)
	}
	return Find(prog, ss)
}

func codesOf(ds []diag.Diagnostic) string {
	var out []string
	for _, d := range ds {
		out = append(out, string(d.Code))
	}
	return strings.Join(out, ",")
}

func TestFindOrderAndExpectations(t *testing.T) {
	tests, ds := find(t, map[string]string{
		"a.kern":      "module t\nfunc main() -> i32 { return 0i32 }\nfunc test_not_in_test_file() {}\n",
		"b_test.kern": "module t\n// a plain comment\n//! expect: trap bounds\nfunc test_b() {}\n",
		"a_test.kern": "module t\nfunc helper() -> u64 { return 1u64 }\n//! phase: 3\n//! expect: return\n// trailing words\nfunc test_z() {}\nfunc test_a() {}\n\n//! expect: trap overflow\n\nfunc test_gap() {}\n",
	})
	if len(ds) > 0 {
		t.Fatalf("diagnostics: %v", ds)
	}
	var got []string
	for _, x := range tests {
		got = append(got, x.Name+"="+x.Expect.Outcome+x.Expect.Kind)
	}
	want := "t.test_z=return t.test_a=return t.test_gap=return t.test_b=trapbounds"
	if strings.Join(got, " ") != want {
		t.Fatalf("tests %v\nwant %s", got, want)
	}
	if tests[0].File != "a_test.kern" || tests[0].Span.Start == 0 {
		t.Errorf("location: %+v", tests[0])
	}
}

func TestFindDirectiveErrors(t *testing.T) {
	_, ds := find(t, map[string]string{
		"a.kern": "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\n" +
			"//! expect: trap nonsense\nfunc test_kind() {}\n" +
			"//! expect: maybe\nfunc test_word() {}\n" +
			"//! expect: return\n//! expect: trap bounds\nfunc test_two() {}\n" +
			"//! expect: return\nfunc helper() {}\n",
	})
	if got := codesOf(ds); got != "TEST_DIRECTIVE,TEST_DIRECTIVE,TEST_DIRECTIVE,TEST_DIRECTIVE" {
		t.Fatalf("got %s: %v", got, ds)
	}
	for _, d := range ds {
		if d.File != "a_test.kern" || d.Span.End <= d.Span.Start {
			t.Errorf("located at the directive line: %+v", d)
		}
	}
}

func TestFindSignatures(t *testing.T) {
	_, ds := find(t, map[string]string{
		"a.kern": "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\n" +
			"func test_param(x: u64) {}\n" +
			"func test_generic[T]() {}\n" +
			"func test_result() -> u64 { return 1u64 }\n" +
			"extern \"C\" func test_extern()\n" +
			"func test_ok() {}\n",
	})
	if got := codesOf(ds); got != "TEST_SIGNATURE,TEST_SIGNATURE,TEST_SIGNATURE,TEST_SIGNATURE" {
		t.Fatalf("got %s: %v", got, ds)
	}
}

func TestClassify(t *testing.T) {
	rec := []byte("noise\n{\"trap\":{\"kind\":\"bounds\",\"file\":\"a.kern\",\"span\":{\"start\":3,\"end\":7},\"thread\":0}}\n")
	cases := []struct {
		status             int
		timedOut, signaled bool
		stderr             []byte
		want               string
	}{
		{0, false, false, nil, "return"},
		{134, false, false, rec, "trap"},
		{134, false, false, []byte("abort\n"), "crash"},
		{139, false, true, nil, "crash"},
		{3, false, false, nil, "exit"},
		{-1, true, false, rec, "timeout"},
	}
	for _, c := range cases {
		r := Classify(c.status, c.timedOut, c.signaled, []byte("out"), c.stderr, time.Millisecond)
		if r.Outcome != c.want {
			t.Errorf("status %d timedOut %v signaled %v: %s, want %s", c.status, c.timedOut, c.signaled, r.Outcome, c.want)
		}
	}
	r := Classify(134, false, false, nil, rec, 0)
	if r.Trap == nil || r.Trap.Kind != "bounds" || r.Trap.File != "a.kern" || r.Trap.Span != (diag.Span{Start: 3, End: 7}) {
		t.Errorf("record: %+v", r.Trap)
	}
	big := make([]byte, MaxStdout+10)
	for i := range big {
		big[i] = 'x'
	}
	big[0] = 0xff
	r = Classify(0, false, false, big, nil, 0)
	if !r.StdoutTruncated || len(r.Stdout) != MaxStdout+2 || !strings.HasPrefix(r.Stdout, "�") {
		t.Errorf("truncation and UTF-8 repair: truncated=%v len=%d", r.StdoutTruncated, len(r.Stdout))
	}
}

func trapRun(kind string, file string, start int, out string) Run {
	return Classify(134, false, false, []byte(out), []byte(`{"trap":{"kind":"`+kind+`","file":"`+file+`","span":{"start":`+strconv.Itoa(start)+`,"end":`+strconv.Itoa(start+1)+`},"thread":7}}`), 0)
}

func TestAgree(t *testing.T) {
	base := trapRun("bounds", "a.kern", 3, "x")
	if !Agree(base, trapRun("bounds", "a.kern", 3, "x")) {
		t.Error("identical runs must agree (the thread is not compared)")
	}
	for name, other := range map[string]Run{
		"kind":   trapRun("overflow", "a.kern", 3, "x"),
		"file":   trapRun("bounds", "b.kern", 3, "x"),
		"span":   trapRun("bounds", "a.kern", 4, "x"),
		"stdout": trapRun("bounds", "a.kern", 3, "y"),
	} {
		if Agree(base, other) {
			t.Errorf("runs differing in %s must disagree", name)
		}
	}
	if !Agree(trapRun("stack", "a.kern", 3, ""), trapRun("stack", "a.kern", 5, "")) {
		t.Error("stack spans are not compared (ADR-012)")
	}
	if !Agree(trapRun("stack", "lib/lib.kern", 3, ""), trapRun("stack", "app.kern", 0, "")) {
		t.Error("stack files are not compared (specs/runtime-trap-file R7)")
	}
	if Agree(trapRun("bounds", "lib/lib.kern", 3, ""), trapRun("bounds", "app.kern", 3, "")) {
		t.Error("the file of any other kind is compared")
	}
	e3 := Classify(3, false, false, nil, nil, 0)
	e4 := Classify(4, false, false, nil, nil, 0)
	if Agree(e3, e4) || !Agree(e3, Classify(3, false, false, nil, nil, 0)) {
		t.Error("exit statuses are compared")
	}
	if Agree(Classify(0, false, false, nil, nil, 0), e3) {
		t.Error("outcomes are compared")
	}
}

func TestStatus(t *testing.T) {
	ret := Classify(0, false, false, nil, nil, 0)
	tb := trapRun("bounds", "a.kern", 3, "")
	to := Classify(-1, true, false, nil, nil, 0)
	cases := []struct {
		e    Expect
		runs []Run
		want string
	}{
		{Expect{"return", ""}, nil, "skipped"},
		{Expect{"return", ""}, []Run{ret, ret}, "pass"},
		{Expect{"trap", "bounds"}, []Run{tb, tb}, "pass"},
		{Expect{"trap", "bounds"}, []Run{ret, ret}, "fail"},
		{Expect{"trap", "overflow"}, []Run{tb, tb}, "fail"},
		{Expect{"return", ""}, []Run{tb}, "fail"},
		{Expect{"return", ""}, []Run{ret, tb}, "mismatch"},
		{Expect{"return", ""}, []Run{ret, tb, to}, "timeout"},
	}
	for i, c := range cases {
		if got := Status(c.e, c.runs); got != c.want {
			t.Errorf("case %d: %s, want %s", i, got, c.want)
		}
	}
}

// A native build that fails is an internal error naming the build, and
// nothing runs (R11).
func TestExecuteNativeBuildFailure(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "clang")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho broken >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ss := srcs(map[string]string{
		"a.kern":      "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\nfunc test_a() { expect(true) }\n",
	})
	res, ds, err := Execute(ss, Options{Configs: []Config{{"native", "debug"}}, Timeout: 5 * time.Second})
	var ie *InternalError
	if !errors.As(err, &ie) || !strings.Contains(err.Error(), "native build (debug)") || res != nil || len(ds) > 0 {
		t.Fatalf("res=%v ds=%v err=%v", res, ds, err)
	}
}

// The interpreter configurations run in process: a timed-out run reports
// what it had written, and its later writes are discarded (R8).
func TestExecuteInterpTimeout(t *testing.T) {
	ss := srcs(map[string]string{
		"a.kern":      "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\nfunc test_loop() {\n    print_str(\"start\")\n    var i: u64 = 0u64\n    while true { i = wrapping_add(i, 1u64) }\n}\nfunc test_ok() { expect(true) }\n",
	})
	res, ds, err := Execute(ss, Options{Configs: []Config{{"interp", "debug"}}, Timeout: time.Second})
	if err != nil || len(ds) > 0 {
		t.Fatalf("ds=%v err=%v", ds, err)
	}
	if len(res.Tests) != 2 || res.Tests[0].Status != "timeout" || res.Tests[1].Status != "pass" {
		t.Fatalf("statuses: %+v", res.Tests)
	}
	r := res.Tests[0].Runs[0]
	if r.Outcome != "timeout" || r.Status != -1 || r.Stdout != "start" {
		t.Fatalf("timed-out run: %+v", r)
	}
	if res.Summary != (Summary{Pass: 1, Timeout: 1}) || res.OK() {
		t.Fatalf("summary %+v ok=%v", res.Summary, res.OK())
	}
}

// lowerTests compiles test sources the way Execute does, for one level.
func lowerTests(t *testing.T, files map[string]string, optLevel string) (*ir.Module, []Test) {
	t.Helper()
	ss := srcs(files)
	prog := resolve.ResolveFor(ss, optLevel == "release")
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %v", prog.Diags[0].Message)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %v", ds[0].Message)
	}
	tests, ds := Find(prog, ss)
	if len(ds) > 0 {
		t.Fatalf("find: %v", ds)
	}
	var decls []*ast.FuncDecl
	for _, x := range tests {
		decls = append(decls, x.Decl)
	}
	mod, lds := lower.LowerWith(prog, lower.Options{Tests: decls})
	if len(lds) > 0 {
		t.Fatalf("lower: %v", lds[0].Message)
	}
	if err := opt.Run(mod, opt.OptionsFor(optLevel)); err != nil {
		t.Fatal(err)
	}
	return mod, tests
}

// Stop ends a looping interpreter run, on the main thread and on a
// spawned one, within the grace period (prism: a timed-out run must not
// keep the CPU).
func TestInterpStop(t *testing.T) {
	mod, tests := lowerTests(t, map[string]string{
		"a.kern": "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\n" +
			"func spin(n: u64) -> u64 {\n    var i: u64 = n\n    while true { i = wrapping_add(i, 1u64) }\n    return i\n}\n" +
			"func joined() -> Result[u64, SpawnErr] {\n    with s := thread.scope() {\n        h := s.spawn(spin, 1u64)?\n        return Ok(h.get())\n    }\n}\n" +
			"func test_main_loops() { print_u64(spin(0u64)) }\n" +
			"func test_thread_loops() {\n    match joined() {\n        Ok(v) => print_u64(v)\n        Err(e) => {}\n    }\n}\n",
	}, "debug")
	for _, x := range tests {
		it := interp.New(mod, x.File, io.Discard, io.Discard)
		done := make(chan int, 1)
		go func() { done <- it.RunEntry(x.Name) }()
		time.Sleep(50 * time.Millisecond)
		it.Stop()
		select {
		case st := <-done:
			if st != interp.StoppedStatus {
				t.Errorf("%s: status %d, want %d", x.Name, st, interp.StoppedStatus)
			}
		case <-time.After(stopGrace):
			t.Errorf("%s: still running after Stop", x.Name)
		}
	}
}

// The capture keeps MaxStdout+1 bytes of the head and compares the whole
// output by length and digest, so outputs that differ only past the
// response's prefix still disagree.
func TestCaptureBounded(t *testing.T) {
	big := []byte(strings.Repeat("x", 3*MaxStdout))
	c := newCapture(0)
	for i := 0; i < 3; i++ {
		_, _ = c.Write(big[i*MaxStdout : (i+1)*MaxStdout])
	}
	o := c.output()
	if len(o.head) != MaxStdout+1 || o.n != int64(len(big)) {
		t.Fatalf("head %d n %d", len(o.head), o.n)
	}
	other := append([]byte(nil), big...)
	other[len(other)-1] = 'y'
	a := classify(0, false, false, o, nil, 0)
	b := classify(0, false, false, outputOf(other), nil, 0)
	if Agree(a, b) || !Agree(a, classify(0, false, false, outputOf(big), nil, 0)) {
		t.Error("agreement must compare the whole output")
	}
	if !a.StdoutTruncated || len(a.Stdout) != MaxStdout {
		t.Errorf("rendered %d bytes truncated=%v", len(a.Stdout), a.StdoutTruncated)
	}
	tail := newCapture(8)
	for i := 0; i < 100; i++ {
		_, _ = tail.Write([]byte("0123456789"))
	}
	if got := tail.tailBytes(); len(got) > 16 || !strings.HasSuffix(string(got), "89") {
		t.Errorf("tail %q", got)
	}
	huge := newCapture(8)
	_, _ = huge.Write([]byte(strings.Repeat("a", 1000) + "01234567"))
	if got := string(huge.tailBytes()); got != "01234567" {
		t.Errorf("a write longer than the tail keeps its last bytes only: %q", got)
	}
	tail.Close()
	_, _ = tail.Write([]byte("late"))
	if strings.HasSuffix(string(tail.tailBytes()), "late") {
		t.Error("a closed capture keeps no later write")
	}
}

// The native test executable runs only a test its argument names exactly
// (prism: atoi would run test 0 for "" or "abc").
func TestNativeIndexStrict(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not found")
	}
	files := map[string]string{
		"a.kern":      "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\nfunc test_a() { print_str(\"a\") }\nfunc test_b() { print_str(\"b\") }\n",
	}
	mod, _ := lowerTests(t, files, "debug")
	exe := filepath.Join(t.TempDir(), "tests")
	if err := native.BuildModule(mod, srcs(files), exe, native.Options{Opt: "debug"}); err != nil {
		t.Fatal(err)
	}
	for arg, want := range map[string]string{"0": "a", "1": "b"} {
		out, err := exec.Command(exe, arg).Output()
		if err != nil || string(out) != want {
			t.Errorf("%q: %q %v", arg, out, err)
		}
	}
	for _, arg := range []string{"", "abc", "1junk", " 1", "-1", "+1", "2", "99999999999999999999999"} {
		out, err := exec.Command(exe, arg).Output()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 2 || len(out) != 0 {
			t.Errorf("%q: exit %v output %q", arg, err, out)
		}
	}
	if out, err := exec.Command(exe).Output(); len(out) != 0 || err == nil {
		t.Errorf("no argument: %q %v", out, err)
	}
}

// Verify the actual signal and the property argument layout separately
// from the runner's status conversion. A shell exit of 134 is insufficient.
func TestNativeSupervisedDispatch(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not found")
	}
	files := map[string]string{"a_test.kern": `module t
//! prop:
func test_words(a: u64, b: u64) { print_u64(a); print_str(","); print_u64(b) }
func test_trap() { trap() }
`}
	mod, _ := lowerTests(t, files, "debug")
	exe := filepath.Join(t.TempDir(), "tests")
	if err := native.BuildModule(mod, srcs(files), exe, native.Options{Opt: "debug"}); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range [][]string{nil, {"--kern-observed"}} {
		out, err := exec.Command(exe, append([]string{"0", "ff", "11"}, suffix...)...).Output()
		if err != nil || string(out) != "255,17" {
			t.Errorf("property %v: %q %v", suffix, out, err)
		}
		out, err = exec.Command(exe, append([]string{"0", "ff"}, suffix...)...).Output()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 2 || len(out) != 0 {
			t.Errorf("missing input %v: %q %v", suffix, out, err)
		}
	}
	out, err := exec.Command(exe, "1", "--kern-observed").CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.Sys().(syscall.WaitStatus).Signal() != syscall.SIGABRT ||
		!strings.Contains(string(out), `"kind":"explicit"`) {
		t.Fatalf("expected explicit trap and SIGABRT, got %v: %q", err, out)
	}
}

// TestStaticDiags: the test diagnostics from parsing alone equal Find's on
// the same program, and a test file that does not parse contributes none
// (specs/editor-nav R6).
func TestStaticDiags(t *testing.T) {
	files := map[string]string{
		"a.kern": "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\nfunc test_param(x: u64) {}\n//! expect: maybe\nfunc test_word() {}\n" +
			"//! expect: return\nfunc helper() {}\nfunc test_ok() {}\n",
	}
	_, want := find(t, files)
	got := StaticDiags(srcs(files))
	if codesOf(got) != codesOf(want) || len(got) != 3 {
		t.Fatalf("StaticDiags %s, Find %s", codesOf(got), codesOf(want))
	}
	for i := range got {
		if got[i].File != want[i].File || got[i].Span != want[i].Span || got[i].Message != want[i].Message {
			t.Errorf("diagnostic %d: %+v, Find's %+v", i, got[i], want[i])
		}
	}
	broken := map[string]string{"a.kern": files["a.kern"], "a_test.kern": "module t\nfunc test_x( {\n"}
	if ds := StaticDiags(srcs(broken)); len(ds) != 0 {
		t.Errorf("a test file that does not parse: %v", ds)
	}
}

// A failing expect_msg writes its message, JSON-escaped, before the trap,
// and every configuration reports it with the run (specs/test-runs R1).
func TestExpectMessage(t *testing.T) {
	ss := srcs(map[string]string{
		"a.kern":      "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\n//! expect: trap explicit\nfunc test_msg() { eprint_str(\"no newline\"); expect_msg(1u64 == 2u64, \"said \\\"3\\\"\\n\\ttab\\\\ \\0 é\") }\nfunc test_quiet() { expect_msg(true, \"never\") }\n",
	})
	configs := []Config{{"interp", "debug"}, {"interp", "release"}}
	if native.Available() {
		configs = AllConfigs
	}
	res, ds, err := Execute(ss, Options{Configs: configs, Timeout: 20 * time.Second})
	if err != nil || len(ds) > 0 {
		t.Fatalf("ds=%v err=%v", ds, err)
	}
	if res.Tests[0].Status != "pass" || res.Tests[1].Status != "pass" {
		t.Fatalf("statuses: %+v", res.Tests)
	}
	want := "said \"3\"\n\ttab\\ \x00 é"
	for _, r := range res.Tests[0].Runs {
		if r.Message != want {
			t.Errorf("%s %s: message %q, want %q", r.Engine, r.Opt, r.Message, want)
		}
	}
	for _, r := range res.Tests[1].Runs {
		if r.Message != "" {
			t.Errorf("a passing expect_msg reported %q", r.Message)
		}
	}
}

// A test file's setup runs before each of its tests and its teardown after
// a test returns, sharing the thread_locals; a trapping test skips the
// teardown, a trapping setup the test; another file's tests have neither
// (specs/test-runs R2).
func TestSetupTeardown(t *testing.T) {
	ss := srcs(map[string]string{
		"a.kern": "module t\nthread_local seen: u64 = 0u64\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\nfunc setup() { print_str(\"setup \"); seen = 7u64 }\nfunc teardown() { print_str(\" teardown\") }\n" +
			"func test_sees() { expect(seen == 7u64); print_str(\"test\") }\n" +
			"//! expect: trap explicit\nfunc test_traps() { print_str(\"test\"); expect(false) }\n",
		"b_test.kern": "module t\nfunc test_plain() { expect(seen == 0u64); print_str(\"plain\") }\n",
	})
	configs := []Config{{"interp", "debug"}}
	if native.Available() {
		configs = append(configs, Config{"native", "debug"})
	}
	res, ds, err := Execute(ss, Options{Configs: configs, Timeout: 20 * time.Second})
	if err != nil || len(ds) > 0 {
		t.Fatalf("ds=%v err=%v", ds, err)
	}
	want := map[string]string{"t.test_sees": "setup test teardown", "t.test_traps": "setup test", "t.test_plain": "plain"}
	for _, tr := range res.Tests {
		if tr.Status != "pass" {
			t.Errorf("%s: %s", tr.Name, tr.Status)
		}
		for _, r := range tr.Runs {
			if r.Stdout != want[tr.Name] {
				t.Errorf("%s %s: stdout %q, want %q", tr.Name, r.Engine, r.Stdout, want[tr.Name])
			}
		}
	}
	// a trapping setup: the test never runs
	ss = srcs(map[string]string{
		"a.kern":      "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\nfunc setup() { trap_kind(bounds) }\n//! expect: trap bounds\nfunc test_x() { print_str(\"ran\") }\n",
	})
	res, ds, err = Execute(ss, Options{Configs: configs, Timeout: 20 * time.Second})
	if err != nil || len(ds) > 0 {
		t.Fatalf("ds=%v err=%v", ds, err)
	}
	for _, r := range res.Tests[0].Runs {
		if r.Outcome != "trap" || r.Stdout != "" {
			t.Errorf("%s: %+v", r.Engine, r)
		}
	}
}

// setup and teardown take a test function's signature (R2).
func TestSetupSignature(t *testing.T) {
	_, ds := find(t, map[string]string{
		"a.kern":      "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\nfunc setup(n: u64) {}\nfunc teardown() -> u64 { return 0u64 }\nfunc test_a() {}\n",
	})
	if codesOf(ds) != "TEST_SIGNATURE,TEST_SIGNATURE" {
		t.Fatalf("diagnostics %v", ds)
	}
}

// Runs proceed Jobs at a time and the response is the same as one at a
// time, apart from the runs' times (specs/test-runs R3).
func TestParallelRuns(t *testing.T) {
	var b strings.Builder
	b.WriteString("module t\n")
	for i := range 12 {
		if i%3 == 0 {
			fmt.Fprintf(&b, "//! expect: trap overflow\nfunc test_%02d() { x := 255u8; print_u64(u64(x + u8(%d))) }\n", i, i+1)
		} else {
			fmt.Fprintf(&b, "func test_%02d() { print_u64(%du64) }\n", i, i)
		}
	}
	ss := srcs(map[string]string{"a.kern": "module t\nfunc main() -> i32 { return 0i32 }\n", "a_test.kern": b.String()})
	configs := []Config{{"interp", "debug"}, {"interp", "release"}}
	if native.Available() {
		configs = AllConfigs
	}
	strip := func(r *Result) {
		for i := range r.Tests {
			for j := range r.Tests[i].Runs {
				r.Tests[i].Runs[j].Millis = 0
			}
		}
	}
	one, _, err := Execute(ss, Options{Configs: configs, Timeout: 20 * time.Second, Jobs: 1})
	if err != nil {
		t.Fatal(err)
	}
	many, _, err := Execute(ss, Options{Configs: configs, Timeout: 20 * time.Second, Jobs: 8})
	if err != nil {
		t.Fatal(err)
	}
	strip(one)
	strip(many)
	if !reflect.DeepEqual(one, many) {
		t.Fatalf("responses differ:\none  %+v\nmany %+v", one, many)
	}
	if one.Summary.Pass != 12 {
		t.Fatalf("summary %+v", one.Summary)
	}
}

// A stopped run whose threads are deadlocked in locks ends: a thread
// blocked in Mutex.lock wakes when the program terminates
// (specs/test-runs R4).
func TestInterpStopWakesLocks(t *testing.T) {
	mod, tests := lowerTests(t, map[string]string{
		"a.kern": "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\n" +
			"func ab(a: view[Mutex[u64]], b: view[Mutex[u64]], gate: view[Atomic[u64]]) -> u64 {\n" +
			"    with g := a.lock() {\n        gate.fetch_add(1u64, seq_cst)\n        while gate.load(seq_cst) < 2u64 { yield_now() }\n" +
			"        with h := b.lock() { return g + h }\n    }\n}\n" +
			"func run(m1: view[Mutex[u64]], m2: view[Mutex[u64]], gate: view[Atomic[u64]]) -> Result[u64, SpawnErr] {\n" +
			"    with s := thread.scope() {\n        x := s.spawn(ab, m1, m2, gate)?\n        y := s.spawn(ab, m2, m1, gate)?\n        return Ok(x.get() + y.get())\n    }\n}\n" +
			"func test_deadlock() {\n    m1 := Mutex[u64].new(1u64)\n    m2 := Mutex[u64].new(2u64)\n    gate := Atomic[u64].new(0u64)\n" +
			"    match run(m1, m2, gate) {\n        Ok(v) => print_u64(v)\n        Err(e) => {}\n    }\n}\n",
	}, "debug")
	before := runtime.NumGoroutine()
	it := interp.New(mod, tests[0].File, io.Discard, io.Discard)
	done := make(chan int, 1)
	go func() { done <- it.RunEntry(tests[0].Name) }()
	time.Sleep(200 * time.Millisecond)
	it.Stop()
	select {
	case <-done:
	case <-time.After(stopGrace):
		t.Fatal("the run did not end after Stop")
	}
	// the deadlocked threads end too
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		t.Fatalf("%d goroutines left over (%d before)", n, before)
	}
}

// A message longer than 4096 bytes is cut there, so that, escaped, it
// stays in the stderr tail kern test keeps (specs/test-runs R1).
func TestExpectMessageLong(t *testing.T) {
	ss := srcs(map[string]string{
		"a.kern": "module t\nfunc main() -> i32 { return 0i32 }\n",
		"a_test.kern": "module t\n//! expect: trap explicit\nfunc test_long() {\n    v := Vec[u8].new()\n" +
			"    for i in 0usize..20000usize { v.push(10u8) }\n    expect_msg(false, v.as_view())\n}\n",
	})
	res, ds, err := Execute(ss, Options{Configs: []Config{{"interp", "debug"}}, Timeout: 20 * time.Second})
	if err != nil || len(ds) > 0 {
		t.Fatalf("ds=%v err=%v", ds, err)
	}
	if got := res.Tests[0].Runs[0].Message; got != strings.Repeat("\n", 4096) {
		t.Fatalf("message of %d bytes, want 4096 newlines", len(got))
	}
}

func TestNativeInheritedStderr(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "test")
	// The direct child exits successfully. Its descendant inherits only
	// the stderr pipe and outlives the driver's one-second drain limit.
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nsleep 2 >/dev/null &\nprintf done\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r, err := runNative(exe, 0, 5*time.Second)
	if err != nil || r.Status != 0 || r.Outcome != "return" || r.Stdout != "done" {
		t.Fatalf("inherited stderr: %+v, %v", r, err)
	}
	if _, err := runNative(exe+".missing", 0, 5*time.Second); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing executable: %v", err)
	}
}
