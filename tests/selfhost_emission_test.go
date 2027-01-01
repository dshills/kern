package tests

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/diag"
)

func TestSelfhostEmission(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const file = "π program.kern"
	write(file, `module demo
func plus(x: u64) -> u64 { return x + 1u64 }
func main() { print_str("Kern "); print_u64(plus(41u64)); println() }
`)
	write("kern.mod", `{"entry":"missing.kern"}`)
	write("bad_test.kern", "module demo\nfunc test_bad() { missing() }\n")
	for _, mode := range []string{"debug", "release"} {
		opt := "--opt=" + mode
		var ir diag.EmitIRResult
		run(0, &ir, "emit-ir", "--json", opt, file)
		raw := sourceCommand(t, dir, nil, 0, "emit-ir", opt, file)
		if ir.IR != string(raw) || !strings.HasPrefix(ir.IR, "entry @demo.main\n") {
			t.Fatalf("%s: wrong semantic IR %.160q", mode, ir.IR)
		}
		var asm diag.EmitAsmResult
		run(0, &asm, "emit-asm", opt, file)
		if asm.Target != native.HostTriple() || !strings.Contains(asm.Asm, "main:") {
			t.Fatalf("%s: target %s, assembly %.160q", mode, asm.Target, asm.Asm)
		}
		text := sourceCommand(t, dir, nil, 0, "emit-asm", "--human", opt, file)
		if string(text) != asm.Asm {
			t.Fatalf("%s: text differs from JSON assembly", mode)
		}
		// Assemble and run what the caller actually received. Generating
		// executable code from the original LLVM would miss quoting bugs.
		write("program.s", asm.Asm)
		bin := filepath.Join(dir, "demo")
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		cc := exec.CommandContext(ctx, "clang", filepath.Join(dir, "program.s"), "../runtime/hosted/src/kern_rt.c", "-lpthread", "-lm", "-o", bin)
		if data, err := cc.CombinedOutput(); err != nil {
			t.Fatalf("%s assemble: %v %.500s", mode, err, data)
		}
		cmd := exec.CommandContext(ctx, bin)
		cmd.Env = append(os.Environ(), "KERN_ALLOC_REPORT=0")
		if data, err := cmd.CombinedOutput(); err != nil || string(data) != "Kern 42\n" {
			t.Fatalf("%s execute: %v %.500s", mode, err, data)
		}
		if mode == "debug" {
			for _, v := range []string{"0.2", "0.3", "0.4", "0.5", "0.6"} {
				for name, expect := range map[string]any{"emit-ir": ir, "emit-asm": asm} {
					req := fmt.Sprintf(`{"schema_version":%q,"command":%q,"files":[%q],"target":%q}`, v, name, file, asm.Target)
					compareSiteReport(t, dir, []byte(req), v, expect, name, "--json", opt)
				}
			}
		}
	}
}

func TestSelfhostEmissionLibrary(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("kern.mod", fmt.Sprintf(`{"entry":"api.kern","opt":"release","target":%q}`, native.HostTriple()))
	write("api.kern", `module demo
func plain(a: u64) -> u64 { return a + 1u64 }
extern "C" func adjust(a: u16) -> i16 { return i16(a) - 44i16 }
`)
	var ir diag.EmitIRResult
	run(0, &ir, "emit-ir", "--json")
	if strings.Contains(ir.IR, "entry @") || !strings.Contains(ir.IR, "func @demo.plain(") || !strings.Contains(ir.IR, "func @demo.adjust(") {
		t.Fatal(ir.IR)
	}
	var asm diag.EmitAsmResult
	run(0, &asm, "emit-asm")
	if asm.Target != native.HostTriple() || !strings.Contains(asm.Asm, "adjust:") || strings.Contains(asm.Asm, "main:") {
		t.Fatalf("bad library %.512s", asm.Asm)
	}
	// A C caller supplies the entry point. Test both signs of the narrow
	// return value across the target's C ABI in the optimized library.
	write("api.s", asm.Asm)
	write("caller.c", `#include <stdint.h>
extern int16_t adjust(uint16_t);
int main(void) { return adjust(2) != -42 || adjust(86) != 42; }
`)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	bin := filepath.Join(dir, "caller")
	cc := exec.CommandContext(ctx, "clang", "-O2", filepath.Join(dir, "caller.c"), filepath.Join(dir, "api.s"), "../runtime/hosted/src/kern_rt.c", "-lpthread", "-lm", "-o", bin)
	if data, err := cc.CombinedOutput(); err != nil {
		t.Fatalf("link C caller: %v %.500s", err, data)
	}
	if data, err := exec.CommandContext(ctx, bin).CombinedOutput(); err != nil {
		t.Fatalf("execute C caller: %v %.500s", err, data)
	}
	// The legacy entry requirement still applies to executable LLVM.
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	if data := sourceCommand(t, dir, nil, 1, "emit-llvm", "--std", std, "api.kern"); !bytes.Contains(data, []byte("IR_ENTRY")) {
		t.Fatal(string(data))
	}
	write("api.kern", "module demo\n")
	run(0, &ir, "emit-ir", "--json")
	if ir.IR != "" {
		t.Fatalf("empty module has IR %q", ir.IR)
	}
	run(0, &asm, "emit-asm")
	if strings.Contains(asm.Asm, "main:") {
		t.Fatal("empty module gained a main")
	}
}

// Assemble the returned text for both Linux architectures. In particular,
// changing the target label alone cannot pass the non-host case.
func TestSelfhostEmissionTargets(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("api.kern", "module demo\nextern \"C\" func adjust(n: u16) -> i16 { return i16(n) }\n")
	t.Run("C scalar ABI", func(t *testing.T) {
		// Echo Clang's input. The object architecture alone cannot tell us
		// if the compiler assumed the upper register bits were defined.
		if err := os.WriteFile(filepath.Join(dir, "clang"), []byte("#!/bin/sh\ncat\n"), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		for _, triple := range []string{"x86_64-unknown-linux-gnu", "aarch64-unknown-linux-gnu", "x86_64-apple-macosx", "aarch64-apple-macosx"} {
			want := `define signext i16 @"adjust"(i16 zeroext %p0)`
			if triple == "aarch64-unknown-linux-gnu" {
				want = `define i16 @"adjust"(i16 %p0)`
			}
			var result diag.EmitAsmResult
			run(0, &result, "emit-asm", "--opt=release", "--target="+triple, "api.kern")
			if !strings.Contains(result.Asm, want) {
				t.Errorf("%s: missing C signature %q", triple, want)
			}
		}
	})
	for _, tc := range []struct {
		triple  string
		machine elf.Machine
	}{
		{"x86_64-unknown-linux-gnu", elf.EM_X86_64},
		{"aarch64-unknown-linux-gnu", elf.EM_AARCH64},
	} {
		t.Run(tc.triple, func(t *testing.T) {
			obj := filepath.Join(dir, "api.o")
			assemble := func(text string) ([]byte, error) {
				cmd := exec.Command("clang", "-target", tc.triple, "-c", "-x", "assembler", "-", "-o", obj)
				cmd.Stdin = strings.NewReader(text)
				return cmd.CombinedOutput()
			}
			if data, err := assemble(".text\n"); err != nil {
				t.Skipf("Clang lacks %s assembler: %v %.200s", tc.triple, err, data)
			}
			var result diag.EmitAsmResult
			run(0, &result, "emit-asm", "--target="+tc.triple, "api.kern")
			if result.Target != tc.triple || !strings.Contains(result.Asm, "adjust:") {
				t.Fatalf("target %q, assembly %.200s", result.Target, result.Asm)
			}
			if data, err := assemble(result.Asm); err != nil {
				t.Fatalf("assembly: %v %.300s", err, data)
			}
			data, err := os.ReadFile(obj)
			if err != nil {
				t.Fatal(err)
			}
			file, err := elf.NewFile(bytes.NewReader(data))
			if err != nil || file.Machine != tc.machine || file.Type != elf.ET_REL {
				t.Fatalf("expected %s relocatable object: %v", tc.triple, err)
			}
		})
	}
}

func TestSelfhostEmissionErrors(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("bad.kern", "module demo\nfunc main() { missing() }\n")
	write("ok.kern", "module demo\nfunc main() {}\n")
	for _, name := range []string{"emit-ir", "emit-asm"} {
		for _, tc := range []struct {
			args []string
			code string
		}{
			{[]string{"bad.kern"}, "NAME_UNRESOLVED"},
			{[]string{"--target=wasm32-wasi", "ok.kern"}, "CLI_INVALID_FLAGS"},
			{[]string{"--target=wasm64-wasi", "ok.kern"}, "CLI_INVALID_FLAGS"},
			{[]string{"--c-source=file.c", "ok.kern"}, "CLI_INVALID_FLAGS"},
			{[]string{"--test-hooks", "ok.kern"}, "CLI_INVALID_FLAGS"},
		} {
			ds := run(2, nil, append([]string{name, "--json"}, tc.args...)...)
			if len(ds) != 1 || string(ds[0].Code) != tc.code {
				t.Fatalf("%s %v: %v", name, tc.args, ds)
			}
		}
		request := []byte(`{"schema_version":"0.6","target":"x86_64-unknown-linux-gnu","files":["ok.kern"]}`)
		data := sourceCommand(t, dir, request, 2, name, "--json", "--target=aarch64-unknown-linux-gnu")
		var resp diag.Response
		if json.Unmarshal(data, &resp) != nil || resp.Result != nil || len(resp.Diagnostics) != 1 || resp.Diagnostics[0].Code != "API_TARGET_CONFLICT" {
			t.Fatal(string(data))
		}
	}
	// The subprocess can fail after writing partial output. Never return
	// those bytes as a successful result or leak them into the envelope.
	path := filepath.Join(dir, "clang")
	if err := os.WriteFile(path, []byte("#!/bin/sh\ncat >/dev/null\necho PARTIAL\necho diagnostic >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ds := run(3, nil, "emit-asm", "ok.kern")
	if len(ds) != 1 || ds[0].Code != "INTERNAL" || !strings.Contains(ds[0].Message, "diagnostic") || strings.Contains(ds[0].Message, "PARTIAL") {
		t.Fatal(ds)
	}
}

// A standard module can wrap ordinary C functions alongside the bodyless
// intrinsics that the compiler implements itself.
func TestSelfhostStandardExternC(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	std := filepath.Join(dir, "std")
	if err := os.CopyFS(std, os.DirFS("../std")); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("ffi/import_ffi", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write("std/lib.kern", read("lib/lib.kern"))
	write("main.kern", strings.Replace(read("app.kern"), `import "lib"`, `import "std/lib"`, 1))
	write("ffi_lib.c", read("ffi_lib.c"))
	want := read("import_ffi.out")
	for _, mode := range []string{"debug", "release"} {
		out := sourceCommand(t, dir, nil, 0, "run", "--std", std, "--opt="+mode, "--c-source=ffi_lib.c", "main.kern")
		if string(out) != want {
			t.Fatalf("%s: got %q, want %q", mode, out, want)
		}
	}
}
