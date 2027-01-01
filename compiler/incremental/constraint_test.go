package incremental

import (
	"slices"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

type checkFunc func([]*source.File) ([]diag.Diagnostic, Stats, error)

// bothCaches runs f against a live session and against a disk cache.
func bothCaches(t *testing.T, f func(*testing.T, checkFunc)) {
	t.Run("session", func(t *testing.T) {
		var s Session
		f(t, func(fs []*source.File) ([]diag.Diagnostic, Stats, error) { return s.Check(fs, Config{}) })
	})
	t.Run("disk", func(t *testing.T) {
		dir := t.TempDir()
		f(t, func(fs []*source.File) ([]diag.Diagnostic, Stats, error) { return Check(dir, fs, Config{}) })
	})
}

func pair(lib, app string) []*source.File {
	return []*source.File{{Name: "app.kern", Bytes: []byte(app)}, {Name: "lib/lib.kern", Bytes: []byte(lib)}}
}

// An edit that leaves lib's interface alone must not recheck its importer,
// whatever lib's generic functions are bounded by.
func TestConstraintReuse(t *testing.T) {
	for _, tc := range []struct{ name, bound string }{{"marker", "Copy"}, {"interface", "Clock"}} {
		lib := "module lib\ninterface Clock { func Now(view self) -> u64 }\nfunc Same[C: " + tc.bound + "](c: view[C]) -> u64 { return 1u64 }\n"
		app := "module app\nimport \"lib\"\nfunc main() -> i32 { return 0i32 }\n"
		t.Run(tc.name, func(t *testing.T) {
			bothCaches(t, func(t *testing.T, run checkFunc) {
				if ds, _, err := run(pair(lib, app)); err != nil || len(ds) != 0 {
					t.Fatal(ds, err)
				}
				ds, st, err := run(pair(lib+"// a comment\n", app))
				if err != nil || len(ds) != 0 {
					t.Fatal(ds, err)
				}
				if !slices.Equal(st.Rechecked, []string{"lib"}) || st.Hits != 1 {
					t.Errorf("comment in lib rechecked %v with %d hits", st.Rechecked, st.Hits)
				}
			})
		})
	}
}

// The importer's text and the signatures in lib stay the same, and a copy
// in the importer becomes a move.
func TestGenericInterfaceInvalidation(t *testing.T) {
	const types = "module lib\nstruct Plain { A: u64 }\nstruct Res nocopy { A: u64 }\n"
	for _, tc := range []struct{ name, before, after, app string }{
		{
			"parameter order",
			types + "interface Source[A, B] { func Get(view self) -> A }\n",
			types + "interface Source[B, A] { func Get(view self) -> A }\n",
			"func use[C: lib.Source[lib.Plain, lib.Res]](c: view[C]) -> u64 { x := c.Get(); y := x; return x.A + y.A }\n",
		},
		{
			"capability arguments",
			types + "interface Source[A] { func Get(view self) -> A }\ncapability Main: Source[Plain]\n",
			types + "interface Source[A] { func Get(view self) -> A }\ncapability Main: Source[Res]\n",
			"func use() -> u64 needs { lib.Main } { x := lib.Main.Get(); y := x; return x.A + y.A }\n",
		},
	} {
		app := "module app\nimport \"lib\"\n" + tc.app + "func main() -> i32 { return 0i32 }\n"
		t.Run(tc.name, func(t *testing.T) {
			bothCaches(t, func(t *testing.T, run checkFunc) {
				for i, lib := range []string{tc.before, tc.after, tc.before} {
					fs := pair(lib, app)
					want := full(fs)
					if i == 1 && (len(want) == 0 || want[0].Code != "OWN_USE_AFTER_MOVE") || i != 1 && len(want) != 0 {
						t.Fatalf("step %d: unexpected full diagnostics %v", i, want)
					}
					got, _, err := run(fs)
					if err != nil || !same(t, got, want) {
						t.Errorf("step %d: %v, got %v, want %v", i, err, got, want)
					}
				}
			})
		})
	}
}
