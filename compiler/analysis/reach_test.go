package analysis_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/diag"
)

// reachCase is one program under testdata/reach and what its header
// comments say of it (specs/cost-gate/SPEC.md R3, R2):
//
//	// root NAME = FUNCTION...        the root's `functions`
//	// member NAME : IRNAME...        functions of the plain module in its reach
//	// nonmember NAME : NAME...       not in its reach, nor among its `functions`
//	// fault NAME : none|library|ambiguous|nobody|intest|notlive
type reachCase struct {
	name      string
	files     map[string]string
	roots     map[string][]string
	members   map[string][]string
	nonmember map[string][]string
	faults    map[string]analysis.RootFault
}

var faultNames = map[string]analysis.RootFault{
	"none": analysis.RootNone, "library": analysis.RootLibrary, "ambiguous": analysis.RootAmbiguous,
	"nobody": analysis.RootNoBody, "intest": analysis.RootInTest, "notlive": analysis.RootNotLive,
}

// reachCases loads every program of testdata/reach: a .kern file alone,
// or a directory of them (its files named relative to it, so that a
// subdirectory is a module).
func reachCases(t *testing.T) []reachCase {
	t.Helper()
	root := filepath.Join("testdata", "reach")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var out []reachCase
	for _, e := range entries {
		c := reachCase{name: strings.TrimSuffix(e.Name(), ".kern"), files: map[string]string{}, roots: map[string][]string{}, members: map[string][]string{}, nonmember: map[string][]string{}, faults: map[string]analysis.RootFault{}}
		if e.IsDir() {
			dir := filepath.Join(root, e.Name())
			err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(p, ".kern") {
					return err
				}
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				rel, err := filepath.Rel(dir, p)
				if err != nil {
					return err
				}
				c.files[filepath.ToSlash(rel)] = string(b)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		} else if strings.HasSuffix(e.Name(), ".kern") {
			b, err := os.ReadFile(filepath.Join(root, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			c.files[e.Name()] = string(b)
		} else {
			continue
		}
		for _, src := range c.files {
			for _, line := range strings.Split(src, "\n") {
				f := strings.Fields(line)
				if len(f) < 4 || f[0] != "//" {
					continue
				}
				switch {
				case f[1] == "root" && f[3] == "=":
					if len(f) < 5 {
						t.Fatalf("%s: root %s names no function", c.name, f[2])
					}
					c.roots[f[2]] = f[4:]
					sort.Strings(c.roots[f[2]])
				case f[1] == "member" && f[3] == ":":
					c.members[f[2]] = f[4:]
				case f[1] == "nonmember" && f[3] == ":":
					c.nonmember[f[2]] = f[4:]
				case f[1] == "fault" && f[3] == ":" && len(f) == 5:
					fault, ok := faultNames[f[4]]
					if !ok {
						t.Fatalf("%s: unknown fault %q", c.name, f[4])
					}
					c.faults[f[2]] = fault
				}
			}
		}
		if len(c.roots)+len(c.faults) == 0 {
			t.Fatalf("%s: no root or fault line", c.name)
		}
		out = append(out, c)
	}
	if len(out) < 10 {
		t.Fatalf("%d programs under %s, want at least 10", len(out), root)
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// TestReach checks, for every program of testdata/reach, each root's
// functions, the members and non-members its header names, and each
// fault (R3, R2).
func TestReach(t *testing.T) {
	for _, c := range reachCases(t) {
		c := c
		t.Run(c.name, func(t *testing.T) {
			p := buildBudgeted(t, c.files, "debug")
			cs := analysis.NewCallStructure(p.prog, p.mod)
			for _, root := range sortedKeys(c.roots) {
				r, fault := cs.Reach(root)
				if fault != analysis.RootOK {
					t.Errorf("root %s: fault %d", root, fault)
					continue
				}
				if got, want := strings.Join(r.Functions, " "), strings.Join(c.roots[root], " "); got != want {
					t.Errorf("root %s: functions\n got %s\nwant %s", root, got, want)
				}
				members := map[string]bool{}
				for _, n := range analysis.MemberNames(r) {
					members[n] = true
				}
				for _, n := range c.members[root] {
					if !members[n] {
						t.Errorf("root %s: %s is not a member; members: %v", root, n, analysis.MemberNames(r))
					}
				}
				for _, n := range c.nonmember[root] {
					if members[n] {
						t.Errorf("root %s: %s is a member", root, n)
					}
				}
			}
			for _, name := range sortedKeys(c.faults) {
				if _, fault := cs.Reach(name); fault != c.faults[name] {
					t.Errorf("%s: fault %d, want %d", name, fault, c.faults[name])
				}
			}
		})
	}
}

// TestReachExtents checks §2.3 on the closure written outside the reach:
// the closure's expression is an extent, the declaration it is written in
// is not, and a location in each is told apart.
func TestReachExtents(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("testdata", "reach", "closure_outside.kern"))
	if err != nil {
		t.Fatal(err)
	}
	p := buildBudgeted(t, map[string]string{"closure_outside.kern": string(src)}, "debug")
	r, fault := analysis.NewCallStructure(p.prog, p.mod).Reach("co.hot")
	if fault != analysis.RootOK {
		t.Fatalf("fault %d", fault)
	}
	at := func(text string) diag.Loc {
		i := strings.Index(string(src), text)
		if i < 0 {
			t.Fatalf("no %q in the program", text)
		}
		return diag.Loc{File: "closure_outside.kern", Span: diag.Span{Start: i, End: i + len(text)}}
	}
	if fn, ok := r.Function(at("y * k")); !ok || fn != "co.maker" {
		t.Errorf("the closure's body: %q %v, want co.maker true", fn, ok)
	}
	if fn, ok := r.Function(at("k := 5u64")); ok {
		t.Errorf("a statement of maker outside its closure belongs to the reach, as %q", fn)
	}
	if fn, ok := r.Function(at("return f(x)")); !ok || fn != "co.apply" {
		t.Errorf("apply's body: %q %v, want co.apply true", fn, ok)
	}
	if fn, ok := r.Function(at("print_u64(maker(2u64))")); ok {
		t.Errorf("main's body belongs to the reach, as %q", fn)
	}
	if fn, ok := r.Function(diag.Loc{File: "other.kern", Span: diag.Span{Start: 200, End: 201}}); ok {
		t.Errorf("a location of another file belongs to the reach, as %q", fn)
	}
}

// TestReachDeclNames checks that a declaration's name, which the index
// computes from the source alone, is the name show-effects prints for
// the functions lowered from it, without a specialization suffix (§2.1).
func TestReachDeclNames(t *testing.T) {
	seen := 0
	for _, c := range reachCases(t) {
		p := buildBudgeted(t, c.files, "debug")
		cs := analysis.NewCallStructure(p.prog, p.mod)
		for _, f := range p.mod.Funcs {
			if f.Library || f.Intrinsic || f.Closure {
				continue
			}
			name, ok := cs.DeclName(f)
			if !ok {
				continue // a destructor the compiler made
			}
			base := f.Name
			if i := strings.Index(base, "["); i >= 0 && !strings.HasSuffix(base, ".destructor") {
				base = base[:i]
			}
			if name != base {
				t.Errorf("%s: %s is lowered from the declaration named %s", c.name, f.Name, name)
			}
			seen++
		}
	}
	if seen < 40 {
		t.Errorf("%d functions compared, want at least 40", seen)
	}
}

func TestReachDestructorInSeparateFile(t *testing.T) {
	const cleanup = `module app

impl V {
    destructor(edit self) { print_u64(self.x) }
}
`
	b := buildReach(t, map[string]string{
		"app.kern":     "module app\nstruct V nocopy { x: u64 }\nfunc main() { v := V { x: 1u64 } }\n",
		"cleanup.kern": cleanup,
	}, "debug")
	r, _ := b.entries(t, "app.main")
	if got := strings.Join(r.Functions, " "); got != "V.destructor app.main" {
		t.Errorf("functions %q, want V.destructor app.main", got)
	}
	start := strings.Index(cleanup, "print_u64")
	loc := diag.Loc{File: "cleanup.kern", Span: diag.Span{Start: start, End: start + 1}}
	if fn, ok := r.Function(loc); !ok || fn != "V.destructor" {
		t.Errorf("destructor body maps to %q, %v", fn, ok)
	}
}

// TestReachDeepDestructor drops a value whose destructor lies under 24
// structs of different declarations: no bound on a type's depth hides it
// (only an instantiation of one declaration that grows without end is
// cut, as the lowering cuts it).
func TestReachDeepDestructor(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("module deep\nstruct Tok nocopy { id: u64 }\nimpl Tok {\n    destructor(edit self) { print_u64(self.id); println() }\n}\n")
	sb.WriteString("struct L0 nocopy { t: Tok }\n")
	const levels = 24
	for i := 1; i < levels; i++ {
		fmt.Fprintf(&sb, "struct L%d nocopy { inner: L%d }\n", i, i-1)
	}
	sb.WriteString("func hot(n: u64) {\n    v := ")
	for i := levels - 1; i >= 1; i-- {
		fmt.Fprintf(&sb, "L%d { inner: ", i)
	}
	sb.WriteString("L0 { t: Tok { id: n } }")
	sb.WriteString(strings.Repeat(" }", levels-1))
	sb.WriteString("\n}\nfunc main() -> i32 {\n    hot(1u64)\n    return 0i32\n}\n")
	p := buildBudgeted(t, map[string]string{"deep.kern": sb.String()}, "debug")
	r, fault := analysis.NewCallStructure(p.prog, p.mod).Reach("deep.hot")
	if fault != analysis.RootOK {
		t.Fatalf("fault %d", fault)
	}
	if got := strings.Join(r.Functions, " "); got != "Tok.destructor deep.hot" {
		t.Errorf("functions %q, want %q", got, "Tok.destructor deep.hot")
	}
}

func TestReachAmbiguousRoot(t *testing.T) {
	if fault := analysis.AmbiguousRootFault(); fault != analysis.RootAmbiguous {
		t.Errorf("fault %d, want %d", fault, analysis.RootAmbiguous)
	}
}

// reachBuilt is a program built for the reach analysis at a level: the
// call structure of the debug build and the show module of the level.
type reachBuilt struct {
	cs   *analysis.CallStructure
	show budgetProgram
}

func buildReach(t *testing.T, files map[string]string, level string) reachBuilt {
	t.Helper()
	plain := buildBudgeted(t, files, "debug")
	show := plain
	if level != "debug" {
		show = buildBudgeted(t, files, level)
	}
	return reachBuilt{analysis.NewCallStructure(plain.prog, plain.mod), show}
}

func (b reachBuilt) entries(t *testing.T, root string) (*analysis.Reach, []diag.ReachEntry) {
	t.Helper()
	r, fault := b.cs.Reach(root)
	if fault != analysis.RootOK {
		t.Fatalf("root %s: fault %d", root, fault)
	}
	return r, b.cs.Entries(r, b.show.mod, "", b.show.srcs)
}

// assertAgrees is R4: for each root, the entries of the three counted
// classes are exactly the entries of the three show queries, at the same
// level, whose location belongs to the reach.
func assertAgrees(t *testing.T, name string, files map[string]string, roots []string) {
	t.Helper()
	for _, level := range []string{"debug", "release"} {
		b := buildReach(t, files, level)
		for _, root := range roots {
			r, es := b.entries(t, root)
			got := map[string]map[diag.Loc]bool{diag.ClassAllocations: {}, diag.ClassBoundsChecks: {}, diag.ClassCopies: {}}
			for _, e := range es {
				if set, counted := got[e.Class]; counted {
					if set[e.Loc] {
						t.Errorf("%s %s %s: %s entry at %v twice", name, level, root, e.Class, e.Loc)
					}
					set[e.Loc] = true
				}
			}
			want := map[string]map[diag.Loc]bool{diag.ClassAllocations: {}, diag.ClassBoundsChecks: {}, diag.ClassCopies: {}}
			in := func(class string, l diag.Loc) {
				if _, ok := r.Function(l); ok {
					want[class][l] = true
				}
			}
			for _, s := range analysis.Allocations(b.show.mod).Sites {
				in(diag.ClassAllocations, s.Loc)
			}
			for _, c := range analysis.BoundsChecks(b.show.mod).Checks {
				if c.Kind == diag.CheckBounds && c.Label == diag.LabelRuntimeChecked {
					in(diag.ClassBoundsChecks, c.Loc)
				}
			}
			for _, c := range analysis.Copies(b.show.mod, "").Copies {
				in(diag.ClassCopies, c.Loc)
			}
			for class := range want {
				if len(got[class]) != len(want[class]) {
					t.Errorf("%s %s %s: %d %s entries, the query has %d in the reach", name, level, root, len(got[class]), class, len(want[class]))
				}
				for l := range want[class] {
					if !got[class][l] {
						t.Errorf("%s %s %s: the %s entry at %v is missing", name, level, root, class, l)
					}
				}
			}
		}
	}
}

// TestReachAgreesWithQueries is R4 over every program of testdata/reach.
func TestReachAgreesWithQueries(t *testing.T) {
	for _, c := range reachCases(t) {
		if c.name == "intest" {
			continue // the commands load no test file; its root is in TestReach
		}
		assertAgrees(t, c.name, c.files, sortedKeys(c.roots))
	}
}

const reachCosts = `module rc
extern "C" func malloc(n: usize) -> RawPtr[u8]
extern "C" func getpid() -> i32
struct Page { id: u64; data: [8]u64 }
struct Pair { a: u64; b: u64 }
union E { Bad }
func fill(p: out Page) -> Result[(), E] {
    p.id = 3u64
    p.data = zero()
    return Ok(())
}
func boxed() -> Result[u64, E] {
    b := Box[Page].new_with(fill)?
    with g := b.get() {
        return Ok(g.id)
    }
}
func checked(xs: view[]u64, i: usize, v: edit[Vec[u64]]) -> u64 {
    v.push(1u64)
    return xs[i]
}
func copies(p: view[Pair]) -> u64 {
    q := p
    return q.a + q.b
}
contract { requires "p points at n values" }
func raw(p: RawPtr[u64], n: usize) -> u64 {
    unsafe {
        q := malloc(n)
        return ptr_load(ptr_offset(p, 0isize))
    }
}
contract { requires "the C library is linked" }
func value() -> i32 {
    var f: func() -> i32
    unsafe { f = getpid }
    return f()
}
func plain(x: u64) -> u64 { return x + 1u64 }
contract { requires "nothing: the raw path gets a null pointer and no values" }
func main() -> i32 {
    v := Vec[u64].new()
    xs := [1u64, 2u64]
    pr := Pair { a: 1u64, b: 2u64 }
    var r: u64
    unsafe { r = raw(ptr_null[u64](), 0usize) }
    match boxed() {
        Ok(n) => { r = r + n }
        Err(e) => { }
    }
    print_u64(checked(xs, 1usize, v) + copies(pr) + r + plain(1u64) + u64(value()))
    println()
    return 0i32
}
`

// TestReachEntries checks each class and the label on one program
// (§2.4, §2.5), at both levels.
func TestReachEntries(t *testing.T) {
	files := map[string]string{"rc.kern": reachCosts}
	type want struct {
		label  diag.Label
		counts diag.ReachCounts
		texts  []string // class:text of every entry, in order
	}
	wants := map[string]want{
		"rc.plain":   {diag.LabelProven, diag.ReachCounts{}, nil},
		"rc.checked": {diag.LabelProven, diag.ReachCounts{Allocations: 1, BoundsChecks: 1}, []string{"allocations:v.push(1u64)", "bounds_checks:xs[i]"}},
		"rc.copies":  {diag.LabelProven, diag.ReachCounts{Copies: 1}, []string{"copies:p"}},
		// the two pointer operations are one inside the other: two entries
		"rc.raw": {diag.LabelAssumedUnsafe, diag.ReachCounts{UnsafeOps: 2, ForeignCalls: 1}, []string{"unsafe_ops:ptr_load(ptr_offset(p, 0isize))", "unsafe_ops:ptr_offset(p, 0isize)", "foreign_calls:malloc(n)"}},
		// a foreign function taken as a value is an unsafe operation, and
		// the call through the value a call through a function value
		"rc.value": {diag.LabelUnknown, diag.ReachCounts{UnsafeOps: 1, IndirectCalls: 1}, []string{"unsafe_ops:getpid", "indirect_calls:f()"}},
		// a library function that runs an initializer, counted at the
		// user-level call; and its own allocation, likewise
		"rc.boxed": {diag.LabelUnknown, diag.ReachCounts{Allocations: 1, IndirectCalls: 1}, []string{"allocations:Box[Page].new_with(fill)", "indirect_calls:Box[Page].new_with(fill)"}},
	}
	for _, level := range []string{"debug", "release"} {
		b := buildReach(t, files, level)
		for _, root := range sortedKeys(wants) {
			w := wants[root]
			if level == "release" && root == "rc.checked" {
				// the first three classes are the level's: main calls
				// checked with a constant index into an array of two, and
				// the copy inlined there is proven
				w.counts.BoundsChecks = 0
				w.texts = []string{"allocations:v.push(1u64)"}
			}
			_, es := b.entries(t, root)
			counts := analysis.ReachCounts(es)
			if counts != w.counts || analysis.ReachLabel(counts) != w.label {
				t.Errorf("%s %s: %s with %+v, want %s with %+v", level, root, analysis.ReachLabel(counts), counts, w.label, w.counts)
			}
			var texts []string
			for _, e := range es {
				texts = append(texts, e.Class+":"+e.Text)
			}
			if strings.Join(texts, " | ") != strings.Join(w.texts, " | ") {
				t.Errorf("%s %s: entries\n got %v\nwant %v", level, root, texts, w.texts)
			}
		}
	}
	assertAgrees(t, "costs", files, sortedKeys(wants))
}

// TestReachUnsafeInImportedModule: an unsafe operation in a module the
// root's module imports is an entry, in that module's file.
func TestReachUnsafeInImportedModule(t *testing.T) {
	files := map[string]string{
		"app.kern":     "module app\nimport \"lib\"\nfunc hot() -> u64 { return lib.Peek() }\nfunc main() -> i32 {\n    print_u64(hot())\n    println()\n    return 0i32\n}\n",
		"lib/lib.kern": "module lib\ncontract { ensures \"the address of nothing\" }\nfunc Peek() -> u64 {\n    unsafe { return u64(ptr_addr(ptr_null[u64]())) }\n}\n",
	}
	b := buildReach(t, files, "debug")
	_, es := b.entries(t, "app.hot")
	if len(es) != 2 {
		t.Fatalf("%d entries, want 2: %+v", len(es), es)
	}
	for _, e := range es {
		if e.Class != diag.ClassUnsafeOps || e.Loc.File != "lib/lib.kern" || e.Function != "lib.Peek" || e.Label != diag.LabelAssumedUnsafe {
			t.Errorf("entry %+v", e)
		}
	}
}
