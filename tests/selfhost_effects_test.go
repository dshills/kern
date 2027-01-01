package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
)

func effectReport(t *testing.T, bin, dir string, args ...string) diag.ShowEffectsResult {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, append([]string{"show-effects"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_ALLOC_REPORT=0")
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %.500s", err, data)
	}
	var r struct {
		Version     string `json:"schema_version"`
		OK          bool
		Result      diag.ShowEffectsResult
		Diagnostics []diag.Diagnostic
	}
	if err := json.Unmarshal(data, &r); err != nil || !r.OK || r.Version != diag.SchemaVersion || r.Diagnostics == nil || len(r.Diagnostics) != 0 || r.Result.Functions == nil {
		t.Fatalf("bad effects response: %v %.500s", err, data)
	}
	prev := ""
	for _, f := range r.Result.Functions {
		if f.Name <= prev || f.TrapKinds == nil {
			t.Fatalf("missing kinds or unsorted function %q after %q", f.Name, prev)
		}
		prev = f.Name
	}
	return r.Result
}

func TestSelfhostEffects(t *testing.T) {
	bin := frontBinary(t)
	dir := t.TempDir()
	write := func(file, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("kern.mod", `{"entry":"app.kern","target":"from-manifest"}`)
	write("app_test.kern", "module app\nfunc test_broken() { missing() }\n")
	write("app.kern", `module app
extern "C" func outside()
func recursive(n: u64) { if n == 0u64 { return }; again(n - 1u64) }
func again(n: u64) { recursive(n); trap_kind(vacant) }
func through(f: func()) { f() }
contract { requires "linked by the host" }
func foreign() { unsafe { outside() } }
func mixed(f: func()) { foreign(); through(f) }
struct Token { id: u64 }
impl Token { destructor(edit self) { m := Mutex.new(1u64) } }
union Wrapper { Item(value: Token); Empty }
func cleanup(x: own [2]Wrapper) {}
struct Cell { tag: u64; item: Token }
impl Cell { destructor(edit self) { trap_kind(vacant) } }
union E { Bad }
func partial(c: out Cell) -> Result[(), E] { c.item = Token { id: 2u64 }; return Err(Bad) }
func complete(c: out Cell) -> Result[(), E] { c.item = Token { id: 2u64 }; c.tag = 4u64; return Err(Bad) }
func success(c: out Cell) -> Result[(), E] { c.item = Token { id: 2u64 }; c.tag = 4u64; return Ok(()) }
func either(t: out Token, b: bool) { if b { t = Token { id: 1u64 } } else { t = Token { id: 2u64 } } }
func overwrite(t: out Token, b: bool) { if b { t = Token { id: 1u64 } }; t = Token { id: 2u64 } }
struct Holder { n: u64 }
func done(h: view[Holder]) { trap_kind(generation) }
impl Holder { func borrow(view self) -> view[u64] release done { return self.n } }
func use(h: view[Holder]) -> u64 { with x := h.borrow() { return x } }
func stack_only() { trap_kind(stack) }
func byte_load(b: view[]u8, i: usize) -> u8 { return load_le[u8](b, i) }
func byte_store(b: edit[]u8, i: usize) { store_be[i8](b, i, 1i8) }
func wide_store(b: edit[]u8, i: usize) { store_le[u16](b, i, 1u16) }
func safe_shift(a: u64) -> u64 { return a >> 63u32 }
func bad_shift(a: u8) -> u8 { return a >> 8u32 }
func round_int(a: i64) -> f32 { return f32(a) }
func unit(a: u64) -> f64 { return f64(a >> 11u32) }
func dynamic_shift(a: u64, n: u32) -> f64 { return f64(a >> n) }
func from_float(a: f64) -> u64 { return u64(a) }
func pure(x: f64) -> f64 { return -x }
func choose(x: u8) -> u64 { return u64(x) }
func main() { print_u64(choose(1u8)) }
`)
	if r := effectReport(t, bin, dir); r.Target != "from-manifest" {
		t.Fatalf("manifest target: %q", r.Target)
	}
	target := "test-target"
	r := effectReport(t, bin, dir, "--target="+target)
	if r.Target != target {
		t.Fatal(r.Target)
	}
	got := map[string]diag.FunctionEffects{}
	for _, f := range r.Functions {
		got[f.Name] = f
	}
	for name, want := range map[string]string{
		"app.partial": "oom", "app.complete": "vacant oom", "app.success": "", "app.either": "", "app.overwrite": "oom",
		"app.stack_only": "", "app.byte_load": "bounds", "app.byte_store": "bounds", "app.wide_store": "bounds overflow",
		"app.safe_shift":    "",
		"app.bad_shift":     "shift",
		"app.round_int":     "",
		"app.unit":          "",
		"app.dynamic_shift": "shift",
		"app.from_float":    "conversion",
		"app.recursive":     "overflow vacant", "app.again": "overflow vacant", "app.cleanup": "oom", "app.use": "generation", "app.pure": "", "app.main": "conversion"} {
		f, ok := got[name]
		if !ok || strings.Join(f.TrapKinds, " ") != want || f.Traps != (want != "") || f.Label != diag.LabelProven || f.Allocates != strings.Contains(want, "oom") {
			t.Errorf("%s: %+v", name, f)
		}
	}
	if _, ok := got["app.outside"]; ok {
		t.Error("foreign declaration listed as a definition")
	}
	for name, label := range map[string]diag.Label{"app.foreign": diag.LabelAssumedUnsafe, "app.through": diag.LabelUnknown, "app.mixed": diag.LabelUnknown} {
		f := got[name]
		if f.Label != label || !f.Allocates || !f.Traps || !f.Spawns || !f.Unsafe || strings.Join(f.TrapKinds, " ") != "bounds overflow div_zero shift conversion generation vacant identity disjoint oom explicit unreachable" {
			t.Errorf("%s: %+v", name, f)
		}
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	release := effectReport(t, bin, dir, "--opt=release", "app.kern")
	if release.Target != native.HostTriple() {
		t.Fatal(release.Target)
	}
	for _, f := range release.Functions {
		if f.Name == "app.main" && strings.Join(f.TrapKinds, " ") == "conversion" {
			return
		}
	}
	t.Fatal("lost conversion after inlining")
}

// Debug inventories must be identical. In release the inliners choose
// different callees, so compare the complete effect of each shared name
// and require the executable entry point to survive on both sides.
func TestSelfhostEffectsCorpus(t *testing.T) {
	bin := frontBinary(t)
	projects := []string{"../selfhost"}
	manifests, err := filepath.Glob("../examples/*/kern.mod")
	if err != nil {
		t.Fatal(err)
	}
	for _, manifest := range manifests {
		projects = append(projects, filepath.Dir(manifest))
	}
	for _, path := range fixtures(t) {
		if strings.HasPrefix(path, "run/") || strings.HasPrefix(path, "ffi/") {
			projects = append(projects, path)
		}
	}
	for _, mode := range []string{"debug", "release"} {
		common, exact, kernCount, goCount := 0, 0, 0, 0
		for _, path := range projects {
			t.Run(mode+"/"+path, func(t *testing.T) {
				dir, files := selfhostFixtureFiles(t, path)
				if strings.HasPrefix(path, "../") {
					files = nil // Exercise manifest discovery for the compiler and examples.
				}
				pr := project.Load(dir, files)
				if len(pr.Diags) > 0 {
					t.Fatal(pr.Diags)
				}
				prog := resolve.ResolveFor(pr.Files, mode == "release")
				if len(prog.Diags) > 0 {
					t.Fatal(prog.Diags)
				}
				if ds := check.Check(prog); len(ds) > 0 {
					t.Fatal(ds)
				}
				mod, ds := lower.Lower(prog)
				if len(ds) > 0 {
					t.Fatal(ds)
				}
				if err := opt.Run(mod, opt.OptionsFor(mode)); err != nil {
					t.Fatal(err)
				}
				want := analysis.Effects(mod, native.HostTriple())
				got := effectReport(t, bin, dir, append([]string{"--opt=" + mode}, files...)...)
				if got.Target != want.Target {
					t.Fatalf("target %q want %q", got.Target, want.Target)
				}
				kernCount += len(got.Functions)
				goCount += len(want.Functions)
				byName := map[string]diag.FunctionEffects{}
				for _, f := range got.Functions {
					byName[f.Name] = f
				}
				if reflect.DeepEqual(got, want) {
					exact++
				}
				for _, f := range want.Functions {
					actual, ok := byName[f.Name]
					if !ok {
						if mode == "debug" || f.Name == prog.Main.Name+".main" {
							t.Errorf("missing %s", f.Name)
						}
						continue
					}
					common++
					if !reflect.DeepEqual(actual, f) {
						t.Errorf("got %+v, want %+v", actual, f)
					}
					delete(byName, f.Name)
				}
				if mode == "debug" && len(byName) > 0 {
					for name := range byName {
						t.Errorf("extra %s", name)
					}
				}
			})
		}
		t.Logf("%s: %d projects, %d full matches, %d shared functions (%d Kern, %d Go)", mode, len(projects), exact, common, kernCount, goCount)
	}
}
