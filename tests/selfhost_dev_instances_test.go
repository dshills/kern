package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// A successful generic check can survive edits to literal values. A change in
// an importing module can also invalidate copy(x) in an unchanged library.
func TestSelfhostDevGenericInstances(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	library := func(n int) {
		write("lib/lib.kern", fmt.Sprintf("module lib\nfunc Dup[T](x: view[T]) -> T { print_u64(%du64); return copy(x) }\n", n))
	}
	app := func(x string, n int) {
		write("app.kern", fmt.Sprintf("module app\nimport \"lib\"\nfunc main() { x := %s; y := lib.Dup(x); print_u64(%du64) }\n", x, n))
	}
	library(1)
	app("Box.new(8u8)", 2)
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	check := func(code diag.Code, hits int, functions ...string) {
		t.Helper()
		status := 0
		if code != "" {
			status = 2
		}
		r := dev("check")
		ref := run(status, &diag.CheckResult{}, "check", "app.kern")
		if r.OK != (status == 0) || r.Result == nil || !reflect.DeepEqual(r.Diagnostics, ref) || (code != "" && (len(ref) != 1 || ref[0].Code != code)) {
			t.Fatalf("want %q, session %+v, clean %+v", code, r.Diagnostics, ref)
		}
		if r.Result.Hits != hits || !reflect.DeepEqual(r.checkedFunctions(), functions) {
			t.Fatalf("want %d hits, functions %v, got %+v", hits, functions, r.Result)
		}
	}
	check("", 0)
	app("Box.new(128u8)", 33)
	check("", 1, "app.main")
	app("Box.new(256u8)", 4)
	check("TYPE_MISMATCH", 1, "app.main")
	library(55)
	check("TYPE_MISMATCH", 0, "app.main", "lib.Dup")
	app("Box.new(7u8)", 4)
	check("", 0, "app.main", "lib.Dup")
	library(6)
	check("", 1, "lib.Dup")
	app("Box.new(7u16)", 4)
	check("", 0)
	app("Mutex.new(7u16)", 4)
	check("CONSTRAINT_UNSATISFIED", 0)
	library(77)
	check("CONSTRAINT_UNSATISFIED", 0)
	app("Box.new(9u16)", 8)
	check("", 0, "app.main", "lib.Dup")
	if r := dev(`run {"engine":"interp"}`); !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != "778" {
		t.Fatalf("run after repair %+v %v", r.Result, r.Diagnostics)
	}
}

// A fixed-size buffer in a generic body doesn't depend on T. Introducing
// copy(x) later must still validate every concrete caller, even unedited ones.
func TestSelfhostDevConcreteGenericOperations(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	library := func(body string) {
		write("lib/lib.kern", "module lib\nfunc Inspect[T](x: view[T]) { "+body+" }\n"+
			"func Retain[T](x: view[Shared[T]]) { handle := x.clone() }\n")
	}
	app := func(x string) {
		write("app.kern", "module app\nimport \"lib\"\nfunc main() { x := "+x+"; lib.Inspect(x) }\n")
	}
	const fixed = "var buf: [4]u8 = zero()"
	library(fixed)
	app("Box.new(7u8)")
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	check := func(status int, functions ...string) {
		t.Helper()
		r := dev("check")
		ref := run(status, &diag.CheckResult{}, "check", "app.kern")
		if r.OK != (status == 0) || r.Result == nil || !reflect.DeepEqual(r.Diagnostics, ref) ||
			!reflect.DeepEqual(r.checkedFunctions(), functions) {
			t.Fatalf("want functions %v, clean diagnostics %+v, got %v %+v", functions, ref, r.Result, r.Diagnostics)
		}
		if status != 0 && (len(ref) != 1 || ref[0].Code != "CONSTRAINT_UNSATISFIED") {
			t.Fatalf("unexpected diagnostic %+v", ref)
		}
	}
	check(0)
	app("Mutex.new(8u16)")
	check(0, "app.main")
	library(fixed + "; n := 2usize")
	check(0, "lib.Inspect")
	library("y := copy(x)")
	check(2)
	app("Box.new(7u8)")
	check(0)
	app("Mutex.new(8u16)")
	check(2)
	library(fixed)
	check(0)
	app("Box.new(9u16)")
	check(0, "app.main")
}

func TestSelfhostDevGenericZeroTransition(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	dev := nativeDev(t, dir, "--stdio", "app.kern")
	check := func(zeroType, callerType string, status int) {
		t.Helper()
		write("app.kern", fmt.Sprintf(`module app
struct Hooks { run: func() }
func clear[T: Copy]() { v := zero[%s]() }
func relay[T: Copy]() { clear[T]() }
func main() { relay[%s]() }
`, zeroType, callerType))
		r := dev("check")
		ref := run(status, &diag.CheckResult{}, "check", "app.kern")
		if r.OK != (status == 0) || !reflect.DeepEqual(r.Diagnostics, ref) {
			t.Fatalf("zero[%s] via relay[%s]: session %+v, clean %+v", zeroType, callerType, r.Diagnostics, ref)
		}
	}
	check("u64", "u64", 0)
	check("u64", "Hooks", 0)
	check("T", "Hooks", 2)
	check("T", "u64", 0)
	check("T", "Hooks", 2)
	check("u64", "Hooks", 0)
}
