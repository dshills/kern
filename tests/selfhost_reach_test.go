package tests

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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

func TestSelfhostReachGolden(t *testing.T) {
	const dir = "../cmd/kern"
	const file = "testdata/reach/hot.kern"
	for _, mode := range []string{"debug", "release"} {
		want, err := os.ReadFile(filepath.Join(dir, "testdata/reach/hot-"+mode+".json"))
		if err != nil {
			t.Fatal(err)
		}
		args := []string{"show-reach", "--opt=" + mode}
		cli := sourceCommand(t, dir, nil, 0, append(args, "--root=p.hot_checked", "--root=p.hot_raw", "--root=p.hot_indirect", file)...)
		body := []byte(`{"schema_version":"0.6","command":"show-reach","files":["testdata/reach/hot.kern"],"roots":["p.hot_checked","p.hot_raw"]}`)
		mixed := sourceCommand(t, dir, body, 0, append(args, "--root=p.hot_indirect")...)
		if !bytes.Equal(cli, want) || !bytes.Equal(mixed, want) {
			t.Fatalf("%s golden mismatch: CLI %s, mixed %s", mode, cli, mixed)
		}
	}
}

// Membership always comes from the unoptimized module. Lower a second
// copy for release costs so inlining cannot mutate the reference graph.
func referenceReach(t *testing.T, dir, file, mode string, names []string) ([]*analysis.Reach, diag.ShowReachResult) {
	t.Helper()
	pr := project.Load(dir, []string{file})
	if len(pr.Diags) != 0 {
		t.Fatal(pr.Diags)
	}
	prog := resolve.Resolve(pr.Files)
	mod, ds := frontend.Lower(prog, nil, lower.Options{})
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	cs := analysis.NewCallStructure(prog, mod)
	var roots []*analysis.Reach
	for _, name := range names {
		r, fault := cs.Reach(name)
		if fault != analysis.RootOK {
			t.Fatalf("root %s: %s", name, fault.Reason())
		}
		roots = append(roots, r)
	}
	if mode == "release" {
		mod, ds = frontend.Lower(resolve.ResolveFor(pr.Files, true), nil, lower.Options{})
		if len(ds) != 0 {
			t.Fatal(ds)
		}
		if err := opt.Run(mod, opt.OptionsFor(mode)); err != nil {
			t.Fatal(err)
		}
	}
	return roots, cs.ShowReach(roots, mod, native.HostTriple(), pr.Files)
}

const reachFixtures = "../compiler/analysis/testdata/reach"

func TestSelfhostReachFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(reachFixtures, "*.kern"))
	if err != nil || len(files) == 0 {
		t.Fatalf("reach fixtures: %v", err)
	}
	for _, path := range append(files, filepath.Join(reachFixtures, "twomods/app.kern"), filepath.Join(reachFixtures, "intest/m.kern")) {
		t.Run(filepath.Base(path), func(t *testing.T) {
			dir, file := filepath.Dir(path), filepath.Base(path)
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for line := range strings.Lines(string(src)) {
				if strings.HasPrefix(line, "// root ") {
					names = append(names, strings.Fields(line)[2])
				}
			}
			if len(names) == 0 {
				t.Fatal("no annotated roots")
			}
			switch file {
			case "app.kern":
				names = append(names, "one.Acc.Add", "two.Acc.Add")
			case "generic.kern":
				names = append(names, "generic.pick")
			case "destructor.kern":
				names = append(names, "Tok.destructor")
			}
			names = append(names, names[0]) // duplicate roots retain their position
			for _, mode := range []string{"debug", "release"} {
				_, want := referenceReach(t, dir, file, mode, names)
				args := []string{"show-reach", "--opt=" + mode}
				for _, name := range names {
					args = append(args, "--root="+name)
				}
				compareSiteReport(t, dir, nil, diag.SchemaVersion, want, append(args, file)...)
			}
		})
	}
}

// A callback can reach a literal in a factory without reaching the
// factory's own allocation. Both sites belong to the same declaration.
func TestSelfhostReachClosureExtent(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("literal.kern", `module co
func hot(f: closure(u64) -> u64, x: u64) -> u64 { return f(x) }
func maker(x: u64) -> u64 {
    noise := Box.new(x)
    k := 5u64
    return hot(|y| { inside := Box.new(y); return y * k }, x)
}
func main() -> i32 {
    print_u64(maker(2u64))
    return 0i32
}
`)
	for _, mode := range []string{"debug", "release"} {
		_, want := referenceReach(t, dir, "literal.kern", mode, []string{"co.hot"})
		compareSiteReport(t, dir, nil, diag.SchemaVersion, want, "show-reach", "--opt="+mode, "--root=co.hot", "literal.kern")
	}
}

func TestSelfhostReachErrors(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("bad.kern", "module m\nfunc f() -> i32 { return false }\n")
	reject := func(dir, request string, args ...string) []diag.Diagnostic {
		t.Helper()
		data := sourceCommand(t, dir, []byte(request), 2, append([]string{"show-reach"}, args...)...)
		var r diag.Response
		if json.Unmarshal(data, &r) != nil || r.OK || r.Result != nil || len(r.Diagnostics) == 0 {
			t.Fatalf("invalid rejection: %s", data)
		}
		return r.Diagnostics
	}
	for _, tc := range []struct {
		body string
		args []string
		code diag.Code
	}{
		{"", nil, "API_MALFORMED_REQUEST"},
		{"", []string{"bad.kern"}, "API_MALFORMED_REQUEST"},
		{`{"schema_version":"0.5","roots":["m.f"]}`, nil, "API_UNKNOWN_COMMAND"},
		{`{"schema_version":"0.6","roots":[1]}`, nil, "API_MALFORMED_REQUEST"},
		{"", []string{"--root=m.missing", "bad.kern"}, "TYPE_MISMATCH"},
	} {
		if ds := reject(dir, tc.body, tc.args...); len(ds) != 1 || ds[0].Code != tc.code {
			t.Errorf("%v %s: %v", tc.args, tc.body, ds)
		}
	}
	type rootCase struct {
		name  string
		fault analysis.RootFault
	}
	for _, tc := range []struct {
		dir   string
		files []string
		roots []rootCase
	}{
		{reachFixtures, []string{"faults.kern"}, []rootCase{
			{"fl.dead", analysis.RootNotLive}, {"fl.used", analysis.RootOK},
			{"fl.getpid", analysis.RootNoBody}, {"fl.nothing", analysis.RootNone},
			{"Vec.push", analysis.RootLibrary}, {"fl.unused", analysis.RootNotLive},
		}},
		{filepath.Join(reachFixtures, "intest"), []string{"m.kern", "m_test.kern"}, []rootCase{
			{"m.in_test", analysis.RootInTest}, {"m.bodyless_in_test", analysis.RootNoBody},
		}},
	} {
		var args []string
		var want []diag.Diagnostic
		for _, root := range tc.roots {
			args = append(args, "--root="+root.name)
			if root.fault != analysis.RootOK {
				want = append(want, diag.New("GATE_ROOT_INVALID", tc.files[0], diag.Span{}, "`%s` is not a root: %s", root.name, root.fault.Reason()))
			}
		}
		if got := reject(tc.dir, "", append(args, tc.files...)...); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	}
}

// The optimizers can prove different bounds or inline different calls.
// Compare source obligations against Go and every optimized site against
// the native inspection commands, restricted to Go's source extents.
func TestSelfhostReachCorpus(t *testing.T) {
	paths, err := filepath.Glob("run/*.kern")
	if err != nil || len(paths) == 0 {
		t.Fatalf("run fixtures: %v", err)
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var name string
			for line := range strings.Lines(string(src)) {
				if strings.HasPrefix(line, "module ") {
					name = strings.Fields(line)[1] + ".main"
					break
				}
			}
			roots, ref := referenceReach(t, ".", path, "debug", []string{name})
			for _, mode := range []string{"debug", "release"} {
				checkReachSites(t, path, mode, roots[0], ref.Roots[0])
			}
		})
	}
}

func checkReachSites(t *testing.T, path, mode string, root *analysis.Reach, want diag.ReachRoot) {
	t.Helper()
	inspect := func(cmd string, result any, args ...string) {
		t.Helper()
		data := sourceCommand(t, ".", nil, 0, append([]string{cmd, "--opt=" + mode, path}, args...)...)
		r := diag.Response{Result: result}
		if json.Unmarshal(data, &r) != nil || !r.OK || r.Result == nil {
			t.Fatalf("%s %s: %.300s", mode, cmd, data)
		}
	}
	var report diag.ShowReachResult
	inspect("show-reach", &report, "--root="+want.Name)
	if len(report.Roots) != 1 {
		t.Fatalf("%s: got %d roots", mode, len(report.Roots))
	}
	got := report.Roots[0]
	if got.Name != want.Name || !slices.Equal(got.Functions, want.Functions) || got.Counts != analysis.ReachCounts(got.Entries) || got.Label != analysis.ReachLabel(got.Counts) {
		t.Fatalf("%s: got %s %v %+v %s, expected root %s %v and consistent counts and label", mode, got.Name, got.Functions, got.Counts, got.Label, want.Name, want.Functions)
	}
	type key struct {
		class string
		loc   diag.Loc
	}
	expected := map[key]diag.Label{}
	add := func(class string, loc diag.Loc, label diag.Label) {
		if _, ok := root.Function(loc); ok {
			expected[key{class, loc}] = label
		}
	}
	for _, e := range want.Entries {
		switch e.Class {
		case diag.ClassForeignCalls, diag.ClassIndirectCalls, diag.ClassUnsafeOps:
			add(e.Class, e.Loc, e.Label)
		}
	}
	var allocs diag.ShowAllocationsResult
	var checks diag.ShowBoundsChecksResult
	var copies diag.ShowCopiesResult
	inspect("show-allocations", &allocs)
	inspect("show-bounds-checks", &checks)
	inspect("show-copies", &copies)
	for _, s := range allocs.Sites {
		add(diag.ClassAllocations, s.Loc, s.Label)
	}
	for _, s := range checks.Checks {
		if s.Kind == diag.CheckBounds && s.Label == diag.LabelRuntimeChecked {
			add(diag.ClassBoundsChecks, s.Loc, s.Label)
		}
	}
	for _, s := range copies.Copies {
		add(diag.ClassCopies, s.Loc, diag.LabelProven)
	}
	for _, e := range got.Entries {
		k := key{e.Class, e.Loc}
		fn, ok := root.Function(e.Loc)
		if !ok || fn != e.Function || expected[k] != e.Label {
			t.Fatalf("%s: unexpected or duplicate entry %+v, expected %s %s", mode, e, fn, expected[k])
		}
		delete(expected, k)
	}
	if len(expected) != 0 {
		t.Errorf("%s: missing sites %v", mode, expected)
	}
}
