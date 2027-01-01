package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// On Darwin arm64 LLVM 23 can switch only the caller to SelectionDAG
// because of the atomic store. Without a consistent selector the caller
// stores port at stack offset 36 and the callee reads it at offset 10.
func TestNativeNarrowStackArgs(t *testing.T) {
	source := filepath.Join(t.TempDir(), "main.kern")
	const program = `
module n
struct Ip { b: [17]u8 }
struct Addr { ip: Ip; port: u16; scope: u32 }
func port(a: Addr) -> u16 { return a.port }
func main() -> i32 {
    a := Addr { ip: Ip { b: zero() }, port: 777u16, scope: 9u32 }
    print_u64(u64(port(a)))
    println()
    stop := Atomic[bool].new(false)
    stop.store(true, Ordering.release)
    return 0i32
}
`
	if err := os.WriteFile(source, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	for name, bin := range map[string]string{"go": kernBinary(t), "selfhost": frontBinary(t)} {
		t.Run(name, func(t *testing.T) {
			exe := filepath.Join(t.TempDir(), "demo")
			build := exec.Command(bin, "build", "-o", exe, source)
			build.Env = append(os.Environ(), "KERN_ROOT="+selfhostRoot(t))
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v, output %q", err, out)
			}
			cmd := exec.Command(exe)
			if out, err := cmd.CombinedOutput(); err != nil || string(out) != "777\n" {
				t.Fatalf("run: %v, output %q", err, out)
			}
		})
	}
	t.Run("worker", func(t *testing.T) {
		t.Setenv("KERN_LLVM_WORKER", buildLLVMWorker(t))
		dev := nativeDev(t, filepath.Dir(source), "--stdio", "-o", "demo", "main.kern")
		expectWorkerRun(t, dev, "777\n", false)
	})
}
