package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/frontend"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

const explainCommand = "explain-ownership"

// Compare the full wire result, including null contracts, empty accesses,
// source paths and byte offsets. Keep the reference IR before inlining.
func TestSelfhostExplainOwnership(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const entry = "app.kern"
	const lib = "lib/lib.kern"
	const helper = `module lib
contract { requires "valid \"input\""; requires "nonempty"; ensures "π" }
func Total(v: own Vec[u64]) -> u64 { return v.get(0usize) }
`
	const src = `module app
import "lib"
func see(x: view[u64], y: edit[u64]) { y = x }
func visit(fn: closure(u8)) { fn(1u8) }
func init(x: out u64) { x = 2 }
func read[T: Copy](x: view[T]) -> T { return x }
interface Counter { func tick(edit self) }
struct Count { n: u64 }
impl Counter for Count { func tick(edit self) { self.n = self.n + 1u64 } }
const START: Count = Count { n: 1u64 }
capability counter: edit Counter
func bump() needs { counter } { counter.tick() }
func main() {
    v := Vec[u64].new()
    v.push(u64(v.len()))
    a := copy(v)
    drop(a)
    n := lib.Total(move v)
    var y: u64
    init(out y)
    see(n, y)
    val := read[u64](y)
    initial := 2u8; other := read[u8](initial)
    visit(|z| { other = z; local := z })
    xs := [1u8, 2u8]
    with s := xs[0usize:1usize] { first := s[0usize] }
    for item in xs { saved := item }
    for i, item in xs { item = u8(i) }
    q := Some(Vec[u8].new())
    match q { Some(b) => { b.push(3u8) }; None => {} }
    provide { counter = START } { bump() }
    c := START
    provide { counter = c } { bump() }
}
`
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write("kern.mod", `{"entry":"app.kern","opt":"release"}`)
	write(entry, src)
	write(lib, helper)
	write("lib/lib_test.kern", "module lib\nfunc test_ignored() { missing() }\n")
	files := []string{entry}
	pr := project.Load(dir, files)
	if len(pr.Diags) != 0 {
		t.Fatal(pr.Diags)
	}
	prog := resolve.Resolve(pr.Files)
	mod, ds := frontend.Lower(prog, nil, lower.Options{})
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	if errs := ir.Validate(mod); len(errs) != 0 {
		t.Fatal(errs)
	}
	check := func(version, file string, start, end int) {
		t.Helper()
		span := &diag.RequestSpan{File: file, Start: start, End: end}
		req, err := json.Marshal(diag.Request{SchemaVersion: version, Command: explainCommand, Files: files, Span: span})
		if err != nil {
			t.Fatal(err)
		}
		want := analysis.ExplainOwnership(prog, mod, file, diag.Span{Start: start, End: end})
		compareSiteReport(t, dir, req, version, want, explainCommand, "--opt=release")
	}
	for _, version := range diag.Accepted {
		check(version, lib, 0, len(helper))
		check(version, entry, 0, len(src))
	}
	pos := strings.Index(src, "v := Vec")
	check(diag.SchemaVersion, entry, pos, pos)
	check(diag.SchemaVersion, entry, pos+1, pos+1)
	line := fmt.Sprintf("--line=%d", 1+strings.Count(src[:pos], "\n"))
	want := analysis.ExplainOwnership(prog, mod, entry, diag.Span{Start: pos, End: pos + 1})
	if len(want.Places) != 1 || len(want.Places[0].Accesses) != 4 {
		t.Fatal(want)
	}
	compareSiteReport(t, dir, nil, diag.SchemaVersion, want, explainCommand, line, entry)
	compareSiteReport(t, dir, nil, diag.SchemaVersion, want, explainCommand, line)
	compareSiteReport(t, dir, nil, diag.SchemaVersion, diag.ExplainOwnershipResult{Places: []diag.Place{}}, explainCommand, "--line=99999", entry)
}

func TestSelfhostExplainOwnershipScope(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const src = `module app
struct D nocopy { a: u64 }
impl D {
    destructor(edit self) { print_u64(self.a) }
}
func f() {
    v := Vec[u8].new()
    if true { v := Vec[u8].new(); drop(v) }
    v.push(1u8)
}
func replace_owner(early: bool) {
    w := Vec[u8].new()
    if early { return }
    w = Vec[u8].new()
    drop(w)
}
func reset() {
    a := Vec[u8].new()
    a.push(1u8)
    b := move a
    a = Vec[u8].new()
    a.push(2u8)
}
func inspect(data: [2]u8) {
    with part := data[0usize:1usize] { first := part[0usize] }
}
func consume[T](item: own Option[T]) {
    match move item { Some(v) => {}; None => {} }
}
func demo() { consume[u8](Some(1u8)) }
`
	write("app.kern", src)
	// Check against the actual declarations. Matching by spelling alone
	// merges the inner drop into the outer place and loses its push.
	places := func(line int) diag.Place {
		t.Helper()
		data := sourceCommand(t, dir, nil, 0, explainCommand, fmt.Sprintf("--line=%d", line), "app.kern")
		var result diag.ExplainOwnershipResult
		response := diag.Response{Result: &result}
		if err := json.Unmarshal(data, &response); err != nil || !response.OK || len(result.Places) != 1 {
			t.Fatalf("line %d: %s", line, data)
		}
		return result.Places[0]
	}
	// The destructor receiver opens one edit, just like an edit parameter.
	if p := places(4); p.State != "access" || len(p.Accesses) != 1 ||
		p.Accesses[0].Kind != "edit" || p.Accesses[0].Span != p.Loc.Span || p.Accesses[0].Root != p.Loc {
		t.Fatal(p)
	}
	outer, inner := places(7), places(8)
	if len(outer.Accesses) != 1 || outer.Accesses[0].Kind != "edit" || outer.Accesses[0].Root != outer.Loc || outer.DropAt == nil || *outer.DropAt != outer.Loc {
		t.Fatal(outer)
	}
	if len(inner.Accesses) != 0 || inner.DropAt == nil || inner.DropAt.Span.Start != strings.Index(src, "drop(v)") {
		t.Fatal(inner)
	}
	// Neither the early cleanup nor the later explicit drop should hide
	// the assignment that destroys the original value.
	w := places(12)
	if w.DropAt == nil || src[w.DropAt.Span.Start:w.DropAt.Span.End] != "w = Vec[u8].new()" {
		t.Fatal(w)
	}
	// Moving, then reinitializing, does not destroy the moved value.
	// The consume points to the declaration but sorts at the move.
	a := places(18)
	if a.DropAt == nil || *a.DropAt != a.Loc || len(a.Accesses) != 3 ||
		a.Accesses[0].Kind != "edit" || a.Accesses[0].Span.Start != strings.Index(src, "a.push(1") ||
		a.Accesses[1].Kind != "consume" || a.Accesses[1].Span != a.Loc.Span ||
		a.Accesses[2].Kind != "edit" || a.Accesses[2].Span.Start != strings.Index(src, "a.push(2") {
		t.Fatal(a)
	}
	// A by-value array parameter yields a view, even in a local slot.
	if p := places(24); len(p.Accesses) != 1 || p.Accesses[0].Kind != "view" {
		t.Fatal(p)
	}
	// A Copy instantiation still consumes the explicitly moved subject.
	if p := places(27); len(p.Accesses) != 1 || p.Accesses[0].Kind != "consume" || p.Accesses[0].Span != p.Loc.Span {
		t.Fatal(p)
	}
}

func TestSelfhostExplainOwnershipErrors(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const src = "module app\n// π\nfunc main() {}\n"
	write("app.kern", src)
	write("other.kern", "module other\n")
	write("bad.kern", "module app\nfunc f() -> i32 { return false }\n")
	bad := func(code, body string, args ...string) {
		t.Helper()
		data := sourceCommand(t, dir, []byte(body), 2, append([]string{explainCommand}, args...)...)
		var r diag.Response
		if json.Unmarshal(data, &r) != nil || r.OK || r.Result != nil || len(r.Diagnostics) == 0 || string(r.Diagnostics[0].Code) != code {
			t.Fatalf("want %s: %s", code, data)
		}
	}
	bad("API_MISSING_SPAN", "", "app.kern")
	bad("TYPE_MISMATCH", "", "--line=2", "bad.kern")
	for _, flag := range []string{"--line=0", "--line=-1", "--line=x", "--line=9223372036854775808"} {
		bad("CLI_INVALID_FLAGS", "", flag, "app.kern")
	}
	const req = `{"schema_version":"0.6","files":["app.kern"],"span":%s}`
	bad("API_MISSING_SPAN", fmt.Sprintf(req, "null"))
	bad("API_MALFORMED_REQUEST", fmt.Sprintf(req, `{"file":"app.kern","start":"1"}`))
	for _, span := range []string{
		`{"file":"other.kern"}`, `{"file":"app.kern","start":-1}`,
		`{"file":"app.kern","start":3,"end":1}`, `{"file":"app.kern","end":1000}`,
		fmt.Sprintf(`{"file":"app.kern","end":%d}`, strings.Index(src, "π")+1),
	} {
		bad("API_INVALID_SPAN", fmt.Sprintf(req, span))
	}
}

// Inspect hosted fixtures without executing them. Check declarations
// independently so agreement cannot hide missing variables.
func TestSelfhostExplainOwnershipCorpus(t *testing.T) {
	var files []string
	for _, group := range []string{"run", "trap", "concurrency", "../examples/*"} {
		paths, err := filepath.Glob(filepath.Join(group, "*.kern"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("%s fixtures: %v", group, err)
		}
		for _, path := range paths {
			if !project.TestFile(path) {
				files = append(files, path)
			}
		}
	}
	for _, path := range files {
		t.Run(strings.TrimPrefix(filepath.ToSlash(path), "../"), func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			// Keep the project directory so imports in examples resolve.
			dir, name := filepath.Dir(path), filepath.Base(path)
			req, err := json.Marshal(diag.Request{
				SchemaVersion: diag.SchemaVersion, Command: explainCommand, Files: []string{name},
				Span: &diag.RequestSpan{File: name, End: len(src)},
			})
			if err != nil {
				t.Fatal(err)
			}
			data := sourceCommand(t, dir, req, 0, explainCommand)
			var result diag.ExplainOwnershipResult
			response := diag.Response{Result: &result}
			if err := json.Unmarshal(data, &response); err != nil || !response.OK || result.Places == nil {
				t.Fatalf("bad response %.260s", data)
			}
			file := source.File{Name: name, Bytes: src}
			want, prog := sourcePlaceStates(t, dir, name)
			mod, ds := frontend.Lower(prog, nil, lower.Options{})
			if len(ds) != 0 {
				t.Fatal(ds)
			}
			if errs := ir.Validate(mod); len(errs) != 0 {
				t.Fatal(errs)
			}
			ref := analysis.ExplainOwnership(prog, mod, name, diag.Span{End: len(src)})
			if len(result.Places) != len(ref.Places) {
				t.Fatalf("got %d places, Go reports %d", len(result.Places), len(ref.Places))
			}
			checkSpan := func(span diag.Span) {
				t.Helper()
				if span.Start >= span.End || !file.OnBoundary(span.Start) || !file.OnBoundary(span.End) {
					t.Fatalf("invalid source span %v", span)
				}
			}

			prev := 0
			for i, p := range result.Places {
				if !reflect.DeepEqual(p, ref.Places[i]) {
					t.Fatalf("place %d: Kern %+v; Go %+v", i, p, ref.Places[i])
				}
				checkSpan(p.Loc.Span)
				if state, ok := want[p.Loc.Span]; !ok || state != p.State {
					t.Fatalf("unexpected state %q at %v, want %q (present %v)", p.State, p.Loc, state, ok)
				}
				if p.Loc.Span.Start < prev || p.Loc.File != name || p.Owner != p.Loc || p.Label != diag.LabelProven || p.Accesses == nil {
					t.Fatalf("invalid declaration %+v", p)
				}
				delete(want, p.Loc.Span)
				prev = p.Loc.Span.Start
				if p.DropAt != nil {
					checkSpan(p.DropAt.Span)
					if p.DropAt.File != name {
						t.Fatalf("foreign drop %+v", p)
					}
				}
				for _, a := range p.Accesses {
					checkSpan(a.Span)
					if a.Root != p.Loc || (a.Kind != "consume" && a.Kind != "edit" && a.Kind != "view") {
						t.Fatalf("invalid access %+v", a)
					}
				}
			}
			if len(want) > 0 {
				t.Fatalf("missing declarations: %v", want)
			}
		})
	}
}

// The Go resolver prefixes its synthetic cursor variables with #.
func sourcePlaceStates(t *testing.T, dir, name string) (map[diag.Span]string, *resolve.Program) {
	t.Helper()
	pr := project.Load(dir, []string{name})
	if len(pr.Diags) != 0 {
		t.Fatal(pr.Diags)
	}
	prog := resolve.Resolve(pr.Files)
	if len(prog.Diags) != 0 {
		t.Fatal(prog.Diags)
	}
	want := map[diag.Span]string{}
	for _, sym := range prog.Info.Decls {
		if sym == nil || sym.File != name || strings.HasPrefix(sym.Name, "#") {
			continue
		}
		if sym.Kind != resolve.SymLocal && sym.Kind != resolve.SymParam && sym.Kind != resolve.SymAccess {
			continue
		}
		state := diag.StateOwned
		if sym.Kind == resolve.SymAccess || (sym.Kind == resolve.SymParam && (sym.Conv == ast.ConvView || sym.Conv == ast.ConvEdit)) {
			state = diag.StateAccess
		}
		want[diag.Span{Start: sym.Pos.Start, End: sym.Pos.End}] = state
	}
	return want, prog
}
