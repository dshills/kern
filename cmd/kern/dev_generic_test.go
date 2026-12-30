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

func TestDevGeneric(t *testing.T) {
	const app = `module app
struct Cell[T: Copy] { v: T }
impl[T: Copy] Cell[T] {
    func score(view self) -> u64 { return width(self.v) + 1u64 }
}
func width[T: Copy](x: T) -> u64 { return u64(size_of[T]()) + 2u64 }
func main() -> i32 { c := Cell[u32] { v: 0u32 }; print_u64(c.score()); return 0i32 }
`
	root := inProject(t, map[string]string{"kern.mod": `{"entry":"main.kern"}`, "main.kern": app})
	t.Setenv("KERN_NO_RUNTIME_CACHE", "")
	t.Setenv("HOME", root)
	t.Setenv("XDG_CACHE_HOME", root)
	s := devSession{cwd: root, devOptions: devOptions{json: true, out: filepath.Join(root, "app")}}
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
	devRequest(t, &s, "check", 0)
	if native.Available() {
		devRequest(t, &s, "build", 0)
		run("7")
	}
	edited := strings.NewReplacer("+ 1u64", "+ 4u64", "+ 2u64", "+ 3u64").Replace(app)
	devWrite(t, "main.kern", edited)
	names := []string{"app.Cell.score", "app.width"}
	if r := devRequest(t, &s, "check", 0).Result; !slices.Equal(r.Functions, names) {
		t.Fatal(r)
	}
	if native.Available() {
		r := devRequest(t, &s, "build", 0).Result
		if !slices.Equal(r.Functions, names) || r.IR == nil || r.IR.Hits == 0 || r.IR.Functions-r.IR.Hits != 2 {
			t.Fatal(r, r.IR)
		}
		run("11")
	}
	// Neither a rejected method nor a newly requested type may resurrect
	// the original checked definition.
	devWrite(t, "main.kern", strings.Replace(edited, "self.v", "self.missing", 1))
	devRequest(t, &s, "check", 2)
	if native.Available() {
		devRequest(t, &s, "build", 2)
		run("11")
	}
	devWrite(t, "main.kern", strings.ReplaceAll(edited, "u32", "u64"))
	devRequest(t, &s, "check", 0)
	if native.Available() {
		r := devRequest(t, &s, "build", 0).Result
		if r.Function != "app.main" || r.IR == nil || r.IR.Hits == 0 || r.IR.Functions-r.IR.Hits != 4 {
			t.Fatal(r, r.IR)
		}
		run("15")
	}
	renamed := strings.ReplaceAll(edited, "score", "read")
	devWrite(t, "main.kern", renamed)
	if r := devRequest(t, &s, "check", 0).Result; r.Function != "" || len(r.Functions) > 0 {
		t.Fatal(r)
	}
	if native.Available() {
		if r := devRequest(t, &s, "build", 0).Result; r.IR == nil || r.IR.Hits != 0 {
			t.Fatal(r, r.IR)
		}
		run("11")
	}
}
