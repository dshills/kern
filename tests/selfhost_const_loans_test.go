package tests

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

// Constant slices are evaluated on every use. A slice into thread-local
// storage still refers to the same place, even across constant aliases.
func TestSelfhostConstLoans(t *testing.T) {
	const local = `module app
thread_local data: [8]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
const Alias: edit[]u8 = Head
const Tail: edit[]u8 = data[4usize:8usize]
`
	const lib = `module lib
thread_local data: [8]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
const Middle: edit[]u8 = data[2usize:6usize]
const Tail: edit[]u8 = data[4usize:8usize]
`
	const imported = `module app
import "lib"
thread_local data: [8]u8 = zero()
const Alias: edit[]u8 = lib.Head
`
	const projected = `module app
struct Row { bytes: [8]u8; spare: [8]u8 }
impl Row { func window(edit self) -> edit[]u8 { return self.bytes[2usize:6usize] } }
thread_local rows: [2]Row = zero()
const Alias: edit[]u8 = (Head)
const Head: edit[]u8 = rows[0usize].bytes[0usize:4usize]
const Spare: edit[]u8 = rows[0usize].spare[0usize:4usize]
const Other: edit[]u8 = rows[1usize].bytes[0usize:4usize]
const Method: edit[]u8 = rows[0usize].window()
func project(offset: usize, xs: edit[]u8) -> edit[]u8 { return xs[offset:] }
const Result: edit[]u8 = project(1usize, Alias)
`
	const copied = `module app
const Array: [2]u8 = [1u8, 2u8]
const Fresh: view[]u8 = Array[0usize:2usize]
`
	const fresh = `module app
func make() -> Vec[u8] {
    xs := Vec[u8].new()
    xs.push(1u8)
    return xs
}
const Fresh: view[]u8 = make().as_view()
`
	const functions = `func update(a: edit[]u8, b: edit[]u8) { a[0usize] = b[0usize] }
func main() {
    `
	for _, tc := range []struct {
		name, header, body string
		conflict           bool
	}{
		{"alias before store", local, "with a := Alias { data[1usize] = 4u8; print_u64(u64(a[0usize])) }", true},
		{"direct before alias read", local, "with a := data[0usize:4usize] { print_u64(u64(Alias[1usize])); a[0usize] = 4u8 }", true},
		{"alias before direct argument", local, "update(Alias, data[2usize:6usize])", true},
		{"direct before alias argument", local, "update(data[2usize:6usize], Alias)", true},
		{"two aliases", local, "update(Alias, Head)", true},
		{"adjacent store", local, "with a := Alias { data[4usize] = 4u8; print_u64(u64(a[0usize])) }", false},
		{"adjacent read", local, "with a := data[0usize:4usize] { print_u64(u64(Tail[1usize])); a[0usize] = 4u8 }", false},
		{"adjacent arguments", local, "update(Alias, Tail)", false},
		{"released alias", local, "with a := Alias { a[0usize] = 4u8 }; data[1usize] = 7u8", false},
		{"imported overlap", imported, "update(Alias, lib.Middle)", true},
		{"imported adjacent", imported, "update(Alias, lib.Tail)", false},
		{"same name different module", imported, "update(Alias, data[0usize:4usize])", false},
		{"forward alias", projected, "update(Alias, Head)", true},
		{"disjoint fields", projected, "update(Alias, Spare)", false},
		{"method projection", projected, "update(Method, Alias)", true},
		{"separate method source", projected, "update(Method, Other)", false},
		{"argument projection", projected, "update(Result, Alias)", true},
		{"disjoint indices", projected, "update(Result, Other)", false},
		{"fresh arrays", copied, "with a := Fresh { with b := Fresh {} }", false},
		{"fresh owners", fresh, "with a := Fresh { with b := Fresh { print_u64(u64(a[0usize] + b[0usize])) } }", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, run := selfhostJSONProject(t)
			prefix := tc.header + functions
			src := prefix + tc.body + "\n}\n"
			write("main.kern", src)
			files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}}
			if tc.header == imported {
				if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
					t.Fatal(err)
				}
				write("lib/lib.kern", lib)
				files = append(files, &source.File{Name: "lib/lib.kern", Bytes: []byte(lib)})
			}
			status := 0
			if tc.conflict {
				status = 2
			}
			check := func(engine string, ds []diag.Diagnostic) {
				t.Helper()
				if tc.conflict {
					if len(ds) != 1 || ds[0].Code != "ACC_CONFLICT" || ds[0].File != "main.kern" ||
						ds[0].Span.Start < len(prefix) || ds[0].Span.End > len(prefix)+len(tc.body) {
						t.Errorf("%s: wanted ACC_CONFLICT in %q, got %+v", engine, tc.body, ds)
					}
				} else if len(ds) != 0 {
					t.Errorf("%s: unexpected diagnostics %+v", engine, ds)
				}
			}
			check("Go", checkFiles(files))
			check("Kern", run(status, &diag.CheckResult{}, "check", "main.kern"))
		})
	}
}

func TestSelfhostConstLoansDev(t *testing.T) {
	const library = `module lib
thread_local data: [8]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
const Tail: edit[]u8 = data[4usize:8usize]
`
	const app = `module app
import "lib"
const Alias: edit[]u8 = lib.Head
func update(a: edit[]u8, b: edit[]u8) {}
func main() { update(Alias, lib.Tail) }
`
	dir, write, clean := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	dev := nativeDev(t, dir, "--stdio", "main.kern")
	for _, change := range []string{"initial", "initializer", "restore", "body", "restore"} {
		main, lib, status := app, library, 0
		switch change {
		case "initializer":
			lib = strings.Replace(lib, "4usize:8", "3usize:8", 1)
			status = 2
		case "body":
			main = strings.Replace(main, "lib.Tail", "lib.Head", 1)
			status = 2
		}
		write("main.kern", main)
		write("lib/lib.kern", lib)
		got := dev("check")
		want := clean(status, &diag.CheckResult{}, "check", "main.kern")
		if got.OK != (status == 0) || !reflect.DeepEqual(got.Diagnostics, want) ||
			(status == 2 && (len(want) != 1 || want[0].Code != "ACC_CONFLICT")) {
			t.Fatalf("%s: session %+v, clean %+v", change, got.Diagnostics, want)
		}
	}
}

func TestSelfhostConstLoansAssignment(t *testing.T) {
	const src = `module app
thread_local data: [8]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
func main() { Head[1usize] = 4u8 }
`
	_, write, run := selfhostJSONProject(t)
	write("main.kern", src)
	for _, ds := range [][]diag.Diagnostic{
		checkFiles([]*source.File{{Name: "main.kern", Bytes: []byte(src)}}),
		run(2, &diag.CheckResult{}, "check", "main.kern"),
	} {
		if len(ds) != 1 || ds[0].Code != "ASSIGN_IMMUTABLE" {
			t.Fatalf("expected an immutable assignment diagnostic, got %+v", ds)
		}
	}
}
