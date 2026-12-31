package testrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
)

// Check the kernel setting directly. Timing an expected trap cannot
// distinguish a fast core collector from a correctly supervised test.
func TestNativeObservedCorePolicy(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not found")
	}
	dir := t.TempDir()
	c := filepath.Join(dir, "policy.c")
	const probe = `#include <sys/prctl.h>
#include <stdint.h>
static int initial;
__attribute__((constructor)) static void record(void) {
    initial = prctl(PR_GET_DUMPABLE);
}
uint64_t policy(void) {
    int current = prctl(PR_GET_DUMPABLE);
    return current == 0 ? 0 : current == initial && initial > 0 ? 1 : 2;
}
`
	if err := os.WriteFile(c, []byte(probe), 0600); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"a_test.kern": `module t
extern "C" func policy() -> u64
contract { requires "policy only reads this process's core dump setting" }
func test_policy() { unsafe { print_u64(policy()) } }
`}
	mod, _ := lowerTests(t, files, "debug")
	exe := filepath.Join(dir, "tests")
	if err := native.BuildModule(mod, srcs(files), exe, native.Options{Opt: "debug", ExtraSources: []string{c}}); err != nil {
		t.Fatal(err)
	}
	r, err := runNative(exe, 0, 5*time.Second)
	if err != nil || r.Outcome != "return" || r.Stdout != "0" {
		t.Fatalf("supervised test: %+v %v", r, err)
	}
	if out, err := exec.Command(exe, "0").Output(); err != nil || string(out) != "1" {
		t.Fatalf("direct ordinal must retain the original setting: %q %v", out, err)
	}
}
