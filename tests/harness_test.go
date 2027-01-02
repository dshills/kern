// Package tests drives every fixture under tests/ through the checker and
// verifies the diagnostic registry's coverage rules (PLAN.md §0).
package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/edit"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// Phase is the current implementation phase; fixtures whose executable phase
// is later are check-only.
const Phase = 6

type header struct {
	phase     int
	stdin     bool
	input     []byte
	expect    string // accept | reject | trap | output
	code      string
	rule      string
	twin      string
	fix       string
	testHooks bool
	config    string // config: opt=debug|release — the fixture is valid in that configuration only
	noRecord  bool   // trap-record: none — a custom handler writes no default record
	trapFile  string // trap-file: the file the trap record must name (a suffix), for a multi-file fixture
	message   []byte // expect-message: a JSON string — the message expect_msg writes before the trap record, nil for none
	cfile     string // c: the C counterpart of an FFI fixture (native-only execution)
	native    bool   // native-only: true — the interpreter cannot execute it (inline assembly)
	env       string // env: freestanding — run under the freestanding emulation and build bare-metal
	tsan      string // tsan: clean | race — build natively with ThreadSanitizer and expect no report, or a report
	target    string // target: aarch64 | x86_64 — a freestanding fixture tied to one machine's devices
}

func parseHeader(t *testing.T, f *source.File) header {
	t.Helper()
	h, err := readHeader(f)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestTSanHeader(t *testing.T) {
	for _, val := range []string{"clean", "race", "claen", ""} {
		h, err := readHeader(&source.File{Name: "fixture.kern", Bytes: []byte("//! tsan: " + val + "\n")})
		valid := val == "clean" || val == "race"
		if (err == nil) != valid || (valid && h.tsan != val) {
			t.Errorf("tsan %q parsed as %q with error %v", val, h.tsan, err)
		}
	}
}

// readHeader is parseHeader for a caller that is not the fixture's test.
func readHeader(f *source.File) (header, error) {
	h := header{phase: -1}
	for _, line := range f.Headers() {
		key, val, _ := strings.Cut(line, ":")
		val = strings.TrimSpace(val)
		switch strings.TrimSpace(key) {
		case "stdin":
			if val != "true" {
				return h, fmt.Errorf("%s: expected stdin: true", f.Name)
			}
			h.stdin = true
		case "phase":
			n := 0
			for _, ch := range val {
				n = n*10 + int(ch-'0')
			}
			h.phase = n
		case "expect":
			parts := strings.Fields(val)
			if len(parts) == 0 {
				return h, fmt.Errorf("%s: empty expect", f.Name)
			}
			h.expect = parts[0]
			for _, p := range parts[1:] {
				if strings.HasPrefix(p, "rule=") {
					h.rule = strings.TrimPrefix(p, "rule=")
				} else {
					h.code = p
				}
			}
		case "twin":
			h.twin = val
		case "fix":
			h.fix = val
		case "test-hooks":
			h.testHooks = val == "true"
		case "config":
			h.config = val
		case "trap-record":
			h.noRecord = val == "none"
		case "trap-file":
			h.trapFile = val
		case "expect-message":
			// a JSON string, so that quotes, control bytes and an empty
			// message can be written. Declare the emitted bytes after
			// expect_msg applies its 4096-byte limit.
			if h.message != nil {
				return h, fmt.Errorf("%s: more than one expect-message", f.Name)
			}
			var msg *string
			if err := json.Unmarshal([]byte(val), &msg); err != nil || msg == nil || !utf8.ValidString(val) {
				return h, fmt.Errorf("%s: expect-message is not a JSON string: %s", f.Name, val)
			}
			h.message = []byte(*msg) // not nil when empty
		case "c":
			h.cfile = val
		case "native-only":
			h.native = val == "true"
		case "env":
			h.env = val
		case "tsan":
			if val != "clean" && val != "race" {
				return h, fmt.Errorf("%s: tsan must be clean or race, got %q", f.Name, val)
			}
			h.tsan = val
		case "target":
			h.target = val
		}
	}
	// refused where the message would not be checked
	if h.message != nil && (h.expect != "trap" || h.code != "explicit" || h.noRecord || h.cfile != "" || h.native || h.env == "freestanding" || h.tsan != "") {
		return h, fmt.Errorf("%s: expect-message requires a hosted differential fixture with expect: trap explicit and a trap record", f.Name)
	}
	return h, nil
}

// cutMessage removes the line expect_msg writes before the trap record
// from the start of a run's standard error, leaving the record to the
// checks every trap fixture has. The line must be exactly the one
// std/core.kern writes for the message the fixture declares. A fixture
// that declares none keeps its standard error whole.
func (h header) cutMessage(stderr []byte) ([]byte, error) {
	if h.message == nil {
		return stderr, nil
	}
	var line strings.Builder
	line.WriteString(`{"expect":{"message":"`)
	for _, b := range h.message {
		switch {
		case b == '"' || b == '\\':
			line.WriteByte('\\')
			line.WriteByte(b)
		case b < 0x20:
			fmt.Fprintf(&line, `\u%04x`, b)
		default:
			line.WriteByte(b)
		}
	}
	line.WriteString("\"}}\n")
	rest, ok := bytes.CutPrefix(stderr, []byte(line.String()))
	if !ok {
		return nil, fmt.Errorf("expected standard error to start with %q, got %q", line.String(), stderr)
	}
	if len(rest) > 0 && rest[0] != '{' {
		return nil, fmt.Errorf("expected trap record immediately after expect message")
	}
	return rest, nil
}

func fixText(fix *diag.StructuredEdit) string {
	b, _ := json.Marshal(fix)
	return string(b)
}

// applyFix applies a diagnostic's fix to the fixture's files and checks the
// result, which must be free of diagnostics.
func applyFix(t *testing.T, all []*source.File, fix *diag.StructuredEdit) {
	t.Helper()
	out, fail := edit.Apply(all, fix.Ops)
	if fail != nil {
		t.Fatalf("fix does not apply: %+v", fail)
	}
	var fixed []*source.File
	for _, f := range all {
		b := f.Bytes
		if nb, ok := out[f.Name]; ok {
			b = nb
		}
		fixed = append(fixed, &source.File{Name: f.Name, Bytes: b})
	}
	if ds := checkFiles(fixed); len(ds) != 0 {
		t.Fatalf("fix left %d diagnostics:\n%s\n--- fixed source\n%s", len(ds), render(ds), out[all[0].Name])
	}
}

// checkFiles is what `kern check` reports for the files at the default
// debug level: resolution, checking and, when the files declare a budget
// and check clean, the budgets, over the module the show queries read
// (spec §7.6; as cmd/kern's Build, without importing it).
func checkFiles(fs []*source.File) []diag.Diagnostic { return checkFilesIn(fs, "hosted") }

// checkFilesIn is checkFiles in an environment: in freestanding mode a
// clean program is also evaluated for calls that need the hosted runtime,
// as `kern check --env freestanding` does (Rule 6.8), on the default
// bare-metal target.
func checkFilesIn(fs []*source.File, env string) []diag.Diagnostic {
	return checkFilesAt(fs, env, "debug")
}

// The reference must select the same prelude and optimization level
// as the CLI being tested. Inlining can change the budget verdict.
func checkFilesAt(fs []*source.File, env, mode string) []diag.Diagnostic {
	_, ds := checkProgramAt(fs, env, mode)
	return ds
}

// checkProgramAt is checkFilesAt that also hands over the checked program
// when it is clean and no one has lowered it, so that the caller can lower
// it as the CLI does, without resolving and checking the files again. The
// program is nil when there are diagnostics or the check itself had to
// lower it (budgets, freestanding, wasm): lowering is given a program once.
func checkProgramAt(fs []*source.File, env, mode string) (*resolve.Program, []diag.Diagnostic) {
	prog := resolve.ResolveFor(fs, mode == "release")
	if len(prog.Diags) > 0 {
		return nil, prog.Diags
	}
	if ds := check.Check(prog); len(ds) > 0 {
		return nil, ds
	}
	names := map[string]bool{}
	for _, f := range fs {
		names[f.Name] = true
	}
	var own []*ast.File
	for _, m := range prog.Modules {
		for _, f := range m.Files {
			if names[f.Name] {
				own = append(own, f)
			}
		}
	}
	if !analysis.HasBudgets(own) && env != "freestanding" && env != "wasm" {
		return prog, nil
	}
	return nil, checkLowered(prog, own, fs, env, mode)
}

// checkLowered is the part of a check that reads the lowered module: the
// budgets of the program's own files, and what the environment refuses.
func checkLowered(prog *resolve.Program, own []*ast.File, fs []*source.File, env, mode string) []diag.Diagnostic {
	if env == "wasm" {
		if err := analysis.SelectWasmEntry(prog); err != nil {
			panic(err)
		}
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		return ds
	}
	if err := opt.Run(mod, opt.OptionsFor(mode)); err != nil {
		panic(err)
	}
	if analysis.HasBudgets(own) {
		if ds := analysis.Budgets(prog, fs, mod, "", analysis.ClassifyBounds); len(ds) > 0 {
			return ds
		}
	}
	if env == "wasm" {
		_, _, ds, err := analysis.WasmLibrary(prog, mod)
		if err != nil {
			panic(err)
		}
		return ds
	}
	if env != "freestanding" {
		return nil
	}
	res, err := analysis.HostedOnly(mod, native.FreestandingTriple)
	if err != nil {
		panic(err)
	}
	return res.Diagnostics
}

// fixtures lists fixture paths: single .kern files, and directories holding a
// multi-file fixture (its header is in the alphabetically first file).
func fixtures(t *testing.T) []string {
	t.Helper()
	var out []string
	dirs := []string{"positive", "negative", "adversarial", "trap", "run", "ffi", "freestanding", "concurrency", filepath.Join("concurrency", "litmus")}
	listed := map[string]bool{}
	for _, dir := range dirs {
		listed[dir] = true
	}
	for _, dir := range dirs {
		m, _ := filepath.Glob(filepath.Join(dir, "*.kern"))
		out = append(out, m...)
		ds, _ := filepath.Glob(filepath.Join(dir, "*"))
		for _, d := range ds {
			// a subdirectory is a multi-file fixture unless it is a fixture directory itself
			if st, err := os.Stat(d); err == nil && st.IsDir() && !listed[d] {
				out = append(out, d)
			}
		}
	}
	// an example is one fixture per file, or one directory fixture when it
	// is a project (it holds a kern.mod); test files are never fixtures,
	// `kern test` runs them (specs/test-command/SPEC.md)
	exDirs, _ := filepath.Glob(filepath.Join("..", "examples", "*"))
	for _, d := range exDirs {
		if _, err := os.Stat(filepath.Join(d, project.ManifestName)); err == nil {
			out = append(out, d)
			continue
		}
		ex, _ := filepath.Glob(filepath.Join(d, "*.kern"))
		for _, f := range ex {
			if !project.TestFile(f) {
				out = append(out, f)
			}
		}
	}
	sort.Strings(out)
	return out
}

// expectedOutput is the fixture's expected-output file: beside a single-file
// fixture, inside a directory fixture.
func expectedOutput(path, name string) string {
	dir := filepath.Dir(path)
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		dir = path
	}
	return filepath.Join(dir, name+".out")
}

// A hosted fixture with //! stdin: true reads <fixture>.in beside its .out.
func fixtureInput(t *testing.T, path string, h header) []byte {
	t.Helper()
	if !h.stdin {
		return nil
	}
	name := strings.TrimSuffix(filepath.Base(path), ".kern")
	input, err := os.ReadFile(strings.TrimSuffix(expectedOutput(path, name), ".out") + ".in")
	if err != nil {
		t.Fatal(err)
	}
	return input
}

// loadFixture loads a single-file or directory fixture.
func loadFixture(t *testing.T, path string) (*source.File, []*source.File) {
	t.Helper()
	f, all, err := readFixture(path)
	if err != nil {
		t.Fatal(err)
	}
	return f, all
}

// readFixture is loadFixture for a caller that is not the fixture's test.
func readFixture(path string) (*source.File, []*source.File, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !st.IsDir() {
		f, err := source.Load(path)
		if err != nil {
			return nil, nil, err
		}
		return f, []*source.File{f}, nil
	}
	var names []string
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".kern") && !project.TestFile(p) {
			names = append(names, p)
		}
		return nil
	})
	sort.Strings(names)
	if len(names) == 0 {
		return nil, nil, fmt.Errorf("directory fixture %s holds no .kern file that is not a test file", path)
	}
	var files []*source.File
	for _, n := range names {
		f, err := source.Load(n)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, f)
	}
	return files[0], files, nil
}

func TestFixtures(t *testing.T) {
	paths := fixtures(t)
	// the native executables the subtests compare with the interpreter are
	// built first, several at a time; everything else is in the loop
	ahead := buildAhead(t, paths)
	defer func() {
		if ahead != nil && ahead.late > 0 {
			t.Logf("%d native builds were not made ahead", ahead.late)
		}
	}()
	for _, path := range paths {
		path := path
		t.Run(path, func(t *testing.T) {
			f, all := loadFixture(t, path)
			h := parseHeader(t, f)
			prog, ds := checkProgramAt(all, h.env, "debug")
			switch h.expect {
			case "accept", "output", "trap":
				if h.phase < 1 {
					t.Fatalf("accept/trap fixture must declare phase >= 1")
				}
				if len(ds) != 0 {
					t.Fatalf("expected acceptance, got %d diagnostics:\n%s", len(ds), render(ds))
				}
				if h.phase <= Phase {
					executeProgram(t, path, all, prog, h, ahead)
				}
			case "reject":
				if h.phase != -1 {
					t.Fatalf("reject fixtures carry no phase line")
				}
				if len(ds) != 1 {
					t.Fatalf("expected exactly one diagnostic %s, got %d:\n%s", h.code, len(ds), render(ds))
				}
				if string(ds[0].Code) != h.code {
					t.Fatalf("expected %s, got %s: %s", h.code, ds[0].Code, ds[0].Message)
				}
				if h.rule != "" && ds[0].Rule != h.rule {
					t.Fatalf("expected rule %s, got %s", h.rule, ds[0].Rule)
				}
				// a fix the diagnostic carries must apply and leave the
				// program clean, unless the fixture says it is partial
				switch {
				case ds[0].Fix != nil && h.fix == "none":
					t.Fatalf("expected %s to carry no fix, got %s", h.code, fixText(ds[0].Fix))
				case ds[0].Fix != nil && h.fix != "partial":
					applyFix(t, all, ds[0].Fix)
				case h.fix == "clean":
					t.Fatalf("expected %s to carry a fix", h.code)
				}
			default:
				t.Fatalf("unknown expect %q", h.expect)
			}
			if h.twin != "" {
				twin := filepath.Join(filepath.Dir(path), h.twin+".kern")
				if _, err := os.Stat(twin); err != nil {
					if _, err2 := os.Stat(filepath.Join(filepath.Dir(path), h.twin)); err2 != nil {
						t.Fatalf("twin %s does not exist", twin)
					}
				}
			}
		})
	}
}

func render(ds []diag.Diagnostic) string {
	var sb strings.Builder
	for _, d := range ds {
		sb.WriteString(diag.Render(d))
		sb.WriteString("\n")
	}
	return sb.String()
}

var codeRe = regexp.MustCompile("`([A-Z]+(?:_[A-Z]+)+)`")

// TestRegistryInventory checks level 1: every code named in the spec and the
// language reference is registered (an omitted registry entry cannot evade
// coverage).
func TestRegistryInventory(t *testing.T) {
	seen := map[string]bool{}
	for _, doc := range []string{"../specs/initial/AI_Native_Systems_Language_SPEC.md", "../docs/ownership.md", "../spec/types.md"} {
		b, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range codeRe.FindAllStringSubmatch(string(b), -1) {
			seen[m[1]] = true
		}
	}
	skip := map[string]bool{"TRAP_INFO": true, "OWN_": true, "INIT_": true, "ACC_": true, "SEND_": true, "SHARE_": true, "UNSAFE_": true, "EDIT_": true, "API_": true}
	for code := range seen {
		if skip[code] || strings.HasSuffix(code, "_") || strings.HasPrefix(code, "KERN_") {
			continue // KERN_*: the runtime's environment variables, not diagnostic codes
		}
		if !diag.Valid(diag.Code(code)) {
			t.Errorf("code %s appears in the spec or reference but is not registered", code)
		}
	}
}

// TestRegistryCoverage checks levels 2 and 3: every registered lang code
// introduced in this phase or earlier has a reject fixture with an accepting
// twin, and every api/cli/internal code has its test file.
func TestRegistryCoverage(t *testing.T) {
	covered := map[string]bool{}
	for _, path := range fixtures(t) {
		f, _ := loadFixture(t, path)
		h := parseHeader(t, f)
		if h.expect != "reject" || h.twin == "" {
			continue
		}
		twin := filepath.Join(filepath.Dir(path), h.twin+".kern")
		if _, err := os.Stat(twin); err != nil {
			twin = filepath.Join(filepath.Dir(path), h.twin)
		}
		tf, _ := loadFixture(t, twin)
		if th := parseHeader(t, tf); th.expect != "accept" {
			t.Errorf("%s: twin %s is not an accepting fixture", path, twin)
			continue
		}
		covered[h.code] = true
	}
	// Codes whose rejecting input cannot be a committed fixture file are
	// covered by generated tests in this package; each names its test.
	generated := map[string]string{"TYPE_TOO_MANY_VARIANTS": "TestTooManyVariants", "MODULE_NOT_FOUND": "TestModuleNotFound"}
	for code := range generated {
		covered[code] = true
	}
	for code, info := range diag.Registry {
		if info.Phase > Phase {
			continue
		}
		switch info.Category {
		case diag.CatLang:
			if !covered[string(code)] {
				t.Errorf("lang code %s (phase %d) has no reject fixture with an accepting twin", code, info.Phase)
			}
		case diag.CatAPI, diag.CatEdit:
			if _, err := os.Stat(filepath.Join("api", strings.ToLower(string(code))+".json")); err != nil {
				t.Errorf("api code %s has no request fixture tests/api/%s.json", code, strings.ToLower(string(code)))
			}
		}
	}
}

// TestTooManyVariants generates a union with 65,537 variants in memory (the
// fixture is too large to commit) and its accepting twin with 65,536.
func TestTooManyVariants(t *testing.T) {
	gen := func(n int) *source.File {
		var sb strings.Builder
		sb.WriteString("module m\nunion Big {\n")
		for i := 0; i < n; i++ {
			sb.WriteString("V")
			sb.WriteString(strings.TrimLeft(strings.Repeat("0", 6-len(itoa(i)))+itoa(i), "x"))
			sb.WriteString("\n")
		}
		sb.WriteString("}\n")
		return &source.File{Name: "big.kern", Bytes: []byte(sb.String())}
	}
	ds := checkFiles([]*source.File{gen(65537)})
	if len(ds) != 1 || ds[0].Code != "TYPE_TOO_MANY_VARIANTS" {
		t.Fatalf("expected TYPE_TOO_MANY_VARIANTS, got %v", render(ds))
	}
	if ds := checkFiles([]*source.File{gen(65536)}); len(ds) != 0 {
		t.Fatalf("twin rejected: %s", render(ds))
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

// execute runs an accepted fixture that has a main function through the
// interpreter and checks its expected output or trap (spec §7 Testing).
// ahead holds the native builds made before the fixture loop, nil for none.
func execute(t *testing.T, path string, files []*source.File, h header, ahead *aheadBuilds) {
	t.Helper()
	executeProgram(t, path, files, nil, h, ahead)
}

// executeProgram is execute for files already resolved and checked at the
// debug level: prog is that program, not lowered yet, or nil to make it here.
func executeProgram(t *testing.T, path string, files []*source.File, prog *resolve.Program, h header, ahead *aheadBuilds) {
	t.Helper()
	if prog == nil {
		prog = resolve.Resolve(files)
		if ds := check.Check(prog); len(ds) > 0 {
			t.Fatalf("check: %s", ds[0].Message)
		}
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %s", ds[0].Message)
	}
	if err := opt.Run(mod, opt.Options{}); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if mod.Entry == "" {
		if h.expect != "accept" {
			t.Fatalf("%s fixture has no main", h.expect)
		}
		return
	}
	if h.stdin && (h.cfile != "" || h.native || h.env == "freestanding" || h.tsan != "") {
		t.Fatal("stdin requires a hosted differential fixture")
	}
	h.input = fixtureInput(t, path, h)
	if h.cfile != "" || h.native {
		// FFI fixtures execute natively with their C counterpart (the
		// interpreter bridge is deferred, docs/reports/phase-2.md); inline
		// assembly fixtures are native-only by nature
		if h.cfile != "" {
			importTraps(t, path, mod)
		}
		nativeOnly(t, path, files, h)
		return
	}
	var out, errb bytes.Buffer
	it := interp.New(mod, path, &out, &errb)
	if h.stdin {
		it.SetStdin(string(h.input))
	}
	it.TestHooks = h.testHooks
	if h.env == "freestanding" {
		freestandingRun(t, path, files, h, mod)
		return
	}
	status := it.Run()
	stderr := errb.Bytes()
	switch h.expect {
	case "trap":
		if status != 134 {
			t.Fatalf("expected trap %s (status 134), got status %d, stderr %q", h.code, status, stderr)
		}
		var err error
		if stderr, err = h.cutMessage(stderr); err != nil {
			t.Fatalf("interpreter: %v", err)
		}
		if h.noRecord {
			if len(stderr) != 0 {
				t.Fatalf("expected no trap record (custom handler), got %q", stderr)
			}
			break
		}
		var rec struct {
			Trap struct {
				Kind string `json:"kind"`
				File string `json:"file"`
			} `json:"trap"`
		}
		line := bytes.SplitN(stderr, []byte("\n"), 2)[0]
		if err := json.Unmarshal(line, &rec); err != nil || rec.Trap.Kind != h.code {
			t.Fatalf("expected trap record of kind %s, got %q", h.code, stderr)
		}
		if h.trapFile != "" && !strings.HasSuffix(rec.Trap.File, h.trapFile) {
			t.Fatalf("expected the trap record to name %s, got %q", h.trapFile, stderr)
		}
		if bytes.Count(bytes.TrimSpace(stderr), []byte("\n")) != 0 {
			t.Fatalf("expected exactly one trap record, got %q", stderr)
		}
		// a trap fixture may say what the program wrote before it
		// trapped, in a file of its own name: what a trap must not run
		// (a destructor, a release function) then shows by its absence
		want, err := os.ReadFile(expectedOutput(path, strings.TrimSuffix(filepath.Base(path), ".kern")))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the file of output before the trap: %v", err)
		}
		if err == nil && !bytes.Equal(out.Bytes(), want) {
			t.Fatalf("output before the trap:\n--- want\n%s\n--- got\n%s", want, out.String())
		}
	case "output", "accept":
		if status == 134 {
			t.Fatalf("unexpected trap: %s", errb.String())
		}
		name := h.code
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(path), ".kern")
		}
		want, err := os.ReadFile(expectedOutput(path, name))
		if err != nil && h.expect == "output" {
			t.Fatalf("missing expected-output file for %s", name)
		}
		if err == nil && !bytes.Equal(out.Bytes(), want) {
			t.Fatalf("output mismatch:\n--- want\n%s\n--- got\n%s", want, out.String())
		}
	}
	if h.tsan == "race" {
		// a deliberate-race twin: only ThreadSanitizer judges it
		tsanRun(t, files, h)
		return
	}
	// every executable fixture also runs natively, with or without an
	// expected-output file
	nativeRun(t, path, files, h, out.Bytes(), stderr, status, ahead)
	if h.tsan == "clean" {
		tsanRun(t, files, h)
	}
}

// freestandingRun executes a freestanding fixture in the interpreter's
// freestanding emulation (console device, halt line) against its expected
// console output, then builds each applicable target. Even without QEMU
// we check compilation. Without ld.lld the build produces an archive.
// KERN_REQUIRE_QEMU makes missing build or boot tools fatal.
func freestandingRun(t *testing.T, path string, files []*source.File, h header, mod *ir.Module) {
	t.Helper()
	var out, errb bytes.Buffer
	it := interp.New(mod, path, &out, &errb)
	it.TestHooks = h.testHooks
	it.Freestanding = true
	status := it.Run()
	name := h.code
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), ".kern")
	}
	want, err := os.ReadFile(expectedOutput(path, name))
	if err != nil {
		t.Fatalf("missing expected console file for %s", name)
	}
	if !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("console mismatch (status %d):\n--- want\n%s\n--- got\n%s", status, want, out.String())
	}
	if errb.Len() != 0 {
		t.Fatalf("freestanding emulation wrote to standard error: %q", errb.String())
	}
	if !native.Available() {
		if os.Getenv("KERN_REQUIRE_QEMU") != "" {
			t.Fatal("KERN_REQUIRE_QEMU is set but clang is missing")
		}
		t.Skip("clang not available for freestanding build")
	}
	for _, triple := range fsTriples {
		if h.target != "" && !strings.HasPrefix(triple, h.target) {
			continue // the fixture drives a device only this machine has
		}
		img := filepath.Join(t.TempDir(), "image")
		ds, err := native.Build(files, img, native.Options{Freestanding: true, Triple: triple})
		if err != nil {
			t.Fatalf("freestanding build for %s: %v", triple, err)
		}
		if len(ds) > 0 {
			t.Fatalf("freestanding build diagnostics for %s: %s", triple, render(ds))
		}
		t.Run(triple, func(t *testing.T) {
			bootable(t, triple)
			qemuRun(t, triple, img, want)
		})
	}
}

// qemuRun boots a freestanding image under QEMU and checks the console
// transcript and the exit status. The AArch64 guest powers off through PSCI
// SYSTEM_OFF, so QEMU exits 0; the x86-64 guest writes its halt code to the
// isa-debug-exit device, so QEMU exits with (code << 1) | 1, of which the
// process status keeps the low eight bits (PLAN.md 3.1).
func qemuRun(t *testing.T, triple, img string, want []byte) {
	t.Helper()
	qemuRunCode(t, triple, img, want, haltCode(t, want))
}

// qemuRunCode is qemuRun for a transcript whose halt code is given, not
// read from its last line (a board may write the console its own way).
func qemuRunCode(t *testing.T, triple, img string, want []byte, code int) {
	t.Helper()
	emu, args := native.QEMUFor(triple)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, emu, append(args, "-kernel", img)...)
	var qout, qerr bytes.Buffer
	cmd.Stdout = &qout
	cmd.Stderr = &qerr
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("QEMU (%s) did not exit within the budget", triple)
	}
	wantStatus := 0
	if strings.HasPrefix(triple, "x86_64") {
		wantStatus = ((code << 1) | 1) & 0xff
	}
	status := 0
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		status = exitErr.ExitCode()
	case err != nil:
		t.Fatalf("QEMU (%s): %v\n%s", triple, err, qerr.String())
	}
	if status != wantStatus {
		t.Fatalf("QEMU (%s) exited with status %d, want %d\n%s", triple, status, wantStatus, qerr.String())
	}
	if !bytes.Equal(bytes.ReplaceAll(qout.Bytes(), []byte("\r\n"), []byte("\n")), want) {
		t.Fatalf("QEMU (%s) console mismatch:\n--- want\n%s\n--- got\n%s", triple, want, qout.String())
	}
}

// haltCode is the code on the halt line that ends a freestanding transcript.
func haltCode(t *testing.T, transcript []byte) int {
	t.Helper()
	lines := bytes.Split(bytes.TrimRight(transcript, "\n"), []byte("\n"))
	last := lines[len(lines)-1]
	var rec struct {
		Halt struct{ Code int }
	}
	if err := json.Unmarshal(last, &rec); err != nil {
		t.Fatalf("transcript does not end with a halt line: %q", last)
	}
	return rec.Halt.Code
}

// tsanRun builds the fixture with ThreadSanitizer and checks that a report
// appears exactly when the fixture declares a deliberate race (PLAN.md 3.3).
func tsanRun(t *testing.T, files []*source.File, h header) {
	t.Helper()
	if !tsanSupported(t) {
		if os.Getenv("KERN_REQUIRE_TSAN") != "" {
			t.Fatal("KERN_REQUIRE_TSAN is set but clang with ThreadSanitizer is unavailable")
		}
		t.Skip("clang with ThreadSanitizer is unavailable")
	}
	exe := filepath.Join(t.TempDir(), "prog")
	ds, err := native.Build(files, exe, native.Options{TSan: true, TestHooks: h.testHooks})
	if err != nil {
		t.Fatalf("ThreadSanitizer build: %v", err)
	}
	if len(ds) > 0 {
		t.Fatalf("native build diagnostics: %s", render(ds))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	runErr := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("sanitized program did not finish within the budget")
	}
	race := strings.Contains(errb.String(), "WARNING: ThreadSanitizer: data race")
	if strings.Contains(errb.String(), "FATAL: ThreadSanitizer") {
		t.Fatalf("ThreadSanitizer failed to start:\n%s", errb.String())
	}
	switch h.tsan {
	case "race":
		if !race {
			t.Fatalf("deliberate race not reported by ThreadSanitizer; stderr %q", errb.String())
		}
	case "clean":
		if race {
			t.Fatalf("ThreadSanitizer report on a race-free fixture:\n%s", errb.String())
		}
		if runErr != nil {
			t.Fatalf("sanitized program failed: %v, stderr %q", runErr, errb.String())
		}
	}
}

var tsanProbe struct {
	once sync.Once
	ok   bool
}

// tsanSupported probes the toolchain once with a trivial sanitized C program.
func tsanSupported(t *testing.T) bool {
	t.Helper()
	tsanProbe.once.Do(func() {
		dir, err := os.MkdirTemp("", "kern-tsan-probe-")
		if err != nil {
			return
		}
		defer func() { _ = os.RemoveAll(dir) }()
		src := filepath.Join(dir, "p.c")
		if err := os.WriteFile(src, []byte("int main(void){return 0;}\n"), 0o644); err != nil {
			return
		}
		exe := filepath.Join(dir, "p")
		if err := exec.Command("clang", "-fsanitize=thread", "-o", exe, src).Run(); err != nil {
			return
		}
		tsanProbe.ok = exec.Command(exe).Run() == nil
	})
	return tsanProbe.ok
}

// importTraps runs an FFI fixture in the interpreter, which has no bridge
// to C: the first call of an imported extern "C" function ends the run with
// one trap record of kind explicit, as inline assembly does (Rule 6.7).
func importTraps(t *testing.T, path string, mod *ir.Module) {
	t.Helper()
	var out, errb bytes.Buffer
	if status := interp.New(mod, path, &out, &errb).Run(); status != 134 {
		t.Fatalf("interpreter: expected trap explicit (status 134) at the imported call, got status %d, stderr %q", status, errb.String())
	}
	var rec struct {
		Trap struct {
			Kind string `json:"kind"`
		} `json:"trap"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(errb.Bytes()), &rec); err != nil || rec.Trap.Kind != "explicit" {
		t.Fatalf("interpreter: expected exactly one trap record of kind explicit, got %q", errb.String())
	}
}

// nativeOnly runs an FFI fixture natively against its expected output.
func nativeOnly(t *testing.T, path string, files []*source.File, h header) {
	t.Helper()
	if !native.Available() {
		t.Skip("clang not available")
	}
	exe := filepath.Join(t.TempDir(), "prog")
	var extra []string
	if h.cfile != "" {
		extra = append(extra, filepath.Join(filepath.Dir(path), h.cfile))
	}
	ds, err := native.Build(files, exe, native.Options{ExtraSources: extra, TestHooks: h.testHooks})
	if err != nil {
		t.Fatalf("native build: %v", err)
	}
	if len(ds) > 0 {
		t.Fatalf("native build diagnostics: %s", render(ds))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("native run: %v, stderr %q", err, errb.String())
	}
	name := h.code
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), ".kern")
	}
	want, err := os.ReadFile(expectedOutput(path, name))
	if err != nil {
		t.Fatalf("missing expected-output file for %s", name)
	}
	if !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("output mismatch:\n--- want\n%s\n--- got\n%s", want, out.String())
	}
}

// nativeRun builds the fixture natively and compares the run with the
// interpreter's: exit status, standard output byte for byte, and the trap
// record's kind and span (PLAN.md 2.1 differential testing). Stack traps
// compare by kind only: the native fault handler has no source span
// (ADR-012). Without clang the native half is skipped and logged. The
// build runs in every configuration the fixture is valid in: `--opt debug`
// (every fixture) and `--opt release` (not one with test hooks, which the
// release runtime lacks, not an identity-tag trap, which only a debug
// build raises, and not one whose `config:` names debug), so the release
// inliner (PLAN.md 6) is compared against the interpreter on every
// executable fixture. A build made before the fixture loop (buildAhead) is
// taken in place of building here.
func nativeRun(t *testing.T, path string, files []*source.File, h header, wantOut, wantErr []byte, wantStatus int, ahead *aheadBuilds) {
	t.Helper()
	for _, level := range nativeLevels(h) {
		if b := ahead.take(t, path, level); b != nil {
			nativeCompareInput(t, b.exe, b.ds, b.err, h, wantOut, wantErr, wantStatus)
			continue
		}
		nativeRunOpt(t, files, h, wantOut, wantErr, wantStatus, level)
	}
}

// nativeLevels are the configurations nativeRun builds a fixture in, in
// the order it runs them.
func nativeLevels(h header) []string {
	var levels []string
	if !strings.Contains(h.config, "opt=release") {
		levels = append(levels, "debug")
	}
	if h.testHooks || h.code == "identity" || strings.Contains(h.config, "opt=debug") {
		return levels
	}
	return append(levels, "release")
}

// nativeOptions are the build options of a fixture's differential run.
func nativeOptions(h header, optLevel string) native.Options {
	return native.Options{TestHooks: h.testHooks, Opt: optLevel}
}

func nativeRunOpt(t *testing.T, files []*source.File, h header, wantOut, wantErr []byte, wantStatus int, optLevel string) {
	t.Helper()
	if !native.Available() {
		t.Log("clang not available: native differential run skipped")
		return
	}
	exe := filepath.Join(t.TempDir(), "prog")
	ds, err := native.Build(files, exe, nativeOptions(h, optLevel))
	nativeCompareInput(t, exe, ds, err, h, wantOut, wantErr, wantStatus)
}

// nativeCompare runs the executable a build made, when the build
// succeeded, and compares the run with the interpreter's.
func nativeCompare(t *testing.T, exe string, ds []diag.Diagnostic, err error, wantOut, wantErr []byte, wantStatus int) {
	t.Helper()
	nativeCompareInput(t, exe, ds, err, header{}, wantOut, wantErr, wantStatus)
}

// nativeCompareInput is nativeCompare for a fixture's header: its input,
// and the message expected before the trap record, which wantErr no longer
// holds.
func nativeCompareInput(t *testing.T, exe string, ds []diag.Diagnostic, err error, h header, wantOut, wantErr []byte, wantStatus int) {
	t.Helper()
	if err != nil {
		t.Fatalf("native build: %v", err)
	}
	if len(ds) > 0 {
		t.Fatalf("native build diagnostics: %s", render(ds))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe)
	var out, errb bytes.Buffer
	if h.input != nil {
		cmd.Stdin = bytes.NewReader(h.input)
	}
	cmd.Stdout = &out
	cmd.Stderr = &errb
	status := 0
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("native run: %v", err)
		}
		ws, ok := ee.Sys().(syscall.WaitStatus)
		if !ok {
			t.Fatalf("native run: %v", err)
		}
		switch {
		case ws.Signaled() && ws.Signal() == syscall.SIGABRT:
			status = 134
		case ws.Signaled():
			t.Fatalf("native program died by signal %v, stderr %q", ws.Signal(), errb.String())
		default:
			status = ws.ExitStatus()
		}
	}
	if status != wantStatus {
		t.Fatalf("native status %d, interpreter status %d; native stderr %q", status, wantStatus, errb.String())
	}
	if !bytes.Equal(out.Bytes(), wantOut) {
		t.Fatalf("native output differs from the interpreter's:\n--- interpreter\n%s\n--- native\n%s", wantOut, out.String())
	}
	gotErr, err := h.cutMessage(errb.Bytes())
	if err != nil {
		t.Fatalf("native: %v", err)
	}
	compareTrapRecords(t, wantErr, gotErr)
}

type trapRecord struct {
	Trap struct {
		Kind string `json:"kind"`
		File string `json:"file"`
		Span struct {
			Start int `json:"start"`
			End   int `json:"end"`
		} `json:"span"`
	} `json:"trap"`
}

func compareTrapRecords(t *testing.T, want, got []byte) {
	t.Helper()
	want = bytes.TrimSpace(want)
	got = bytes.TrimSpace(got)
	if len(want) == 0 || len(got) == 0 {
		if len(want) != len(got) {
			t.Fatalf("trap records differ:\n--- interpreter\n%s\n--- native\n%s", want, got)
		}
		return
	}
	var w, g trapRecord
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("interpreter record is not JSON: %q", want)
	}
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("native record is not JSON: %q", got)
	}
	if w.Trap.Kind != g.Trap.Kind {
		t.Fatalf("trap kind: interpreter %s, native %s", w.Trap.Kind, g.Trap.Kind)
	}
	if w.Trap.Kind != "stack" && w.Trap.Span != g.Trap.Span {
		t.Fatalf("trap span: interpreter %v, native %v", w.Trap.Span, g.Trap.Span)
	}
	// a native stack record names the function the guard page was hit in,
	// the interpreter the one whose activation exceeded its budget, which
	// can differ (ADR-012, specs/native-trap-loc), so neither span nor
	// file is compared (specs/runtime-trap-file/SPEC.md R7)
	if w.Trap.Kind != "stack" && w.Trap.File != g.Trap.File {
		t.Fatalf("trap file: interpreter %q, native %q", w.Trap.File, g.Trap.File)
	}
}
