package tests

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// Comment edits keep the previous check, and a single broken file reports
// its syntax errors without reloading the project. Compare each reply
// with a fresh process, including the byte spans after shifted lines.
func TestSelfhostDevTriviaEdits(t *testing.T) {
	// A generic deep copy makes type-changing edits recheck every caller.
	// Comment edits keep the types, so they never need that.
	t.Run("plain", func(t *testing.T) { devTriviaEdits(t, "func Dup(x: u64) -> u64 { return x }\n", 2, "app.second") })
	t.Run("generic copy", func(t *testing.T) { devTriviaEdits(t, "func Dup[T](x: view[T]) -> T { return copy(x) }\n", -1) })
}

func devTriviaEdits(t *testing.T, dup string, errorHits int, errorFunctions ...string) {
	t.Helper()
	dir, write, clean := selfhostJSONProject(t)
	for _, name := range []string{"lib", "solo"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	const app = `module app
import "lib"
import "solo"
const step: u64 = 1u64
func first(x: u64) -> u64 { return lib.Dup(x) + step }
func second() -> u64 { return solo.One() }
`
	lib := "module lib\n" + dup
	const solo = "module solo\nfunc One() -> u64 { return 1u64 }\n"
	const tests = "module app\nfunc test_first() { expect(first(1u64) == 2u64) }\n"
	files := map[string]string{"kern.mod": `{"entry":"app.kern"}`, "app.kern": app,
		"lib/lib.kern": lib, "lib/more.kern": "module lib\nfunc More() -> u64 { return 2u64 }\n", "solo/solo.kern": solo, "app_test.kern": tests}
	for name, src := range files {
		write(name, src)
	}
	dev := nativeDev(t, dir, "--stdio")
	// A negative hit count skips the reuse check on full fallback paths.
	check := func(label string, status, hits int, code diag.Code, functions ...string) {
		t.Helper()
		r := dev("check")
		want := clean(status, &diag.CheckResult{}, "check")
		if r.OK != (status == 0) || r.Result == nil || !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("%s: session %+v, clean %+v", label, r.Diagnostics, want)
		}
		if code != "" && (len(want) == 0 || want[0].Code != code) {
			t.Fatalf("%s: want %s, got %+v", label, code, want)
		}
		if hits >= 0 && (r.Result.Modules != 3 || r.Result.Hits != hits || !reflect.DeepEqual(r.checkedFunctions(), functions)) {
			t.Fatalf("%s: want %d hits and %v, got %+v", label, hits, functions, r.Result)
		}
	}
	restore := func() {
		t.Helper()
		for name, src := range files {
			write(name, src)
		}
		check("restore", 0, -1, "")
	}
	check("cold", 0, 0, "")
	check("unchanged", 0, 3, "")

	noted := strings.NewReplacer("const step", "// A step.\nconst step", "func second", "\n// Shifted.\nfunc second").Replace(app)
	write("app.kern", noted)
	check("comments", 0, 3, "")
	write("lib/lib.kern", "// The library.\n"+lib+"// The end.\n")
	check("library", 0, 3, "")
	// The stored tree must supply current offsets for later diagnostics.
	write("app.kern", strings.Replace(noted, "return solo.One()", "return false", 1))
	check("error after comments", 2, errorHits, "TYPE_MISMATCH", errorFunctions...)
	write("app.kern", strings.Replace(noted, "x: u64", "x: u64, y: u64", 1))
	check("signature", 2, -1, "")
	write("app.kern", "// Above.\n"+noted)
	check("another comment", 0, 3, "")
	restore()

	// A comment above a declaration can attach or detach a directive.
	write("app_test.kern", strings.Replace(tests, "func", "//! prop: cases=0\nfunc", 1))
	check("bad directive", 2, -1, "TEST_DIRECTIVE")
	write("app_test.kern", strings.Replace(tests, "func", "//! prop: cases=0\n\nfunc", 1))
	check("detached directive", 0, -1, "")
	write("app_test.kern", strings.Replace(tests, "func", "//! prop: cases=0\n//\nfunc", 1))
	check("joined directive", 2, -1, "TEST_DIRECTIVE")
	restore()

	// Entry, one file of a module, a module's only file and a test.
	for name, src := range map[string]string{"app.kern": app, "lib/lib.kern": lib, "solo/solo.kern": solo, "app_test.kern": tests} {
		write(name, src+"func broken(\n")
		check(name, 2, 2, "SYNTAX")
		check(name+" again", 2, 2, "SYNTAX")
		write(name, src+"func text() { x := \"\\q\"; y := `;\n")
		check(name+" lexical", 2, 2, "SYNTAX")
		write(name, src)
		check(name+" repaired", 0, 3, "")
	}
	write("app_test.kern", "module other\nfunc broken(\n")
	check("other module", 0, -1, "")
	restore()
	write("app.kern", app+"func broken(\n")
	write("solo/solo.kern", solo+"func broken(\n")
	check("two broken files", 2, -1, "SYNTAX")
	write("solo/solo.kern", solo)
	check("one left", 2, 2, "SYNTAX")
	restore()
}
