package main

import (
	"strings"
	"testing"
)

func TestFuzzFlags(t *testing.T) {
	propertyProject(t)
	for _, args := range [][]string{
		{"test", "--fuzz", "--engine=native"},
		{"test", "--det-sched", "--fuzz"},
		{"test", "--replay=1", "--fuzz"},
		{"dev", "--fuzz", "--check-only"},
		{"dev", "--fuzz", "--replay=1"},
	} {
		if code, out, _ := invoke(t, "", args...); code != 2 || firstCode(t, out) != "CLI_INVALID_FLAGS" {
			t.Fatal(args, out)
		}
	}
	code, out, _ := invoke(t, "", "test", "--fuzz", "--opt=release")
	_, res := testResult(t, out)
	if code != 1 || configsOf(res) != "interp/release" || res.Tests[0].Prop.Coverage == nil {
		t.Fatal(out)
	}
}

func TestFuzzSearchReplayAndCapture(t *testing.T) {
	root := propertyProject(t)
	const body = `module demo
//! prop: seed=42 cases=500
func test_marker(a: u8, b: u8, c: u8, d: u8) {
    if a == 1u8 {
        if b == 2u8 {
            if c == 3u8 { expect_msg(d != 4u8, "marker found") }
        }
    }
}
`
	devWrite(t, "main_test.kern", body)
	opts, err := parseDev([]string{"--stdio", "--fuzz", "--capture"})
	if err != nil {
		t.Fatal(err)
	}
	s := devSession{cwd: root, devOptions: opts}
	a := devRequest(t, &s, "test", 1).Result
	c := a.Coverage["demo.test_marker"]
	if c == nil || c.Corpus < 3 || c.Mutations == 0 || c.Edges < c.Corpus || len(a.Captured) != 1 || a.Failures[0].Prop.Replay != "1,2,3,4" {
		t.Fatal(a)
	}
	b := devRequest(t, &s, "test", 1).Result
	if b.RegressionCases != 1 || b.PropertyCases != 0 || b.Coverage["demo.test_marker"].Mutations != 0 {
		t.Fatal(b)
	}
	code, out, _ := invoke(t, "", "test", "--cases=1", "--engine=interp", "--human")
	if code != 1 || !strings.Contains(out, `"marker found"`) || !strings.Contains(out, "[saved case ") {
		t.Fatal(out)
	}
	devWrite(t, "main_test.kern", strings.Replace(body, "d != 4u8", "d == d", 1))
	d := devRequest(t, &s, "test", 0).Result
	if d.RegressionCases != 1 || d.PropertyCases != 500 || d.Coverage["demo.test_marker"].Mutations == 0 {
		t.Fatal(d)
	}
	code, out, _ = invoke(t, "", "test", "--fuzz", "--human")
	if code != 0 || !strings.Contains(out, "mutations") {
		t.Fatal(out)
	}
}

func TestFuzzNamedReplayCommand(t *testing.T) {
	inProject(t, map[string]string{"my case_test.kern": "module m\n//! prop:\nfunc test_bad() { expect(false) }\n"})
	code, out, _ := invoke(t, "", "test", "--fuzz", "--human", "my case_test.kern")
	if code != 1 || !strings.Contains(out, "--replay=- 'my case_test.kern'") {
		t.Fatal(out)
	}
}

func TestFuzzRequiresRunnableProperty(t *testing.T) {
	propertyProject(t)
	devWrite(t, "other_test.kern", "module demo\nfunc test_plain() {}\n")
	for _, flag := range []string{"--fuzz", "--replay=1"} {
		for _, filter := range []string{"--run=test_plain", "--run=missing"} {
			for _, args := range [][]string{{"test", flag, filter}, {"dev", "--once", "--json", flag, filter}} {
				if code, out, _ := invoke(t, "", args...); code != 2 || firstCode(t, out) != "CLI_INVALID_FLAGS" {
					t.Fatalf("%v: %s", args, out)
				}
			}
		}
	}
	devWrite(t, "main_test.kern", "module demo\n//! prop:\n//! det_sched:\nfunc test_both() {}\n")
	if code, out, _ := invoke(t, "", "test", "--fuzz"); code != 2 || firstCode(t, out) != "TEST_DIRECTIVE" {
		t.Fatal(out)
	}
}

func TestFuzzAffectedSelection(t *testing.T) {
	root := propertyProject(t)
	devWrite(t, "other_test.kern", "module demo\nfunc test_plain() { expect(1 == 1) }\n")
	opts, err := parseDev([]string{"--stdio", "--fuzz", "--affected", "--cases=1"})
	if err != nil {
		t.Fatal(err)
	}
	s := devSession{cwd: root, devOptions: opts}
	devRequest(t, &s, "test", 0)
	devWrite(t, "other_test.kern", "module demo\nfunc test_plain() { expect(2 == 2) }\n")
	if r := devRequest(t, &s, "test", 0).Result; r.Omitted != 1 || r.Tests.Pass != 1 || r.PropertyCases != 0 {
		t.Fatal(r)
	}
}

func TestFuzzAffectedCallbackRegression(t *testing.T) {
	root := propertyProject(t)
	const body = `module demo
func check(f: closure(u64) -> bool, x: u64) { expect(f(x)) }
//! prop:
func test_first(x: u64) { check(|n| n == x, x) }
//! prop:
func test_second(x: u64) { check(|n| x == n, x) }
`
	opts, err := parseDev([]string{"--stdio", "--affected", "--fuzz", "--capture", "--cases=3"})
	if err != nil {
		t.Fatal(err)
	}
	s := devSession{cwd: root, devOptions: opts}
	run := func(src string, code int) devResult {
		t.Helper()
		devWrite(t, "main_test.kern", src)
		return devRequest(t, &s, "test", code).Result
	}
	if r := run(body, 0); r.PropertyCases != 6 {
		t.Fatal(r)
	}
	broken := strings.Replace(body, "n == x", "n != x", 1)
	if r := run(broken, 1); r.Omitted != 1 || len(r.Captured) != 1 || r.Coverage["demo.test_first"] == nil {
		t.Fatal(r)
	}
	// An unrelated closure edit must still replay the outstanding failure.
	change := func(src string) string { return strings.Replace(src, "x == n", "x <= n", 1) }
	if r := run(change(broken), 1); r.Omitted != 0 || r.RegressionCases != 1 || r.PropertyCases != 3 {
		t.Fatal(r)
	}
	if r := run(change(body), 0); r.Omitted != 1 || r.RegressionCases != 1 || r.PropertyCases != 3 {
		t.Fatal(r)
	}
	if r := run(body, 0); r.Omitted != 1 || r.RegressionCases != 0 || r.Coverage["demo.test_second"] == nil {
		t.Fatal(r)
	}
}
