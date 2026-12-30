// Package wasm builds and checks the binary interface of Memory64 libraries.
// It has no dependency on a board, system C library, SDK or JavaScript engine.
package wasm

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/target"
)

// Options describes a validated library build. StackBytes is the rounded
// usable size, excluding the reserved bytes at the bottom of the stack.
// Inputs includes all the source files and the project manifest if present.
type Options struct {
	Opt        string
	StackBytes uint64
	Out        string
	EmitLLVM   string
	Inputs     []string
}

func toolFailure(tool, stage string, err error) []diag.Diagnostic {
	return []diag.Diagnostic{diag.New("WASM_TOOLCHAIN", "", diag.Span{}, "%s %s for %s: %v", tool, stage, target.Wasm64, err)}
}

// Clang's default CPU features change with the toolchain. Start at MVP
// and opt in to the ABI v1 features on both IR and C compilation.
func clang(input []byte, args ...string) ([]byte, error) {
	options := []string{
		"--target=" + target.Wasm64, "-mcpu=mvp", "-mbulk-memory",
		"-mmutable-globals", "-msign-ext", "-mnontrapping-fptoint",
		"-mreference-types", "-mmultivalue",
	}
	cmd := exec.Command("clang", append(options, args...)...)
	cmd.Stdin = bytes.NewReader(input)
	var log strings.Builder
	cmd.Stderr = &log
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(log.String()))
	}
	return out, nil
}

func level(opts Options) string {
	if opts.Opt == "release" {
		return "-O2"
	}
	return "-O0"
}

// Assembly emits only the library assembly, without invoking the linker.
func Assembly(irText string, opts Options) (string, []diag.Diagnostic, error) {
	b, err := clang([]byte(irText), level(opts), "-S", "-x", "ir", "-", "-o", "-")
	if err != nil {
		return "", toolFailure("clang", "assembly", err), nil
	}
	if len(b) == 0 {
		return "", toolFailure("clang", "assembly", fmt.Errorf("no assembly emitted")), nil
	}
	return string(b), nil, nil
}

type linker struct {
	top     uint64
	imports string
}

func (l linker) link(out string, exports []target.Export, objects ...string) error {
	args := []string{
		"-mwasm64", "--no-entry", "--stack-first", "-z", "stack-size=" + strconv.FormatUint(l.top, 10),
		"--export-memory", "--fatal-warnings", "--allow-undefined-file=" + l.imports,
		"--strip-all", "-o", out,
	}
	for _, e := range exports {
		args = append(args, "--export="+e.Name)
	}
	log, err := exec.Command("wasm-ld", append(args, objects...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(log))
	}
	return nil
}

// Exercise the actual tool pair and flags rather than guessing from version
// numbers. The undefined trap is intentional and checks the import contract.
func (l linker) probe(dir string) []diag.Diagnostic {
	const probe = `target triple = "wasm64-unknown-unknown"
declare void @kern_trap(i32, i64, i64, ptr)
define void @probe() {
  call void @kern_trap(i32 1, i64 0, i64 0, ptr null)
  unreachable
}
`
	obj := filepath.Join(dir, "probe.o")
	out := filepath.Join(dir, "probe.wasm")
	if _, err := clang([]byte(probe), "-c", "-x", "ir", "-", "-o", obj); err != nil {
		return toolFailure("clang", "capability probe", err)
	}
	exports := []target.Export{{Name: "probe"}}
	if err := l.link(out, exports, obj); err != nil {
		return toolFailure("wasm-ld", "capability probe", err)
	}
	b, err := os.ReadFile(out)
	if err == nil {
		err = inspect(append(b, abiSection...), exports, l.top)
	}
	if err != nil {
		return toolFailure("wasm-ld", "capability probe", err)
	}
	return nil
}

// The support routines are permitted no linear stack usage. Reject a
// toolchain which spills to the linear stack or turns multiplication in
// __multi3 back into a recursive call. Assemble exactly the checked text.
func supportObject(obj string) error {
	asm, err := clang(llvm.WasmSupportC, "-O2", "-ffreestanding", "-fno-builtin", "-nostdlib", "-S", "-x", "c", "-", "-o", "-")
	if err != nil {
		return err
	}
	if bytes.Contains(asm, []byte("__stack_pointer")) {
		return fmt.Errorf("arithmetic helpers require an unchecked stack frame")
	}
	for line := range strings.Lines(string(asm)) {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "call" && fields[1] == "__multi3" {
			return fmt.Errorf("arithmetic helpers require recursive __multi3")
		}
	}
	_, err = clang(asm, "-c", "-x", "assembler", "-", "-o", obj)
	return err
}

// Build compiles the exact LLVM input supplied by the front end. Report
// environmental failures as diagnostics and compiler invariants as errors.
func Build(irText string, exports []target.Export, opts Options) ([]diag.Diagnostic, error) {
	if err := checkPaths(opts); err != nil {
		return outputFailure(err), nil
	}
	dir, err := os.MkdirTemp("", "kern-wasm-")
	if err != nil {
		return outputFailure(err), nil
	}
	defer func() { _ = os.RemoveAll(dir) }()

	l := linker{top: opts.StackBytes + 16, imports: filepath.Join(dir, "imports")}
	if err := os.WriteFile(l.imports, []byte("kern_trap\n"), 0600); err != nil {
		return outputFailure(err), nil
	}
	if ds := l.probe(dir); len(ds) != 0 {
		return ds, nil
	}
	obj := filepath.Join(dir, "library.o")
	support := filepath.Join(dir, "support.o")
	out := filepath.Join(dir, "library.wasm")
	if _, err := clang([]byte(irText), level(opts), "-c", "-x", "ir", "-", "-o", obj); err != nil {
		return toolFailure("clang", "compile", err), nil
	}
	if err := supportObject(support); err != nil {
		return toolFailure("clang", "compile support", err), nil
	}
	if err := l.link(out, exports, obj, support); err != nil {
		// Missing symbols on a qualified toolchain are compiler bugs.
		// Never relax undefined-symbol or signature checking to compensate.
		if strings.Contains(err.Error(), "undefined symbol") || strings.Contains(err.Error(), "signature mismatch") {
			return nil, fmt.Errorf("wasm-ld: broken %s dependency or signature: %w", target.Wasm64, err)
		}
		return toolFailure("wasm-ld", "link", err), nil
	}
	b, err := os.ReadFile(out)
	if err != nil {
		return nil, fmt.Errorf("wasm-ld did not produce a readable module: %w", err)
	}
	b = append(b, abiSection...)
	if err := inspect(b, exports, l.top); err != nil {
		return nil, fmt.Errorf("linked %s module: %w", target.Wasm64, err)
	}
	if err := publish(opts, b, []byte(irText), os.Rename); err != nil {
		return outputFailure(err), nil
	}
	return nil, nil
}
