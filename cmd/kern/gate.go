package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/target"
)

// baselineName is the cost gate's record beside a project's kern.mod.
const baselineName = "kern.gate.json"

// GateResult is the result of `kern gate` when it passes, and of `kern
// gate --update` (spec §7.7).
type GateResult struct {
	Baseline string     `json:"baseline"`
	Opt      string     `json:"opt"`
	Roots    []GateRoot `json:"roots"`
}

// GateRoot is one root of a passing gate: what it costs now and what the
// baseline says.
type GateRoot struct {
	Name           string           `json:"name"`
	Label          diag.Label       `json:"label"`
	Counts         diag.ReachCounts `json:"counts"`
	BaselineCounts diag.ReachCounts `json:"baseline_counts"`
}

// gateDeps are the gate's dependencies on the file system, so that a
// test can make a step fail: reading the baseline, and the three steps of
// replacing it (a temporary file beside it, renamed over it, and removed
// if that fails).
type gateDeps struct {
	readFile   func(string) ([]byte, error)
	createTemp func(dir string) (io.WriteCloser, string, error)
	rename     func(from, to string) error
	remove     func(string) error
}

func gateDefaults() gateDeps {
	return gateDeps{
		readFile: os.ReadFile,
		createTemp: func(dir string) (io.WriteCloser, string, error) {
			f, err := os.CreateTemp(dir, baselineName+".*.tmp")
			if err != nil {
				return nil, "", err
			}
			return f, f.Name(), nil
		},
		rename: os.Rename,
		remove: os.Remove,
	}
}

// gateCommand is `kern gate` (spec §7.7). Without --update it evaluates
// the roots of the baseline at the baseline's level and fails when a
// count is above the baseline's; with --update it writes the baseline of
// the program as it is.
func gateCommand(args []string, stdout, stderr io.Writer) int {
	return runGate(args, gateDefaults(), stdout, stderr)
}

// gateRun is one invocation of the gate, once its arguments are read.
type gateRun struct {
	deps     gateDeps
	human    bool
	baseline string
	req      Request
	pr       project.Result
	stdout   io.Writer
	stderr   io.Writer
}

func runGate(args []string, deps gateDeps, stdout, stderr io.Writer) int {
	g := &gateRun{deps: deps, stdout: stdout, stderr: stderr}
	update := false
	optLevel := ""
	var triple string
	var roots, files []string
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--target="):
			triple = strings.TrimPrefix(a, "--target=")
		case a == "--human":
			g.human = true
		case a == "--update":
			update = true
		case strings.HasPrefix(a, "--baseline="):
			g.baseline = strings.TrimPrefix(a, "--baseline=")
		case strings.HasPrefix(a, "--opt="):
			optLevel = strings.TrimPrefix(a, "--opt=")
		case strings.HasPrefix(a, "--root="):
			name := strings.TrimPrefix(a, "--root=")
			again := false
			for _, r := range roots {
				again = again || r == name
			}
			if !again {
				roots = append(roots, name) // a name given twice is taken once
			}
		case len(a) > 1 && a[0] == '-':
			return fail(stdout, "CLI_INVALID_FLAGS", "unknown flag %s", a)
		default:
			files = append(files, a)
		}
	}
	if !update && optLevel != "" {
		return fail(stdout, "CLI_INVALID_FLAGS", "gate takes its level from the baseline; --opt goes with --update")
	}
	if !update && len(roots) > 0 {
		return fail(stdout, "CLI_INVALID_FLAGS", "gate takes its roots from the baseline; --root goes with --update")
	}
	if optLevel != "" && optLevel != "debug" && optLevel != "release" {
		return fail(stdout, "CLI_INVALID_FLAGS", "--opt must be debug or release")
	}
	cwd, _ := os.Getwd()
	g.pr = project.Load(cwd, files)
	if g.baseline == "" && g.pr.Manifest == nil {
		return fail(stdout, "CLI_INVALID_FLAGS", "gate needs --baseline=PATH, or a %s to keep %s beside", "kern.mod", baselineName)
	}
	if len(g.pr.Diags) > 0 {
		return g.fail(g.pr.Diags)
	}
	if g.baseline == "" {
		g.baseline = filepath.Join(g.pr.Root, baselineName)
	}
	selection, err := target.Resolve(triple, "", 0, g.pr.Manifest)
	if err != nil {
		return fail(stdout, "CLI_INVALID_FLAGS", "%v", err)
	}
	if selection.Triple == "" {
		selection.Triple = native.HostTriple()
	}
	g.req = Request{Target: selection.Triple, SchemaVersion: diag.SchemaVersion, Command: "gate", Files: g.pr.Names()}
	// the program first: its errors, and nothing about the baseline
	plain, ds, err := buildReach(g.pr.Files, "debug", g.req.Target)
	if err != nil {
		return internal(g.req, diag.SchemaVersion, err, stdout, stderr)
	}
	if len(ds) > 0 {
		return g.fail(ds)
	}
	if update {
		return g.update(plain, roots, optLevel)
	}
	base, ds, _ := g.read()
	if len(ds) > 0 {
		return g.fail(ds)
	}
	names := make([]string, len(base.Roots))
	for i, r := range base.Roots {
		names[i] = r.Name
	}
	shown, code := g.evaluate(plain, base.Opt, names)
	if shown == nil {
		return code
	}
	text := map[string][]byte{}
	for _, s := range g.pr.Files {
		text[s.Name] = s.Bytes
	}
	res := GateResult{Baseline: g.baseline, Opt: base.Opt, Roots: []GateRoot{}}
	var regs []diag.Diagnostic
	for i, br := range base.Roots {
		cur := shown.Roots[i]
		for _, r := range analysis.CompareRoot(br, cur.Entries) {
			regs = append(regs, r.Diagnostic(text))
		}
		res.Roots = append(res.Roots, GateRoot{Name: cur.Name, Label: cur.Label, Counts: cur.Counts, BaselineCounts: br.Counts})
	}
	if len(regs) > 0 {
		// in the baseline's root order and, for a root, the classes'
		return g.fail(regs)
	}
	return g.pass(res)
}

// fail reports diagnostics and exits 2.
func (g *gateRun) fail(ds []diag.Diagnostic) int {
	return endWith(g.human, diag.SchemaVersion, ds, g.stdout)
}

// pass reports a result and exits 0.
func (g *gateRun) pass(res GateResult) int {
	if g.human {
		for _, r := range res.Roots {
			_, _ = fmt.Fprintln(g.stdout, gateLine(r))
		}
		return 0
	}
	if err := diag.Write(g.stdout, diag.Response{SchemaVersion: diag.SchemaVersion, OK: true, Result: res, Diagnostics: []diag.Diagnostic{}}); err != nil {
		return 3
	}
	return 0
}

// read reads and validates the baseline: API_FILE_NOT_FOUND or
// GATE_BASELINE_INVALID, located at its path, when it cannot. The last
// result says that no file is at the path, which an update takes for "no
// baseline yet" and a comparison for the error it is.
func (g *gateRun) read() (*analysis.Baseline, []diag.Diagnostic, bool) {
	data, err := g.deps.readFile(g.baseline)
	if err != nil {
		d := diag.New("API_FILE_NOT_FOUND", g.baseline, diag.Span{}, "cannot read the baseline %s: %v", g.baseline, err)
		return nil, []diag.Diagnostic{d}, errors.Is(err, fs.ErrNotExist)
	}
	base, fault := analysis.ParseBaseline(data)
	if fault != "" {
		return nil, []diag.Diagnostic{diag.New("GATE_BASELINE_INVALID", g.baseline, diag.Span{}, "%s is not a baseline: %s", g.baseline, fault)}, false
	}
	return base, nil, false
}

// evaluate answers show-reach for the named roots at a level. On a
// failure it has reported it, and returns nil with the exit code.
func (g *gateRun) evaluate(plain *reachProgram, level string, names []string) (*diag.ShowReachResult, int) {
	p := plain
	if level != "debug" {
		var ds []diag.Diagnostic
		var err error
		p, ds, err = buildReach(g.pr.Files, level, g.req.Target)
		if err != nil {
			return nil, internal(g.req, diag.SchemaVersion, err, g.stdout, g.stderr)
		}
		if len(ds) > 0 {
			return nil, g.fail(ds)
		}
	}
	reaches, ds := p.reaches(g.req.Files[0], names)
	if len(ds) > 0 {
		return nil, g.fail(ds)
	}
	shown := p.cs.ShowReach(reaches, p.show, g.req.Target, g.pr.Files)
	return &shown, 0
}

// update is `kern gate --update`: the roots are the --root flags, else
// the existing baseline's; the level is --opt, else the existing
// baseline's, else debug. The existing file is read only when one of the
// two comes from it, and must then be a baseline; with both given it is
// not read, so that a damaged one can be replaced.
func (g *gateRun) update(plain *reachProgram, roots []string, level string) int {
	if len(roots) == 0 || level == "" {
		base, ds, absent := g.read()
		switch {
		case ds == nil:
			if len(roots) == 0 {
				for _, r := range base.Roots {
					roots = append(roots, r.Name)
				}
			}
			if level == "" {
				level = base.Opt
			}
		case absent:
			// no baseline yet: it is made from the flags
			if len(roots) == 0 {
				return fail(g.stdout, "CLI_INVALID_FLAGS", "there is no baseline at %s yet: name its roots with --root=NAME", g.baseline)
			}
			level = "debug"
		default:
			return g.fail(ds)
		}
	}
	shown, code := g.evaluate(plain, level, roots)
	if shown == nil {
		return code
	}
	b := analysis.Baseline{Opt: level}
	res := GateResult{Baseline: g.baseline, Opt: level, Roots: []GateRoot{}}
	for _, r := range shown.Roots {
		br := analysis.BaselineRootOf(r.Name, r.Entries)
		b.Roots = append(b.Roots, br)
		res.Roots = append(res.Roots, GateRoot{Name: r.Name, Label: r.Label, Counts: r.Counts, BaselineCounts: br.Counts})
	}
	if err := g.write(b.Marshal()); err != nil {
		return g.fail([]diag.Diagnostic{diag.New("GATE_BASELINE_UNWRITABLE", g.baseline, diag.Span{}, "cannot write the baseline %s: %v", g.baseline, err)})
	}
	return g.pass(res)
}

// write replaces the baseline whole or not at all: the bytes go to a
// temporary file beside it, which is renamed over it; when a step fails
// the temporary file is removed, and the baseline keeps the bytes it had.
func (g *gateRun) write(data []byte) error {
	w, tmp, err := g.deps.createTemp(filepath.Dir(g.baseline))
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = g.deps.rename(tmp, g.baseline)
	}
	if err != nil {
		_ = g.deps.remove(tmp)
		return err
	}
	return nil
}

// gateLine is a passing root as --human prints it.
func gateLine(r GateRoot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "root `%s`: %s; ", r.Name, r.Label)
	for i, c := range diag.ReachClasses {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s %d", c, r.Counts.Count(c))
	}
	return b.String()
}
