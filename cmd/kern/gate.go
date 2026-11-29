package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/project"
)

// baselineName is the cost gate's record beside a project's kern.mod.
const baselineName = "kern.gate.json"

// GateResult is the result of `kern gate` when it passes (spec §7.7).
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
// test can make one fail.
type gateDeps struct {
	readFile func(string) ([]byte, error)
}

func gateDefaults() gateDeps {
	return gateDeps{readFile: os.ReadFile}
}

// gateCommand is `kern gate [--baseline=PATH] [--human] [files]` (spec
// §7.7): it evaluates the roots of the baseline at the baseline's level
// and fails when a count is above the baseline's.
func gateCommand(args []string, stdout, stderr io.Writer) int {
	return runGate(args, gateDefaults(), stdout, stderr)
}

func runGate(args []string, deps gateDeps, stdout, stderr io.Writer) int {
	human, update := false, false
	baseline, optLevel := "", ""
	var roots, files []string
	for _, a := range args {
		switch {
		case a == "--human":
			human = true
		case a == "--update":
			update = true
		case strings.HasPrefix(a, "--baseline="):
			baseline = strings.TrimPrefix(a, "--baseline=")
		case strings.HasPrefix(a, "--opt="):
			optLevel = strings.TrimPrefix(a, "--opt=")
		case strings.HasPrefix(a, "--root="):
			roots = append(roots, strings.TrimPrefix(a, "--root="))
		case len(a) > 1 && a[0] == '-':
			return fail(stdout, "CLI_INVALID_FLAGS", "unknown flag %s", a)
		default:
			files = append(files, a)
		}
	}
	if update {
		return fail(stdout, "CLI_INVALID_FLAGS", "gate --update is not implemented")
	}
	if optLevel != "" {
		return fail(stdout, "CLI_INVALID_FLAGS", "gate takes its level from the baseline; --opt goes with --update")
	}
	if len(roots) > 0 {
		return fail(stdout, "CLI_INVALID_FLAGS", "gate takes its roots from the baseline; --root goes with --update")
	}
	cwd, _ := os.Getwd()
	pr := project.Load(cwd, files)
	if baseline == "" && pr.Manifest == nil {
		return fail(stdout, "CLI_INVALID_FLAGS", "gate needs --baseline=PATH, or a %s to keep %s beside", "kern.mod", baselineName)
	}
	if len(pr.Diags) > 0 {
		return endWith(human, diag.SchemaVersion, pr.Diags, stdout)
	}
	if baseline == "" {
		baseline = filepath.Join(pr.Root, baselineName)
	}
	req := Request{SchemaVersion: diag.SchemaVersion, Command: "gate", Files: pr.Names()}
	srcs := pr.Files
	// the program first: its errors, and nothing about the baseline
	plain, ds, err := buildReach(srcs, "debug")
	if err != nil {
		return internal(req, diag.SchemaVersion, err, stdout, stderr)
	}
	if len(ds) > 0 {
		return endWith(human, diag.SchemaVersion, ds, stdout)
	}
	data, err := deps.readFile(baseline)
	if err != nil {
		return endWith(human, diag.SchemaVersion, []diag.Diagnostic{diag.New("API_FILE_NOT_FOUND", baseline, diag.Span{}, "cannot read the baseline %s: %v", baseline, err)}, stdout)
	}
	base, fault := analysis.ParseBaseline(data)
	if fault != "" {
		return endWith(human, diag.SchemaVersion, []diag.Diagnostic{diag.New("GATE_BASELINE_INVALID", baseline, diag.Span{}, "%s is not a baseline: %s", baseline, fault)}, stdout)
	}
	p := plain
	if base.Opt != "debug" {
		p, ds, err = buildReach(srcs, base.Opt)
		if err != nil {
			return internal(req, diag.SchemaVersion, err, stdout, stderr)
		}
		if len(ds) > 0 {
			return endWith(human, diag.SchemaVersion, ds, stdout)
		}
	}
	names := make([]string, len(base.Roots))
	for i, r := range base.Roots {
		names[i] = r.Name
	}
	reaches, ds := p.reaches(req.Files[0], names)
	if len(ds) > 0 {
		return endWith(human, diag.SchemaVersion, ds, stdout)
	}
	shown := p.cs.ShowReach(reaches, p.show, native.HostTriple(), srcs)
	text := map[string][]byte{}
	for _, s := range srcs {
		text[s.Name] = s.Bytes
	}
	res := GateResult{Baseline: baseline, Opt: base.Opt, Roots: []GateRoot{}}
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
		return endWith(human, diag.SchemaVersion, regs, stdout)
	}
	if human {
		for _, r := range res.Roots {
			_, _ = fmt.Fprintln(stdout, gateLine(r))
		}
		return 0
	}
	if err := diag.Write(stdout, diag.Response{SchemaVersion: diag.SchemaVersion, OK: true, Result: res, Diagnostics: []diag.Diagnostic{}}); err != nil {
		return 3
	}
	return 0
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
