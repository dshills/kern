package tests

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// Each check starts a new compiler process. Compare the entire response
// payload, including file discovery order, diagnostic spans and fixes.
func checkCacheProject(t *testing.T) (string, func(string, string), func(int, string) []diag.Diagnostic) {
	t.Helper()
	dir, write, run := selfhostJSONProject(t)
	for _, name := range []string{"item", "maker"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	check := func(status int, opt string) []diag.Diagnostic {
		t.Helper()
		var full, cached diag.CheckResult
		want := run(status, &full, "check", opt)
		got := run(status, &cached, "check", opt, "--cache=private checks")
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(cached, full) {
			t.Fatalf("%s cached %+v %v, fresh %+v %v", opt, cached, got, full, want)
		}
		return got
	}
	return dir, write, check
}

func TestSelfhostCheckCacheImports(t *testing.T) {
	dir, write, check := checkCacheProject(t)
	const item = `module item
struct Item { A: u64 }
struct Pair { A: u64; B: u64 }
const Scale: u64 = 3u64
func Pick[T: Copy](a: T, b: T) -> T { return a }
contract { requires "nothing" }
func Raw() -> u64 { return 5u64 }
`
	write("item/item.kern", item)
	write("maker/maker.kern", `module maker
import "item"
func Make() -> item.Item { return item.Item { A: item.Pick(item.Raw(), item.Scale) } }
`)
	write("app.kern", `module app
import "maker"
func main() { x := maker.Make(); y := x; print_u64(x.A) }
`)
	entries := func() int {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(dir, "private checks", "kern-check-v1", "*.ok"))
		if err != nil {
			t.Fatal(err)
		}
		return len(files)
	}
	const debug = "--opt=debug"
	assertAdded := func(edit, opt string, added int) {
		t.Helper()
		before := entries()
		check(0, opt)
		if n := entries() - before; n != added {
			t.Fatalf("%s: got %d new entries, want %d", edit, n, added)
		}
	}
	assertAdded("initial", debug, 3)
	assertAdded("unchanged", debug, 0)
	assertAdded("configuration", "--opt=release", 3)
	assertAdded("restored configuration", debug, 0)
	for _, tc := range []struct {
		name, before, after string
		added               int
	}{
		{"body only", "5u64", "6u64", 1},
		{"generic body", "return a", "return b", 3},
		{"constant", "3u64", "4u64", 3},
		{"layout", "B: u64", "B: u8", 3},
		{"marker", "B: u64", "B: Vec[u64]", 3},
		{"contract", "nothing", "ready", 3},
		{"effect", "return 5u64", "println(); return 5u64", 3},
	} {
		write("item/item.kern", strings.Replace(item, tc.before, tc.after, 1))
		assertAdded(tc.name, debug, tc.added)
		assertAdded(tc.name+" repeated", debug, 0)
	}

	// app cannot name item.Item directly. Its inferred value now moves
	// through y even though maker.Make's signature did not change.
	write("item/item.kern", strings.Replace(item, "struct Item {", "struct Item nocopy {", 1))
	for range 2 {
		if ds := check(2, debug); len(ds) != 1 || ds[0].Code != "OWN_USE_AFTER_MOVE" || ds[0].File != "app.kern" {
			t.Fatalf("transitive move: %v", ds)
		}
	}
	write("item/item.kern", item)
	assertAdded("restored interface", debug, 0)
}

func TestSelfhostCheckCacheEdits(t *testing.T) {
	_, write, check := checkCacheProject(t)
	// Keep several edits outstanding across modules and a discovered
	// test sibling. Returning to an old body must not hide a newer error.
	sources := []struct{ path, template string }{
		{"item/item.kern", "module item\nfunc Value() -> u64 { return %s }\n"},
		{"maker/maker.kern", "module maker\nimport \"item\"\nfunc Make() -> u64 { return item.Value() + %s }\n"},
		{"app.kern", "module app\nimport \"maker\"\nfunc total() -> u64 { return maker.Make() + %s }\n"},
		{"app_test.kern", "module app\nfunc test_total() { expect(total() == %s) }\n"},
	}
	for _, src := range sources {
		write(src.path, fmt.Sprintf(src.template, "1u64"))
	}
	check(0, "--opt=debug")
	rng := rand.New(rand.NewSource(42))
	values := []string{"1u64", "2u64", "false", "missing()", "3u64"}
	broken := make([]bool, len(sources))
	for i := range 48 {
		n := rng.Intn(len(sources))
		value := values[rng.Intn(len(values))]
		src := sources[n]
		write(src.path, fmt.Sprintf(src.template, value))
		broken[n] = value == "false" || value == "missing()"
		status := 0
		for _, bad := range broken {
			if bad {
				status = 2
			}
		}
		opt := []string{"--opt=debug", "--opt=release"}[i%2]
		t.Logf("edit %d: %s = %s (%s)", i, src.path, value, opt)
		check(status, opt)
	}
}
