package main

import (
	"bytes"
	"strings"
	"testing"
)

func propertyProject(t *testing.T) string {
	t.Helper()
	return inProject(t, map[string]string{
		"kern.mod":       `{"entry":"main.kern"}`,
		"main.kern":      "module demo\nfunc main() -> i32 { return 0i32 }\n",
		"main_test.kern": "module demo\n//! prop:\nfunc test_bug(x: u64) { expect(x < 17u64) }\n",
	})
}

func TestDevPropertyRetry(t *testing.T) {
	s := devSession{cwd: propertyProject(t), devOptions: devOptions{json: true, affected: true}}
	a := devRequest(t, &s, "test", 1).Result
	if a.PropertyCases != 2 || a.PropertyRetries != 0 || a.Failures[0].Prop.Replay != "11" {
		t.Fatal(a)
	}
	b := devRequest(t, &s, "test", 1).Result
	if b.PropertyCases != 0 || b.PropertyRetries != 1 || b.Failures[0].Prop.Previous != "fail" {
		t.Fatal(b)
	}
	// The old input passes but the next generated maximum still fails.
	devWrite(t, "main_test.kern", "module demo\n//! prop:\nfunc test_bug(x: u64) { expect(x < 18u64) }\n")
	c := devRequest(t, &s, "test", 1).Result
	if c.PropertyCases != 2 || c.PropertyRetries != 1 || c.Failures[0].Prop.Previous != "pass" || c.Failures[0].Prop.Replay != "12" {
		t.Fatal(c)
	}
	devWrite(t, "main_test.kern", "module demo\n//! prop:\nfunc test_bug(x: u64) { expect(x == x) }\n")
	d := devRequest(t, &s, "test", 0).Result
	if d.PropertyCases != 100 || d.PropertyRetries != 1 || d.Tests.Pass != 1 {
		t.Fatal(d)
	}
	e := devRequest(t, &s, "test", 0).Result
	if e.PropertyCases != 100 || e.PropertyRetries != 0 {
		t.Fatal(e)
	}
}

func TestDevPropertySignatureChange(t *testing.T) {
	s := devSession{cwd: propertyProject(t), devOptions: devOptions{json: true}}
	devRequest(t, &s, "test", 1)
	for _, decl := range []string{"func test_bug(y: u64) { expect(y < 17u64) }", "func test_bug(y: u8) { expect(y < 17u8) }"} {
		devWrite(t, "main_test.kern", "module demo\n//! prop:\n"+decl+"\n")
		if a := devRequest(t, &s, "test", 1).Result; a.PropertyRetries != 0 || a.PropertyCases != 2 {
			t.Fatal(a)
		}
	}
}

func TestCLIPropertyFlags(t *testing.T) {
	propertyProject(t)
	check := func(want int, match string, args ...string) {
		t.Helper()
		var out, errb bytes.Buffer
		code := run(args, strings.NewReader(""), &out, &errb)
		if code != want || !strings.Contains(out.String(), match) {
			t.Fatalf("%v: exit %d, want %q: %s %s", args, code, match, out.String(), errb.String())
		}
	}
	check(1, "x=17", "test", "--engine=interp", "--opt=debug", "--human")
	check(1, `--run='^demo\.test_bug$' --replay=11`, "dev", "--once")
	check(0, "1 property case, seed 0", "test", "--engine=interp", "--opt=debug", "--human", "--cases=1", "--seed=0")
	check(0, `"property_cases":1`, "dev", "--once", "--json", "--replay=10")
	check(1, `"value":"17"`, "dev", "--once", "--json", "--run=test_bug", "--replay=11")
	for _, mode := range []string{"test", "dev"} {
		check(2, "--cases", mode, "--cases=0")
		check(2, "--cases", mode, "--cases=100001")
		check(2, "--replay", mode, "--replay=1", "--cases=2")
		check(2, "--seed", mode, "--seed=-1")
	}
}
