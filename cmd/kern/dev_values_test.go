package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
)

func TestDevValues(t *testing.T) {
	var helpers strings.Builder
	for i := range 64 {
		fmt.Fprintf(&helpers, "func add%d(x: u64) -> u64 { return x + %du64 }\n", i, i)
	}
	const app = `module app
import "lib"
thread_local total: u64 = 1u64
func update() { total = total + lib.Data[0usize] }
func main() -> i32 { update(); print_u64(total); return 0i32 }
`
	const lib = `module lib
const Base: u64 = 2u64
const Data: [2]u64 = [Base, 7u64]
`
	root := inProject(t, map[string]string{"kern.mod": `{"entry":"main.kern"}`, "main.kern": app + helpers.String(), "lib/v.kern": lib})
	t.Setenv("HOME", root)
	t.Setenv("XDG_CACHE_HOME", root)
	t.Setenv("KERN_NO_RUNTIME_CACHE", "")
	s := devSession{cwd: root, devOptions: devOptions{json: true, stdio: true, out: filepath.Join(root, "app")}}
	defer func() {
		if s.cache != "" {
			_ = os.RemoveAll(s.cache)
		}
	}()
	binary := func(want string) {
		t.Helper()
		if got, err := exec.Command(s.out).CombinedOutput(); err != nil || string(got) != want {
			t.Fatalf("got %q, %v want %q", got, err, want)
		}
	}
	step := func(want, values, fn string, rebuilt int) {
		t.Helper()
		names := strings.Fields(values)
		for _, action := range []string{"check", "build", "run"} {
			if action == "build" && !native.Available() {
				continue
			}
			r := devRequest(t, &s, action, 0).Result
			miss := rebuilt
			if action == "run" && native.Available() {
				names = nil
				fn = ""
				miss = 0
			}
			if !slices.Equal(r.Initializers, names) || r.Function != fn {
				t.Fatalf("%s: %+v want %v %s", action, r, names, fn)
			}
			if action == "check" {
				continue
			}
			if r.IR == nil || miss >= 0 && r.IR.Functions-r.IR.Hits != miss {
				t.Fatalf("%s: %+v want %d rebuilt", action, r.IR, miss)
			}
			if action == "run" {
				if r.Run == nil || r.Run.Stdout != want {
					t.Fatal(r.Run, want)
				}
			} else {
				binary(want)
				if miss > 0 && r.Objects.Units > 1 && r.Objects.Hits != r.Objects.Units-1 {
					t.Fatal(r.Objects)
				}
			}
		}
	}
	step("3", "", "", -1)
	devWrite(t, "lib/v.kern", strings.Replace(lib, "2u64", "5u64", 1))
	step("6", "lib.Base", "", 1)
	main := strings.Replace(app, "= 1u64", "= 4u64", 1) + helpers.String()
	devWrite(t, "main.kern", main)
	step("9", "app.total", "", 2)
	// Reject a bad mixed batch and leave both the snapshot and the output intact.
	devWrite(t, "lib/v.kern", strings.Replace(lib, "2u64", "8u64", 1))
	devWrite(t, "main.kern", strings.Replace(main, "= 4u64", "= true", 1))
	for _, action := range []string{"check", "run", "build"} {
		r := devRequest(t, &s, action, 2)
		if len(r.Diagnostics) == 0 || r.Diagnostics[0].Code != "TLS_INVALID_DECL" {
			t.Fatal(r)
		}
	}
	if native.Available() {
		binary("9")
	}
	devWrite(t, "main.kern", main)
	step("12", "lib.Base", "", 1)
	devWrite(t, "main.kern", strings.Replace(main, "[0usize]", "[1usize]", 1))
	step("11", "", "app.update", 1)
	devWrite(t, "lib/v.kern", strings.Replace(lib, "7u64", "3u64", 1))
	step("7", "lib.Base lib.Data", "", 1)
	step("7", "", "", 0)
}

func TestDevThreadLocalInitialization(t *testing.T) {
	const app = `module app
thread_local total: u64 = 10u64
func bump(n: u64) -> u64 { total = total + n; return total }
func child() -> Result[u64, SpawnErr] {
    t := thread.spawn(bump, 5u64)?
    return Ok(t.join())
}
func main() -> i32 {
    total = total + 1u64
    match child() {
        Ok(v) => { print_u64(v) }
        Err(e) => { return 1i32 }
    }
    print_u64(total)
    return 0i32
}
`
	root := inProject(t, map[string]string{"kern.mod": `{"entry":"main.kern"}`, "main.kern": app})
	s := devSession{cwd: root, devOptions: devOptions{stdio: true, json: true}}
	for i, tc := range []struct{ init, want string }{
		{"10u64", "1511"}, {"20u64", "2521"}, {"20u64", "2521"}, {"zero()", "51"}, {"10u64", "1511"},
	} {
		devWrite(t, "main.kern", strings.Replace(app, "10u64", tc.init, 1))
		r := devRequest(t, &s, "run", 0).Result
		if r.Run == nil || r.Run.Stdout != tc.want || (i > 0 && i <= 2 && r.IR.Hits == 0) {
			t.Fatal(tc, r.Run, r.IR)
		}
	}
}
