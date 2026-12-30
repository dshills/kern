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

// M7 attributes a conflict to the earliest write that makes an arm borrow
// its subject. The edit can be later than the conflict, or in a nested arm.
func TestSelfhostMatchEditRelated(t *testing.T) {
	const header = `module demo
union Pair { Both(a: u64, b: u64); Empty }
union Mixed { Both(a: Vec[u8], b: u64); Empty }
struct Point { a: u64; b: u64 }
struct State { x: Option[u64]; y: u64 }
thread_local state: State = zero()
func apply(fn: closure()) { fn() }
func inc(x: edit[u64]) { x = x + 1u64 }
func demo(o: edit[Option[u64]], pair: edit[Pair], mixed: edit[Mixed], point: edit[Option[Point]], nested: edit[Option[Option[u64]]]) {
    `
	for _, tc := range []struct {
		name, stmt, conflict, binding, edit string
	}{
		{"later write", "match o { Some(n) => { o = None; n = 1u64 }; None => {} }", "o", "n", "n ="},
		{"first argument", "match o { Some(n) => { inc(n); n = 2u64; o = None }; None => {} }", "o", "n", "n);"},
		{"binding order", "match pair { Both(a, b) => { b = 1u64; a = 2u64; pair = Pair.Empty }; Empty => {} }", "pair", "b", "b ="},
		{"nested", "match nested { Some(inner) => { match inner { Some(x) => { x = 1u64 }; None => {} }; nested = None }; None => {} }", "nested", "inner", "x ="},
		{"field", "match point { Some(item) => { item.a = 1u64; point = None }; None => {} }", "point", "item", "item.a"},
		{"callback edit", "match o { Some(n) => { apply(|| { n = 1u64 }); o = None }; None => {} }", "o", "n", "n ="},
		{"capture", "match o { Some(n) => { n = 1u64; apply(|| { o = None }) }; None => {} }", "|| { o = None }", "n", "n ="},
		{"replace", "match o { Some(n) => { n = 1u64; v := replace(o, None) }; None => {} }", "replace(o, None)", "n", "n ="},
		{"thread local field", "match state.x { Some(n) => { n = 1u64; state.x = None }; None => {} }", "state.x", "n", "n ="},
		{"thread local root", "match state.x { Some(n) => { n = 1u64; state = zero() }; None => {} }", "state", "n", "n ="},
		{"noncopy", "match mixed { Both(a, b) => { b = 1u64; mixed = Mixed.Empty }; Empty => {} }", "mixed", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := header + tc.stmt + "\n}\n"
			_, write, run := selfhostJSONProject(t)
			write("main.kern", src)
			files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}}
			at := strings.LastIndex(src, tc.conflict+" =")
			if at < 0 {
				at = strings.LastIndex(src, tc.conflict)
			}
			span := diag.Span{Start: at, End: at + len(tc.conflict)}
			want := []diag.Related{}
			if tc.binding != "" {
				start := len(header) + strings.Index(tc.stmt, tc.edit)
				end := start + len(strings.TrimRight(tc.edit, " =);"))
				label := "the arm writes " + tc.binding + " here, which makes " + tc.binding + " an edit of the matched place"
				want = append(want, diag.Related{Start: start, End: end, Label: label})
			}
			for _, mode := range []string{"debug", "release"} {
				ref := checkFilesAt(files, "hosted", mode)
				native := run(2, &diag.CheckResult{}, "check", "--opt="+mode, "main.kern")
				for engine, ds := range map[string][]diag.Diagnostic{"Go": ref, "Kern": native} {
					if len(ds) != 1 || ds[0].Code != "ACC_CONFLICT" || ds[0].Span != span || !reflect.DeepEqual(ds[0].Related, want) {
						t.Fatalf("%s %s: expected conflict at %+v with related %+v, got %+v", engine, mode, span, want, ds)
					}
				}
			}
		})
	}
}

func TestSelfhostMatchEditConstant(t *testing.T) {
	const lib = `module lib
const SINGLE: Result[Box[u64], u8] = Ok(Box[u64].new(3u64))
struct Choice { Value: Result[Box[u64], u8] }
const SAMPLE: Choice = Choice { Value: SINGLE }
func Make() -> Choice { return SAMPLE }
`
	for _, subject := range []string{"local", "lib.SINGLE", "lib.SAMPLE.Value", "lib.Make().Value"} {
		t.Run(subject, func(t *testing.T) {
			src := `module app
import "lib"
const local: Result[Box[u64], u8] = lib.SINGLE
func main() {
    match ` + subject + ` { Ok(n) => { n = Box[u64].new(4u64) }; Err(e) => print_u64(u64(e)) }
}
`
			dir, write, run := selfhostJSONProject(t)
			if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
				t.Fatal(err)
			}
			write("lib/lib.kern", lib)
			write("main.kern", src)
			files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}, {Name: "lib/lib.kern", Bytes: []byte(lib)}}
			at := strings.Index(src, "n =")
			span := diag.Span{Start: at, End: at + 1}
			for _, mode := range []string{"debug", "release"} {
				ref := checkFilesAt(files, "hosted", mode)
				native := run(2, &diag.CheckResult{}, "check", "--opt="+mode, "main.kern")
				for engine, ds := range map[string][]diag.Diagnostic{"Go": ref, "Kern": native} {
					if len(ds) != 1 || ds[0].Code != "ASSIGN_IMMUTABLE" || ds[0].Span != span {
						t.Fatalf("%s %s: expected immutable binding at %+v, got %+v", engine, mode, span, ds)
					}
				}
			}
		})
	}
}

func TestSelfhostMatchEditThreadLocal(t *testing.T) {
	const src = `module demo
struct State { x: Option[u64]; y: u64 }
thread_local state: State = zero()
func main() {
    state.x = Some(40u64)
    match state.x {
        Some(n) => { n = n + 2u64; state.y = n + 1u64 }
        None => {}
    }
    match state.x {
        Some(n) => { state.x = None; print_u64(n) }
        None => {}
    }
    print_str("|")
    print_u64(state.y)
}
`
	const want = "42|43"
	if out, stderr, err := ranEngine(t, src, true); err != nil || out != want {
		t.Fatalf("interpreter: %v, got %q, want %q, stderr %s", err, out, want, stderr)
	}
	checkOutputTrace(t, src, []byte(want))
}

// A changed write can move the related span without changing the conflict.
// Removing the last write restores a Copy snapshot and frees the subject.
func TestSelfhostDevMatchEdit(t *testing.T) {
	const prefix = `module demo
func change(o: edit[Option[u64]]) {
    match o {
        Some(n) => { o = None; `
	const suffix = ` }
        None => {}
    }
}
`
	dir, write, clean := selfhostJSONProject(t)
	dev := nativeDev(t, dir, "--stdio", "main.kern")
	for i, body := range []string{
		"print_u64(n)",
		"n = 1u64",
		"print_u64(n); n = 2u64",
		"if true { n := 1u64; n = 3u64 }",
		"print_u64(n)",
	} {
		write("main.kern", prefix+body+suffix)
		got := dev("check")
		status := 0
		if i == 1 || i == 2 {
			status = 2
			at := len(prefix) + strings.Index(body, "n =")
			if len(got.Diagnostics) != 1 || len(got.Diagnostics[0].Related) != 1 || got.Diagnostics[0].Related[0].Start != at {
				t.Fatalf("edit %d: expected write at %d, got %+v", i, at, got.Diagnostics)
			}
		}
		want := clean(status, &diag.CheckResult{}, "check", "main.kern")
		if got.OK != (status == 0) || !reflect.DeepEqual(got.Diagnostics, want) || (i == 1 && (got.Result == nil || got.Result.Function != "demo.change")) {
			t.Fatalf("edit %d: %+v, diagnostics %+v, clean %+v", i, got.Result, got.Diagnostics, want)
		}
	}
}
