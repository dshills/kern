package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/backend/wasm"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/frontend"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/target"
)

const wasmHostHint = "wasm64 builds a library; call its exports from a WebAssembly host"

// showProgram keeps inspection usable even when the library has no exports.
func showProgram(srcs []*source.File, level, triple string) (*resolve.Program, *ir.Module, []diag.Diagnostic, error) {
	if triple != target.Wasm64 {
		return buildProg(srcs, level, opt.OptionsFor(level))
	}
	return lowerWasm(srcs, level, opt.OptionsFor(level))
}

func lowerWasm(srcs []*source.File, level string, options opt.Options) (*resolve.Program, *ir.Module, []diag.Diagnostic, error) {
	p := resolve.ResolveFor(srcs, level == "release")
	if len(p.Diags) > 0 {
		return nil, nil, p.Diags, nil
	}
	if err := analysis.SelectWasmEntry(p); err != nil {
		return nil, nil, nil, &InternalError{Err: err}
	}
	mod, ds := frontend.Lower(p, nil, lower.Options{})
	if len(ds) > 0 {
		return nil, nil, ds, nil
	}
	if err := opt.Run(mod, options); err != nil {
		return nil, nil, nil, &InternalError{Err: err}
	}
	return p, mod, nil, nil
}

// prepareWasm is shared by check (including cache hits), dev, emit-asm and
// build. Keep program and test budgets separate and decide eligibility on
// a validated module before any proof pass or inlining.
func prepareWasm(pr project.Result, level string) (mod *ir.Module, exports []target.Export, ds []diag.Diagnostic, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &InternalError{Err: fmt.Errorf("wasm64 preparation: %v", r)}
		}
	}()
	var files []*source.File
	entries := map[string]bool{}
	for i, s := range pr.Files {
		if !project.TestFile(s.Name) {
			files = append(files, s)
			if i < pr.Entry {
				entries[s.Name] = true
			}
		}
	}
	if len(entries) == 0 {
		return nil, nil, []diag.Diagnostic{diag.New("WASM_ENTRY", pr.Files[0].Name, diag.Span{}, "a wasm64 library needs an extern \"C\" definition and no main function")}, nil
	}
	p, plain, ds, err := lowerWasm(files, level, opt.Options{SkipProve: true})
	if err != nil || len(ds) != 0 {
		return nil, nil, ds, err
	}
	deps := budgetDefaults()
	deps.lower = func(files []*source.File, level string) (*ir.Module, []diag.Diagnostic, error) {
		_, m, ds, err := showProgram(files, level, target.Wasm64)
		return m, ds, err
	}
	if ds, err = budgetDiags(pr.Files, level, target.Wasm64, deps); err != nil || len(ds) > 0 {
		return nil, nil, ds, err
	}
	if pr.Manifest != nil && pr.Manifest.Caps != nil {
		cp, cm := p, plain
		if level == "release" {
			cp, cm, ds, err = lowerWasm(files, "debug", opt.Options{SkipProve: true})
			if err != nil || len(ds) > 0 {
				return nil, nil, ds, err
			}
		}
		if ds = analysis.CheckCapabilities(cp, cm, entries, pr.Manifest); len(ds) > 0 {
			return nil, nil, ds, nil
		}
	}
	mod, exports, ds, err = analysis.WasmLibrary(p, plain)
	if err != nil {
		err = &InternalError{Err: err}
	}
	return
}

func wasmCommand(req Request, wire string, pr project.Result, cfg target.Config, opts wasm.Options, stdout, stderr io.Writer) int {
	for _, file := range pr.Files {
		if project.TestFile(file.Name) {
			return failAt(stdout, wire, "CLI_INVALID_FLAGS", "test file %s is not a library input", file.Name)
		}
	}
	mod, exports, ds, err := prepareWasm(pr, opts.Opt)
	if err != nil {
		return internal(req, wire, err, stdout, stderr)
	}
	if len(ds) != 0 {
		return respond(stdout, wire, nil, ds)
	}
	if err := opt.Run(mod, opt.ExecOptionsFor(opts.Opt)); err != nil {
		return internal(req, wire, &InternalError{Err: err}, stdout, stderr)
	}
	text, errs := llvm.EmitWith(mod, llvm.Options{Wasm: true, Triple: cfg.Triple, StackBytes: cfg.StackBytes, Release: opts.Opt == "release"})
	if len(errs) > 0 {
		return internal(req, wire, &InternalError{Err: errors.Join(errs...)}, stdout, stderr)
	}
	opts.StackBytes = cfg.StackBytes
	opts.Inputs = pr.Names()
	if pr.Manifest != nil {
		opts.Inputs = append(opts.Inputs, pr.Manifest.Path)
	}
	var asm string
	if req.Command == "emit-asm" {
		asm, ds, err = wasm.Assembly(text, opts)
	} else {
		ds, err = wasm.Build(text, exports, opts)
	}
	if err != nil {
		return internal(req, wire, &InternalError{Err: err}, stdout, stderr)
	}
	if req.Command == "emit-asm" || len(ds) > 0 {
		return respond(stdout, wire, diag.EmitAsmResult{Target: cfg.Triple, Asm: asm}, ds)
	}
	return 0
}

func wasmProject(m *project.Manifest) bool {
	cfg, err := target.Resolve("", "", 0, m)
	return err != nil || cfg.Library()
}
