package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
)

func TestDevBatch(t *testing.T) {
	const app = `module app
import "lib"
func main() -> i32 { print_u64(total()); return 0i32 }
func total() -> u64 { return lib.Value() + 1u64 }
`
	const lib = "module lib\nfunc Value() -> u64 { return 1u64 }\n"
	root := inProject(t, map[string]string{
		"kern.mod":  `{"entry":"main.kern"}`,
		"main.kern": app, "lib/value.kern": lib,
		"main_test.kern": "module app\nfunc test_total() { expect(total() == 2u64) }\nfunc test_other() { expect(true) }\n",
	})
	t.Setenv("KERN_NO_RUNTIME_CACHE", "")
	t.Setenv("HOME", root)
	t.Setenv("XDG_CACHE_HOME", root)
	s := devSession{cwd: root, devOptions: devOptions{json: true, affected: true, out: filepath.Join(root, "app")}}
	defer func() {
		if s.cache != "" {
			_ = os.RemoveAll(s.cache)
		}
	}()
	run := func(want string) {
		t.Helper()
		if got, err := exec.Command(s.out).CombinedOutput(); err != nil || string(got) != want {
			t.Fatalf("got %q %v, want %q", got, err, want)
		}
	}
	// Check, test and build advance independently, even at the same bytes.
	devRequest(t, &s, "check", 0)
	devRequest(t, &s, "test", 0)
	if native.Available() {
		devRequest(t, &s, "build", 0)
		run("2")
	}
	devWrite(t, "main.kern", strings.Replace(app, "+ 1u64", "+ 12u64", 1))
	devWrite(t, "lib/value.kern", strings.Replace(lib, "1u64", "3u64", 1))
	verify := func(action string, code int) devResult {
		t.Helper()
		r := devRequest(t, &s, action, code).Result
		if !slices.Equal(r.Functions, []string{"app.total", "lib.Value"}) || r.Function != "" || !slices.Equal(r.Rechecked, []string{"app", "lib"}) || r.Hits != 0 || r.Modules != 2 {
			t.Fatalf("%s: %+v", action, r)
		}
		if action != "check" && (r.IR == nil || r.IR.Hits == 0 || r.IR.Functions-r.IR.Hits != 2) {
			t.Fatalf("%s: %+v", action, r.IR)
		}
		return r
	}
	verify("check", 0)
	if r := verify("test", 1); r.Omitted != 1 || len(r.Failures) != 1 || r.Failures[0].Name != "app.test_total" {
		t.Fatal(r)
	}
	if !native.Available() {
		return
	}
	verify("build", 0)
	run("15")
	devWrite(t, "main.kern", app)
	devWrite(t, "lib/value.kern", strings.Replace(lib, "1u64", "missing", 1))
	devRequest(t, &s, "build", 2)
	run("15")
	devWrite(t, "lib/value.kern", lib)
	verify("build", 0)
	run("2")
	if r := devRequest(t, &s, "build", 0).Result; r.IR == nil || r.IR.Functions != r.IR.Hits || r.Objects.Hits != r.Objects.Units {
		t.Fatal(r)
	}
	s.opt = "release"
	if r := devRequest(t, &s, "build", 0).Result; r.IR != nil {
		t.Fatal("release reused debug IR", r.IR)
	}
	run("2")
}
