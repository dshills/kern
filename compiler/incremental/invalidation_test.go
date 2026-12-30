package incremental

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/source"
)

// Make's signature stays unchanged in both programs. Changing a type
// that app cannot name directly can still turn a copy into a move there.
func TestInferredTypeInvalidation(t *testing.T) {
	for _, kind := range []string{"transitive", "private"} {
		t.Run(kind, func(t *testing.T) {
			var s Session
			dir := t.TempDir()
			for _, marker := range []string{"", "nocopy", ""} {
				fs := []*source.File{
					{Name: "app.kern", Bytes: []byte("module app\nimport \"lib\"\nfunc main() -> i32 { x := lib.Make(); y := x; print_u64(x.A); return 0i32 }\n")},
				}
				if kind == "transitive" {
					fs = append(fs,
						&source.File{Name: "item/same.kern", Bytes: []byte("module item\nstruct Item " + marker + " { A: u64 }\n")},
						&source.File{Name: "lib/same.kern", Bytes: []byte("module lib\nimport \"item\"\nfunc Make() -> item.Item { return item.Item { A: 1u64 } }\n")},
					)
				} else {
					fs = append(fs, &source.File{Name: "lib/same.kern", Bytes: []byte("module lib\nstruct hidden " + marker + " { A: u64 }\nfunc Make() -> hidden { trap() }\n")})
				}
				want := full(fs)
				if marker == "" && len(want) != 0 || marker != "" && (len(want) != 1 || want[0].Code != "OWN_USE_AFTER_MOVE" || want[0].File != "app.kern") {
					t.Fatalf("unexpected full diagnostics %v", want)
				}
				got, _, err := s.Check(fs, Config{})
				if err != nil || !same(t, got, want) {
					t.Fatalf("session %q: %v, got %v, want %v", marker, err, got, want)
				}
				got, _, err = Check(dir, fs, Config{})
				if err != nil || !same(t, got, want) {
					t.Fatalf("disk %q: %v, got %v, want %v", marker, err, got, want)
				}
			}
		})
	}
}

func TestSessionModuleRename(t *testing.T) {
	var s Session
	for _, name := range []string{"first", "second", "first"} {
		fs := []*source.File{
			{Name: "same.kern", Bytes: []byte("module app\nimport \"" + name + "\"\nfunc main() -> i32 { return " + name + ".Answer() }\n")},
			{Name: "lib/same.kern", Bytes: []byte("module " + name + "\nfunc Answer() -> i32 { return 42i32 }\n")},
		}
		ds, st, err := s.Check(fs, Config{})
		if err != nil || len(ds) != 0 || st.Hits != 0 || strings.Join(st.Rechecked, ",") != "app,"+name || len(s.entries) != 2 {
			t.Fatalf("%s: %v, %v, %+v", name, err, ds, st)
		}
	}
}

func TestAmbiguousFileNamesBypassCache(t *testing.T) {
	var s Session
	fs := []*source.File{
		{Name: "app.kern", Bytes: []byte("module app\nimport \"lib\"\nfunc main() -> i32 { x := lib.Make(); y := x; print_u64(x.A); return 0i32 }\n")},
		{Name: "app.kern", Bytes: []byte("module app\nfunc other() {}\n")},
		{Name: "lib/lib.kern"},
	}
	for _, marker := range []string{"", "nocopy"} {
		fs[2].Bytes = []byte("module lib\nstruct Item " + marker + " { A: u64 }\nfunc Make() -> Item { return Item { A: 42u64 } }\n")
		ds, st, err := s.Check(fs, Config{})
		want := full(fs)
		if err != nil || st.Hits != 0 || !same(t, ds, want) || len(s.entries) != 0 {
			t.Fatalf("duplicate buffers %q: got %v, want %v, stats %+v, error %v", marker, ds, want, st, err)
		}
	}
}
