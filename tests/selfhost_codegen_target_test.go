package tests

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
)

// Test the actual LLVM consumed by external tools, including the test runner.
// An ARM64 Linux callback cannot assume its caller extended the argument.
func TestSelfhostCodegenTarget(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	write("app.kern", `module demo
extern "C" func adjust(n: u16) -> i16 { return i16(n) - 44i16 }
func main() { print_u64(42u64) }
`)
	write("app_test.kern", "module demo\nfunc test_ok() { expect(true) }\n")
	for _, tc := range []struct {
		triple  string
		machine elf.Machine
		cpu     macho.Cpu
	}{
		{"x86_64-unknown-linux-gnu", elf.EM_X86_64, 0},
		{"aarch64-unknown-linux-gnu", elf.EM_AARCH64, 0},
		{"x86_64-apple-macosx", 0, macho.CpuAmd64},
		{"aarch64-apple-macosx", 0, macho.CpuArm64},
	} {
		t.Run(tc.triple, func(t *testing.T) {
			write("kern.mod", fmt.Sprintf(`{"entry":"app.kern","target":%q}`, tc.triple))
			want := `define signext i16 @"adjust"(i16 zeroext %p0)`
			if tc.machine == elf.EM_AARCH64 {
				want = `define i16 @"adjust"(i16 %p0)`
			}
			program := sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "--std", std)
			runner := sourceCommand(t, dir, nil, 0, "emit-tests", "--target="+tc.triple, "--std", std)
			section := "kern_text"
			if tc.cpu != 0 {
				section = "__TEXT,__kern_text,regular,pure_instructions"
			}
			for name, ir := range map[string][]byte{"program": program, "runner": runner} {
				if !bytes.Contains(ir, []byte(fmt.Sprintf("section %q", section))) ||
					!bytes.Contains(ir, []byte("call void @kern_set_fn_locs(")) {
					t.Errorf("%s missing runtime markers for %s", name, tc.triple)
				}
				if !bytes.HasPrefix(ir, []byte(fmt.Sprintf("target triple = %q\n", tc.triple))) || !bytes.Contains(ir, []byte(want)) {
					t.Errorf("%s missing target triple or %s in %.180s", name, want, ir)
				}
			}
			obj := filepath.Join(dir, "app.o")
			compile := func(ir []byte) ([]byte, error) {
				cmd := exec.CommandContext(t.Context(), "clang", "-target", tc.triple, "-c", "-x", "ir", "-", "-o", obj)
				cmd.Stdin = bytes.NewReader(ir)
				return cmd.CombinedOutput()
			}
			if out, err := compile(nil); err != nil && tc.triple != native.HostTriple() {
				t.Skipf("Clang lacks %s backend: %v %.200s", tc.triple, err, out)
			}
			if out, err := compile(program); err != nil {
				t.Fatalf("compile program: %v %.320s", err, out)
			}
			data, err := os.ReadFile(obj)
			if err != nil {
				t.Fatal(err)
			}
			if tc.machine != 0 {
				f, err := elf.NewFile(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				if f.Machine != tc.machine || f.Type != elf.ET_REL {
					t.Fatal(f.FileHeader)
				}
			} else {
				f, err := macho.NewFile(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				if f.Cpu != tc.cpu || f.Type != macho.TypeObj {
					t.Fatal(f.FileHeader)
				}
			}
		})
	}
}

func TestSelfhostCodegenTargetExecution(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	foreign := "aarch64-unknown-linux-gnu"
	if foreign == native.HostTriple() {
		foreign = "x86_64-unknown-linux-gnu"
	}
	write("kern.mod", fmt.Sprintf(`{"entry":"app.kern","target":%q}`, foreign))
	write("app.kern", "module app\nfunc main() { print_u64(42u64) }\n")
	write("app_test.kern", "module app\nfunc test_ok() { expect(true) }\n")
	for _, cmd := range []string{"run", "test"} {
		ds := run(2, nil, cmd)
		if len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" || !strings.Contains(ds[0].Message, "host target") {
			t.Fatalf("%s: %v", cmd, ds)
		}
		host := "--target=" + native.HostTriple()
		out := sourceCommand(t, dir, nil, 0, cmd, "--human", host, "--env=hosted", "--opt=release")
		if cmd == "run" && string(out) != "42" {
			t.Fatalf("program returned %q", out)
		}
	}
}
