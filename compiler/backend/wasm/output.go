package wasm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dshills/kern/compiler/diag"
)

func outputFailure(err error) []diag.Diagnostic {
	return []diag.Diagnostic{diag.New("WASM_OUTPUT", "", diag.Span{}, "%v", err)}
}

func parent(name string) string {
	dir, _ := filepath.Split(name)
	if dir == "" {
		return "."
	}
	return dir
}

// Check both existing files (including hard links) and names which would
// refer to the same file through two paths to the same parent directory.
func checkPaths(opts Options) error {
	var module, moduleDir os.FileInfo
	paths := []string{opts.Out}
	if opts.EmitLLVM != "" {
		paths = append(paths, opts.EmitLLVM)
	}
	for i, name := range paths {
		if name == "" {
			return errors.New("missing Wasm output path")
		}
		dir, err := os.Stat(parent(name))
		if err != nil {
			return fmt.Errorf("check destination %q: %w", name, err)
		}
		info, err := os.Lstat(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if info != nil && !info.Mode().IsRegular() {
			return fmt.Errorf("cannot replace %q: expected a regular file", name)
		}
		if i == 0 {
			module, moduleDir = info, dir
		} else {
			a, b := filepath.Base(name), filepath.Base(opts.Out)
			caseFold := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
			sameName := a == b || caseFold && strings.EqualFold(a, b)
			if (sameName && os.SameFile(moduleDir, dir)) || (module != nil && info != nil && os.SameFile(module, info)) {
				return fmt.Errorf("LLVM output %q aliases module output %q", name, opts.Out)
			}
		}
		if info == nil {
			continue
		}
		for _, input := range opts.Inputs {
			source, err := os.Stat(input)
			if err != nil {
				return fmt.Errorf("check destination %q against input: %w", name, err)
			}
			if os.SameFile(source, info) {
				return fmt.Errorf("output %q aliases input %q", name, input)
			}
		}
	}
	return nil
}

func stage(path string, contents []byte) (string, error) {
	f, err := os.CreateTemp(parent(path), ".kern-wasm-*")
	if err != nil {
		return "", fmt.Errorf("stage %q: %w", path, err)
	}
	_, writeErr := f.Write(contents)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("write %q: %w", path, err)
	}
	return f.Name(), nil
}

// Stage both outputs before replacing either. The module is the commit
// point, even if the earlier optional LLVM rename succeeded.
func publish(opts Options, module, ir []byte, rename func(string, string) error) error {
	tmp, err := stage(opts.Out, module)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	if opts.EmitLLVM != "" {
		ll, err := stage(opts.EmitLLVM, ir)
		if err != nil {
			return err
		}
		defer func() { _ = os.Remove(ll) }()
		if err := rename(ll, opts.EmitLLVM); err != nil {
			return fmt.Errorf("publish %q: %w", opts.EmitLLVM, err)
		}
	}
	if err := rename(tmp, opts.Out); err != nil {
		return fmt.Errorf("publish %q: %w", opts.Out, err)
	}
	return nil
}
