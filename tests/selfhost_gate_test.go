package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/diag"
)

const gateFile = "kern.gate.json"

const gateSource = `module app
extern "C" func getpid() -> i32
struct Pair { a: u64; b: u64 }
func apply(f: closure(u64) -> u64, x: u64) -> u64 { return f(x) }
func idle() -> u64 { return 0u64 }
func pick(xs: view[]u64, i: usize) -> u64 { return xs[i] }
contract { requires "the C library is linked" }
budget { allocations 0 }
func hot(xs: view[]u64, i: usize, v: edit[Vec[u64]], p: view[Pair]) -> u64 {
    v.push(9u64)
    v.push(2u64)
    v.push(2u64)
    n := xs[i]
    // EDIT
    return n
}
func main() {
    // Keep hot visible for both inliners while allowing pick to disappear.
    keep := hot
    v := Vec[u64].new()
    xs := [1u64, 2u64]
    p := Pair { a: 1u64, b: 2u64 }
    print_u64(hot(xs, 0usize, v, p) + idle())
    print_u64(pick(xs, 0usize))
}
`

func gateProject(t *testing.T) (string, func(string, string)) {
	t.Helper()
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern","opt":"release"}`)
	write("app.kern", gateSource)
	// Gate ignores test files and declared budgets.
	write("app_test.kern", "module app\nfunc test_bad() { missing() }\n")
	return dir, write
}

func referenceGate(t *testing.T, dir, mode string, names ...string) analysis.Baseline {
	t.Helper()
	_, report := referenceReach(t, dir, "app.kern", mode, names)
	b := analysis.Baseline{Opt: mode}
	for _, r := range report.Roots {
		b.Roots = append(b.Roots, analysis.BaselineRootOf(r.Name, r.Entries))
	}
	return b
}

func checkGateFile(t *testing.T, dir string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, gateFile))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("baseline: %v\ngot %s\nwant %s", err, got, want)
	}
}

func TestSelfhostGateUpdate(t *testing.T) {
	dir, write := gateProject(t)
	check := func(current, base analysis.Baseline, args ...string) {
		t.Helper()
		roots := []any{}
		for i, r := range current.Roots {
			roots = append(roots, map[string]any{"name": r.Name, "label": r.Label, "counts": r.Counts, "baseline_counts": base.Roots[i].Counts})
		}
		want := map[string]any{"baseline": gateFile, "opt": current.Opt, "roots": roots}
		compareSiteReport(t, dir, nil, diag.SchemaVersion, want, append([]string{"gate"}, args...)...)
		checkGateFile(t, dir, base.Marshal())
	}
	// A new gate defaults to debug even on a release project. Its result
	// follows flag order, while the file sorts roots and keeps duplicate sites.
	first := referenceGate(t, dir, "debug", "app.idle", "app.hot")
	check(first, first, "--update", "--root=app.idle", "--root=app.hot", "--root=app.idle")
	sorted := referenceGate(t, dir, "debug", "app.hot", "app.idle")
	check(sorted, sorted)
	check(sorted, sorted, "--update")
	const lines = "root `app.hot`: proven; allocations 3, bounds_checks 1, copies 0, unsafe_ops 0, foreign_calls 0, indirect_calls 0\n" +
		"root `app.idle`: proven; allocations 0, bounds_checks 0, copies 0, unsafe_ops 0, foreign_calls 0, indirect_calls 0\n"
	for _, args := range [][]string{{"gate", "--human"}, {"gate", "--update", "--human"}} {
		if out := sourceCommand(t, dir, nil, 0, args...); string(out) != lines {
			t.Fatalf("%v: %s", args, out)
		}
	}
	checkGateFile(t, dir, sorted.Marshal())
	release := referenceGate(t, dir, "release", "app.hot", "app.idle")
	check(release, release, "--update", "--opt=release")
	pick := referenceGate(t, dir, "release", "app.pick")
	if pick.Roots[0].Counts.BoundsChecks != 0 || referenceGate(t, dir, "debug", "app.pick").Roots[0].Counts.BoundsChecks != 1 {
		t.Fatal("pick must distinguish release from debug")
	}
	check(pick, pick, "--update", "--root=app.pick")
	check(pick, pick)
	hot := referenceGate(t, dir, "release", "app.hot")
	check(hot, hot, "--update", "--root=app.hot")
	write("app.kern", strings.Replace(gateSource, "    v.push(9u64)\n", "", 1))
	check(referenceGate(t, dir, "release", "app.hot"), hot, "--baseline="+gateFile, "app.kern")
}

func TestSelfhostGateRegressions(t *testing.T) {
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			dir, write := gateProject(t)
			names := []string{"app.hot", "app.main"}
			base := referenceGate(t, dir, mode, names...)
			write(gateFile, string(base.Marshal()))
			// Identical occurrences pair one-for-one with the baseline.
			// All new sites remain related even after the message clips at ten.
			edit := strings.Repeat("v.push(2u64)\n    ", 12) + `q := p
    n = n + q.b + xs[len(xs)]
    unsafe { n = n + u64(ptr_addr(ptr_null[u64]())) + u64(getpid()) }
    n = n + apply(|y| y + 2u64, n)`
			src := strings.Replace(gateSource, "// EDIT", edit, 1)
			write("app.kern", src)
			_, current := referenceReach(t, dir, "app.kern", mode, names)
			var ds []diag.Diagnostic
			var lines strings.Builder
			for i, r := range current.Roots {
				regs := analysis.CompareRoot(base.Roots[i], r.Entries)
				if len(regs) != len(diag.ReachClasses) {
					t.Fatalf("%s should regress in all six classes: %+v", r.Name, regs)
				}
				for _, reg := range regs {
					d := reg.Diagnostic(map[string][]byte{"app.kern": []byte(src)})
					ds = append(ds, d)
					lines.WriteString(diag.Render(d) + "\n")
				}
			}
			if len(ds[0].Related) != 11 || !strings.Contains(ds[0].Message, ", and 2 more") {
				t.Fatalf("unexpected repeated-site case: %+v", ds[0])
			}
			var want bytes.Buffer
			if err := diag.Write(&want, diag.Response{Diagnostics: ds}); err != nil {
				t.Fatal(err)
			}
			if got := sourceCommand(t, dir, nil, 2, "gate"); !bytes.Equal(got, want.Bytes()) {
				t.Fatalf("got %s\nwant %s", got, want.Bytes())
			}
			if got := sourceCommand(t, dir, nil, 2, "gate", "--human"); string(got) != lines.String() {
				t.Fatalf("got %s\nwant %s", got, lines.String())
			}
			checkGateFile(t, dir, base.Marshal())
		})
	}
}

func TestSelfhostGateInvalidBaseline(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", gateSource)
	base := referenceGate(t, dir, "debug", "app.hot", "app.idle")
	good := string(base.Marshal())
	change := func(old, new string) string {
		t.Helper()
		if !strings.Contains(good, old) {
			t.Fatalf("missing %q in baseline", old)
		}
		return strings.Replace(good, old, new, 1)
	}
	for _, tc := range []struct{ name, body string }{
		{"array", "[]"},
		{"duplicate before missing", strings.Replace(change(`"opt": "debug",`, ""), `"text": "v.push(9u64)"`, `"text": "v.push(9u64)", "text": "x"`, 1)},
		{"missing before extra", change(`"bounds_checks": 1`, `"traps": 1`)},
		{"extra before wrong type", change(`"gate_version": 1`, `"gate_version": false, "note": 0`)},
		{"wrong type", change(`"gate_version": 1`, `"gate_version": "1"`)},
		{"fractional count", change(`"copies": 0`, `"copies": 0.0`)},
		{"huge count", change(`"copies": 0`, `"copies": 9223372036854775808`)},
		{"version", change(`"gate_version": 1`, `"gate_version": 2`)},
		{"level", change(`"opt": "debug"`, `"opt": "fast"`)},
		{"class", change(`"class": "allocations"`, `"class": "traps"`)},
		{"duplicate root", change(`"name": "app.idle"`, `"name": "app.hot"`)},
		{"root order", change(`"name": "app.idle"`, `"name": "a.first"`)},
		{"entry order", change(`"text": "v.push(2u64)"`, `"text": "z"`)},
		{"count", change(`"copies": 0`, `"copies": 1`)},
		{"label", change(`"label": "proven"`, `"label": "unknown"`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(gateFile, tc.body)
			_, fault := analysis.ParseBaseline([]byte(tc.body))
			if fault == "" {
				t.Fatal("bad fixture: expected a baseline fault")
			}
			ds := run(2, nil, "gate")
			if len(ds) != 1 || ds[0].Code != "GATE_BASELINE_INVALID" || ds[0].File != gateFile || ds[0].Span != (diag.Span{}) || ds[0].Message != gateFile+" is not a baseline: "+fault {
				t.Fatalf("want %q, got %+v", fault, ds)
			}
			checkGateFile(t, dir, []byte(tc.body))
		})
	}
}

func TestSelfhostGateFailures(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	reject := func(code diag.Code, file string, args ...string) {
		t.Helper()
		ds := run(2, nil, append([]string{"gate"}, args...)...)
		if len(ds) != 1 || ds[0].Code != code || ds[0].File != file {
			t.Fatalf("%v: want %s at %s, got %+v", args, code, file, ds)
		}
		if strings.HasPrefix(string(code), "GATE_BASELINE_") && (ds[0].Span != (diag.Span{}) || !strings.Contains(ds[0].Message, file)) {
			t.Fatalf("invalid baseline location: %+v", ds[0])
		}
	}
	write("app.kern", gateSource)
	reject("CLI_INVALID_FLAGS", "", "app.kern")
	reject("CLI_INVALID_FLAGS", "", "--update", "--root=app.hot", "app.kern")
	var result map[string]any
	run(0, &result, "gate", "--baseline=custom.json", "--update", "--root=app.hot", "app.kern")
	run(0, &result, "gate", "--baseline=custom.json", "app.kern")
	if result["baseline"] != "custom.json" {
		t.Fatalf("explicit baseline: %v", result)
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	reject("API_FILE_NOT_FOUND", gateFile)
	reject("CLI_INVALID_FLAGS", "", "--update")
	reject("CLI_INVALID_FLAGS", "", "--root=app.hot")
	reject("CLI_INVALID_FLAGS", "", "--opt=release")
	reject("CLI_INVALID_FLAGS", "", "--update", "--opt=fast")
	if _, err := os.Stat(filepath.Join(dir, gateFile)); !os.IsNotExist(err) {
		t.Fatalf("refused command created a baseline: %v", err)
	}
	write(gateFile, "{")
	for _, args := range [][]string{{}, {"--update"}, {"--update", "--root=app.hot"}, {"--update", "--opt=debug"}} {
		reject("GATE_BASELINE_INVALID", gateFile, args...)
		checkGateFile(t, dir, []byte("{"))
	}
	write("app.kern", "module app\nfunc main() -> i32 { return false }\n")
	reject("TYPE_MISMATCH", "app.kern")
	reject("TYPE_MISMATCH", "app.kern", "--update", "--root=app.hot", "--opt=debug")
	checkGateFile(t, dir, []byte("{"))
	write("app.kern", gateSource)
	// Both supplied flags allow replacement without reading the broken file.
	run(0, &result, "gate", "--update", "--opt=debug", "--root=app.hot")
	good := referenceGate(t, dir, "debug", "app.hot")
	checkGateFile(t, dir, good.Marshal())
	reject("GATE_ROOT_INVALID", "app.kern", "--update", "--root=app.hot", "--root=app.missing")
	write("app.kern", strings.ReplaceAll(gateSource, "hot", "renamed"))
	reject("GATE_ROOT_INVALID", "app.kern")
	write("app.kern", gateSource)
	// A directory as the destination forces rename to fail after the sibling
	// temporary file has been written. The failed command must clean it up.
	if err := os.Mkdir(filepath.Join(dir, "blocked"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"blocked", "app.kern/bad.json"} {
		reject("GATE_BASELINE_UNWRITABLE", path, "--baseline="+path, "--update", "--root=app.hot", "--opt=release")
	}
	checkGateFile(t, dir, good.Marshal())
	if files, err := os.ReadDir(dir); err != nil || len(files) != 5 {
		t.Fatalf("unexpected files after failure: %v %v", files, err)
	}
}

// Related spans carry no filename. Another file's new sites must appear
// in the message without being attributed to the first file.
func TestSelfhostGateImportedSites(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	const app = `module app
import "lib"
func hot(v: edit[Vec[u64]]) {
    lib.Fill(v)
    // EDIT
}
func main() { v := Vec[u64].new(); hot(v) }
`
	write("app.kern", app)
	write("lib/lib.kern", "module lib\nfunc Fill(v: edit[Vec[u64]]) { v.push(1u64) }\n")
	base := referenceGate(t, dir, "debug", "app.hot")
	write(gateFile, string(base.Marshal()))
	write("app.kern", strings.Replace(app, "// EDIT", "v.push(2u64)\n    v.push(3u64)", 1))
	write("lib/lib.kern", "module lib\nfunc Fill(v: edit[Vec[u64]]) {\n    v.push(1u64)\n    v.push(4u64)\n}\n")
	ds := run(2, nil, "gate")
	const msg = "root `app.hot` has 4 allocation sites, baseline 1: app.hot 5:5 `v.push(2u64)`, app.hot 6:5 `v.push(3u64)`, lib.Fill 4:5 `v.push(4u64)`"
	if len(ds) != 1 || ds[0].Code != "GATE_REGRESSION" || ds[0].File != "app.kern" || len(ds[0].Related) != 1 || ds[0].Message != msg {
		t.Fatalf("cross-file diagnostic: %+v", ds)
	}
}

func TestSelfhostGatePaths(t *testing.T) {
	dir, write := gateProject(t)
	child := filepath.Join(dir, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	// The default path is relative to the invocation, even below the manifest.
	body := sourceCommand(t, child, []byte("not a request"), 0, "gate", "--update", "--root=app.hot")
	if !bytes.Contains(body, []byte(`"baseline":"../kern.gate.json"`)) {
		t.Fatalf("wrong baseline path: %s", body)
	}
	want := referenceGate(t, dir, "debug", "app.hot")
	checkGateFile(t, dir, want.Marshal())
	write("app.kern", strings.Replace(gateSource, "// EDIT", "v.push(4u64)", 1))
	if got := sourceCommand(t, child, nil, 2, "gate", "--human"); !bytes.HasPrefix(got, []byte("../app.kern:")) {
		t.Fatalf("expected parent source path: %s", got)
	}
	// An explicit update can replace a damaged baseline, but never its own input.
	for _, path := range []string{"./app.kern", "kern.mod"} {
		file := filepath.Join(dir, path)
		before, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		out := sourceCommand(t, dir, nil, 2, "gate", "--update", "--root=app.hot", "--opt=debug", "--baseline="+path)
		after, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(before, after) || !bytes.Contains(out, []byte("CLI_INVALID_FLAGS")) {
			t.Fatalf("input collision %s: %s, %v", path, out, err)
		}
	}
}

// Verify both release shapes directly on this compiler. The large Go
// property fixture includes a scalar loop which Kern keeps out of line.
func TestSelfhostGateInlinedSites(t *testing.T) {
	for _, keep := range []bool{true, false} {
		_, write, run := selfhostJSONProject(t)
		write("kern.mod", `{"entry":"app.kern"}`)
		src := `module app
func leaf(v: edit[Vec[u64]]) { v.push(1u64) }
func hot(v: edit[Vec[u64]]) { leaf(v) }
func main() {
    // retain
    v := Vec[u64].new()
    hot(v)
}
`
		if keep {
			src = strings.Replace(src, "// retain", "keep := hot", 1)
		}
		write("app.kern", src)
		var result map[string]any
		run(0, &result, "gate", "--update", "--opt=release", "--root=app.hot")
		write("app.kern", strings.Replace(src, "v.push(1u64)", "v.push(1u64); v.push(2u64)", 1))
		var effects diag.ShowEffectsResult
		run(0, &effects, "show-effects", "--opt=release")
		kept := map[string]bool{}
		for _, fn := range effects.Functions {
			kept[fn.Name] = true
		}
		if !kept["app.main"] || kept["app.hot"] != keep || kept["app.leaf"] {
			t.Fatalf("keep root %v: unexpected release bodies %v", keep, kept)
		}
		ds := run(2, nil, "gate")
		if len(ds) != 1 || ds[0].Code != "GATE_REGRESSION" || !strings.Contains(ds[0].Message, "app.leaf 2:") || !strings.Contains(ds[0].Message, "v.push(2u64)") {
			t.Fatalf("keep root %v: %+v", keep, ds)
		}
	}
}
