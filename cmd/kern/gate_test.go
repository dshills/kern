package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/diag"
)

// gateProgram is a program with one root, g.hot, whose reach holds a
// helper with an allocation and an unproven index. A test puts lines in
// place of the MARK comment.
const gateProgram = `module g
extern "C" func getpid() -> i32
struct Pair { a: u64; b: u64 }
func apply(f: closure(u64) -> u64, x: u64) -> u64 { return f(x) }
contract { requires "idx holds indexes into xs" }
func helper(xs: view[]u64, idx: view[]usize, v: edit[Vec[u64]], pr: view[Pair]) -> u64 {
    s := pr.a
    i := 0usize
    while i < len(idx) {
        s = s + xs[idx[i]]
        i = i + 1usize
    }
    v.push(s)
    // MARK
    return s
}
func hot(xs: view[]u64, idx: view[]usize, v: edit[Vec[u64]], pr: view[Pair]) -> u64 {
    return helper(xs, idx, v, pr)
}
func cold() -> u64 { return apply(|y| y + 1u64, 2u64) }
func main() -> i32 {
    v := Vec[u64].new()
    xs := [1u64, 2u64, 3u64]
    idx := [2usize, 0usize]
    pr := Pair { a: 1u64, b: 2u64 }
    print_u64(hot(xs, idx, v, pr) + cold())
    println()
    return 0i32
}
`

func gateWith(lines string) string {
	return strings.Replace(gateProgram, "    // MARK\n", lines, 1)
}

// baselineFor writes the baseline of the program in the working
// directory for the given roots at a level, built from show-reach's
// answer as `gate --update` builds it.
func baselineFor(t *testing.T, path, level string, roots ...string) {
	t.Helper()
	args := []string{"show-reach", "--opt=" + level}
	for _, r := range roots {
		args = append(args, "--root="+r)
	}
	code, out, _ := invoke(t, "", args...)
	if code != 0 {
		t.Fatalf("show-reach: exit %d\n%s", code, out)
	}
	b := analysis.Baseline{Opt: level}
	for _, r := range reachResult(t, out).Roots {
		b.Roots = append(b.Roots, analysis.BaselineRootOf(r.Name, r.Entries))
	}
	if err := os.WriteFile(path, b.Marshal(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// gateProject makes a project of the gate program with its baseline at a
// level, and leaves the test in its directory.
func gateProject(t *testing.T, level string) {
	t.Helper()
	inProject(t, map[string]string{"kern.mod": `{"entry": "g.kern"}`, "g.kern": gateProgram})
	baselineFor(t, "kern.gate.json", level, "g.hot")
}

func setProgram(t *testing.T, src string) {
	t.Helper()
	if err := os.WriteFile("g.kern", []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

// lineColOf is the line and column of the n-th occurrence (from 0) of
// text in src.
func lineColOf(t *testing.T, src, text string, n int) (string, int) {
	t.Helper()
	at := -1
	for i := 0; i <= n; i++ {
		j := strings.Index(src[at+1:], text)
		if j < 0 {
			t.Fatalf("no occurrence %d of %q", n, text)
		}
		at += 1 + j
	}
	line := 1 + strings.Count(src[:at], "\n")
	col := at - strings.LastIndex(src[:at], "\n")
	return fmt.Sprintf("%d:%d", line, col), at
}

func TestGatePasses(t *testing.T) {
	for _, level := range []string{"debug", "release"} {
		gateProject(t, level)
		code, out, _ := invoke(t, "", "gate")
		var resp struct {
			SchemaVersion string     `json:"schema_version"`
			OK            bool       `json:"ok"`
			Result        GateResult `json:"result"`
			Diagnostics   []any      `json:"diagnostics"`
		}
		if err := json.Unmarshal([]byte(out), &resp); err != nil || code != 0 || !resp.OK || len(resp.Diagnostics) != 0 || resp.SchemaVersion != diag.SchemaVersion {
			t.Fatalf("%s: exit %d, %v\n%s", level, code, err, out)
		}
		want := diag.ReachCounts{Allocations: 1, BoundsChecks: 1}
		res := resp.Result
		if res.Baseline != "kern.gate.json" || res.Opt != level || len(res.Roots) != 1 || res.Roots[0].Name != "g.hot" || res.Roots[0].Label != diag.LabelProven || res.Roots[0].Counts != want || res.Roots[0].BaselineCounts != want {
			t.Errorf("%s: result %+v", level, res)
		}
		code, out, _ = invoke(t, "", "gate", "--human")
		if want := "root `g.hot`: proven; allocations 1, bounds_checks 1, copies 0, unsafe_ops 0, foreign_calls 0, indirect_calls 0\n"; code != 0 || out != want {
			t.Errorf("%s --human: exit %d\n%s", level, code, out)
		}
		// a count that falls passes
		setProgram(t, strings.Replace(gateProgram, "    v.push(s)\n", "", 1))
		if code, out, _ := invoke(t, "", "gate"); code != 0 {
			t.Errorf("%s: a removed allocation: exit %d\n%s", level, code, out)
		}
		// and so does the baseline named, from anywhere
		setProgram(t, gateProgram)
		if code, out, _ := invoke(t, "", "gate", "--baseline=kern.gate.json", "g.kern"); code != 0 {
			t.Errorf("%s: --baseline: exit %d\n%s", level, code, out)
		}
	}
}

// TestGateRegressions is a rise in each class, with its message (R5).
func TestGateRegressions(t *testing.T) {
	type newEntry struct {
		fn, text string
		nth      int
	}
	cases := []struct {
		name, lines string
		head        string // the message up to the entries
		entries     []newEntry
		tail        string
		related     string
	}{
		{"an allocation", "    v.push(1u64)\n", "root `g.hot` has 2 allocation sites, baseline 1: ", []newEntry{{"g.helper", "v.push(1u64)", 0}}, "", "new allocation site"},
		{"an unproven index", "    s = s + xs[v.len() / 2usize]\n", "root `g.hot` has 2 runtime-checked bounds checks, baseline 1: ", []newEntry{{"g.helper", "xs[v.len() / 2usize]", 0}}, "", ""},
		{"a copy", "    q := pr\n    s = s + q.b\n", "root `g.hot` has 1 copy, baseline 0: ", []newEntry{{"g.helper", "pr", 2}}, "", ""},
		{"unsafe operations", "    unsafe { s = s + u64(ptr_addr(ptr_null[u64]())) }\n", "root `g.hot` has 2 unsafe operations, baseline 0: ", []newEntry{{"g.helper", "ptr_addr(ptr_null[u64]())", 0}, {"g.helper", "ptr_null[u64]()", 0}}, "; its counts were proven and are now assumed-unsafe", "new unsafe operation"},
		{"a foreign call", "    unsafe { s = s + u64(getpid()) }\n", "root `g.hot` has 1 foreign call, baseline 0: ", []newEntry{{"g.helper", "getpid()", 1}}, "; its counts were proven and are now assumed-unsafe", ""},
		{"a call through a function value", "    s = s + apply(|y| y + 2u64, s)\n", "root `g.hot` has 1 call through a function value, baseline 0: ", []newEntry{{"g.apply", "f(x)", 0}}, "; its counts were proven and are now unknown", ""},
	}
	for _, level := range []string{"debug", "release"} {
		gateProject(t, level)
		for _, c := range cases {
			src := gateWith(c.lines)
			setProgram(t, src)
			code, out, _ := invoke(t, "", "gate")
			resp := response(t, out)
			if code != 2 || resp.OK || resp.Result != nil || len(resp.Diagnostics) != 1 {
				t.Errorf("%s %s: exit %d, %+v", level, c.name, code, resp)
				continue
			}
			d := resp.Diagnostics[0]
			var parts []string
			var first int
			for i, e := range c.entries {
				lc, at := lineColOf(t, src, e.text, e.nth)
				if i == 0 {
					first = at
				}
				parts = append(parts, fmt.Sprintf("%s %s `%s`", e.fn, lc, e.text))
			}
			want := c.head + strings.Join(parts, ", ") + c.tail
			if d.Code != "GATE_REGRESSION" || d.Rule != "7.7" || d.Message != want {
				t.Errorf("%s %s:\n got %s: %s\nwant %s", level, c.name, d.Code, d.Message, want)
			}
			if d.File != "g.kern" || d.Span.Start != first || d.Span.End != first+len(c.entries[0].text) || d.Fix != nil {
				t.Errorf("%s %s: located at %s %v, want g.kern %d", level, c.name, d.File, d.Span, first)
			}
			if len(d.Related) != len(c.entries)-1 {
				t.Errorf("%s %s: %d related locations, want %d", level, c.name, len(d.Related), len(c.entries)-1)
			}
			for _, r := range d.Related {
				if r.Label != c.related {
					t.Errorf("%s %s: related label %q, want %q", level, c.name, r.Label, c.related)
				}
			}
			// the plain rendering is the one line
			if _, human, _ := invoke(t, "", "gate", "--human"); human != diag.Render(d)+"\n" {
				t.Errorf("%s %s --human:\n%s", level, c.name, human)
			}
		}
	}
}

// Twelve new entries: ten listed and "and 2 more", eleven related; and two
// classes at once, in the classes' order.
func TestGateManyAndSeveral(t *testing.T) {
	gateProject(t, "debug")
	src := gateWith(strings.Repeat("    v.push(1u64)\n", 12))
	setProgram(t, src)
	_, out, _ := invoke(t, "", "gate")
	ds := response(t, out).Diagnostics
	if len(ds) != 1 {
		t.Fatalf("%d diagnostics", len(ds))
	}
	var parts []string
	for i := 0; i < 10; i++ {
		lc, _ := lineColOf(t, src, "v.push(1u64)", i)
		parts = append(parts, "g.helper "+lc+" `v.push(1u64)`")
	}
	want := "root `g.hot` has 13 allocation sites, baseline 1: " + strings.Join(parts, ", ") + ", and 2 more"
	if ds[0].Message != want || len(ds[0].Related) != 11 {
		t.Errorf("twelve new entries (%d related):\n got %s\nwant %s", len(ds[0].Related), ds[0].Message, want)
	}
	setProgram(t, gateWith("    unsafe { s = s + u64(getpid()) }\n    v.push(1u64)\n"))
	_, out, _ = invoke(t, "", "gate")
	ds = response(t, out).Diagnostics
	if len(ds) != 2 || !strings.Contains(ds[0].Message, "allocation sites") || !strings.Contains(ds[1].Message, "foreign call") {
		t.Errorf("two classes: %+v", ds)
	}
	// only the diagnostic of the class that made the label fall says so
	// of itself; both name the label, since both are of that root
	for _, d := range ds {
		if !strings.HasSuffix(d.Message, "; its counts were proven and are now assumed-unsafe") {
			t.Errorf("no label sentence: %s", d.Message)
		}
	}
}

// New entries in two files: the related locations are the first file's,
// and the message has both (R5).
func TestGateTwoFiles(t *testing.T) {
	app := "module app\nimport \"lib\"\nfunc hot(v: edit[Vec[u64]]) {\n    lib.Fill(v)\n    // MARK\n}\nfunc main() -> i32 {\n    v := Vec[u64].new()\n    hot(v)\n    return 0i32\n}\n"
	lib := "module lib\nfunc Fill(v: edit[Vec[u64]]) {\n    v.push(1u64)\n    // MARK\n}\n"
	inProject(t, map[string]string{"kern.mod": `{"entry": "app.kern"}`, "app.kern": app, "lib/lib.kern": lib})
	baselineFor(t, "kern.gate.json", "debug", "app.hot")
	app2 := strings.Replace(app, "    // MARK\n", "    v.push(2u64)\n    v.push(3u64)\n", 1)
	lib2 := strings.Replace(lib, "    // MARK\n", "    v.push(4u64)\n", 1)
	if err := os.WriteFile("app.kern", []byte(app2), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("lib/lib.kern", []byte(lib2), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := invoke(t, "", "gate")
	ds := response(t, out).Diagnostics
	if code != 2 || len(ds) != 1 {
		t.Fatalf("exit %d, %+v", code, ds)
	}
	want := "root `app.hot` has 4 allocation sites, baseline 1: app.hot 5:5 `v.push(2u64)`, app.hot 6:5 `v.push(3u64)`, lib.Fill 4:5 `v.push(4u64)`"
	if ds[0].Message != want || ds[0].File != "app.kern" || len(ds[0].Related) != 1 {
		t.Errorf("two files: %s, %d related\n got %s\nwant %s", ds[0].File, len(ds[0].Related), ds[0].Message, want)
	}
}

// A root that was unknown in the baseline and still is: no sentence about
// the label.
func TestGateLabelSentence(t *testing.T) {
	inProject(t, map[string]string{"kern.mod": `{"entry": "g.kern"}`, "g.kern": gateProgram})
	baselineFor(t, "kern.gate.json", "debug", "g.cold")
	setProgram(t, strings.Replace(gateProgram, "func cold() -> u64 { return apply(|y| y + 1u64, 2u64) }", "func cold() -> u64 {\n    v := Vec[u64].new()\n    v.push(1u64)\n    return apply(|y| y + 1u64, 2u64)\n}", 1))
	_, out, _ := invoke(t, "", "gate")
	ds := response(t, out).Diagnostics
	if len(ds) != 1 || ds[0].Message != "root `g.cold` has 1 allocation site, baseline 0: g.cold 22:5 `v.push(1u64)`" {
		t.Errorf("%+v", ds)
	}
}

// TestGateFailures is R6, and the flags gate refuses.
func TestGateFailures(t *testing.T) {
	one := func(what string, args []string, code diag.Code, in string) diag.Diagnostic {
		t.Helper()
		exit, out, _ := invoke(t, "", append([]string{"gate"}, args...)...)
		resp := response(t, out)
		if exit != 2 || resp.OK || resp.Result != nil || len(resp.Diagnostics) != 1 || resp.Diagnostics[0].Code != code || !strings.Contains(resp.Diagnostics[0].Message, in) {
			t.Errorf("%s: exit %d, %+v, want one %s holding %q", what, exit, resp.Diagnostics, code, in)
			return diag.Diagnostic{}
		}
		return resp.Diagnostics[0]
	}
	gateProject(t, "debug")
	good, err := os.ReadFile("kern.gate.json")
	if err != nil {
		t.Fatal(err)
	}
	// the flags of another use
	one("--opt", []string{"--opt=release"}, "CLI_INVALID_FLAGS", "--opt goes with --update")
	one("--root", []string{"--root=g.hot"}, "CLI_INVALID_FLAGS", "--root goes with --update")
	one("an unknown flag", []string{"--frob"}, "CLI_INVALID_FLAGS", "unknown flag")
	// a baseline that is not one
	if err := os.WriteFile("kern.gate.json", []byte(strings.Replace(string(good), `"opt": "debug"`, `"opt": "fast"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if d := one("an invalid baseline", nil, "GATE_BASELINE_INVALID", `opt is "fast"`); d.File != "kern.gate.json" || d.Span != (diag.Span{}) || d.Rule != "7.7" {
		t.Errorf("an invalid baseline is located at %s %v rule %s", d.File, d.Span, d.Rule)
	}
	// a program error: alone, though the baseline is invalid too
	setProgram(t, strings.Replace(gateProgram, "    v.push(s)\n", "    w := v\n    v.push(s)\n", 1))
	exit, out, _ := invoke(t, "", "gate")
	if ds := response(t, out).Diagnostics; exit != 2 || len(ds) == 0 || strings.HasPrefix(string(ds[0].Code), "GATE_") {
		t.Errorf("a program error: exit %d, %+v", exit, ds)
	}
	setProgram(t, gateProgram)
	// no baseline
	if err := os.Remove("kern.gate.json"); err != nil {
		t.Fatal(err)
	}
	if d := one("no baseline", nil, "API_FILE_NOT_FOUND", "kern.gate.json"); d.File != "kern.gate.json" || d.Span != (diag.Span{}) {
		t.Errorf("a missing baseline is located at %s %v", d.File, d.Span)
	}
	if d := one("no baseline at the path given", []string{"--baseline=elsewhere.json"}, "API_FILE_NOT_FOUND", "elsewhere.json"); d.File != "elsewhere.json" {
		t.Errorf("located at %s", d.File)
	}
	// a root that is no longer one: renamed, and removed from what runs
	if err := os.WriteFile("kern.gate.json", good, 0o644); err != nil {
		t.Fatal(err)
	}
	setProgram(t, strings.ReplaceAll(gateProgram, "hot(", "warm("))
	one("a renamed root", nil, "GATE_ROOT_INVALID", "`g.hot` is not a root: no function has that name")
	setProgram(t, strings.Replace(gateProgram, "print_u64(hot(xs, idx, v, pr) + cold())", "print_u64(cold())", 1))
	one("a root nothing calls", nil, "GATE_ROOT_INVALID", "`g.hot` is not a root: it is not live")
	// no manifest and no --baseline
	inProject(t, map[string]string{"g.kern": gateProgram})
	one("no manifest", []string{"g.kern"}, "CLI_INVALID_FLAGS", "--baseline=PATH")
}

func readBaseline(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("kern.gate.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func listing(t *testing.T, dir string) string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

// TestGateUpdate is R8: creating a baseline, rewriting it unchanged,
// changing its roots or its level, and what is refused.
func TestGateUpdate(t *testing.T) {
	inProject(t, map[string]string{"kern.mod": `{"entry": "g.kern"}`, "g.kern": gateProgram})
	// nothing to take roots from
	code, out, _ := invoke(t, "", "gate", "--update")
	if ds := response(t, out).Diagnostics; code != 2 || len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" || !strings.Contains(ds[0].Message, "--root=NAME") {
		t.Errorf("no baseline and no root: exit %d, %+v", code, ds)
	}
	if _, err := os.Stat("kern.gate.json"); err == nil {
		t.Fatal("a refused update made a baseline")
	}
	// creation, with a root named twice
	code, out, _ = invoke(t, "", "gate", "--update", "--opt=release", "--root=g.hot", "--root=g.cold", "--root=g.hot")
	if code != 0 {
		t.Fatalf("creation: exit %d\n%s", code, out)
	}
	const want = `{
  "gate_version": 1,
  "opt": "release",
  "roots": [
    {
      "name": "g.cold",
      "label": "unknown",
      "counts": {"allocations": 0, "bounds_checks": 0, "copies": 0, "unsafe_ops": 0, "foreign_calls": 0, "indirect_calls": 1},
      "entries": [
        {"class": "indirect_calls", "function": "g.apply", "text": "f(x)"}
      ]
    },
    {
      "name": "g.hot",
      "label": "proven",
      "counts": {"allocations": 1, "bounds_checks": 1, "copies": 0, "unsafe_ops": 0, "foreign_calls": 0, "indirect_calls": 0},
      "entries": [
        {"class": "allocations", "function": "g.helper", "text": "v.push(s)"},
        {"class": "bounds_checks", "function": "g.helper", "text": "xs[idx[i]]"}
      ]
    }
  ]
}
`
	if got := readBaseline(t); got != want {
		t.Fatalf("the baseline written:\n%s", got)
	}
	// its result is the gate's, the baseline's counts being the counts
	var resp struct {
		OK     bool       `json:"ok"`
		Result GateResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil || !resp.OK || resp.Result.Opt != "release" || resp.Result.Baseline != "kern.gate.json" || len(resp.Result.Roots) != 2 {
		t.Fatalf("the update's result: %v\n%s", err, out)
	}
	for _, r := range resp.Result.Roots {
		if r.Counts != r.BaselineCounts {
			t.Errorf("%s: counts %+v, baseline counts %+v", r.Name, r.Counts, r.BaselineCounts)
		}
	}
	if code, out, _ := invoke(t, "", "gate"); code != 0 {
		t.Errorf("gate after the update: exit %d\n%s", code, out)
	}
	// again, with nothing changed: the same bytes, twice
	for i := 0; i < 2; i++ {
		if code, out, _ := invoke(t, "", "gate", "--update"); code != 0 || readBaseline(t) != want {
			t.Errorf("an update that changes nothing: exit %d\n%s\n%s", code, out, readBaseline(t))
		}
	}
	if got := listing(t, "."); got != "g.kern kern.gate.json kern.mod" {
		t.Errorf("the directory holds %s", got)
	}
	code, out, _ = invoke(t, "", "gate", "--update", "--human")
	if lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); code != 0 || len(lines) != 2 || !strings.HasPrefix(lines[0], "root `g.cold`: unknown; ") || !strings.HasPrefix(lines[1], "root `g.hot`: proven; ") {
		t.Errorf("--update --human: exit %d\n%s", code, out)
	}
	// other roots, the level kept
	if code, _, _ := invoke(t, "", "gate", "--update", "--root=g.cold"); code != 0 {
		t.Fatalf("other roots: exit %d", code)
	}
	if got := readBaseline(t); !strings.Contains(got, `"opt": "release"`) || strings.Contains(got, "g.hot") || !strings.Contains(got, `"name": "g.cold"`) {
		t.Errorf("other roots:\n%s", got)
	}
	// another level, the roots kept
	if code, _, _ := invoke(t, "", "gate", "--update", "--opt=debug"); code != 0 {
		t.Fatalf("another level: exit %d", code)
	}
	if got := readBaseline(t); !strings.Contains(got, `"opt": "debug"`) || !strings.Contains(got, `"name": "g.cold"`) {
		t.Errorf("another level:\n%s", got)
	}
	code, out, _ = invoke(t, "", "gate", "--update", "--opt=fast")
	if ds := response(t, out).Diagnostics; code != 2 || len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
		t.Errorf("--opt=fast: exit %d, %+v", code, ds)
	}
	// nothing is written when a root is not one, or the program has an error
	before := readBaseline(t)
	code, out, _ = invoke(t, "", "gate", "--update", "--root=g.nothing", "--root=g.hot")
	if ds := response(t, out).Diagnostics; code != 2 || len(ds) != 1 || ds[0].Code != "GATE_ROOT_INVALID" {
		t.Errorf("an invalid root: exit %d, %+v", code, ds)
	}
	setProgram(t, strings.Replace(gateProgram, "    v.push(s)\n", "    w := v\n    v.push(s)\n", 1))
	code, out, _ = invoke(t, "", "gate", "--update")
	if ds := response(t, out).Diagnostics; code != 2 || len(ds) == 0 || strings.HasPrefix(string(ds[0].Code), "GATE_") {
		t.Errorf("a program error: exit %d, %+v", code, ds)
	}
	if readBaseline(t) != before || listing(t, ".") != "g.kern kern.gate.json kern.mod" {
		t.Errorf("a refused update changed the baseline or the directory: %s", listing(t, "."))
	}
	setProgram(t, gateProgram)
	// a damaged baseline: read when the roots or the level come from it
	if err := os.WriteFile("kern.gate.json", []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--update"}, {"--update", "--root=g.hot"}, {"--update", "--opt=debug"}} {
		code, out, _ := invoke(t, "", append([]string{"gate"}, args...)...)
		if ds := response(t, out).Diagnostics; code != 2 || len(ds) != 1 || ds[0].Code != "GATE_BASELINE_INVALID" || readBaseline(t) != "{" {
			t.Errorf("%v on a damaged baseline: exit %d, %+v", args, code, ds)
		}
	}
	// and replaced when both are given
	if code, out, _ := invoke(t, "", "gate", "--update", "--root=g.hot", "--opt=debug"); code != 0 || !strings.Contains(readBaseline(t), `"name": "g.hot"`) {
		t.Errorf("replacing a damaged baseline: exit %d\n%s", code, out)
	}
	// a first baseline with no --opt is at debug
	if err := os.Remove("kern.gate.json"); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := invoke(t, "", "gate", "--update", "--root=g.hot"); code != 0 || !strings.Contains(readBaseline(t), `"opt": "debug"`) {
		t.Errorf("a first baseline with no --opt: exit %d", code)
	}
}

// failingWriter is a temporary file whose writes fail.
type failingWriter struct{ f *os.File }

func (w failingWriter) Write([]byte) (int, error) { return 0, fmt.Errorf("the disk is full") }
func (w failingWriter) Close() error              { return w.f.Close() }

// TestGateUpdateWriteFailures: when the baseline cannot be written the
// existing one keeps its bytes, nothing else is left beside it, and the
// command says so (R8).
func TestGateUpdateWriteFailures(t *testing.T) {
	gateProject(t, "debug")
	before := readBaseline(t)
	run := func(deps gateDeps, args ...string) (int, diag.Response) {
		t.Helper()
		var out, errb strings.Builder
		code := runGate(append([]string{"--update", "--opt=release"}, args...), deps, &out, &errb)
		return code, response(t, out.String())
	}
	unwritable := func(what string, code int, resp diag.Response, file, reason string) {
		t.Helper()
		if code != 2 || resp.OK || resp.Result != nil || len(resp.Diagnostics) != 1 {
			t.Errorf("%s: exit %d, %+v", what, code, resp)
			return
		}
		d := resp.Diagnostics[0]
		if d.Code != "GATE_BASELINE_UNWRITABLE" || d.Rule != "7.7" || d.File != file || d.Span != (diag.Span{}) || !strings.Contains(d.Message, file) || !strings.Contains(d.Message, reason) {
			t.Errorf("%s: %+v, want GATE_BASELINE_UNWRITABLE at %s holding %q", what, d, file, reason)
		}
	}
	untouched := func(what string) {
		t.Helper()
		if readBaseline(t) != before {
			t.Errorf("%s: the baseline changed", what)
		}
		if got := listing(t, "."); got != "g.kern kern.gate.json kern.mod" {
			t.Errorf("%s: the directory holds %s", what, got)
		}
	}
	// the rename fails
	deps := gateDefaults()
	deps.rename = func(string, string) error { return fmt.Errorf("renaming is refused") }
	code, resp := run(deps)
	unwritable("a failed rename", code, resp, "kern.gate.json", "renaming is refused")
	untouched("a failed rename")
	// the write fails, after the temporary file exists
	deps = gateDefaults()
	create := deps.createTemp
	made := ""
	deps.createTemp = func(dir string) (io.WriteCloser, string, error) {
		w, name, err := create(dir)
		if err != nil {
			return nil, "", err
		}
		made = name
		return failingWriter{w.(*os.File)}, name, nil
	}
	code, resp = run(deps)
	unwritable("a failed write", code, resp, "kern.gate.json", "the disk is full")
	if made == "" {
		t.Error("a failed write: no temporary file was made, so the test showed nothing")
	}
	untouched("a failed write")
	// a path under something that is not a directory
	code, resp = run(gateDefaults(), "--root=g.hot", "--baseline=g.kern/kern.gate.json")
	unwritable("a parent that is a file", code, resp, "g.kern/kern.gate.json", "")
	untouched("a parent that is a file")
	// a directory that refuses writes: the one case that is the system's
	if err := os.Mkdir("locked", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("locked/kern.gate.json", []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod("locked", 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod("locked", 0o755) }()
	if f, err := os.CreateTemp("locked", "probe"); err == nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		t.Log("this user can write to a directory without write permission: that case is skipped")
		return
	}
	code, resp = run(gateDefaults(), "--baseline=locked/kern.gate.json")
	unwritable("a directory that refuses writes", code, resp, "locked/kern.gate.json", "")
	if b, _ := os.ReadFile("locked/kern.gate.json"); string(b) != before || listing(t, "locked") != "kern.gate.json" {
		t.Errorf("a directory that refuses writes: the baseline or the directory changed (%s)", listing(t, "locked"))
	}
}
