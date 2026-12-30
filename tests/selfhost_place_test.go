package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

// A subscript is an expression with its own ownership effects. Check the
// expected source range independently of whether the two compilers agree.
func TestSelfhostPlaceEvaluation(t *testing.T) {
	const prelude = `module demo
func idx(a: own [2]u64) -> usize { return 0usize }
func init(a: out [2]u64) -> usize { a = [1u64,2u64]; return 0usize }
func see(xs: view[]u64) {}
func read(x: view[u64]) {}
func write(x: edit[u64]) {}
func build(a: out [2][2]u64) -> usize {
    a = [[1u64,2u64],[3u64,4u64]]
    return 0usize
}
`
	const local = "func f() { a := [1u64,2u64]; "
	for _, tc := range []struct {
		name, body, site string
	}{
		{"read", "x := a[idx(move a)]", "a[idx(move a)]"},
		{"store", "a[idx(move a)] = 3u64", "a[idx(move a)]"},
		{"low", "see(a[idx(move a):])", "a[idx(move a):]"},
		{"high", "see(a[:idx(move a)])", "a[:idx(move a)]"},
		{"view", "read(a[idx(move a)])", "a[idx(move a)]"},
		{"edit", "write(a[idx(move a)])", "a[idx(move a)]"},
		{"replace", "x := replace(a[idx(move a)], 2u64)", "a[idx(move a)]"},
		{"take", "x := take(a[idx(move a)])", "a[idx(move a)]"},
		{"copy", "x := copy(a[idx(move a)])", "a[idx(move a)]"},
		{"branch", "if true { a[idx(move a)] = 1u64; return }", "a[idx(move a)]"},
		{"loop", "while true { x := a[idx(move a)]; break }", "a[idx(move a)]"},
		{"moved before read", "drop(a); x := a[init(out a)]", "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, write, run := selfhostJSONProject(t)
			src := prelude + local + tc.body + " }\n"
			write("main.kern", src)
			start := len(prelude+local) + strings.Index(tc.body, "a[")
			want := diag.Span{Start: start, End: start + len(tc.site)}
			for _, mode := range []string{"debug", "release"} {
				files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}}
				ref := checkFilesAt(files, "hosted", mode)
				var result diag.CheckResult
				kern := run(2, &result, "check", "--opt="+mode, "main.kern")
				for name, ds := range map[string][]diag.Diagnostic{"Go": ref, "Kern": kern} {
					if len(ds) != 1 || ds[0].Code != "OWN_USE_AFTER_MOVE" || ds[0].Span != want {
						t.Errorf("%s %s: want OWN_USE_AFTER_MOVE at %v, got %v", name, mode, want, ds)
					}
				}
			}
		})
	}

	// A store only requires the destination at store time. Evaluate its
	// index once, after the RHS, even if it restores moved storage.
	dir, write, _ := selfhostJSONProject(t)
	src := prelude + `func rhs() -> u64 { print_u64(7u64); return 3u64 }
func reset(a: out [2]u64) -> usize { print_u64(8u64); return init(out a) }
func main() {
    var a: [2]u64
    a[reset(out a)] = rhs()
    print_u64(a[0usize])
    drop(a)
    a[reset(out a)] = 4u64
    print_u64(a[0usize])
    b := [5u64,6u64]
    print_u64(a[idx(move b)])
    var matrix: [2][2]u64
    matrix[1usize][build(out matrix)] = 9u64
    print_u64(matrix[1usize][0usize])
}`
	write("main.kern", src)
	for _, mode := range []string{"debug", "release"} {
		files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}}
		if ds := checkFilesAt(files, "hosted", mode); len(ds) != 0 {
			t.Fatalf("Go %s: %v", mode, ds)
		}
		if got := sourceCommand(t, dir, nil, 0, "run", "--opt="+mode, "main.kern"); string(got) != "7838449" {
			t.Fatalf("Kern %s: got %q, want 7838449", mode, got)
		}
	}

	// An earlier bounds trap must win over the later subscript's trap.
	const bad = prelude + `func stop(a: out [2][2]u64) -> usize { trap() }
func main() {
    var matrix: [2][2]u64
    matrix[2usize][stop(out matrix)] = 9u64
}`
	write("main.kern", bad)
	for _, mode := range []string{"debug", "release"} {
		data := sourceCommand(t, dir, nil, 134, "run", "--opt="+mode, "main.kern")
		var rec trapRecord
		const subscript = "matrix[2usize]"
		start := strings.Index(bad, subscript)
		if json.Unmarshal(data, &rec) != nil || rec.Trap.Kind != "bounds" || rec.Trap.Span.Start != start || rec.Trap.Span.End != start+len(subscript) {
			t.Fatalf("%s: wanted bounds trap at first subscript, got %s", mode, data)
		}
	}
}

func checkPlaceRejection(t *testing.T, lib, src string, code diag.Code, span diag.Span) {
	t.Helper()
	dir, write, run := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write("lib/lib.kern", lib)
	write("main.kern", src)
	files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}, {Name: "lib/lib.kern", Bytes: []byte(lib)}}
	for _, mode := range []string{"debug", "release"} {
		ref := checkFilesAt(files, "hosted", mode)
		native := run(2, &diag.CheckResult{}, "check", "--opt="+mode, "main.kern")
		build := run(2, nil, "build", "--opt="+mode, "--emit-llvm=app.ll", "-o", "app", "main.kern")
		for engine, ds := range map[string][]diag.Diagnostic{"Go": ref, "Kern": native, "Kern build": build} {
			if len(ds) != 1 || ds[0].Code != code || ds[0].File != "main.kern" || ds[0].Span != span {
				t.Fatalf("%s %s: expected %s at %+v, got %+v", engine, mode, code, span, ds)
			}
		}
		for _, out := range []string{"app.ll", "app"} {
			if _, err := os.Stat(filepath.Join(dir, out)); !os.IsNotExist(err) {
				t.Fatalf("%s: expected no %s after rejection, stat returned %v", mode, out, err)
			}
		}
	}
}

// The same storage rules apply before and after a projection. In particular
// a module qualifier cannot grant permission to write into a constant table.
func TestSelfhostPlacePermissions(t *testing.T) {
	const lib = `module lib
struct Row { Data: [2]u64 }
impl Row { func Update(edit self) { self.Data[0usize] = 9u64 } }
const TAB: [2]u64 = [1u64, 2u64]
const VAL: Row = Row { Data: TAB }
func Values() -> [2]u64 { return TAB }
func New() -> Row { return VAL }
`
	const header = `module app
import "lib"
const VAL: lib.Row = lib.VAL
func editAll(a: edit[]u64) { a[0usize] = 3u64 }
func editOne(a: edit[u64]) { a = 3u64 }
func main() {
    `
	for _, tc := range []struct {
		name, stmt string
		code       diag.Code
	}{
		{"imported loop", "for t in lib.TAB { |t| = 2u64 }", "ASSIGN_IMMUTABLE"},
		{"indexed loop", "for i, t in (lib.VAL.Data) { |t| = 2u64 }", "ASSIGN_IMMUTABLE"},
		{"temporary loop", "for t in lib.Values() { editOne(|t|) }", "ACC_PERMISSION_ESCALATION"},
		{"temporary slice", "for t in lib.Values()[0usize:2usize] { |t| = 2u64 }", "ASSIGN_IMMUTABLE"},
		{"slice binding", "with a := lib.TAB[0usize:2usize] { |a[0usize]| = 9u64 }", "ASSIGN_IMMUTABLE"},
		{"nested slice", "editAll(|lib.VAL.Data[0usize:2usize]|)", "ACC_PERMISSION_ESCALATION"},
		{"local receiver", "|VAL|.Update()", "PLACE_REQUIRED"},
		{"imported receiver", "|lib.VAL|.Update()", "PLACE_REQUIRED"},
		{"temporary receiver", "|lib.New()|.Update()", "PLACE_REQUIRED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, rest, _ := strings.Cut(tc.stmt, "|")
			target, after, _ := strings.Cut(rest, "|")
			at := len(header) + len(before)
			span := diag.Span{Start: at, End: at + len(target)}
			src := header + before + target + after + "\n}\n"
			checkPlaceRejection(t, lib, src, tc.code, span)
		})
	}
}

// A same-width edit changes a loop from writable local storage to a
// constant at the same byte range. A cached successful run must not
// conceal the error, and restoring the local must restore the write.
func TestSelfhostDevPlacePermissions(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write("lib/lib.kern", "module lib\nconst TAB: [2]u64 = [3u64, 5u64]\n")
	const app = `module app
import "lib"
func borrow(data: edit[]u64) -> edit[]u64 { return data }
func read(data: view[]u64) -> view[]u64 { return data }
func main() {
    working := lib.TAB
    for item in working[0usize:2usize] { item = item + 1u64 }
    print_u64(working[0usize])
    print_u64(lib.TAB[0usize])
}
`
	write("main.kern", app)
	dev := nativeDev(t, dir, "--stdio", "main.kern")
	for _, tc := range []struct {
		source   string
		writable bool
	}{
		{"working", true},
		{"lib.TAB", false},
		{"working", true},
		{"borrow(working)", true},
		{"read(working)", false},
	} {
		write("main.kern", strings.Replace(app, "in working", "in "+tc.source, 1))
		r := dev("run")
		if tc.writable {
			if !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != "43" {
				t.Fatalf("%s: expected an edited local and unchanged table, got %+v %v", tc.source, r.Result, r.Diagnostics)
			}
			continue
		}
		want := clean(2, &diag.CheckResult{}, "check", "main.kern")
		if r.OK || len(want) != 1 || want[0].Code != "ASSIGN_IMMUTABLE" || !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("%s: expected immutable loop element, got %+v, clean %+v", tc.source, r, want)
		}
	}
}
