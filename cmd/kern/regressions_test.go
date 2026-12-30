package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dshills/kern/compiler/testrun"
)

func TestCaptureAcrossProcesses(t *testing.T) {
	root := propertyProject(t)
	runTest := func(code int, args ...string) testrun.TestResult {
		t.Helper()
		got, out, errb := invoke(t, "", append([]string{"test"}, args...)...)
		if code != got {
			t.Fatalf("want %d, got %d: %s %s", code, got, out, errb)
		}
		_, res := testResult(t, out)
		if len(res.Tests) != 1 {
			t.Fatal(out)
		}
		return res.Tests[0]
	}
	runTest(1, "--engine=interp")
	if _, err := os.Stat(regressionDir); !os.IsNotExist(err) {
		t.Fatal("wrote without opt-in")
	}
	p := runTest(1, "--engine=interp", "--capture").Prop
	if p.Captured == "" || p.Replay != "11" {
		t.Fatal(p)
	}
	original, err := os.ReadFile(p.Captured)
	if err != nil {
		t.Fatal(err)
	}
	var record testrun.Regression
	if err := json.Unmarshal(original, &record); err != nil || record.Test != "demo.test_bug" || record.Replay != "11" || !slices.Equal(record.Arguments, p.Arguments) {
		t.Fatal(err, record)
	}
	// Trial zero alone passes. The failure must come from the saved input.
	got := runTest(1, "--cases=1", "--seed=111", "--capture")
	if got.Prop.Regression != p.Captured || got.Prop.Captured != "" || got.Prop.Passed != 0 || got.Prop.Regressions != 1 || got.Status != "fail" || hasClang() && len(got.Runs) != 4 {
		t.Fatal(got)
	}
	if q := runTest(0, "--engine=interp", "--replay=10").Prop; q.Passed != 1 || q.Regressions != 0 {
		t.Fatal(q)
	}
	if q := runTest(1, "--engine=interp", "--replay=11", "--capture").Prop; q.Captured != p.Captured {
		t.Fatal(q)
	}
	devWrite(t, "main_test.kern", "module demo\n//! prop:\nfunc test_bug(x: u64) { expect(x == x) }\n")
	repaired := runTest(0, "--cases=10")
	if repaired.Prop.Regressions != 1 || repaired.Prop.Passed != 10 || hasClang() && len(repaired.Runs) != 4 {
		t.Fatal(repaired)
	}
	c := readCorpus(root, ".")
	if len(c.cases) != 1 || c.problem != "" {
		t.Fatal(c)
	}
	if after, err := os.ReadFile(p.Captured); err != nil || string(after) != string(original) {
		t.Fatal("saved case changed")
	}
}

func TestCaptureSession(t *testing.T) {
	s := devSession{cwd: propertyProject(t), devOptions: devOptions{json: true, stdio: true, affected: true}}
	a := devRequest(t, &s, "test", 1).Result
	if a.PropertyCases != 2 {
		t.Fatal(a)
	}
	// Saving is independent of another run or even an intervening file edit.
	devWrite(t, "main_test.kern", "module demo\n//! prop:\nfunc test_bug(x: u64) { expect(x < 18u64) }\n")
	b := devRequest(t, &s, "capture", 0).Result
	if b.Sequence != 2 || len(b.Captured) != 1 {
		t.Fatal(b)
	}
	devRequest(t, &s, "capture", 2)
	s.prop.capture = true
	c := devRequest(t, &s, "test", 1).Result
	if c.RegressionCases != 1 || c.PropertyRetries != 0 || len(c.Captured) != 1 || c.Failures[0].Prop.Replay != "12" {
		t.Fatal(c)
	}
	if _, changed := s.poll("test"); changed {
		t.Fatal("capture triggered its own watch cycle")
	}
	d := devRequest(t, &s, "test", 1).Result
	if len(d.Captured) != 0 || d.PropertyCases != 0 || d.PropertyRetries != 0 || d.Failures[0].Prop.Regression != c.Captured[0] {
		t.Fatal(d)
	}
	devWrite(t, "main_test.kern", "module demo\n//! prop:\nfunc test_bug(x: u64) { expect(x == x) }\n")
	e := devRequest(t, &s, "test", 0).Result
	if e.RegressionCases != 2 || e.PropertyRetries != 0 || e.PropertyCases != 100 {
		t.Fatal(e)
	}
	devWrite(t, b.Captured[0], "{")
	if _, changed := s.poll("test"); !changed {
		t.Fatal("missed edit to saved case")
	}
	if bad := devRequest(t, &s, "test", 2); bad.Diagnostics[0].Code != "TEST_REGRESSION" {
		t.Fatal(bad)
	}
	if err := os.Remove(b.Captured[0]); err != nil {
		t.Fatal(err)
	}
	if r := devRequest(t, &s, "test", 0).Result; r.RegressionCases != 1 {
		t.Fatal(r)
	}
}

func TestCaptureRejectsStaleAndInvalidCases(t *testing.T) {
	root := propertyProject(t)
	s := devSession{cwd: root, devOptions: devOptions{json: true, prop: propertyFlags{capture: true}}}
	path := devRequest(t, &s, "test", 1).Result.Captured[0]
	for _, decl := range []string{"func test_bug(y: u64) {}", "func test_bug(x: u8) {}", "func test_bug() {}", "func test_renamed(x: u64) {}"} {
		devWrite(t, "main_test.kern", "module demo\n//! prop:\n"+decl+"\n")
		bad := devRequest(t, &s, "test", 2)
		if bad.Diagnostics[0].Code != "TEST_REGRESSION" || bad.Diagnostics[0].File != path {
			t.Fatal(bad)
		}
	}
	code, out, _ := invoke(t, "", "test", "--engine=interp", "--run=test_renamed")
	if code != 0 {
		t.Fatal(out)
	}
	devWrite(t, "main_test.kern", "module demo\n//! prop:\nfunc test_bug() {}\n")
	for _, raw := range []string{`{}`, `{"test":"demo.test_bug","replay":"xz"}`, `{"test":"demo.test_bug","replay":"-"}{}`, `{"test":"demo.test_bug","replay":"-","unknown":1}`} {
		devWrite(t, path, raw)
		code, out, _ := invoke(t, "", "test", "--engine=interp", "--capture")
		if code != 2 || firstCode(t, out) != "TEST_REGRESSION" {
			t.Fatal(out)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != raw {
			t.Fatal("clobbered bad case")
		}
	}
}

func TestCaptureManualAndEmptyTape(t *testing.T) {
	propertyProject(t)
	devWrite(t, "main_test.kern", `module demo
import "std/prop"
//! prop:
func test_manual() {
    g := prop.Gen.new()
    expect(g.u64_range(0u64, 100u64) < 17u64)
}
//! prop:
func test_empty(x: bool) { expect(x) }
func test_plain() { expect(false) }
`)
	c, out, _ := invoke(t, "", "test", "--capture", "--engine=interp", "--opt=debug")
	_, res := testResult(t, out)
	if c != 1 || len(res.Tests) != 3 || res.Tests[0].Prop.Captured == "" || res.Tests[1].Prop.Replay != "-" {
		t.Fatal(out)
	}
	c, out, _ = invoke(t, "", "dev", "--once", "--cases=1")
	if c != 1 || !strings.Contains(out, "2 saved cases") || strings.Count(out, "[saved case ") != 2 {
		t.Fatal(out)
	}
}

func TestCaptureConcurrentWriters(t *testing.T) {
	root := t.TempDir()
	c := readCorpus(root, ".")
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			copy := c
			tape := []string{"11", "12"}[i%2]
			if _, err := copy.save(testrun.Regression{Test: "m.test_bug", Replay: tape}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if files, err := os.ReadDir(c.dir); err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	if got := readCorpus(root, "."); got.problem != "" || len(got.cases) != 2 {
		t.Fatal(got)
	}
}

func TestCaptureRejectsSymlink(t *testing.T) {
	root := propertyProject(t)
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(root, regressionDir)); err != nil {
		t.Skip(err)
	}
	code, out, _ := invoke(t, "", "dev", "--once", "--capture", "--json")
	if code != 2 || firstCode(t, out) != "TEST_REGRESSION" {
		t.Fatal(out)
	}
	if files, err := os.ReadDir(elsewhere); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestCaptureAffectedAndExternalCase(t *testing.T) {
	root := propertyProject(t)
	// The one generated input passes, so only an external capture can
	// expose the bug when editing a different test.
	devWrite(t, "other_test.kern", "module demo\nfunc test_other() { expect(1 == 1) }\n")
	s := devSession{cwd: root, devOptions: devOptions{json: true, affected: true, prop: propertyFlags{cases: 1}}}
	devRequest(t, &s, "test", 0)
	devWrite(t, "other_test.kern", "module demo\nfunc test_other() { expect(2 == 2) }\n")
	if r := devRequest(t, &s, "test", 0).Result; r.Omitted != 1 {
		t.Fatal(r)
	}
	code, out, _ := invoke(t, "", "test", "--capture", "--engine=interp", "--run=test_bug")
	if code != 1 {
		t.Fatal(out)
	}
	devWrite(t, "other_test.kern", "module demo\nfunc test_other() { expect(3 == 3) }\n")
	r := devRequest(t, &s, "test", 1).Result
	if r.Omitted != 0 || r.Tests.Pass != 1 || r.RegressionCases != 1 || r.Failures[0].Name != "demo.test_bug" {
		t.Fatal(r)
	}
}

func TestCaptureProtocolSingleObservation(t *testing.T) {
	propertyProject(t)
	devWrite(t, "main_test.kern", `module demo
import "std/io"
//! prop:
func test_once() {
    if !io.exists("seen") {
        match io.write_file("seen", "yes") {
            Ok(u) => { expect(false) }
            Err(e) => { trap() }
        }
    }
}
`)
	code, out, _ := invoke(t, "test\ncapture\ntest\n", "dev", "--stdio", "--cases=1")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 3 {
		t.Fatal(out)
	}
	var replies [3]devReply
	for i, line := range lines {
		if err := json.Unmarshal([]byte(line), &replies[i]); err != nil {
			t.Fatal(err)
		}
	}
	if replies[0].OK || !replies[1].OK || len(replies[1].Result.Captured) != 1 || !replies[2].OK || replies[2].Result.RegressionCases != 1 || replies[2].Result.PropertyCases != 1 {
		t.Fatal(out)
	}
}
