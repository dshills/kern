// Command kern is the kern compiler driver. Phase 0 provides `check`;
// `format` prints the canonical form of each file (spec/format.md).
//
// Machine-API form (spec §7): `kern check < request.json > response.json`.
// Convenience form: `kern check file.kern...` builds the request from the
// arguments. Exit codes: 0 success, 2 diagnostics or user error, 3 internal.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/backend/wasm"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/format"
	"github.com/dshills/kern/compiler/heapfloor"
	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/target"
	"github.com/dshills/kern/compiler/testrun"
)

// Request is the §7 machine-API request (compiler/diag/schema.go).
type Request = diag.Request

// ownsProcess is set when this process is the kern command itself, and
// not a test calling run: a program `kern run` interprets then has the
// process's signals to itself.
var ownsProcess bool

func main() {
	ownsProcess = true
	// Keep the default collector settings for long-lived sessions.
	if len(os.Args) < 2 || (os.Args[1] != "lsp" && os.Args[1] != "dev") {
		heapfloor.Set(heapfloor.Default)
	}
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "usage: kern <command> [flags] [files...]")
	_, _ = fmt.Fprintln(w, "")
	_, _ = fmt.Fprintln(w, "Commands:")
	_, _ = fmt.Fprintln(w, "  new <directory>       create a program and test in a new directory")
	_, _ = fmt.Fprintln(w, "  guide [topic]         read the offline guide or use guide --search TERM")
	_, _ = fmt.Fprintln(w, "  doctor                inspect host tools and available WebAssembly targets")
	_, _ = fmt.Fprintln(w, "  check                 parse, resolve, type-check and ownership-check")
	_, _ = fmt.Fprintln(w, "  dev                   watch, check and run interpreter tests (dev --help)")
	_, _ = fmt.Fprintln(w, "  format                canonical source formatting (-w/--write updates files in place)")
	_, _ = fmt.Fprintln(w, "  run                   execute in the reference interpreter")
	_, _ = fmt.Fprintln(w, "  build                 compile a native executable, board image or WebAssembly library (build --help)")
	_, _ = fmt.Fprintln(w, "    --target=wasm32     build a browser-compatible library with 32-bit pointers")
	_, _ = fmt.Fprintln(w, "    --target=wasm64     build a Memory64 library with 64-bit pointers")
	_, _ = fmt.Fprintln(w, "    --cache=DIR         reuse unchanged hosted LLVM objects in a private directory")
	_, _ = fmt.Fprintln(w, "  test                  run test_* functions across interpreter and native builds")
	_, _ = fmt.Fprintln(w, "    --clock-ns=N        start each interpreter test with virtual time N")
	_, _ = fmt.Fprintln(w, "    --fuzz              use interpreter coverage to guide property inputs")
	_, _ = fmt.Fprintln(w, "    --capture           save failing inputs for future test and dev runs")
	_, _ = fmt.Fprintln(w, "  bench                 time a command and compare equivalent stdout (-- APP [--vs BASELINE])")
	_, _ = fmt.Fprintln(w, "  profile               run with interpreter function counts on stderr")
	_, _ = fmt.Fprintln(w, "  gate                  compare reach costs against kern.gate.json (--update writes it)")
	_, _ = fmt.Fprintln(w, "  debug                 build with DWARF info and launch lldb with kern-own")
	_, _ = fmt.Fprintln(w, "  lsp                   run the language server on stdin/stdout")
	_, _ = fmt.Fprintln(w, "  version               print compiler version and supported schema versions")
	_, _ = fmt.Fprintln(w, "  emit-ir, emit-asm     emit semantic IR or target assembly")
	_, _ = fmt.Fprintln(w, "  explain-ownership     show ownership state, drop points and accesses for a span or --line=N")
	_, _ = fmt.Fprintln(w, "  show-layout, show-copies, show-allocations, show-bounds-checks, show-effects, show-reach")
	_, _ = fmt.Fprintln(w, "  apply-structured-edit apply a machine-API semantic edit")
	_, _ = fmt.Fprintln(w, "")
	_, _ = fmt.Fprintln(w, "Files default to the entry of kern.mod, which marks the project root and may set")
	_, _ = fmt.Fprintln(w, "entry, opt, env, target, output, stack_bytes, board, linker_script, startup and heap_bytes.")
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	cmd := args[0]
	if len(args) == 2 && ((cmd == "help" && args[1] == "build") ||
		(cmd == "build" && (args[1] == "--help" || args[1] == "-h"))) {
		_, _ = io.WriteString(stdout, buildUsage)
		return 0
	}
	if cmd == "help" || cmd == "--help" || cmd == "-h" {
		if len(args) > 1 {
			return fail(stdout, "CLI_INVALID_FLAGS", "%s takes no further arguments (got %s)", cmd, args[1])
		}
		printUsage(stdout)
		return 0
	}
	switch cmd {
	case "bench":
		return benchCommand(args[1:], stdout)
	case "new":
		return newProject(args[1:], stdout)
	case "guide":
		return guideCommand(args[1:], stdout)
	case "doctor":
		return doctorCommand(args[1:], stdout)
	}
	if cmd == "version" {
		return versionCommand(args[1:], currentIdentity(), stdout)
	}
	if cmd == "--version" {
		return dashVersion(args[1:], stdout)
	}
	if cmd == "profile" || cmd == "run" || cmd == "test" || cmd == "debug" || cmd == "dev" {
		for _, arg := range args[1:] {
			if arg == "--" {
				break
			}
			if arg == "--env=wasm" || strings.HasPrefix(arg, "--target=") && target.IsWasm(strings.TrimPrefix(arg, "--target=")) {
				return fail(stdout, "CLI_INVALID_FLAGS", wasmHostHint)
			}
		}
	}
	if cmd == "profile" || cmd == "run" {
		return runProgram(args[1:], stdout, stderr, cmd == "profile")
	}
	if cmd == "build" {
		return buildCommand(args[1:], stdout, stderr)
	}
	if cmd == "debug" {
		return debugCommand(args[1:], stdout, stderr)
	}
	if cmd == "gate" {
		return gateCommand(args[1:], stdout, stderr)
	}
	if cmd == "test" {
		return testCommand(args[1:], stdout, stderr)
	}
	if cmd == "dev" {
		return devCommand(args[1:], stdin, stdout)
	}
	if cmd == "lsp" {
		return lspCommand(args[1:], stdin, stdout, stderr)
	}
	human := false
	writeInPlace := false
	cliTarget := ""
	cacheDir := ""
	lineSpan := 0
	wire := diag.SchemaVersion // the response's wire version: the request's once read, else the newest
	cfg := incremental.Config{Opt: "debug", Env: "hosted"}
	optSet, envSet := false, false
	var files, roots []string
	for _, a := range args[1:] {
		if a == "-w" || a == "--write" {
			if cmd != "format" {
				return fail(stdout, "CLI_INVALID_FLAGS", "%s is a flag of format", a)
			}
			writeInPlace = true
			continue
		}
		if strings.HasPrefix(a, "--root=") {
			// show-reach: the roots, as the request's `roots`
			if cmd != "show-reach" {
				return fail(stdout, "CLI_INVALID_FLAGS", "--root is a flag of show-reach and of gate --update")
			}
			roots = append(roots, strings.TrimPrefix(a, "--root="))
			continue
		}
		if a == "--human" {
			human = true
			continue
		}
		if strings.HasPrefix(a, "--target=") {
			cliTarget = strings.TrimPrefix(a, "--target=")
			continue
		}
		if strings.HasPrefix(a, "--cache=") {
			cacheDir = strings.TrimPrefix(a, "--cache=")
			continue
		}
		if strings.HasPrefix(a, "--line=") {
			// explain-ownership convenience: the span of one source line of the first file
			if n, err := strconv.Atoi(strings.TrimPrefix(a, "--line=")); err == nil && n > 0 {
				lineSpan = n
			} else {
				return fail(stdout, "CLI_INVALID_FLAGS", "--line must be a positive integer")
			}
			continue
		}
		if strings.HasPrefix(a, "--opt=") || strings.HasPrefix(a, "--env=") {
			k, v, _ := strings.Cut(a, "=")
			if (k == "--opt" && v != "debug" && v != "release") || (k == "--env" && v != "hosted" && v != "freestanding" && v != "wasm") {
				return fail(stdout, "CLI_INVALID_FLAGS", "%s must be %s", k, map[string]string{"--opt": "debug or release", "--env": "hosted, freestanding or wasm"}[k])
			}
			if k == "--opt" {
				cfg.Opt, optSet = v, true
			} else {
				cfg.Env, envSet = v, true
			}
			continue
		}
		if len(a) > 1 && a[0] == '-' {
			return fail(stdout, "CLI_INVALID_FLAGS", "unknown flag %s", a)
		}
		files = append(files, a)
	}
	if !phase2Commands[cmd] {
		return fail(stdout, "API_UNKNOWN_COMMAND", "unknown command %q", cmd)
	}
	var req Request
	if len(files) > 0 {
		req = Request{SchemaVersion: diag.SchemaVersion, Command: cmd, Files: files}
	} else {
		dec := json.NewDecoder(stdin)
		switch err := dec.Decode(&req); {
		case errors.Is(err, io.EOF):
			// no request on standard input: the manifest's entry files
			req = Request{SchemaVersion: diag.SchemaVersion, Command: cmd}
		case err != nil:
			return fail(stdout, "API_MALFORMED_REQUEST", "request is not valid JSON: %v", err)
		default:
			if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
				return fail(stdout, "API_MALFORMED_REQUEST", "request must be exactly one JSON document")
			}
			// a request of a known version is answered at that version
			// from here on, failures included
			if diag.Supported(req.SchemaVersion) {
				wire = req.SchemaVersion
			}
			if req.Command != "" && req.Command != cmd {
				return failAt(stdout, wire, "API_UNKNOWN_COMMAND", "request command %q does not match %q", req.Command, cmd)
			}
		}
	}
	if !diag.Supported(req.SchemaVersion) {
		return fail(stdout, "API_UNSUPPORTED_SCHEMA", "schema_version %q is not supported (want one of %s)", req.SchemaVersion, strings.Join(diag.Accepted, ", "))
	}
	wire = req.SchemaVersion
	if req.Command != "" && req.Command != cmd {
		return failAt(stdout, wire, "API_UNKNOWN_COMMAND", "unknown command %q", req.Command)
	}
	if cmd == "show-reach" {
		// the command is 0.6's: an older version does not have it; and it
		// needs a root
		if diag.Before06(wire) {
			return failAt(stdout, wire, "API_UNKNOWN_COMMAND", "show-reach is a command of schema_version 0.6")
		}
		if len(roots) > 0 {
			req.Roots = append(req.Roots, roots...)
		}
		if len(req.Roots) == 0 {
			return failAt(stdout, wire, "API_MALFORMED_REQUEST", "show-reach needs at least one root (`roots` in the request, or --root=NAME)")
		}
	}
	cliTarget, req.Target = target.Canonical(cliTarget), target.Canonical(req.Target)
	if cliTarget != "" && req.Target != "" && cliTarget != req.Target {
		return failAt(stdout, wire, "API_TARGET_CONFLICT", "CLI --target %s differs from the request target %s", cliTarget, req.Target)
	}
	// the program's files: the request's, or the manifest's entry, and the
	// files of every module they import (specs/module-discovery/SPEC.md)
	cwd, _ := os.Getwd()
	if len(req.Files) == 0 {
		// an empty file list is the manifest's entry; without a manifest
		// the request names no files, as before discovery
		if _, _, found := project.FindRoot(cwd, nil); !found {
			return failAt(stdout, wire, "API_NO_FILES", "request names no files and no %s is in the working directory or its ancestors", project.ManifestName)
		}
	}
	var pr project.Result
	switch cmd {
	case "format":
		pr = project.Entries(cwd, req.Files) // formatting rewrites the entry files and needs no other
	case "check":
		// check loads the program's test files as kern test does and
		// reports their errors too (specs/editor-nav R5)
		pr = project.LoadTests(cwd, req.Files)
	default:
		pr = project.Load(cwd, req.Files)
	}
	if len(pr.Diags) > 0 {
		return endWith(human, wire, pr.Diags, stdout)
	}
	if m := pr.Manifest; m != nil && !optSet && m.Opt != nil {
		cfg.Opt = *m.Opt
	}
	if cliTarget != "" {
		req.Target = cliTarget
	}
	env := ""
	if envSet {
		env = cfg.Env
	}
	selected, err := target.Resolve(req.Target, env, 0, pr.Manifest)
	if err != nil {
		return failAt(stdout, wire, "CLI_INVALID_FLAGS", "%v", err)
	}
	req.Target, cfg.Env = selected.Triple, selected.Env
	if selected.Library() && cmd == "emit-asm" {
		req.Files = pr.Names()
		return wasmCommand(req, wire, pr, selected, wasm.Options{Opt: cfg.Opt}, stdout, stderr)
	}
	givenTarget := req.Target // a freestanding check builds for it, else the bare-metal default
	if req.Target == "" {
		req.Target = native.HostTriple()
	}
	srcs := pr.Files
	req.Files = pr.Names()
	if lineSpan > 0 && len(srcs) > 0 {
		req.Span = &diag.RequestSpan{File: srcs[0].Name, Start: lineStart(srcs[0].Bytes, lineSpan), End: lineEnd(srcs[0].Bytes, lineSpan)}
	}
	if cmd == "format" {
		return runFormat(req, wire, srcs, human, writeInPlace, stdout, stderr)
	}
	if cmd == "emit-ir" {
		return emitIR(req, wire, cfg.Opt, srcs, stdout, stderr)
	}
	if cmd == "explain-ownership" {
		return explainOwnership(req, wire, srcs, stdout, stderr)
	}
	if fn, ok := analysisCommands[cmd]; ok {
		return fn(req, wire, cfg.Opt, srcs, stdout, stderr)
	}
	cfg.Target = req.Target
	return runCheck(req, wire, srcs, human, cacheDir, cfg, freestandingTriple(givenTarget), stdout, stderr, checkDeps{budget: budgetDefaults(), hosted: hostedDefaults(), manifest: pr.Manifest, entryCount: pr.Entry})
}

// checkDeps are runCheck's dependencies: the budget evaluation's, in
// freestanding mode the hosted-only evaluation's, and when a manifest sets
// "caps" the capability policy check.
type checkDeps struct {
	budget     budgetDeps
	hosted     hostedDeps
	manifest   *project.Manifest
	entryCount int
}

// runCheck is `kern check` once the request is loaded: resolution and
// checking (through the cache when cacheDir is set), the test files'
// static diagnostics and, for a clean program whose files declare a
// budget, the budgets at cfg's level and target, lowered and classified
// with deps (spec §7.6). In freestanding mode a clean program is also evaluated for
// calls that need the hosted runtime, on fsTriple (Rule 6.8,
// specs/freestanding-availability F3); in hosted mode never.
func runCheck(req Request, wire string, srcs []*source.File, human bool, cacheDir string, cfg incremental.Config, fsTriple string, stdout, stderr io.Writer, deps checkDeps) int {
	var ds []diag.Diagnostic
	var err error
	if cacheDir != "" {
		// incremental checking through the per-module cache (PLAN.md 4.1)
		ds, _, err = incremental.Check(cacheDir, srcs, cfg)
		if err != nil {
			err = &InternalError{Err: err}
		}
	} else if target.IsWasm(cfg.Target) {
		ds, err = checkFilesForTarget(srcs, cfg.Target)
	} else {
		ds, err = checkHook(srcs)
	}
	if err != nil {
		if code := internal(req, wire, err, stdout, stderr); code != 0 {
			return code
		}
	}
	ds, err = checkExtras(srcs, ds, cfg, fsTriple, deps)
	if err != nil {
		return internal(req, wire, err, stdout, stderr)
	}
	if human {
		if len(ds) == 0 {
			return 0
		}
		return endWith(true, wire, ds, stdout)
	}
	resp := diag.Response{OK: len(ds) == 0, Result: diag.CheckResult{Files: req.Files}, Diagnostics: ds}
	if err := diag.WriteAt(stdout, wire, resp); err != nil {
		return 3
	}
	if len(ds) > 0 {
		return 2
	}
	return 0
}

// Project policies and test directives are checked even on a module cache hit.
func checkExtras(srcs []*source.File, ds []diag.Diagnostic, cfg incremental.Config, fsTriple string, deps checkDeps) ([]diag.Diagnostic, error) {
	if tds := testrun.StaticDiags(srcs); len(tds) > 0 {
		ds = append(ds, tds...)
		diag.Sort(ds)
	}
	if len(ds) == 0 && target.IsWasm(cfg.Target) {
		_, _, ds, err := prepareWasm(project.Result{Files: srcs, Manifest: deps.manifest, Entry: deps.entryCount}, cfg.Opt, cfg.Target)
		return ds, err
	}
	if len(ds) == 0 && needsSpecializationCheck(srcs) {
		ds = checkSpecializations(srcs, cfg)
	}
	if len(ds) == 0 {
		bds, err := budgetDiags(srcs, cfg.Opt, cfg.Target, deps.budget)
		if err != nil {
			return nil, err
		}
		ds = bds
	}
	if len(ds) == 0 && cfg.Env == "freestanding" {
		hds, err := hostedDiags(srcs, cfg.Opt, fsTriple, deps.hosted)
		if err != nil {
			return nil, err
		}
		ds = hds
	}
	if len(ds) == 0 && deps.manifest != nil && deps.manifest.Caps != nil {
		cds, err := capsDiags(srcs, deps.entryCount, deps.manifest)
		if err != nil {
			return nil, err
		}
		ds = cds
	}
	return ds, nil
}

// runFormat formats every requested file. Any parse failure makes the whole
// request fail with the parse diagnostics (ok=false, exit 2) and no result.
// With writeInPlace set (-w/--write), each changed file is written back to disk
// only after every file formats cleanly.
func runFormat(req Request, wire string, srcs []*source.File, human, writeInPlace bool, stdout, stderr io.Writer) int {
	files, ds, err := formatHook(srcs)
	if err != nil {
		if code := internal(req, wire, err, stdout, stderr); code != 0 {
			return code
		}
	}
	if len(ds) == 0 && writeInPlace {
		for i, f := range files {
			if bytes.Equal(srcs[i].Bytes, []byte(f.Formatted)) {
				continue
			}
			mode := os.FileMode(0o644)
			if fi, serr := os.Stat(f.File); serr == nil {
				mode = fi.Mode().Perm()
			}
			if werr := os.WriteFile(f.File, []byte(f.Formatted), mode); werr != nil {
				wds := []diag.Diagnostic{diag.New("API_FILE_NOT_FOUND", f.File, diag.Span{}, "cannot write %s: %v", f.File, werr)}
				return endWith(human, wire, wds, stdout)
			}
		}
	}
	if human {
		for _, d := range ds {
			_, _ = fmt.Fprintln(stdout, diag.Render(d))
		}
		if !writeInPlace {
			for _, f := range files {
				_, _ = io.WriteString(stdout, f.Formatted)
			}
		}
		if len(ds) > 0 {
			return 2
		}
		return 0
	}
	var result any
	if len(ds) == 0 {
		result = map[string]any{"files": files}
	}
	resp := diag.Response{OK: len(ds) == 0, Result: result, Diagnostics: ds}
	if err := diag.WriteAt(stdout, wire, resp); err != nil {
		return 3
	}
	if len(ds) > 0 {
		return 2
	}
	return 0
}

// internal reports a compiler panic wrapped as InternalError (exit 3) at
// the wire version; it returns 0 for any other error.
func internal(req Request, wire string, err error, stdout, stderr io.Writer) int {
	var ie *InternalError
	if !errors.As(err, &ie) {
		return 0
	}
	_, _ = fmt.Fprintf(stderr, "{\"level\":\"error\",\"internal\":%q}\n", ie.Error())
	d := diag.New("INTERNAL", req.Files[0], diag.Span{}, "%v", ie)
	_ = diag.WriteAt(stdout, wire, diag.Response{OK: false, Result: nil, Diagnostics: []diag.Diagnostic{d}})
	return 3
}

// endWith writes diagnostics that end a command before its own work: the
// human rendering under --human, else the single JSON response at the
// wire version; exit 2.
func endWith(human bool, wire string, ds []diag.Diagnostic, w io.Writer) int {
	if human {
		for _, d := range ds {
			_, _ = fmt.Fprintln(w, diag.Render(d))
		}
		return 2
	}
	_ = diag.WriteAt(w, wire, diag.Response{OK: false, Result: nil, Diagnostics: ds})
	return 2
}

// fail writes one failure diagnostic at the newest wire version: for the
// commands without a request (run, build, debug) and for a machine
// command before its request's version is known.
func fail(w io.Writer, code diag.Code, format string, args ...any) int {
	return failAt(w, diag.SchemaVersion, code, format, args...)
}

// failAt writes one failure diagnostic at a wire version; exit 2.
func failAt(w io.Writer, wire string, code diag.Code, format string, args ...any) int {
	d := diag.New(code, "", diag.Span{}, format, args...)
	_ = diag.WriteAt(w, wire, diag.Response{OK: false, Result: nil, Diagnostics: []diag.Diagnostic{d}})
	return 2
}

// checkHook is the check entry point; tests replace it to inject failures.
var checkHook = CheckFiles

// formatHook is the format entry point; tests replace it to inject failures.
var formatHook = FormatFiles

// FormattedFile is one entry of the `format` result (spec §16).
type FormattedFile struct {
	File      string `json:"file"`
	Formatted string `json:"formatted"`
}

// FormatFiles formats each file, converting panics to InternalError. When
// any file fails to parse it returns the parse diagnostics of every failing
// file, sorted, and no formatted files.
func FormatFiles(srcs []*source.File) (files []FormattedFile, ds []diag.Diagnostic, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &InternalError{Err: fmt.Errorf("%v", r)}
		}
	}()
	for _, f := range srcs {
		out, fds := format.Format(f)
		if len(fds) > 0 {
			ds = append(ds, fds...)
			continue
		}
		files = append(files, FormattedFile{File: f.Name, Formatted: string(out)})
	}
	if len(ds) > 0 {
		diag.Sort(ds)
		return nil, ds, nil
	}
	return files, nil, nil
}

func errorf(format string, args ...any) error { return fmt.Errorf(format, args...) }

// lineStart and lineEnd give the byte span [start, end) of a 1-based line.
func lineStart(src []byte, line int) int {
	off := 0
	for n := 1; n < line && off < len(src); n++ {
		i := bytes.IndexByte(src[off:], '\n')
		if i < 0 {
			return len(src)
		}
		off += i + 1
	}
	return off
}

func lineEnd(src []byte, line int) int {
	start := lineStart(src, line)
	if i := bytes.IndexByte(src[start:], '\n'); i >= 0 {
		return start + i
	}
	return len(src)
}

// InternalError wraps a compiler panic.
type InternalError struct{ Err error }

func (e *InternalError) Error() string { return "internal: " + e.Err.Error() }
func (e *InternalError) Unwrap() error { return e.Err }

// CheckFiles resolves and checks files, converting panics to InternalError.
func CheckFiles(srcs []*source.File) ([]diag.Diagnostic, error) {
	return checkFilesForTarget(srcs, "")
}

func checkFilesForTarget(srcs []*source.File, triple string) (ds []diag.Diagnostic, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &InternalError{Err: fmt.Errorf("%v", r)}
		}
	}()
	prog := resolve.ResolveForTarget(srcs, false, triple)
	if len(prog.Diags) > 0 {
		return prog.Diags, nil
	}
	return check.Check(prog), nil
}
