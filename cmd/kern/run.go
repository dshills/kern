package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/frontend"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// BuildOptions are the configuration dimensions of PLAN.md §0.
type BuildOptions struct {
	Opt string // debug | release
	// NoStackCheck drops the freestanding prologue stack check (an unsafe
	// build option: stack overflow becomes a trusted-boundary obligation).
	NoStackCheck bool
	// ElideChecks drops runtime checks: measurement only (PLAN.md 4.4).
	ElideChecks bool
	// Debug emits DWARF line information.
	Debug      bool
	Env        string // hosted | freestanding
	TestHooks  bool
	StackBytes int
	// optSet and envSet record an explicit --opt or --env, which overrides
	// the manifest's value (specs/module-discovery/SPEC.md R23).
	optSet, envSet bool
	// stackSet: StackBytes came from --stack-bytes or the manifest, not
	// from the default (specs/runtime RC2)
	stackSet, stackFlag bool
	// Backtrace: the default trap handler writes a backtrace unless
	// KERN_BACKTRACE=0 (specs/runtime RE2)
	Backtrace bool
	// Board, LinkerScript and HeapBytes configure a freestanding image
	// (specs/runtime RJ1); a flag's path is as given, a manifest's is
	// joined to the project root by the build. boardFlag, scriptFlag and
	// heapFlag record that a flag set them, which overrides the manifest.
	Board, LinkerScript, Startup                 string
	HeapBytes                                    int
	boardFlag, scriptFlag, heapFlag, startupFlag bool
}

// applyManifest takes the manifest's opt and env where no flag set them.
func (o *BuildOptions) applyManifest(m *project.Manifest) {
	if m == nil {
		return
	}
	if !o.optSet && m.Opt != nil {
		o.Opt = *m.Opt
	}
	if !o.envSet && m.Env != nil {
		o.Env = *m.Env
	}
	if !o.stackFlag && m.StackBytes != nil {
		o.StackBytes, o.stackSet = *m.StackBytes, true
	}
}

// stackBytesFromEnv is KERN_STACK_BYTES when it holds an accepted value
// (a decimal integer of 1 to 10 digits in range), as the hosted runtime
// reads it; the interpreter's simulated stack follows the same sources as
// a native program's (specs/runtime RC2).
func stackBytesFromEnv() (int, bool) {
	s := os.Getenv("KERN_STACK_BYTES")
	if s == "" || len(s) > 10 {
		return 0, false
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if n < project.StackBytesMin || n > project.StackBytesMax {
		return 0, false
	}
	return n, true
}

func (o BuildOptions) effectiveStackBytes() int {
	if n, ok := stackBytesFromEnv(); ok {
		return n
	}
	return o.StackBytes
}

// load discovers the program's files from the named ones, or from the
// manifest when none is named, and writes the single JSON response for a
// failure. It returns the result and whether the caller may go on.
func load(files []string, stdout io.Writer) (project.Result, bool) {
	cwd, _ := os.Getwd()
	pr := project.Load(cwd, files)
	if len(pr.Diags) > 0 {
		_ = diag.Write(stdout, diag.Response{SchemaVersion: diag.SchemaVersion, OK: false, Result: nil, Diagnostics: pr.Diags})
		return pr, false
	}
	return pr, true
}

// Build resolves, checks, lowers and validates a program for the analysis
// commands. Diagnostics are returned for user errors; a validator failure
// is an internal error.
func Build(srcs []*source.File, optLevel string) (*ir.Module, []diag.Diagnostic, error) {
	_, mod, ds, err := buildProg(srcs, optLevel, opt.OptionsFor(optLevel))
	return mod, ds, err
}

// buildExec is Build for a program that runs: with the library inliner in
// release (specs/inline-library).
func buildExec(srcs []*source.File, optLevel string) (*ir.Module, []diag.Diagnostic, error) {
	_, mod, ds, err := compileProgram(srcs, optLevel, opt.ExecOptionsFor(optLevel), true)
	return mod, ds, err
}

// buildProg also returns the resolved program the module
// was lowered from, for a caller that reads the source too (the
// unproven-reasons classification).
func buildProg(srcs []*source.File, optLevel string, o opt.Options) (*resolve.Program, *ir.Module, []diag.Diagnostic, error) {
	return compileProgram(srcs, optLevel, o, false)
}

func compileProgram(srcs []*source.File, optLevel string, o opt.Options, executable bool) (*resolve.Program, *ir.Module, []diag.Diagnostic, error) {
	prog := resolve.ResolveFor(srcs, optLevel == "release")
	var entry func(*resolve.Program) []diag.Diagnostic
	if executable {
		entry = check.Entry
	}
	mod, ds := frontend.Lower(prog, entry, lower.Options{})
	if len(ds) > 0 {
		return nil, nil, ds, nil
	}
	if err := opt.Run(mod, o); err != nil {
		return nil, nil, nil, &InternalError{Err: fmt.Errorf("IR validation after %v", err)}
	}
	return prog, mod, nil, nil
}

// parseRunArgs separates the run subcommand's flags, files and program args.
func parseRunArgs(args []string) (BuildOptions, []string, []string, error) {
	opts := BuildOptions{Opt: "debug", Env: "hosted", StackBytes: 8 << 20}
	var files, prog []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			prog = args[i+1:]
			i = len(args)
		case a == "--test-hooks":
			opts.TestHooks = true
		case a == "--unsafe-no-stack-check":
			opts.NoStackCheck = true
		case a == "--unsafe-elide-checks":
			opts.ElideChecks = true
		case a == "--debug":
			opts.Debug = true
		case a == "--backtrace":
			opts.Backtrace = true
		case strings.HasPrefix(a, "--opt="), strings.HasPrefix(a, "--env="), strings.HasPrefix(a, "--stack-bytes="), strings.HasPrefix(a, "--board="), strings.HasPrefix(a, "--linker-script="), strings.HasPrefix(a, "--heap-bytes="), strings.HasPrefix(a, "--startup="):
			k, v, _ := strings.Cut(a, "=")
			switch k {
			case "--board", "--linker-script", "--startup":
				if v == "" {
					return opts, nil, nil, fmt.Errorf("%s needs a file", k)
				}
				switch k {
				case "--board":
					opts.Board, opts.boardFlag = v, true
				case "--linker-script":
					opts.LinkerScript, opts.scriptFlag = v, true
				default:
					opts.Startup, opts.startupFlag = v, true
				}
			case "--heap-bytes":
				n, err := strconv.Atoi(v)
				if err != nil || strings.TrimLeft(v, "0123456789") != "" || !project.HeapBytesValid(int64(n)) {
					return opts, nil, nil, fmt.Errorf("--heap-bytes must be a positive multiple of 16 up to %d", project.HeapBytesMax)
				}
				opts.HeapBytes, opts.heapFlag = n, true
			case "--opt":
				if v != "debug" && v != "release" {
					return opts, nil, nil, fmt.Errorf("--opt must be debug or release")
				}
				opts.Opt, opts.optSet = v, true
			case "--env":
				if v != "hosted" && v != "freestanding" && v != "wasm" {
					return opts, nil, nil, fmt.Errorf("--env must be hosted, freestanding or wasm")
				}
				opts.Env, opts.envSet = v, true
			case "--stack-bytes":
				n, err := strconv.Atoi(v)
				if err != nil || n < project.StackBytesMin || n > project.StackBytesMax || strings.TrimLeft(v, "0123456789") != "" {
					return opts, nil, nil, fmt.Errorf("--stack-bytes must be a whole number from %d to %d", project.StackBytesMin, project.StackBytesMax)
				}
				opts.StackBytes, opts.stackSet, opts.stackFlag = n, true, true
			}
		case strings.HasPrefix(a, "-"):
			return opts, nil, nil, fmt.Errorf("unknown flag %s", a)
		default:
			files = append(files, a)
		}
	}
	if opts.TestHooks && opts.Opt == "release" {
		return opts, nil, nil, fmt.Errorf("--test-hooks requires --opt debug")
	}
	return opts, files, prog, nil // no file named: the manifest's entry (project.Load)
}

// runHosted is run's hosted-only evaluation; tests replace it.
var runHosted = hostedDefaults()

// runProgram implements `kern run`: check failures write the JSON response
// to stdout and exit 2; otherwise stdout belongs to the program, a trap
// writes its record to stderr and exits 134.
func runProgram(args []string, stdout, stderr io.Writer, profile bool) int {
	opts, named, progArgs, err := parseRunArgs(args)
	if err != nil {
		return fail(stdout, "CLI_INVALID_FLAGS", "%v", err)
	}
	if opts.boardFlag || opts.scriptFlag || opts.heapFlag || opts.startupFlag {
		return fail(stdout, "CLI_INVALID_FLAGS", "--board, --linker-script, --startup and --heap-bytes configure an image: they are options of kern build")
	}
	pr, ok := load(named, stdout)
	if !ok {
		return 2
	}
	if opts.Env == "wasm" || wasmProject(pr.Manifest) {
		return fail(stdout, "CLI_INVALID_FLAGS", wasmHostHint)
	}
	opts.applyManifest(pr.Manifest)
	if opts.TestHooks && opts.Opt == "release" {
		return fail(stdout, "CLI_INVALID_FLAGS", "--test-hooks requires --opt debug")
	}
	srcs, files := pr.Files, pr.Names()
	mod, ds, err := buildExec(srcs, opts.Opt)
	req := Request{SchemaVersion: diag.SchemaVersion, Command: "run", Files: files}
	if err != nil {
		return internal(req, diag.SchemaVersion, err, stdout, stderr)
	}
	if len(ds) > 0 {
		_ = diag.Write(stdout, diag.Response{SchemaVersion: diag.SchemaVersion, OK: false, Result: nil, Diagnostics: ds})
		return 2
	}
	if mod.Entry == "" {
		return fail(stdout, "CLI_INVALID_FLAGS", "program has no main function")
	}
	if opts.Env == "freestanding" {
		// the interpreter emulates hosted entries a freestanding image has
		// not, so the program is refused before it runs (Rule 6.8)
		given := ""
		if m := pr.Manifest; m != nil && m.Target != nil {
			given = *m.Target
		}
		hds, err := hostedDiags(srcs, opts.Opt, freestandingTriple(given), runHosted)
		if err != nil {
			return internal(req, diag.SchemaVersion, err, stdout, stderr)
		}
		if len(hds) > 0 {
			_ = diag.Write(stdout, diag.Response{SchemaVersion: diag.SchemaVersion, OK: false, Result: nil, Diagnostics: hds})
			return 2
		}
	}
	if pr.Manifest != nil && pr.Manifest.Caps != nil {
		cds, err := capsDiags(srcs, pr.Entry, pr.Manifest)
		if err != nil {
			return internal(req, diag.SchemaVersion, err, stdout, stderr)
		}
		if len(cds) > 0 {
			_ = diag.Write(stdout, diag.Response{SchemaVersion: diag.SchemaVersion, OK: false, Result: nil, Diagnostics: cds})
			return 2
		}
	}
	it := interp.New(mod, files[0], stdout, stderr)
	it.SetArgs(append([]string{files[0]}, progArgs...))
	it.TestHooks = opts.TestHooks
	it.Freestanding = opts.Env == "freestanding"
	it.SetIdentityTags(opts.Opt != "release")
	it.SetStackLimit(opts.effectiveStackBytes())
	// the backtrace: --backtrace, which KERN_BACKTRACE overrides either
	// way, as natively
	bt := opts.Backtrace
	switch os.Getenv("KERN_BACKTRACE") {
	case "1":
		bt = true
	case "0":
		bt = false
	}
	it.SetBacktrace(bt)
	if profile {
		counts := interp.NewProfile()
		it.SetCoverage(counts)
		defer func() { _ = json.NewEncoder(stderr).Encode(counts.Functions(mod)) }()
	}
	it.SetOwnsProcess(ownsProcess)
	return it.Run()
}

// emitIR implements the emit-ir machine command.
func emitIR(req Request, wire, optLevel string, srcs []*source.File, stdout, stderr io.Writer) int {
	_, mod, ds, err := showProgram(srcs, optLevel, req.Target)
	if err != nil {
		return internal(req, wire, err, stdout, stderr)
	}
	if len(ds) > 0 {
		_ = diag.WriteAt(stdout, wire, diag.Response{OK: false, Result: nil, Diagnostics: ds})
		return 2
	}
	resp := diag.Response{OK: true, Result: diag.EmitIRResult{IR: ir.Print(mod)}, Diagnostics: []diag.Diagnostic{}}
	if err := diag.WriteAt(stdout, wire, resp); err != nil {
		return 3
	}
	return 0
}
