package tests

import (
	"fmt"
	"strings"
	"testing"
)

// Check the trap independently from the bounded stream. A warm binary
// must report the same frames as a fresh build, including after a repair.
func TestSelfhostDevBacktrace(t *testing.T) {
	t.Setenv("KERN_BACKTRACE", "")
	dir, write, _ := selfhostJSONProject(t)
	const program = `module app
func fail() { trap() }
func main() { eprint_str("prefix"); fail() }
`
	var spare strings.Builder
	for i := range 36 {
		fmt.Fprintf(&spare, "func spare%d() {}\n", i)
	}
	write("app.kern", program+spare.String())
	// Host crash reporters can serialize concurrent aborts. Use the same
	// deadline as sourceCommand for the deliberate traps on both paths.
	dev := nativeDev(t, dir, "--stdio", "--timeout=30", "--backtrace", "--trim-paths", "-o", "demo", "app.kern")
	check := func(name string, reused, long bool) {
		t.Helper()
		r := dev("run")
		if r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Reused != reused {
			t.Fatalf("run with reused=%v: %+v %v", reused, r.Result, r.Diagnostics)
		}
		x := r.Result.Run
		if x.Status != 134 || x.Outcome != "trap" || x.Trap.Kind != "explicit" || x.Trap.File != "app.kern" {
			t.Fatalf("outcome %s (%d), trap %+v", x.Outcome, x.Status, x.Trap)
		}
		if x.StderrTruncated != long || functions(x.backtraceRecord) != "app."+name+" app.main" ||
			x.Backtrace.Frames[0].Line != 2 || x.Backtrace.Frames[0].File != "app.kern" {
			t.Fatalf("wrong frames %+v, truncated=%v", x.Backtrace, x.StderrTruncated)
		}
		if long {
			if x.Stderr != strings.Repeat("a", 65536) {
				t.Fatalf("wrong stderr prefix (%d bytes)", len(x.Stderr))
			}
			return
		}
		cold := sourceCommand(t, dir, nil, 134, "run", "--backtrace", "--trim-paths", "app.kern")
		if !strings.HasPrefix(x.Stderr, "prefix{") || x.Stderr != string(cold) {
			t.Fatalf("warm %q, cold %q", x.Stderr, cold)
		}
	}
	check("fail", false, false)
	if r := dev("build"); !r.OK || !r.Result.Reused {
		t.Fatalf("expected run binary to be published: %+v", r.Result)
	}
	write("app.kern", strings.Replace(program, "trap()", "missing()", 1))
	if r := dev("run"); r.OK || len(r.Diagnostics) == 0 {
		t.Fatal("broken edit ran the old executable")
	}
	write("app.kern", program+spare.String())
	check("fail", true, false)
	renamed := strings.ReplaceAll(program, "fail", "stop")
	write("app.kern", renamed+spare.String())
	check("stop", false, false)
	write("app.kern", strings.Replace(renamed, `eprint_str("prefix")`,
		`for i in 0usize..1024usize { eprint_str("`+strings.Repeat("a", 64)+`") }`, 1))
	check("stop", false, true)
	write("app.kern", `module app
func main() -> i32 { eprint_str("{\"trap\":{\"kind\":\"explicit\"}}\n"); return 134i32 }
`)
	if r := dev("run"); r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Outcome != "exit" ||
		r.Result.Run.Status != 134 || r.Result.Run.Trap.Kind != "" || r.Result.Run.Backtrace.Frames != nil {
		t.Fatalf("expected ordinary exit 134, got %+v %v", r.Result, r.Diagnostics)
	}
}

func TestSelfhostTestBacktrace(t *testing.T) {
	t.Setenv("KERN_BACKTRACE", "")
	dir, write, clean := selfhostJSONProject(t)
	write("app.kern", "module app\nfunc fail() { trap() }\n")
	write("app_test.kern", "module app\nfunc test_fail() { fail() }\nfunc test_other() {}\n")
	const want = "app.fail app.test_fail"
	var suite struct {
		Tests []struct{ Runs []backtraceRecord }
	}
	clean(1, &suite, "test", "--backtrace", "--trim-paths", "--run=fail", "app.kern")
	if len(suite.Tests) != 1 || len(suite.Tests[0].Runs) != 4 {
		t.Fatalf("expected both engines and optimizations: %+v", suite)
	}
	runs := suite.Tests[0].Runs
	for _, i := range []int{0, 2} {
		if functions(runs[i]) != want || !strings.HasSuffix(functions(runs[i+1]), "app.test_fail") {
			t.Fatalf("unexpected traces: %+v", runs)
		}
	}
	human := sourceCommand(t, dir, nil, 1, "test", "--backtrace", "--human", "--opt=debug", "app.kern")
	if !strings.Contains(string(human), "\n  at app.fail (app.kern:2)\n  at app.test_fail (app_test.kern:2)") {
		t.Fatalf("human trace: %s", human)
	}
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "--backtrace", "app.kern")
	expectSelection(t, dev("test"), "full_compile", 1, 1, 0)
	write("app.kern", "module app\nfunc fail() { print_u64(1u64); trap() }\n")
	r := dev("test")
	expectSelection(t, r, "affected", 0, 1, 1, "fail")
	if len(r.Result.Failures) != 1 || len(r.Result.Failures[0].Runs) != 1 || functions(r.Result.Failures[0].Runs[0].backtraceRecord) != want {
		t.Fatalf("affected failure: %+v", r.Result.Failures)
	}
	t.Setenv("KERN_BACKTRACE", "0")
	suite.Tests = nil
	clean(1, &suite, "test", "--backtrace", "--run=fail", "--opt=debug", "app.kern")
	if len(suite.Tests) != 1 || len(suite.Tests[0].Runs) != 2 || suite.Tests[0].Runs[0].Backtrace.Frames != nil || suite.Tests[0].Runs[1].Backtrace.Frames != nil {
		t.Fatalf("trace enabled despite runtime override: %+v", suite)
	}
}
