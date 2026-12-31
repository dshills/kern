package tests

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSuperviseLastOutput runs the test file of examples/supervise, in the
// interpreter and natively: what a child writes just before it ends is
// passed on, and a pipe that something it started still holds, quiet or
// busy, does not keep the supervisor waiting.
func TestSuperviseLastOutput(t *testing.T) {
	dir := filepath.Join("..", "examples", "supervise")
	cmd := exec.Command(kernBinary(t), "test", "--human", "--timeout=60",
		filepath.Join(dir, "supervise.kern"), filepath.Join(dir, "supervise_test.kern"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("kern test: %v\n%s", err, out)
	}
}
