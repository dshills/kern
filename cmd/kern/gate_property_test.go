package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// propProgram is the program of the gate's property suite
// (specs/cost-gate/SPEC.md R7). Three roots:
//
//   - t.hot reaches a helper and a helper of that helper, a closure it
//     passes to a user function and one it passes to a library function,
//     a type with a destructor that it drops, a function it is given as a
//     value (made in main, outside its reach), an index whose check is
//     proven and one whose check is not, and a Vec it grows;
//   - t.plain reaches a helper and no call through a function value;
//   - t.sys allocates through the system allocator, a place of two
//     classes.
//
// t.cold is outside every reach: it calls no member, is passed nothing by
// one and creates no function value. A row of the suite replaces a marker
// comment or a line. `// CALLS` is where the two variants differ: PB
// calls each root once, so that the release build inlines it into main;
// PA also takes each root's value, so that the release build keeps it.
const propProgram = `module t
import "std/map"
extern "C" func malloc(n: usize) -> RawPtr[u8]
struct Tok nocopy { id: u64 }
impl Tok {
    destructor(edit self) {
        // DTOR
    }
}
func apply(f: closure(u64) -> u64, x: u64) -> u64 { return f(x) }
func triple(y: u64) -> u64 {
    // TRIPLE
    return y * 3u64
}
func deep(v: edit[Vec[u64]], x: u64) -> u64 {
    // DEEP
    return x + 1u64
}
contract { requires "idx holds indexes into xs, and p is not read" }
func helper(xs: view[]u64, idx: view[]usize, v: edit[Vec[u64]], p: RawPtr[u64]) -> u64 {
    s := 0u64
    i := 0usize
    while i < len(idx) {
        s = s + xs[idx[i]]
        i = i + 1usize
    }
    if len(xs) > 0usize { s = s + xs[0usize] }
    v.push(s)
    // HELPER
    return deep(v, s)
}
contract { requires "as helper" }
func hot(xs: view[]u64, idx: view[]usize, v: edit[Vec[u64]], m: view[map.Map[u64, u64]], g: func(u64) -> u64, p: RawPtr[u64]) -> u64 {
    t := Tok { id: 1u64 }
    k := 2u64
    a := apply(|y| y + k, 1u64)
    n := 0u64
    m.each(|kk, vv| { n = n + kk + vv })
    b := g(3u64)
    v.push(7u64)
    // ROOT
    return helper(xs, idx, v, p) + a + b + n
}
func pdeep(v: edit[Vec[u64]], x: u64) -> u64 {
    // PDEEP
    return x + 2u64
}
func plain(v: edit[Vec[u64]], x: u64) -> u64 {
    // PLAIN
    return pdeep(v, x)
}
contract { requires "the allocator obligations of the system allocator hold" }
func sys() -> u64 {
    a := SystemAllocator.new()
    unsafe {
        match a.alloc(8usize, 8usize) {
            Ok(q) => {
                a.free(q, 8usize, 8usize)
                return 1u64
            }
            Err(e) => { return 0u64 }
        }
    }
}
contract { requires "ys has more than n values" }
func cold(ys: view[]u64, n: usize, w: edit[Vec[u64]]) -> u64 {
    // COLD
    return 5u64
}
contract { requires "nothing: the null pointer is passed and not read" }
func main() -> i32 {
    v := Vec[u64].new()
    w := Vec[u64].new()
    m := map.Map[u64, u64].new()
    m.insert(1u64, 2u64)
    xs := [1u64, 2u64, 3u64]
    idx := [2usize, 0usize]
    var p: RawPtr[u64]
    unsafe { p = ptr_null[u64]() }
    r := hot(xs, idx, v, m, triple, p)
    r2 := plain(v, 1u64)
    // CALLS
    print_u64(r + r2 + sys() + cold(xs, 1usize, w))
    println()
    return 0i32
}
`

const propKeep = `    hk := hot
    pk := plain
    r = r + hk(xs, idx, v, m, triple, p)
    r2 = r2 + pk(v, 2u64)
`

// propRow is one change of R7: text replaced in the program, the classes
// of each root that must then be reported (none: the gate must pass),
// and what must then hold of the counts.
type propRow struct {
	name string
	edit [][2]string
	// rise names, for a root, the classes that are reported
	rise map[string][]string
	// text is a new entry's text, which the message must hold
	text string
	// delta is, for a root and class, how the count differs from the
	// baseline's (through show-reach); a class not named is unchanged
	delta map[string]map[string]int
	// same: the program prints what the base prints, and is run to see
	same bool
	// inlined names a plain helper the row edits, which the release build
	// of PA must have inlined into the root
	inlined string
}

func propRows() []propRow {
	push := "    v.push(9u64)\n"
	hotAlloc := map[string][]string{"t.hot": {diag.ClassAllocations}}
	one := func(root, class string, n int) map[string]map[string]int {
		return map[string]map[string]int{root: {class: n}}
	}
	return []propRow{
		// changes that must fail
		{name: "an allocation in the root", edit: [][2]string{{"    // ROOT\n", push}}, rise: hotAlloc, text: "v.push(9u64)", delta: one("t.hot", diag.ClassAllocations, 1)},
		{name: "an allocation in a helper", edit: [][2]string{{"    // HELPER\n", push}}, rise: hotAlloc, text: "v.push(9u64)", delta: one("t.hot", diag.ClassAllocations, 1), inlined: "t.helper"},
		{name: "an allocation in a helper's helper", edit: [][2]string{{"    // DEEP\n", push}}, rise: hotAlloc, text: "v.push(9u64)", delta: one("t.hot", diag.ClassAllocations, 1), inlined: "t.deep"},
		{name: "an allocation in a closure passed to a user function", edit: [][2]string{{"apply(|y| y + k, 1u64)", "apply(|y| { v.push(y); return y + k }, 1u64)"}}, rise: hotAlloc, text: "v.push(y)", delta: one("t.hot", diag.ClassAllocations, 1)},
		{name: "an allocation in a closure passed to a library function", edit: [][2]string{{"m.each(|kk, vv| { n = n + kk + vv })", "m.each(|kk, vv| { n = n + kk + vv; v.push(n) })"}}, rise: hotAlloc, text: "v.push(n)", delta: one("t.hot", diag.ClassAllocations, 1)},
		{name: "an allocation in the destructor of a dropped type", edit: [][2]string{{"        // DTOR\n", "        b := Box[u64].new(self.id)\n"}}, rise: hotAlloc, text: "Box[u64].new(self.id)", delta: one("t.hot", diag.ClassAllocations, 1)},
		{name: "an allocation in a function reached through a function value", edit: [][2]string{{"    // TRIPLE\n", "    tv := Vec[u64].new()\n    tv.push(y)\n"}}, rise: hotAlloc, text: "tv.push(y)", delta: one("t.hot", diag.ClassAllocations, 1)},
		// A fixed slice length can become a constant when this loop
		// reaches main. The vector grows twice per call, so this index
		// is 1 and then 2 at runtime, inside the three-element array.
		{name: "an unproven index in a helper", edit: [][2]string{{"    // HELPER\n", "    s = s + xs[v.len() / 2usize]\n"}}, rise: map[string][]string{"t.hot": {diag.ClassBoundsChecks}}, text: "xs[v.len() / 2usize]", delta: one("t.hot", diag.ClassBoundsChecks, 1), inlined: "t.helper"},
		{name: "an indexed read rewritten as a raw load", edit: [][2]string{{"        s = s + xs[idx[i]]\n", "        unsafe { s = s + ptr_load(ptr_offset(p, isize(idx[i]))) }\n"}},
			rise: map[string][]string{"t.hot": {diag.ClassUnsafeOps}}, text: "ptr_load(ptr_offset(p, isize(idx[i])))",
			delta: map[string]map[string]int{"t.hot": {diag.ClassUnsafeOps: 2, diag.ClassBoundsChecks: -1}}, inlined: "t.helper"},
		{name: "a Vec replaced by memory from a foreign malloc", edit: [][2]string{{"    v.push(s)\n", "    unsafe { q := malloc(8usize) }\n"}},
			rise: map[string][]string{"t.hot": {diag.ClassForeignCalls}}, text: "malloc(8usize)",
			delta: map[string]map[string]int{"t.hot": {diag.ClassForeignCalls: 1, diag.ClassAllocations: -1}}, inlined: "t.helper"},
		// the library call is also a possible allocation: anything may
		// happen behind a function value
		{name: "a library function that calls a closure, in a root that made no such call", edit: [][2]string{{"    // PLAIN\n", "    mm := map.Map[u64, u64].new()\n    mm.each(|a, b| { x = x + 0u64 })\n"}, {"func plain(v: edit[Vec[u64]], x: u64) -> u64 {", "func plain(v: edit[Vec[u64]], x0: u64) -> u64 {\n    x := x0"}},
			rise: map[string][]string{"t.plain": {diag.ClassAllocations, diag.ClassIndirectCalls}}, text: "mm.each(|a, b| { x = x + 0u64 })",
			// two possible allocations: the map's own, and the call
			delta: map[string]map[string]int{"t.plain": {diag.ClassIndirectCalls: 1, diag.ClassAllocations: 2}}},
		{name: "a helper's body behind a new call through a function value", edit: [][2]string{{"    return pdeep(v, x)\n", "    return apply(|z| pdeep(v, z), x)\n"}},
			rise: map[string][]string{"t.plain": {diag.ClassIndirectCalls}}, text: "f(x)", delta: one("t.plain", diag.ClassIndirectCalls, 1)},
		// changes that must pass, with every count as it was
		{name: "statements moved into a new helper", edit: [][2]string{{"    v.push(7u64)\n", "    moved(v)\n"}, {"func pdeep(", "func moved(v: edit[Vec[u64]]) { v.push(7u64) }\nfunc pdeep("}}, same: true},
		{name: "a helper renamed", edit: [][2]string{{"func deep(v", "func deeper(v"}, {"return deep(v, s)", "return deeper(v, s)"}}, same: true},
		{name: "comments and blank lines", edit: [][2]string{{"module t\n", "module t\n// a comment, and then a blank line\n\n"}, {"    s := 0u64\n", "    s := 0u64 // another\n\n"}}, same: true},
		{name: "an allocation outside the reach", edit: [][2]string{{"    // COLD\n", "    w.push(1u64)\n"}}, same: true},
		{name: "an unproven index outside the reach", edit: [][2]string{{"    // COLD\n", "    if n > 99usize { return ys[n] }\n"}}, same: true},
		{name: "a raw load outside the reach", edit: [][2]string{{"    // COLD\n", "    if n > 99usize {\n        unsafe { return ptr_load(ptr_null[u64]()) }\n    }\n"}}, same: true},
		{name: "a foreign call outside the reach", edit: [][2]string{{"    // COLD\n", "    if n > 99usize {\n        unsafe { q := malloc(8usize) }\n    }\n"}}, same: true},
		// removals: they pass, with the counts lower
		{name: "an allocation removed", edit: [][2]string{{"    v.push(7u64)\n", ""}}, delta: one("t.hot", diag.ClassAllocations, -1), same: true},
		{name: "a place of two classes removed", edit: [][2]string{{"    a := SystemAllocator.new()\n    unsafe {\n        match a.alloc(8usize, 8usize) {\n            Ok(q) => {\n                a.free(q, 8usize, 8usize)\n                return 1u64\n            }\n            Err(e) => { return 0u64 }\n        }\n    }\n", "    return 1u64\n"}},
			delta: map[string]map[string]int{"t.sys": {diag.ClassAllocations: -1, diag.ClassUnsafeOps: -2, diag.ClassCopies: -1}}, same: true},
	}
}

var propRoots = []string{"t.hot", "t.plain", "t.sys"}

var propMessage = regexp.MustCompile("^root `([^`]+)` has [0-9]+ ([a-z -]+), baseline [0-9]+: ")

var propNouns = map[string]string{
	"allocation site": diag.ClassAllocations, "allocation sites": diag.ClassAllocations,
	"runtime-checked bounds check": diag.ClassBoundsChecks, "runtime-checked bounds checks": diag.ClassBoundsChecks,
	"copy": diag.ClassCopies, "copies": diag.ClassCopies,
	"unsafe operation": diag.ClassUnsafeOps, "unsafe operations": diag.ClassUnsafeOps,
	"foreign call": diag.ClassForeignCalls, "foreign calls": diag.ClassForeignCalls,
	"call through a function value": diag.ClassIndirectCalls, "calls through a function value": diag.ClassIndirectCalls,
}

type gateInvoke func(*testing.T, string, ...string) (int, string, string)

func propCounts(t *testing.T, invoke gateInvoke, level string) map[string]diag.ReachCounts {
	t.Helper()
	args := []string{"show-reach", "--opt=" + level}
	for _, r := range propRoots {
		args = append(args, "--root="+r)
	}
	code, out, _ := invoke(t, "", append(args, "t.kern")...)
	if code != 0 {
		t.Fatalf("show-reach: exit %d\n%s", code, out)
	}
	counts := map[string]diag.ReachCounts{}
	for _, r := range reachResult(t, out).Roots {
		counts[r.Name] = r.Counts
	}
	return counts
}

// keptAtRelease lists the program's own functions the release build
// keeps, as show-effects reports them.
func keptAtRelease(t *testing.T, invoke gateInvoke) map[string]bool {
	t.Helper()
	code, out, _ := invoke(t, "", "show-effects", "--opt=release", "t.kern")
	if code != 0 {
		t.Fatalf("show-effects: exit %d\n%s", code, out)
	}
	var resp struct {
		Result diag.ShowEffectsResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatal(err)
	}
	kept := map[string]bool{}
	for _, f := range resp.Result.Functions {
		kept[f.Name] = true
	}
	return kept
}

// TestGateProperty is R7: from a baseline taken on the program, each
// change that hides or adds cost fails with the class named, and each
// neutral change passes with the counts it should have; at debug and at
// release, on a program whose roots the release build keeps (PA) and on
// one whose roots it inlines into main (PB).
func TestGateProperty(t *testing.T) {
	testGateProperty(t, invoke)
}

// Run the same edits, output checks and inlining assertions against an
// explicitly selected bootstrap stage. Resolve paths before inProject
// switches into each temporary project.
func TestSelfhostGateProperty(t *testing.T) {
	bin := os.Getenv("KERN_FRONT")
	if bin == "" {
		t.Skip("set KERN_FRONT to test a self-hosted compiler")
	}
	bin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	testGateProperty(t, func(t *testing.T, stdin string, args ...string) (int, string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Env = append(os.Environ(), "KERN_ROOT="+filepath.Dir(testsRoot), "KERN_ALLOC_REPORT=0")
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
			t.Fatal(err)
		}
		return cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()
	})
}

func testGateProperty(t *testing.T, invoke gateInvoke) {
	variants := map[string]string{
		"PA": strings.Replace(propProgram, "    // CALLS\n", propKeep, 1),
		"PB": strings.Replace(propProgram, "    // CALLS\n", "", 1),
	}
	for _, vname := range []string{"PA", "PB"} {
		base := variants[vname]
		for _, level := range []string{"debug", "release"} {
			inProject(t, map[string]string{"kern.mod": `{"entry": "t.kern"}`, "t.kern": base})
			status, baseOut, stderr := invoke(t, "", "run", "--opt="+level, "t.kern")
			if status != 0 {
				t.Fatalf("base program: exit %d: %s%s", status, baseOut, stderr)
			}
			args := []string{"gate", "--update", "--opt=" + level}
			for _, r := range propRoots {
				args = append(args, "--root="+r)
			}
			if code, out, _ := invoke(t, "", args...); code != 0 {
				t.Fatalf("%s %s: the baseline: exit %d\n%s", vname, level, code, out)
			}
			baseCounts := propCounts(t, invoke, level)
			// what the rows rely on, so that a change to the program
			// that removes a row's ground fails here
			if got, want := baseCounts["t.hot"], (diag.ReachCounts{Allocations: 3, BoundsChecks: 1, IndirectCalls: 3}); got != want {
				t.Fatalf("%s %s: t.hot is %+v, want %+v", vname, level, got, want)
			}
			if got := baseCounts["t.plain"]; got != (diag.ReachCounts{}) {
				t.Fatalf("%s %s: t.plain is %+v, want nothing", vname, level, got)
			}
			if got, want := baseCounts["t.sys"], (diag.ReachCounts{Allocations: 1, Copies: 1, UnsafeOps: 2}); got != want {
				t.Fatalf("%s %s: t.sys is %+v, want %+v", vname, level, got, want)
			}
			for _, row := range propRows() {
				row := row
				t.Run(vname+"/"+level+"/"+row.name, func(t *testing.T) {
					src := base
					for _, e := range row.edit {
						if strings.Count(src, e[0]) != 1 {
							t.Fatalf("%s: %q occurs %d times in the program", row.name, e[0], strings.Count(src, e[0]))
						}
						src = strings.Replace(src, e[0], e[1], 1)
					}
					if err := os.WriteFile("t.kern", []byte(src), 0o644); err != nil {
						t.Fatal(err)
					}
					what := vname + " " + level + ": " + row.name
					code, out, _ := invoke(t, "", "gate")
					resp := response(t, out)
					got := map[string][]string{}
					sawText := false
					for _, d := range resp.Diagnostics {
						m := propMessage.FindStringSubmatch(d.Message)
						if d.Code != "GATE_REGRESSION" || m == nil || propNouns[m[2]] == "" {
							t.Errorf("%s: %s: %s", what, d.Code, d.Message)
							continue
						}
						got[m[1]] = append(got[m[1]], propNouns[m[2]])
						sawText = sawText || strings.Contains(d.Message, "`"+row.text+"`")
					}
					for _, cs := range got {
						sort.Strings(cs)
					}
					want := map[string][]string{}
					for root, cs := range row.rise {
						want[root] = append([]string(nil), cs...)
						sort.Strings(want[root])
					}
					gs, _ := json.Marshal(got)
					ws, _ := json.Marshal(want)
					if string(gs) != string(ws) {
						t.Errorf("%s: reported %s, want %s", what, gs, ws)
					}
					if (code == 0) != (len(row.rise) == 0) {
						t.Errorf("%s: exit %d", what, code)
					}
					if len(row.rise) > 0 && !sawText {
						t.Errorf("%s: no message names `%s`:\n%s", what, row.text, out)
					}
					// the counts, whatever the gate said
					counts := propCounts(t, invoke, level)
					for _, root := range propRoots {
						wantCounts := baseCounts[root]
						for class, d := range row.delta[root] {
							wantCounts.Set(class, wantCounts.Count(class)+d)
						}
						if counts[root] != wantCounts {
							t.Errorf("%s: %s is %+v, want %+v", what, root, counts[root], wantCounts)
						}
					}
					// t.cold stays outside every reach
					if _, out, _ := invoke(t, "", "show-reach", "--root=t.hot", "--root=t.plain", "--root=t.sys", "t.kern"); strings.Contains(out, `"t.cold"`) {
						t.Errorf("%s: t.cold is in a reach", what)
					}
					if row.same || row.delta["t.hot"][diag.ClassBoundsChecks] > 0 {
						exit, ran, stderr := invoke(t, "", "run", "--opt="+level, "t.kern")
						if exit != 0 {
							t.Errorf("%s: edited program exited %d: %s%s", what, exit, ran, stderr)
						} else if row.same && ran != baseOut {
							t.Errorf("%s: the program prints %q, the base %q", what, ran, baseOut)
						}
					}
					if level == "release" {
						kept := keptAtRelease(t, invoke)
						root := "t.hot"
						if _, plain := row.rise["t.plain"]; plain {
							root = "t.plain"
						}
						if !kept["t.main"] {
							t.Errorf("%s: release does not keep t.main", what)
						}
						switch vname {
						case "PA":
							// the root is kept, and an edited plain helper is
							// inlined into it
							if !kept[root] {
								t.Errorf("%s: release does not keep %s: the row no longer shows a helper inlined into a kept root", what, root)
							}
							if row.inlined != "" && kept[row.inlined] {
								t.Errorf("%s: release keeps %s: the row no longer shows an inlined helper", what, row.inlined)
							}
						case "PB":
							// the root is inlined into its only caller
							if kept[root] {
								t.Errorf("%s: release keeps %s: the row no longer shows a root inlined into its caller", what, root)
							}
						}
					}
				})
			}
		}
	}
}
