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
