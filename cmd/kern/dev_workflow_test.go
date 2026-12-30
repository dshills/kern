package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
)

func TestDevRun(t *testing.T) {
	const app = `module app
import "std/io"
func main() -> i32 {
    a := io.args()
    print_u64(u64(a.len()))
    match io.read_stdin() {
        Ok(x) => { print_u64(u64(x.len())) }
        Err(e) => { return 2i32 }
    }
    match io.write_stderr("oops") {
        Ok(u) => { return 0i32 }
        Err(e) => { return 3i32 }
    }
}
`
	root := inProject(t, map[string]string{"kern.mod": `{"entry":"main.kern"}`, "main.kern": app, "main_test.kern": "module app\nfunc broken("})
	s := devSession{cwd: root, devOptions: devOptions{json: true, stdio: true}}
	first := devRequest(t, &s, `run {"args":["hello world"],"stdin":"a\nb"}`, 0).Result
	if first.Run == nil || first.Run.Stdout != "23" || first.Run.Stderr != "oops" || first.Run.Engine != "interp" {
		t.Fatalf("%+v", first.Run)
	}
	for _, bad := range []string{`run null`, `run ["abc"]`, `run {"typo":0}`, `run {} {}`, `run {"args":"abc"}`} {
		devRequest(t, &s, bad, 2)
	}
	r := devRequest(t, &s, "run", 0).Result
	if r.Run == nil || r.Run.Stdout != "10" || r.IR.Hits != r.IR.Functions || r.Sequence != 2 {
		t.Fatal(r, r.Run, r.IR)
	}
	devRequest(t, &s, "test", 2)
	devWrite(t, "main.kern", strings.Replace(app, "return 0i32", "return 7i32", 1))
	r = devRequest(t, &s, "run", 1).Result
	if r.Run == nil || r.Run.Status != 7 || r.Run.Outcome != "exit" || r.Function != "app.main" || r.IR.Hits == 0 {
		t.Fatal(r, r.Run)
	}
	devWrite(t, "main.kern", strings.Replace(app, "return 0i32", "expect(false); return 0i32", 1))
	if r := devRequest(t, &s, "run", 1).Result; r.Run == nil || r.Run.Trap == nil || r.Run.Outcome != "trap" {
		t.Fatal(r, r.Run)
	}
	devWrite(t, "main.kern", strings.Replace(app, "return 0i32", "return 134i32", 1))
	if r := devRequest(t, &s, "run", 1).Result; r.Run == nil || r.Run.Trap != nil || r.Run.Outcome != "exit" {
		t.Fatal(r, r.Run)
	}
	devWrite(t, "main.kern", app)
	devRequest(t, &s, "run", 0)
	if s.cache != "" {
		t.Fatal("run created a native build cache")
	}
}

func TestDevExplain(t *testing.T) {
	if _, err := parseDev([]string{"--explain"}); err == nil {
		t.Fatal("expected --affected requirement")
	}
	cwd := devFixture(t)
	devWrite(t, "second_test.kern", "module app\nfunc setup() { expect(true) }\nfunc test_other() {}\n")
	devWrite(t, "third_test.kern", "module app\nfunc test_third() {}\n")
	opts, err := parseDev([]string{"--stdio", "--affected", "--explain"})
	if err != nil {
		t.Fatal(err)
	}
	s := devSession{cwd: cwd, devOptions: opts}
	if r := devRequest(t, &s, "test", 0).Result; r.Selection == nil || r.Selection.Mode != "full_compile" {
		t.Fatal(r.Selection)
	}
	devWrite(t, "lib/value.kern", "module lib\nfunc Value() -> u64 { return 2u64 }\n")
	r := devRequest(t, &s, "test", 1).Result
	if r.Omitted != 2 || r.Selection.Mode != "affected" || !slices.Equal(r.Selection.Reasons["app.test_number"].Path, []string{"app.test_number", "lib.Value"}) {
		t.Fatal(r.Selection)
	}
	devWrite(t, "second_test.kern", "module app\nfunc setup() { expect(false) }\nfunc test_other() {}\n")
	r = devRequest(t, &s, "test", 1).Result
	why := r.Selection.Reasons
	if r.Omitted != 1 || why["app.test_number"].Reason != "previous_failure" || why["app.test_other"].Hook != "setup" {
		t.Fatal(r.Selection)
	}
	if r = devRequest(t, &s, "test", 1).Result; r.Selection.Mode != "unchanged" || r.Omitted != 0 {
		t.Fatal(r.Selection)
	}
	devWrite(t, "main.kern", "module app\nimport \"lib\"\nfunc main() -> i32 { print_u64(lib.Value()); return 1i32 }\n")
	if r = devRequest(t, &s, "test", 1).Result; r.Selection.Mode != "unknown_callers" || r.Omitted != 0 {
		t.Fatal(r.Selection)
	}
}

func TestDevNativeUnits(t *testing.T) {
	if !native.Available() || runtime.NumCPU() < 2 {
		t.Skip("needs parallel clang code generation")
	}
	var src strings.Builder
	src.WriteString("module app\n")
	for i := range 100 {
		fmt.Fprintf(&src, "func f%d() -> u64 { return %du64 }\n", i, i)
	}
	src.WriteString("func main() -> i32 { print_u64(value()); return 0i32 }\nfunc value() -> u64 { return f10() + 1u64 }\n")
	root := inProject(t, map[string]string{"kern.mod": `{"entry":"main.kern"}`, "main.kern": src.String()})
	t.Setenv("HOME", root)
	t.Setenv("XDG_CACHE_HOME", root)
	t.Setenv("KERN_NO_RUNTIME_CACHE", "")
	s := devSession{cwd: root, devOptions: devOptions{json: true, stdio: true, out: filepath.Join(root, "bin")}}
	defer func() {
		if s.cache != "" {
			_ = os.RemoveAll(s.cache)
		}
	}()
	build := func(want string, misses int) {
		t.Helper()
		r := devRequest(t, &s, "build", 0).Result
		o := r.Objects
		if o == nil || o.Units < 2 || misses >= 0 && (o.LLVMHits != o.Units-misses || o.Hits != o.Units-misses) {
			t.Fatal(o, r.IR)
		}
		if got, err := exec.Command(s.out).CombinedOutput(); err != nil || string(got) != want {
			t.Fatal(string(got), err)
		}
	}
	build("11", -1)
	build("11", 0)
	// Keep byte offsets stable while changing the arithmetic.
	devWrite(t, "main.kern", strings.Replace(src.String(), "f10() + 1u64", "f10() * 3u64", 1))
	r := devRequest(t, &s, "run", 0).Result
	if r.Run.Stdout != "30" || r.IR.Hits != r.IR.Functions-1 {
		t.Fatal(r.Run, r.IR)
	}
	build("30", 1)
	devWrite(t, "main.kern", strings.Replace(src.String(), "f10() + 1u64", "f10() +\n2u64", 1))
	build("12", 2) // changed helper and main's line tables
	build("12", 0)
}
