// Package wasm builds and checks the binary interface of core Wasm libraries.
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
	Triple     string // canonical Wasm triple, defaults to wasm64 for existing callers
	Opt        string
	StackBytes uint64
	Out        string
	EmitLLVM   string
	Inputs     []string
}

// Select the complete binary contract once for Clang, LLD and inspection.
// The ABI byte and the linked memory width are checked independently.
type abi struct {
	triple, linkerFlag                string
	addressType, memoryFlags, version byte
}

func abiFor(triple string) (abi, error) {
	switch target.Canonical(triple) {
	case target.Wasm32:
		return abi{target.Wasm32, "-mwasm32", 0x7f, 0, 2}, nil
	case "", target.Wasm64:
		return abi{target.Wasm64, "-mwasm64", 0x7e, 4, 1}, nil
	}
	return abi{}, fmt.Errorf("unsupported Wasm library target %q", triple)
}

func (a abi) toolFailure(tool, stage string, err error) []diag.Diagnostic {
	return []diag.Diagnostic{diag.New("WASM_TOOLCHAIN", "", diag.Span{}, "%s %s for %s: %v", tool, stage, a.triple, err)}
}

// Clang's default CPU features change with the toolchain. Start at MVP
// and opt in to the selected features on both IR and C compilation.
func (a abi) clang(input []byte, args ...string) ([]byte, error) {
	options := []string{
		"--target=" + a.triple, "-Werror=override-module", "-mcpu=mvp", "-mbulk-memory",
		"-mmutable-globals", "-msign-ext", "-mnontrapping-fptoint",
		// With multivalue enabled LLVM 18 requests a two-result __multi3.
		// support.c uses a caller-provided result slot on both pointer widths.
		"-mreference-types", "-mno-multivalue",
	}
	if a.triple == target.Wasm32 {
		// LLVM decides the final frame after inlining, spills and alignment.
		// Make the emitter's warn-stack-size limit mandatory: a frame near
		// 4 GiB can wrap a 32-bit subtraction back into the valid stack.
		options = append(options, "-Werror=unknown-warning-option", "-Werror=frame-larger-than")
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
	a, err := abiFor(opts.Triple)
	if err != nil {
		return "", nil, err
	}
	b, err := a.clang([]byte(irText), level(opts), "-S", "-x", "ir", "-", "-o", "-")
	if err != nil {
		return "", a.toolFailure("clang", "assembly", err), nil
	}
	if len(b) == 0 {
		return "", a.toolFailure("clang", "assembly", fmt.Errorf("no assembly emitted")), nil
	}
	return string(b), nil, nil
}

type linker struct {
	abi
	top     uint64
	imports string
}

func (l linker) link(out string, exports []target.Export, objects ...string) error {
	args := []string{
		l.linkerFlag, "--no-entry", "--stack-first", "-z", "stack-size=" + strconv.FormatUint(l.top, 10),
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
	probe := `target triple = "` + l.triple + `"
declare void @kern_trap(i32, i64, i64, ptr)
define void @probe() {
  call void @kern_trap(i32 1, i64 0, i64 0, ptr null)
  unreachable
}
`
	obj := filepath.Join(dir, "probe.o")
	out := filepath.Join(dir, "probe.wasm")
	if _, err := l.clang([]byte(probe), "-c", "-x", "ir", "-", "-o", obj); err != nil {
		return l.toolFailure("clang", "capability probe", err)
	}
	exports := []target.Export{{Name: "probe"}}
	if err := l.link(out, exports, obj); err != nil {
		return l.toolFailure("wasm-ld", "capability probe", err)
	}
	b, err := os.ReadFile(out)
	if err == nil {
		err = l.inspect(l.withABI(b), exports, l.top)
	}
	if err != nil {
		return l.toolFailure("wasm-ld", "capability probe", err)
	}
	return nil
}

// The support routines are permitted no linear stack usage. Reject a
// toolchain which spills to the linear stack or turns multiplication in
// __multi3 back into a recursive call. Assemble exactly the checked text.
func (a abi) supportObject(obj string) error {
	asm, err := a.clang(llvm.WasmSupportC, "-O2", "-ffreestanding", "-fno-builtin", "-nostdlib", "-S", "-x", "c", "-", "-o", "-")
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
	_, err = a.clang(asm, "-c", "-x", "assembler", "-", "-o", obj)
	return err
}

// Build compiles the exact LLVM input supplied by the front end. Report
// environmental failures as diagnostics and compiler invariants as errors.
func Build(irText string, exports []target.Export, opts Options) ([]diag.Diagnostic, error) {
	a, err := abiFor(opts.Triple)
	if err != nil {
		return nil, err
	}
	if err := checkPaths(opts); err != nil {
		return outputFailure(err), nil
	}
	dir, err := os.MkdirTemp("", "kern-wasm-")
	if err != nil {
		return outputFailure(err), nil
	}
	defer func() { _ = os.RemoveAll(dir) }()

	l := linker{abi: a, top: opts.StackBytes + 16, imports: filepath.Join(dir, "imports")}
	if err := os.WriteFile(l.imports, []byte("kern_trap\n"), 0600); err != nil {
		return outputFailure(err), nil
	}
	if ds := l.probe(dir); len(ds) != 0 {
		return ds, nil
	}
	obj := filepath.Join(dir, "library.o")
	support := filepath.Join(dir, "support.o")
	out := filepath.Join(dir, "library.wasm")
	if _, err := a.clang([]byte(irText), level(opts), "-c", "-x", "ir", "-", "-o", obj); err != nil {
		return a.toolFailure("clang", "compile", err), nil
	}
	if err := a.supportObject(support); err != nil {
		return a.toolFailure("clang", "compile support", err), nil
	}
	if err := l.link(out, exports, obj, support); err != nil {
		// Missing symbols on a qualified toolchain are compiler bugs.
		// Never relax undefined-symbol or signature checking to compensate.
		if strings.Contains(err.Error(), "undefined symbol") || strings.Contains(err.Error(), "signature mismatch") {
			return nil, fmt.Errorf("wasm-ld: broken %s dependency or signature: %w", a.triple, err)
		}
		return a.toolFailure("wasm-ld", "link", err), nil
	}
	b, err := os.ReadFile(out)
	if err != nil {
		return nil, fmt.Errorf("wasm-ld did not produce a readable module: %w", err)
	}
	b = a.withABI(b)
	if err := a.inspect(b, exports, l.top); err != nil {
		return nil, fmt.Errorf("linked %s module: %w", a.triple, err)
	}
	if err := publish(opts, b, []byte(irText), os.Rename); err != nil {
		return outputFailure(err), nil
	}
	return nil, nil
}
