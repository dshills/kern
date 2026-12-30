package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/diag"
)

type devReply struct {
	OK          bool              `json:"ok"`
	Result      devResult         `json:"result"`
	Diagnostics []diag.Diagnostic `json:"diagnostics"`
}

func devFixture(t *testing.T) string {
	return inProject(t, map[string]string{
		"kern.mod":       `{"entry":"main.kern"}`,
		"main.kern":      "module app\nimport \"lib\"\nfunc main() -> i32 { print_u64(lib.Value()); return 0i32 }\n",
		"main_test.kern": "module app\nfunc test_number() { expect_msg(lib.Value() == 1u64, \"wrong value\") }\n",
		"lib/value.kern": "module lib\nfunc Value() -> u64 { return 1u64 }\n",
	})
}

func devWrite(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func devRequest(t *testing.T, s *devSession, mode string, want int) devReply {
	t.Helper()
	var out bytes.Buffer
	got := s.request(mode, &out)
	var r devReply
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || got != want || r.OK != (want == 0) {
		t.Fatalf("%s: exit %d, want %d, decode %v: %s", mode, got, want, err, out.String())
	}
	return r
}

func TestDevSession(t *testing.T) {
	s := devSession{cwd: devFixture(t), devOptions: devOptions{json: true}}
	a := devRequest(t, &s, "test", 0).Result
	if a.Modules != 2 || a.Hits != 0 || a.Tests == nil || a.Tests.Pass != 1 {
		t.Fatal(a)
	}
	devWrite(t, "lib/value.kern", "module lib\nfunc Value() -> u64 { return 2u64 }\n")
	b := devRequest(t, &s, "test", 1).Result
	if b.Hits != 1 || !slices.Equal(b.Rechecked, []string{"lib"}) || len(b.Failures) != 1 || !strings.Contains(b.Failures[0].Runs[0].Message, "wrong value") {
		t.Fatal(b)
	}
	// No edit is still a real test request. A cached check is not a pass.
	if r := devRequest(t, &s, "test", 1).Result; r.Hits != 2 || r.Tests.Fail != 1 {
		t.Fatal(r)
	}
	devWrite(t, "main_test.kern", "module app\nfunc test_number() { expect(lib.Value() == 2u64) }\n")
	if r := devRequest(t, &s, "test", 0).Result; r.Hits != 1 || r.Tests.Pass != 1 {
		t.Fatal(r)
	}
	devWrite(t, "lib/value.kern", "module lib\nfunc Value() -> u64 { return missing }\n")
	bad := devRequest(t, &s, "test", 2)
	if bad.Result.Tests != nil || bad.Diagnostics[0].Code != "NAME_UNRESOLVED" {
		t.Fatal(bad)
	}
	devWrite(t, "lib/value.kern", "module lib\nfunc Value() -> u64 { return 2u64 }\nfunc Public() {}\n")
	if r := devRequest(t, &s, "check", 0).Result; r.Hits != 0 || r.Tests != nil || r.Sequence != 6 {
		t.Fatal(r)
	}
}

func TestDevCheckPolicies(t *testing.T) {
	s := devSession{cwd: devFixture(t), devOptions: devOptions{json: true}}
	check := func(want int) devReply {
		t.Helper()
		got := devRequest(t, &s, "check", want)
		code, out, _ := invoke(t, "", "check")
		var normal devReply
		if err := json.Unmarshal([]byte(out), &normal); err != nil || code != want {
			t.Fatalf("check: %d %v %s", code, err, out)
		}
		a, _ := json.Marshal(got.Diagnostics)
		b, _ := json.Marshal(normal.Diagnostics)
		if !bytes.Equal(a, b) {
			t.Fatalf("dev %s, check %s", a, b)
		}
		return got
	}
	check(0)
	devWrite(t, "lib/value.kern", "module lib\nimport \"std/time\"\nfunc Value() -> u64 { return time.wall_nanos() }\n")
	check(0)
	devWrite(t, "kern.mod", `{"entry":"main.kern","caps":{"lib":[]}}`)
	if r := check(2); r.Result.Hits != 2 {
		t.Fatal(r)
	}
	devWrite(t, "kern.mod", `{"entry":"main.kern"}`)
	check(0)
	devWrite(t, "main_test.kern", "module app\nfunc test_bad(x:u64) {}\n")
	check(2)
	devWrite(t, "main_test.kern", "module app\nbudget { bounds_checks 0 }\nfunc at(xs: view[]u64, i: usize) -> u64 { return xs[i] }\nfunc test_at() { a := [1u64]; expect(at(a[0usize:1usize], 0usize) == 1u64) }\n")
	if r := check(2); r.Diagnostics[0].Code != "BUDGET_EXCEEDED" {
		t.Fatal(r)
	}
	check(2)
	devWrite(t, "kern.mod", "{")
	check(2)
}

func TestDevOptionsAndProtocol(t *testing.T) {
	devFixture(t)
	for _, args := range [][]string{{"--once", "--stdio"}, {"--build"}, {"--run=["}, {"--check-only", "--run=x"}, {"--opt=unknown"}, {"--stdio", "--build", "-o", "app"}, {"--check-only", "--build"}} {
		if c, out, _ := invoke(t, "", append([]string{"dev"}, args...)...); c != 2 || firstCode(t, out) != "CLI_INVALID_FLAGS" {
			t.Errorf("%v: %d %s", args, c, out)
		}
	}
	c, out, _ := invoke(t, "check\nunknown\nbuild\ntest\n", "dev", "--stdio")
	if c != 0 {
		t.Fatal(out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 {
		t.Fatal(out)
	}
	for i, line := range lines {
		var r devReply
		if err := json.Unmarshal([]byte(line), &r); err != nil || r.OK != (i == 0 || i == 3) {
			t.Fatal(line)
		}
	}
	devWrite(t, "main_test.kern", "module app\nfunc test_bad() { expect(false) }\nfunc test_good() {}\n")
	if c, out, _ := invoke(t, "", "dev", "--once"); c != 1 || !strings.Contains(out, "FAIL app.test_bad") {
		t.Fatal(c, out)
	}
	if c, out, _ := invoke(t, "", "dev", "--once", "--run=good"); c != 0 || !strings.Contains(out, "1 passed") {
		t.Fatal(c, out)
	}
	if c, out, _ := invoke(t, "", "dev", "--once", "--check-only"); c != 0 || strings.Contains(out, "passed") {
		t.Fatal(c, out)
	}
}

func TestDevWatchRecovers(t *testing.T) {
	s := devSession{cwd: devFixture(t), devOptions: devOptions{mode: "test", json: true}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, w := io.Pipe()
	defer func() { _ = r.Close() }()
	done := make(chan int, 1)
	go func() { done <- s.watchLoop(ctx, w, 2*time.Millisecond); _ = w.Close() }()
	in := bufio.NewScanner(r)
	next := func(seq int, ok bool) {
		t.Helper()
		var reply devReply
		if !in.Scan() || json.Unmarshal(in.Bytes(), &reply) != nil || reply.OK != ok || reply.Result.Sequence != seq {
			t.Fatalf("want %d %v: %s %v", seq, ok, in.Text(), in.Err())
		}
	}
	// Each save should produce one event. An in-place rewrite can also
	// expose the empty file between truncation and the first write.
	save := func(source string) {
		t.Helper()
		devWrite(t, "lib/temp", source)
		if err := os.Rename("lib/temp", "lib/value.kern"); err != nil {
			t.Fatal(err)
		}
	}
	next(1, true)
	save("module lib\nfunc Value(")
	next(2, false)
	save("module lib\nfunc Value() -> u64 { return 1u64 }\n")
	next(3, true)
	cancel()
	if c := <-done; c != 0 {
		t.Fatal(c)
	}
}

func TestDevBuild(t *testing.T) {
	if !native.Available() {
		t.Skip("no clang")
	}
	dir := devFixture(t)
	t.Setenv("KERN_NO_RUNTIME_CACHE", "")
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	s := devSession{cwd: dir, devOptions: devOptions{json: true, out: filepath.Join(dir, "app")}}
	defer func() {
		if s.cache != "" {
			_ = os.RemoveAll(s.cache)
		}
	}()
	run := func(want string) {
		t.Helper()
		if got, err := exec.Command(s.out).CombinedOutput(); err != nil || string(got) != want {
			t.Fatal(err, string(got))
		}
	}
	devWrite(t, "main_test.kern", "module app\nfunc BAD(")
	devRequest(t, &s, "test", 2)
	a := devRequest(t, &s, "build", 0).Result
	if a.Objects == nil || a.Objects.Units != 1 || a.Objects.Hits != 0 {
		t.Fatal(a)
	}
	run("1")
	b := devRequest(t, &s, "build", 0).Result
	if b.Objects.Hits != 1 {
		t.Fatal(b)
	}
	devWrite(t, "lib/value.kern", "module lib\nfunc Value() -> u64 { return missing }\n")
	devRequest(t, &s, "build", 2)
	run("1")
	devWrite(t, "lib/value.kern", "module lib\nfunc Value() -> u64 { return 2u64 }\n")
	c := devRequest(t, &s, "build", 0).Result
	if c.Objects.Hits != 0 {
		t.Fatal(c)
	}
	run("2")
}

func TestDevCheckThenTest(t *testing.T) {
	s := devSession{cwd: devFixture(t), devOptions: devOptions{json: true}}
	devRequest(t, &s, "check", 0)
	devWrite(t, "lib/value.kern", "module lib\nfunc Value() -> u64 { return 2u64 }\n")
	if r := devRequest(t, &s, "check", 0).Result; r.Function != "lib.Value" || r.Hits != 1 {
		t.Fatal(r)
	}
	if r := devRequest(t, &s, "test", 1).Result; r.Tests == nil || r.Tests.Fail != 1 {
		t.Fatal(r)
	}
	devWrite(t, "lib/value.kern", "module lib\nfunc Value() -> u64 { return 1u64 }\n")
	devRequest(t, &s, "check", 0)
	devRequest(t, &s, "test", 0)
}

func TestDevAffected(t *testing.T) {
	cwd := inProject(t, map[string]string{
		"kern.mod":    `{"entry":"main.kern"}`,
		"main.kern":   "module app\nfunc main() -> i32 { return 0i32 }\nfunc value() -> u64 { return 1u64 }\nfunc indirect() -> u64 { return value() }\n",
		"a_test.kern": "module app\nfunc test_first() { expect(indirect() == 1u64) }\n",
		"b_test.kern": "module app\nfunc setup() { expect(true) }\nfunc test_second() { expect(true) }\n",
		"c_test.kern": "module app\nfunc test_other() { expect(true) }\n",
	})
	opts, err := parseDev([]string{"--affected", "--stdio"})
	if err != nil {
		t.Fatal(err)
	}
	s := devSession{cwd: cwd, devOptions: opts}
	check := func(fail, omitted int, fn string) {
		t.Helper()
		code := 0
		if fail > 0 {
			code = 1
		}
		r := devRequest(t, &s, "test", code).Result
		if r.Tests == nil || r.Tests.Fail != fail || r.Tests.Pass != 3-fail-omitted || r.Omitted != omitted || r.Function != fn || r.IR == nil {
			t.Fatalf("result %+v counts %+v", r, r.Tests)
		}
		if fn != "" && r.IR.Hits == 0 {
			t.Fatal("lost reusable functions")
		}
	}
	check(0, 0, "")
	original, err := os.ReadFile("main.kern")
	if err != nil {
		t.Fatal(err)
	}
	devWrite(t, "main.kern", strings.Replace(string(original), "1u64", "2u64", 1))
	check(1, 2, "app.value")
	// Changing another test must not hide the unresolved failure.
	devWrite(t, "b_test.kern", "module app\nfunc setup() { expect(true) }\nfunc test_second() { expect(false) }\n")
	check(2, 1, "app.test_second")
	devWrite(t, "main.kern", string(original))
	check(1, 1, "app.value")
	devWrite(t, "b_test.kern", "module app\nfunc setup() { expect(true) }\nfunc test_second() { expect(true) }\n")
	check(0, 2, "app.test_second")
	// Same byte length, different setup behavior. Test indexing must
	// continue to refer to b_test's setup even in a one-test subset.
	devWrite(t, "b_test.kern", "module app\nfunc setup() { expect(1==2) }\nfunc test_second() { expect(true) }\n")
	check(1, 2, "app.setup")
	check(1, 0, "") // an explicit unchanged request always reruns the suite
	devWrite(t, "main.kern", string(original)+"func added() {}\n")
	check(1, 0, "")
	for _, args := range [][]string{{"--once", "--affected"}, {"--check-only", "--affected"}, {"--build", "-o", "app", "--affected"}} {
		if _, err := parseDev(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
