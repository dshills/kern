package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

const reachHot = "testdata/reach/hot.kern"

var reachHotRoots = []string{"--root=p.hot_checked", "--root=p.hot_raw", "--root=p.hot_indirect"}

func reachResult(t *testing.T, out string) diag.ShowReachResult {
	t.Helper()
	var resp struct {
		SchemaVersion string               `json:"schema_version"`
		OK            bool                 `json:"ok"`
		Result        diag.ShowReachResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil || !resp.OK || resp.SchemaVersion != diag.SchemaVersion {
		t.Fatalf("not a show-reach result at %s: %v\n%s", diag.SchemaVersion, err, out)
	}
	return resp.Result
}

// TestShowReachHot is specs/cost-gate/SPEC.md §1's program: what the
// three functions cost through what they call, at debug and at release,
// where all three are inlined and no other query can be asked about them
// by name. The whole response is a golden file at each level (R1's order
// and shape); KERN_UPDATE_REACH=1 rewrites them.
func TestShowReachHot(t *testing.T) {
	for _, level := range []string{"debug", "release"} {
		args := append([]string{"show-reach", "--opt=" + level}, reachHotRoots...)
		code, out, _ := invoke(t, "", append(args, reachHot)...)
		if code != 0 {
			t.Fatalf("%s: exit %d\n%s", level, code, out)
		}
		golden := filepath.Join("testdata", "reach", "hot-"+level+".json")
		if os.Getenv("KERN_UPDATE_REACH") != "" {
			if err := os.WriteFile(golden, []byte(out), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if out != string(want) {
			t.Errorf("%s: the response differs from %s:\n%s", level, golden, out)
		}
		res := reachResult(t, out)
		if len(res.Roots) != 3 {
			t.Fatalf("%s: %d roots", level, len(res.Roots))
		}
		type want3 struct {
			label  diag.Label
			counts diag.ReachCounts
		}
		for i, w := range []want3{
			{diag.LabelProven, diag.ReachCounts{Allocations: 1, BoundsChecks: 1}},
			{diag.LabelAssumedUnsafe, diag.ReachCounts{UnsafeOps: 4, ForeignCalls: 1}},
			{diag.LabelUnknown, diag.ReachCounts{IndirectCalls: 1}},
		} {
			r := res.Roots[i]
			if r.Label != w.label || r.Counts != w.counts {
				t.Errorf("%s: %s is %s with %+v, want %s with %+v", level, r.Name, r.Label, r.Counts, w.label, w.counts)
			}
		}
		// the request form gives the same bytes
		req := `{"schema_version":"` + diag.SchemaVersion + `","command":"show-reach","files":["` + reachHot + `"],"roots":["p.hot_checked","p.hot_raw","p.hot_indirect"]}`
		if _, again, _ := invoke(t, req, "show-reach", "--opt="+level); again != out {
			t.Errorf("%s: the request form answers differently:\n%s", level, again)
		}
		// and twice the same
		if _, again, _ := invoke(t, "", append(args, reachHot)...); again != out {
			t.Errorf("%s: a second run answers differently", level)
		}
	}
	// at release the three functions are in no other query's result
	_, out, _ := invoke(t, "", "show-effects", "--opt=release", reachHot)
	for _, name := range []string{`"p.hot_checked"`, `"p.hot_raw"`, `"p.hot_indirect"`} {
		if strings.Contains(out, name) {
			t.Errorf("show-effects at release lists %s: the program no longer shows what it was written to show", name)
		}
	}
}

// TestShowReachErrors is R1's three stages and R2's messages.
func TestShowReachErrors(t *testing.T) {
	codes := func(out string) []string {
		var cs []string
		for _, d := range response(t, out).Diagnostics {
			cs = append(cs, string(d.Code))
		}
		return cs
	}
	// no root: the request's error, whatever the program
	for _, tc := range [][2]string{
		{"", reachHot},
		{`{"schema_version":"` + diag.SchemaVersion + `","command":"show-reach","files":["` + reachHot + `"]}`, ""},
		{`{"schema_version":"` + diag.SchemaVersion + `","command":"show-reach","files":["` + reachHot + `"],"roots":[]}`, ""},
	} {
		args := []string{"show-reach"}
		if tc[1] != "" {
			args = append(args, tc[1])
		}
		code, out, _ := invoke(t, tc[0], args...)
		if got := codes(out); code != 2 || len(got) != 1 || got[0] != "API_MALFORMED_REQUEST" {
			t.Errorf("no root (%q): exit %d, %v", tc[0], code, got)
		}
	}
	// a program error: its diagnostics alone, though a root is invalid too
	bad := writeProgram(t, "module m\nfunc main() -> i32 {\n    v := Vec[u64].new()\n    w := v\n    v.push(1u64)\n    return 0i32\n}\n")
	code, out, _ := invoke(t, "", "show-reach", "--root=m.nothing", bad)
	if got := codes(out); code != 2 || len(got) != 1 || got[0] != "OWN_USE_AFTER_MOVE" {
		t.Errorf("a program error: exit %d, %v", code, got)
	}
	// invalid roots: all of them, and no result
	code, out, _ = invoke(t, "", "show-reach", "--root=p.hot_checked", "--root=p.nothing", "--root=Vec.push", reachHot)
	resp := response(t, out)
	if code != 2 || resp.OK || resp.Result != nil || len(resp.Diagnostics) != 2 {
		t.Fatalf("two invalid roots: exit %d, %+v", code, resp)
	}
	for i, want := range []string{"`p.nothing` is not a root: no function has that name", "`Vec.push` is not a root: it is a function of the standard library"} {
		d := resp.Diagnostics[i]
		if d.Code != "GATE_ROOT_INVALID" || d.Rule != "7.7" || d.Message != want || d.File != reachHot || d.Span != (diag.Span{}) {
			t.Errorf("diagnostic %d: %+v, want %q", i, d, want)
		}
	}
	// the other conditions a command can meet
	other := writeProgram(t, "module m\nextern \"C\" func getpid() -> i32\nfunc dead() -> u64 { return 1u64 }\nfunc main() -> i32 { return 0i32 }\n")
	for root, want := range map[string]string{
		"m.getpid": "`m.getpid` is not a root: its declaration has no body",
		"m.dead":   "`m.dead` is not a root: it is not live: nothing the program runs reaches it",
	} {
		_, out, _ := invoke(t, "", "show-reach", "--root="+root, other)
		if ds := response(t, out).Diagnostics; len(ds) != 1 || ds[0].Message != want {
			t.Errorf("%s: %+v, want %q", root, ds, want)
		}
	}
	// the command is 0.6's
	code, out, _ = invoke(t, `{"schema_version":"0.5","command":"show-reach","files":["`+reachHot+`"],"roots":["p.hot_checked"]}`, "show-reach")
	if resp := response(t, out); code != 2 || len(resp.Diagnostics) != 1 || resp.Diagnostics[0].Code != "API_UNKNOWN_COMMAND" || resp.SchemaVersion != "0.5" {
		t.Errorf("show-reach at 0.5: exit %d, %+v", code, resp)
	}
	// and --root belongs to it
	code, out, _ = invoke(t, "", "show-effects", "--root=p.hot_checked", reachHot)
	if got := codes(out); code != 2 || len(got) != 1 || got[0] != "CLI_INVALID_FLAGS" {
		t.Errorf("--root on show-effects: exit %d, %v", code, got)
	}
}

// TestShowReachWithinQueries checks from the outside that every entry of
// a counted class is an entry of its show query at the same level (R4's
// "exactly those" is checked where a location's reach is known, in
// compiler/analysis).
func TestShowReachWithinQueries(t *testing.T) {
	for _, level := range []string{"debug", "release"} {
		_, out, _ := invoke(t, "", append(append([]string{"show-reach", "--opt=" + level}, reachHotRoots...), reachHot)...)
		res := reachResult(t, out)
		has := map[string]map[diag.Loc]bool{diag.ClassAllocations: {}, diag.ClassBoundsChecks: {}, diag.ClassCopies: {}}
		var allocs struct {
			Result diag.ShowAllocationsResult `json:"result"`
		}
		var checks struct {
			Result diag.ShowBoundsChecksResult `json:"result"`
		}
		var copies struct {
			Result diag.ShowCopiesResult `json:"result"`
		}
		for query, into := range map[string]any{"show-allocations": &allocs, "show-bounds-checks": &checks, "show-copies": &copies} {
			_, qout, _ := invoke(t, "", query, "--opt="+level, reachHot)
			if err := json.Unmarshal([]byte(qout), into); err != nil {
				t.Fatal(err)
			}
		}
		for _, s := range allocs.Result.Sites {
			has[diag.ClassAllocations][s.Loc] = true
		}
		for _, c := range checks.Result.Checks {
			if c.Kind == diag.CheckBounds && c.Label == diag.LabelRuntimeChecked {
				has[diag.ClassBoundsChecks][c.Loc] = true
			}
		}
		for _, c := range copies.Result.Copies {
			has[diag.ClassCopies][c.Loc] = true
		}
		n := 0
		for _, r := range res.Roots {
			for _, e := range r.Entries {
				if set, counted := has[e.Class]; counted {
					n++
					if !set[e.Loc] {
						t.Errorf("%s: %s entry %q of %s is not in its query's result", level, e.Class, e.Text, r.Name)
					}
				}
			}
		}
		if n != 2 {
			t.Errorf("%s: %d entries of the counted classes, want 2", level, n)
		}
	}
}

// TestOlderWireVersionsUnchanged answers requests at 0.2 to 0.5 exactly
// as the compiler did before schema_version 0.6 (the files under
// testdata/wire were written by it), and at 0.6 as at 0.5 but for the
// version: 0.6 adds a command and changes no shape.
func TestOlderWireVersionsUnchanged(t *testing.T) {
	const file = "../../examples/packet_parser/parser.kern"
	for _, cmd := range []string{"check", "show-allocations", "show-bounds-checks", "show-effects"} {
		for _, v := range []string{"0.2", "0.3", "0.4", "0.5"} {
			want, err := os.ReadFile(filepath.Join("testdata", "wire", cmd+"-"+v+".json"))
			if err != nil {
				t.Fatal(err)
			}
			// a target is named so that the answer is the same on every host
			req := `{"schema_version": "` + v + `", "command": "` + cmd + `", "files": ["` + file + `"], "target": "x86_64-unknown-linux-gnu"}`
			if _, out, _ := invoke(t, req, cmd); out != string(want) {
				t.Errorf("%s at %s differs from what it was:\n%s", cmd, v, out)
			}
			if v == "0.5" {
				req := `{"schema_version": "0.6", "command": "` + cmd + `", "files": ["` + file + `"], "target": "x86_64-unknown-linux-gnu"}`
				if _, out, _ := invoke(t, req, cmd); out != strings.Replace(string(want), `"schema_version":"0.5"`, `"schema_version":"0.6"`, 1) {
					t.Errorf("%s at 0.6 is not its 0.5 answer with the version changed:\n%s", cmd, out)
				}
			}
		}
	}
}

// A manifest written for 0.5 still loads.
func TestManifestAtOlderSchemaVersion(t *testing.T) {
	inProject(t, map[string]string{
		"kern.mod": `{"schema_version": "0.5", "entry": "app.kern"}`,
		"app.kern": "module app\nfunc main() -> i32 { return 0i32 }\n",
	})
	if code, out, _ := invoke(t, "", "check"); code != 0 {
		t.Errorf("check with a 0.5 manifest: exit %d\n%s", code, out)
	}
}
