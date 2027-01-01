package tests

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// An edit to an imported interface or capability can turn a copy in an
// untouched importer into a move. Neither the importer's text nor the
// signature it calls changes. Compare a warm session and the disk cache
// with a clean check after every edit, including the revert.
func TestSelfhostInterfaceInvalidation(t *testing.T) {
	const types = "module base\nstruct Plain { A: u64 }\nstruct Res nocopy { A: u64 }\n"
	const param = "func use[C: lib.Source[base.Plain, base.Res]](c: view[C]) -> u64 { x := c.Get(); y := x; return x.A + y.A }\n"
	const needs = "func use() -> u64 needs { lib.Main } { x := lib.Main.Get(); y := x; return x.A + y.A }\n"
	const one = "interface Source[A] { func Get(view self) -> A }\n"
	const two = "interface Source[A, B] { func Get(view self) -> A }\n"
	for _, tc := range []struct {
		name, file, before, after, app, code string
	}{
		{"parameter order", "lib", two, strings.Replace(two, "[A, B]", "[B, A]", 1), param, "OWN_USE_AFTER_MOVE"},
		{"capability arguments", "lib", one + "capability Main: Source[base.Plain]\n",
			one + "capability Main: Source[base.Res]\n", needs, "OWN_USE_AFTER_MOVE"},
		{"capability parameter order", "lib", two + "capability Main: Source[base.Plain, base.Res]\n",
			strings.Replace(two, "[A, B]", "[B, A]", 1) + "capability Main: Source[base.Plain, base.Res]\n", needs, "OWN_USE_AFTER_MOVE"},
		{"capability interface", "lib", one + "interface Other[A] { func Get(view self) -> base.Res }\ncapability Main: Source[base.Plain]\n",
			one + "interface Other[A] { func Get(view self) -> base.Res }\ncapability Main: Other[base.Plain]\n", needs, "OWN_USE_AFTER_MOVE"},
		{"capability access", "lib", "interface Count { func Next(edit self) -> u64 }\ncapability Main: edit Count\n",
			"interface Count { func Next(edit self) -> u64 }\ncapability Main: Count\n",
			"func use() -> u64 needs { lib.Main } { return lib.Main.Next() }\n", "*"},
		{"interface parameter constraint", "lib", two, strings.Replace(two, "B]", "B: Copy]", 1), param, "*"},
		// The edited module is not a direct import of the affected one.
		{"transitive type", "base", "", "", needs, "OWN_USE_AFTER_MOVE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, clean := selfhostJSONProject(t)
			for _, name := range []string{"lib", "base", "other"} {
				if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
					t.Fatal(err)
				}
			}
			imports := "module app\nimport \"lib\"\nimport \"other\"\n"
			if strings.Contains(tc.app, "base.") {
				imports += "import \"base\"\n"
			}
			app := imports + tc.app + "func main() -> i32 { return other.Zero() }\n"
			write("kern.mod", `{"entry":"app.kern"}`)
			write("app.kern", app)
			write("other/other.kern", "module other\nfunc Zero() -> i32 { return 0i32 }\n")
			write("base/base.kern", types)
			lib := "module lib\nimport \"base\"\n"
			before, after := lib+tc.before, lib+tc.after
			file := "lib/lib.kern"
			if !strings.Contains(tc.before, "base.") {
				before, after = "module lib\n"+tc.before, "module lib\n"+tc.after
			}
			if tc.file == "base" {
				write("lib/lib.kern", lib+one+"capability Main: Source[base.Plain]\n")
				file, before = "base/base.kern", types
				after = strings.Replace(types, "Plain {", "Plain nocopy {", 1)
			}
			dev := nativeDev(t, dir, "--stdio")
			step := func(label string, bad bool) *devReply {
				t.Helper()
				status := 0
				if bad {
					status = 2
				}
				var full diag.CheckResult
				want := clean(status, &full, "check")
				if bad && tc.code != "*" && string(want[0].Code) != tc.code {
					t.Fatalf("%s: clean check gave %+v", label, want)
				}
				if bad {
					t.Logf("%s: clean %s", label, want[0].Code)
				}
				r := dev("check")
				if r.OK == bad || !reflect.DeepEqual(r.Diagnostics, want) {
					t.Errorf("%s: session %+v, clean %+v", label, r.Diagnostics, want)
				}
				for range 2 { // Store, then restore.
					var got diag.CheckResult
					ds := clean(status, &got, "check", "--cache=private checks")
					if !reflect.DeepEqual(ds, want) || !reflect.DeepEqual(got, full) {
						t.Errorf("%s: disk %+v %+v, clean %+v %+v", label, got, ds, full, want)
					}
				}
				return &r
			}
			write(file, before)
			step("initial", false)
			if r := step("unchanged", false); r.Result.Hits != r.Result.Modules {
				t.Errorf("unchanged: %+v", r.Result)
			}
			// A change of meaning must not hide behind a cheap edit.
			for i, src := range []string{
				after, before,
				before + "// A comment.\n", after + "// A comment.\n", before,
				before + "func Helper() {}\n", after + "func Helper() {}\n", before + "func Helper() {}\n", before,
				"module lib\nfunc broken(\n", after, before,
			} {
				write(file, src)
				if strings.Contains(src, "broken") {
					if r := dev("check"); r.OK {
						t.Fatal("accepted broken source")
					}
					continue
				}
				bad := strings.HasPrefix(src, after)
				step(string(rune('a'+i)), bad)
			}
			// Edit the importer's body in the same cycle.
			write("app.kern", strings.Replace(app, "{ return other.Zero() }", "{ n := other.Zero(); return n }", 1))
			write(file, after)
			step("both", true)
			write(file, before)
			step("both, reverted", false)
			write("app.kern", app)
			step("restored", false)
		})
	}
}

// Trivia in an imported interface must not recheck its importer.
func TestSelfhostInterfaceReuse(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	const lib = "module lib\ninterface Source[A, B] { func Get(view self) -> A }\ncapability Main: Source[u64, u8]\nfunc Same[C: Source[u64, u8]](c: view[C]) -> u64 { return 1u64 }\nfunc Raw() -> u64 { return 1u64 }\n"
	write("kern.mod", `{"entry":"app.kern"}`)
	write("lib/lib.kern", lib)
	write("app.kern", "module app\nimport \"lib\"\nfunc use() -> u64 needs { lib.Main } { return lib.Main.Get() + lib.Raw() }\nfunc main() {}\n")
	dev := nativeDev(t, dir, "--stdio")
	entries := func() int {
		clean(0, &diag.CheckResult{}, "check", "--cache=private checks")
		files, err := filepath.Glob(filepath.Join(dir, "private checks", "kern-check-v1", "*.ok"))
		if err != nil {
			t.Fatal(err)
		}
		return len(files)
	}
	dev("check")
	first := entries()
	for _, edit := range []string{"// A comment.\n" + lib, strings.Replace(lib, "return 1u64 }\nfunc Raw() -> u64 { return 1u64", "return 1u64 }\nfunc Raw() -> u64 { return 2u64", 1)} {
		write("lib/lib.kern", edit)
		r := dev("check")
		t.Logf("dev %+v; disk entries %d -> %d", r.Result.Rechecked, first, entries())
		if !r.OK || r.Result.Hits < 1 {
			t.Errorf("dev rechecked the importer: %+v", r.Result)
		}
	}
}
