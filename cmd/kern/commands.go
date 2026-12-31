package main

import (
	"io"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/edit"
	"github.com/dshills/kern/compiler/format"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// phase2Commands lists the machine-API commands available through `run`
// (`run` and `build` are dispatched before it).
var phase2Commands = map[string]bool{
	"check": true, "format": true, "emit-ir": true, "explain-ownership": true,
	"show-layout": true, "show-copies": true, "show-allocations": true, "show-bounds-checks": true, "emit-asm": true,
	"show-effects": true, "apply-structured-edit": true, "show-reach": true,
}

type command func(req Request, wire, optLevel string, srcs []*source.File, stdout, stderr io.Writer) int

// analysisCommands are the §16 commands of PLAN.md 2.5.
var analysisCommands = map[string]command{
	"show-layout":           showLayout,
	"show-copies":           showCopies,
	"show-allocations":      showAllocations,
	"show-bounds-checks":    showBoundsChecks,
	"emit-asm":              emitAsm,
	"show-effects":          showEffects,
	"apply-structured-edit": applyStructuredEdit,
	"show-reach":            showReach,
}

// reachProgram is a program built for the reach analysis (spec §7.7): its
// call structure, read from the module lowered at debug, where no function
// is inlined or removed, and the show module the three counted queries
// report on at the command's level (the same module at debug).
type reachProgram struct {
	cs   *analysis.CallStructure
	show *ir.Module
}

// buildReach builds srcs for the reach analysis at a level. Diagnostics
// are the program's own errors.
func buildReach(srcs []*source.File, level, triple string) (*reachProgram, []diag.Diagnostic, error) {
	prog, plain, ds, err := showProgram(srcs, "debug", triple)
	if err != nil || len(ds) > 0 {
		return nil, ds, err
	}
	show := plain
	if level != "debug" {
		_, show, ds, err = showProgram(srcs, level, triple)
		if err != nil || len(ds) > 0 {
			return nil, ds, err
		}
	}
	return &reachProgram{cs: analysis.NewCallStructure(prog, plain), show: show}, nil, nil
}

// reaches computes the reach of every named root, or one
// GATE_ROOT_INVALID for each name that is not one, located at file.
func (p *reachProgram) reaches(file string, roots []string) ([]*analysis.Reach, []diag.Diagnostic) {
	var out []*analysis.Reach
	var ds []diag.Diagnostic
	for _, name := range roots {
		r, fault := p.cs.Reach(name)
		if fault != analysis.RootOK {
			ds = append(ds, diag.New("GATE_ROOT_INVALID", file, diag.Span{}, "`%s` is not a root: %s", name, fault.Reason()))
			continue
		}
		out = append(out, r)
	}
	return out, ds
}

// showReach answers show-reach (spec §7.7). Its errors come in stages, a
// later one only when the earlier found nothing: the request's (no
// roots), the program's, the roots'.
func showReach(req Request, wire, optLevel string, srcs []*source.File, stdout, stderr io.Writer) int {
	p, ds, err := buildReach(srcs, optLevel, req.Target)
	if err != nil {
		return internal(req, wire, err, stdout, stderr)
	}
	if len(ds) > 0 {
		return respond(stdout, wire, nil, ds)
	}
	rs, ds := p.reaches(req.Files[0], req.Roots)
	if len(ds) > 0 {
		return respond(stdout, wire, nil, ds)
	}
	return respond(stdout, wire, p.cs.ShowReach(rs, p.show, req.Target, srcs), nil)
}

// respond writes a success response, or the diagnostics with exit 2, at
// the wire version.
func respond(stdout io.Writer, wire string, result any, ds []diag.Diagnostic) int {
	if len(ds) > 0 {
		_ = diag.WriteAt(stdout, wire, diag.Response{OK: false, Result: nil, Diagnostics: ds})
		return 2
	}
	if err := diag.WriteAt(stdout, wire, diag.Response{OK: true, Result: result, Diagnostics: []diag.Diagnostic{}}); err != nil {
		return 3
	}
	return 0
}

func showLayout(req Request, wire, optLevel string, srcs []*source.File, stdout, stderr io.Writer) int {
	prog, ds, err := resolveChecked(srcs, optLevel, req.Target)
	if err != nil {
		return internal(req, wire, err, stdout, stderr)
	}
	if len(ds) > 0 {
		return respond(stdout, wire, nil, ds)
	}
	return respond(stdout, wire, analysis.Layout(prog, req.Target), nil)
}

// resolveChecked resolves and checks, converting panics to InternalError.
func resolveChecked(srcs []*source.File, optLevel, triple string) (prog *resolve.Program, ds []diag.Diagnostic, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &InternalError{Err: errorf("%v", r)}
		}
	}()
	prog = resolve.ResolveForTarget(srcs, optLevel == "release", triple)
	if len(prog.Diags) > 0 {
		return prog, prog.Diags, nil
	}
	return prog, check.Check(prog), nil
}

func showCopies(req Request, wire, optLevel string, srcs []*source.File, stdout, stderr io.Writer) int {
	_, mod, ds, err := showProgram(srcs, optLevel, req.Target)
	if err != nil {
		return internal(req, wire, err, stdout, stderr)
	}
	if len(ds) > 0 {
		return respond(stdout, wire, nil, ds)
	}
	return respond(stdout, wire, analysis.Copies(mod, req.Target), nil)
}

func showAllocations(req Request, wire, optLevel string, srcs []*source.File, stdout, stderr io.Writer) int {
	_, mod, ds, err := showProgram(srcs, optLevel, req.Target)
	if err != nil {
		return internal(req, wire, err, stdout, stderr)
	}
	if len(ds) > 0 {
		return respond(stdout, wire, nil, ds)
	}
	return respond(stdout, wire, analysis.Allocations(mod), nil)
}

func showBoundsChecks(req Request, wire, optLevel string, srcs []*source.File, stdout, stderr io.Writer) int {
	return showBoundsChecksWith(analysis.ClassifyBounds, req, wire, optLevel, srcs, stdout, stderr)
}

// showBoundsChecksWith answers show-bounds-checks, with each unproven
// bounds entry's reason and hint from classify at schema_version 0.5
// (specs/unproven-reasons R3); an older version's request never
// classifies (R5).
func showBoundsChecksWith(classify analysis.Classifier, req Request, wire, optLevel string, srcs []*source.File, stdout, stderr io.Writer) int {
	if diag.Before05(wire) {
		_, mod, ds, err := showProgram(srcs, optLevel, req.Target)
		if err != nil {
			return internal(req, wire, err, stdout, stderr)
		}
		if len(ds) > 0 {
			return respond(stdout, wire, nil, ds)
		}
		return respond(stdout, wire, analysis.BoundsChecks(mod), nil)
	}
	prog, mod, ds, err := showProgram(srcs, optLevel, req.Target)
	if err != nil {
		return internal(req, wire, err, stdout, stderr)
	}
	if len(ds) > 0 {
		return respond(stdout, wire, nil, ds)
	}
	res, err := classifyChecks(classify, prog, srcs, mod)
	if err != nil {
		return internal(req, wire, err, stdout, stderr)
	}
	return respond(stdout, wire, res, nil)
}

// classifyChecks is mod's show-bounds-checks result with reason and hint
// filled on every unproven bounds entry, converting a classifier panic to
// an InternalError.
func classifyChecks(classify analysis.Classifier, prog *resolve.Program, srcs []*source.File, mod *ir.Module) (res diag.ShowBoundsChecksResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &InternalError{Err: errorf("unproven-reasons classification: %v", r)}
		}
	}()
	snap := analysis.Snapshot(mod)
	reasons, _ := classify(prog, srcs, snap, nil)
	res = snap.Result
	for i, r := range reasons {
		code, hint := r.Code, r.Hint
		res.Checks[i].Reason, res.Checks[i].Hint = &code, &hint
	}
	return res, nil
}

func emitAsm(req Request, wire, level string, srcs []*source.File, stdout, stderr io.Writer) int {
	asm, ds, err := native.EmitAsmWithOptions(srcs, native.Options{Triple: req.Target, Opt: level})
	if err != nil {
		return internal(req, wire, &InternalError{Err: err}, stdout, stderr)
	}
	if len(ds) > 0 {
		return respond(stdout, wire, nil, ds)
	}
	return respond(stdout, wire, diag.EmitAsmResult{Target: req.Target, Asm: asm}, nil)
}

func showEffects(req Request, wire, optLevel string, srcs []*source.File, stdout, stderr io.Writer) int {
	_, mod, ds, err := showProgram(srcs, optLevel, req.Target)
	if err != nil {
		return internal(req, wire, err, stdout, stderr)
	}
	if len(ds) > 0 {
		return respond(stdout, wire, nil, ds)
	}
	return respond(stdout, wire, analysis.Effects(mod, req.Target), nil)
}

// applyStructuredEdit implements apply-structured-edit (§16): all-or-nothing
// application, then the new sources with the diagnostics of a check on them.
func applyStructuredEdit(req Request, wire, _ string, srcs []*source.File, stdout, stderr io.Writer) int {
	if req.Edit == nil {
		return failAt(stdout, wire, "API_MALFORMED_REQUEST", "apply-structured-edit requires an edit")
	}
	changed, failure := edit.Apply(srcs, req.Edit.Ops)
	if failure != nil {
		d := diag.New(failure.Code, req.Files[0], diag.Span{}, "%s", failure.Message)
		idx := failure.Index
		d.OpIndex = &idx
		return respond(stdout, wire, nil, []diag.Diagnostic{d})
	}
	var edited []*source.File
	result := diag.ApplyEditResult{Files: []diag.EditedFile{}, Applied: len(req.Edit.Ops)}
	for _, f := range srcs {
		if nb, ok := changed[f.Name]; ok {
			nf := &source.File{Name: f.Name, Bytes: nb}
			edited = append(edited, nf)
			formatted := false
			if out, fds := format.Format(nf); len(fds) == 0 && string(out) == string(nb) {
				formatted = true
			}
			result.Files = append(result.Files, diag.EditedFile{File: f.Name, Source: string(nb), Formatted: formatted})
		} else {
			edited = append(edited, f)
		}
	}
	// Check word-sized literals for the selected target. An edit may
	// describe an unfinished library with no exports yet.
	ds, err := checkFilesForTarget(edited, req.Target)
	if err != nil {
		return internal(req, wire, err, stdout, stderr)
	}
	if ds == nil {
		ds = []diag.Diagnostic{}
	}
	if err := diag.WriteAt(stdout, wire, diag.Response{OK: true, Result: result, Diagnostics: ds}); err != nil {
		return 3
	}
	return 0
}
