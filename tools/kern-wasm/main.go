// Command kern-wasm is an experimental library driver for the Go compiler.
// It deliberately bypasses both native executable startup and the C runtimes.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
)

// Kern's layout package assumes 8-byte pointers, including inside aggregates.
const triple = "wasm64-unknown-unknown"

func main() {
	out := flag.String("o", "", "output .wasm file")
	flag.Parse()
	if flag.NArg() == 0 || filepath.Ext(*out) != ".wasm" {
		fmt.Fprintln(os.Stderr, "usage: kern-wasm -o file.wasm file.kern [more.kern ...]")
		os.Exit(2)
	}
	if err := build(flag.Args(), *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func diagnostics(ds []diag.Diagnostic) error {
	lines := make([]string, len(ds))
	for i, d := range ds {
		lines[i] = diag.Render(d)
	}
	return errors.New(strings.Join(lines, "\n"))
}

func compile(files []string) (string, []string, error) {
	pr := project.Load(".", files)
	if len(pr.Diags) != 0 {
		return "", nil, diagnostics(pr.Diags)
	}
	prog := resolve.ResolveFor(pr.Files, true)
	if len(prog.Diags) != 0 {
		return "", nil, diagnostics(prog.Diags)
	}
	if ds := check.Check(prog); len(ds) != 0 {
		return "", nil, diagnostics(ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) != 0 {
		return "", nil, diagnostics(ds)
	}
	if mod.Entry != "" {
		return "", nil, errors.New("expected a library without main")
	}
	var exports []string
	for _, f := range mod.Funcs {
		if f.Extern == "" || len(f.Blocks) == 0 {
			continue
		}
		if name, ok := strings.CutPrefix(f.Name, mod.Name+"."); ok {
			exports = append(exports, name)
		}
	}
	if len(exports) == 0 {
		return "", nil, errors.New(`define at least one extern "C" function with a body in the entry module`)
	}
	if err := opt.Run(mod, opt.ExecOptionsFor("release")); err != nil {
		return "", nil, err
	}
	// Freestanding omits the native fault handler's data prefixes in code.
	// No board startup or stack-limit global is linked into this library.
	ir, errs := llvm.EmitWith(mod, llvm.Options{Triple: triple, Freestanding: true, Release: true})
	return ir, exports, errors.Join(errs...)
}

func build(files []string, out string) error {
	ir, exports, err := compile(files)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "kern-wasm-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ll := filepath.Join(dir, "module.ll")
	obj := filepath.Join(dir, "module.o")
	imports := filepath.Join(dir, "imports")
	if err := os.WriteFile(ll, []byte(ir), 0600); err != nil {
		return err
	}
	if err := os.WriteFile(imports, []byte("kern_trap\n"), 0600); err != nil {
		return err
	}
	if err := run("clang", "--target="+triple, "-O2", "-c", ll, "-o", obj); err != nil {
		return err
	}
	args := []string{"-mwasm64", "--no-entry", "--stack-first", "--export-memory",
		"--fatal-warnings", "--allow-undefined-file=" + imports, "--strip-all", "-o", out, obj}
	for _, name := range exports {
		args = append(args, "--export="+name)
	}
	return run("wasm-ld", args...)
}

func run(tool string, args ...string) error {
	log, err := exec.Command(tool, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w\n%s", tool, err, log)
	}
	return nil
}
