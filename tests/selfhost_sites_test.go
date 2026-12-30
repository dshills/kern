package tests

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/frontend"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
)

// Mirror the Go inspection path, before execution-only optimizations. Use
// the reference writer to distinguish absent, null and empty JSON fields.
func referenceSites(t *testing.T, dir string, files []string, mode, target string) map[string]any {
	t.Helper()
	pr := project.Load(dir, files)
	if len(pr.Diags) != 0 {
		t.Fatal(pr.Diags)
	}
	prog := resolve.ResolveFor(pr.Files, mode == "release")
	mod, ds := frontend.Lower(prog, nil, lower.Options{})
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	if err := opt.Run(mod, opt.OptionsFor(mode)); err != nil {
		t.Fatal(err)
	}
	snap := analysis.Snapshot(mod)
	reasons, _ := analysis.ClassifyBounds(prog, pr.Files, snap, nil)
	for i, reason := range reasons {
		snap.Result.Checks[i].Reason = &reason.Code
		snap.Result.Checks[i].Hint = &reason.Hint
	}
	return map[string]any{
		"show-layout":        analysis.Layout(prog, target),
		"show-allocations":   analysis.Allocations(mod),
		"show-copies":        analysis.Copies(mod, target),
		"show-bounds-checks": snap.Result,
	}
}

func compareSiteReport(t *testing.T, dir string, request []byte, version string, want any, args ...string) {
	t.Helper()
	var expected bytes.Buffer
	if err := diag.WriteAt(&expected, version, diag.Response{OK: true, Result: want}); err != nil {
		t.Fatal(err)
	}
	got := sourceCommand(t, dir, request, 0, args...)
	var a, b map[string]any
	if json.Unmarshal(got, &a) != nil || json.Unmarshal(expected.Bytes(), &b) != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("%v schema %s: got %s\nwant %s", args, version, got, expected.Bytes())
	}
}

func TestSelfhostSites(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	// A different manifest entry catches drivers that ignore piped requests.
	// A broken sibling test must stay outside inspection.
	write("kern.mod", `{"entry":"empty.kern","target":"from-manifest"}`)
	write("empty.kern", "module app\n")
	write("app_test.kern", "module app\nfunc test_invalid() { missing() }\n")
	write("π sites.kern", `module app
import "std/str"
struct Pair { n: u64; tag: u8 }
budget { allocations 0 }
func allocate(v: edit[Vec[u64]], x: u64) {
    b := Box.new(x)
    v.push(x)
    s := str.String.new()
    s.push_u64(x)
}
func duplicate(p: Pair, v: view[Vec[u64]]) {
    q := copy(p)
    w := copy(v)
}
func pick[T: Copy](xs: view[]T, i: usize) -> T { return xs[i] }
func use(i: usize) {
    a := [1u64]
    b := [true]
    x := pick[u64](a, i)
    y := pick[bool](b, i)
}
`)
	write("a.kern", `module app
func guarded(xs: view[]u8, i: usize) -> u8 {
    if i < len(xs) { return xs[i] }
    return 0u8
}
func read(xs: view[]u8, i: usize) -> u8 { return xs[i] }
func cut(xs: view[]u8, i: usize, j: usize) {
    if j <= len(xs) { print_str(xs[i:j]) }
}
func width(xs: view[]u8, i: usize) -> u64 {
    if i < len(xs) { return load_be[u64](xs, i) }
    return 0u64
}
func pool(p: edit[Pool[Pair]], a: PoolId[Pair], b: PoolId[Pair]) {
    print_u64(p.get(a).n)
    with x, y := p.get2(a, b) { x.n = y.n }
}
`)
	// Address-taking keeps these bodies visible after release inlining.
	write("root.kern", `module app
func main() {
    a := allocate; b := duplicate; c := use
    d := guarded; e := read; f := cut; g := width; h := pool
}
`)
	files := []string{"π sites.kern", "a.kern", "root.kern"}
	const target = "x86_64-unknown-linux-gnu"
	for _, mode := range []string{"debug", "release"} {
		oracle := referenceSites(t, dir, files, mode, target)
		for command, want := range oracle {
			t.Run(command+"/"+mode, func(t *testing.T) {
				for _, version := range diag.Accepted {
					body, err := json.Marshal(diag.Request{SchemaVersion: version, Command: command, Files: files, Target: target})
					if err != nil {
						t.Fatal(err)
					}
					compareSiteReport(t, dir, body, version, want, command, "--opt="+mode)
				}
				args := append([]string{command, "--opt=" + mode, "--target=" + target}, files...)
				compareSiteReport(t, dir, []byte("ignored"), diag.SchemaVersion, want, args...)
			})
		}
	}
	// Missing main is legal, including for a library that exceeds a budget.
	lib := files[:2]
	for command, want := range referenceSites(t, dir, lib, "debug", "from-manifest") {
		t.Run(command+"/library", func(t *testing.T) {
			compareSiteReport(t, dir, nil, diag.SchemaVersion, want, append([]string{command}, lib...)...)
		})
	}
	write("kern.mod", `{"entry":"empty.kern"}`)
	for command, want := range referenceSites(t, dir, nil, "debug", native.HostTriple()) {
		t.Run(command+"/empty", func(t *testing.T) {
			compareSiteReport(t, dir, nil, diag.SchemaVersion, want, command)
		})
	}
}

func TestSelfhostSiteErrors(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("bad.kern", "module app\nfunc f() -> i32 { return false }\n")
	for _, command := range []string{"show-allocations", "show-copies", "show-bounds-checks", "show-layout"} {
		t.Run(command, func(t *testing.T) {
			if ds := run(2, nil, command, "bad.kern"); len(ds) != 1 || ds[0].Code != "TYPE_MISMATCH" || ds[0].File != "bad.kern" {
				t.Fatal(ds)
			}
			data := sourceCommand(t, dir, []byte(`{"schema_version":"0.2","files":["missing.kern"],"target":"other"}`), 2, command, "--target=host")
			var r diag.Response
			if json.Unmarshal(data, &r) != nil || r.OK || r.SchemaVersion != "0.2" || r.Result != nil || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "API_TARGET_CONFLICT" || bytes.Contains(data, []byte(`"message":`)) {
				t.Fatal(string(data))
			}
		})
	}
}

// Named match bindings are source copies. Unpacking a Result during
// propagation, implicit slice conversions and swap_at checks are internal.
func TestSelfhostSiteOrigins(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("origin.kern", `module app
import "std/map"
struct Pair { x: u64; y: u64 }
func make_pair() -> Result[Pair, Pair] {
    return Ok(Pair { x: 1u64, y: 2u64 })
}
func propagate() -> Result[Pair, Pair] {
    p := make_pair()?
    return Ok(p)
}
func bindings() {
    match propagate() { Ok(p) => {}; Err(e) => {} }
    value := make_pair()
    match value { Ok(p) => {}; Err(e) => {} }
    v := Shared.new(1u64)
    a := v.clone()
    b := copy(v)
}
func visit(m: view[map.Map[Pair, Pair]]) {
    for key, value in m { print_u64(key.x); print_u64(value.y) }
}
func consume(s: view[]u8) { with full := s[:] {} }
func use() {
    data := [1u8, 2u8]
    consume(data)
    swap_at(data, 0usize, 1usize)
}
`)
	for command, want := range referenceSites(t, dir, []string{"origin.kern"}, "debug", native.HostTriple()) {
		t.Run(command, func(t *testing.T) {
			compareSiteReport(t, dir, nil, diag.SchemaVersion, want, command, "--opt=debug", "origin.kern")
		})
	}
}

// Before inlining, the two compilers must agree on each user allocation
// and copy. The proof passes can discharge different checks, so compare
// those against focused cases with known guards and proof provenance.
func TestSelfhostSiteCorpus(t *testing.T) {
	paths, err := filepath.Glob("run/*.kern")
	if err != nil || len(paths) == 0 {
		t.Fatalf("run fixtures: %v", err)
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			want := referenceSites(t, ".", []string{path}, "debug", native.HostTriple())
			for _, cmd := range []string{"show-layout", "show-allocations", "show-copies"} {
				compareSiteReport(t, ".", nil, diag.SchemaVersion, want[cmd], cmd, "--opt=debug", path)
			}
		})
	}
}
