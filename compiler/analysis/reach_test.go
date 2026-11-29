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
