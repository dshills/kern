package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func writeProjectFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCapsEnforcedAcrossCommands(t *testing.T) {
	dir := writeProjectFiles(t, map[string]string{
		"kern.mod": `{
			"entry": "main.kern",
			"caps": {
				"main": ["io"],
				"dependencies": []
			}
		}`,
		"main.kern": `module main
import "dep"
func main() -> i32 {
    print_u64(dep.Secret())
    println()
    return 0i32
}
`,
		"dep/d.kern": `module dep
import "std/time"
func Secret() -> u64 { return time.wall_nanos() }
`,
		"main_test.kern": `module main
func test_smoke() {
    print_str("ok")
    if dep.Secret() == 0u64 { trap() }
}
`,
	})
	t.Chdir(dir)

	expectDenied := func(what string, args []string) {
		t.Helper()
		var out, errb bytes.Buffer
		code := run(args, strings.NewReader(""), &out, &errb)
		if code != 2 {
			t.Fatalf("%s: exit %d, want 2\nstdout: %s\nstderr: %s", what, code, out.String(), errb.String())
		}
		var resp struct {
			OK          bool              `json:"ok"`
			Diagnostics []diag.Diagnostic `json:"diagnostics"`
		}
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatalf("%s: invalid JSON (%v): %s", what, err, out.String())
		}
		if resp.OK || len(resp.Diagnostics) == 0 || resp.Diagnostics[0].Code != "CAP_DENIED" {
			t.Fatalf("%s: expected CAP_DENIED, got %+v", what, resp)
		}
	}

	expectDenied("check", []string{"check"})
	outBin := filepath.Join(dir, "prog")
	expectDenied("build", []string{"build", "-o", outBin})
	if _, err := os.Stat(outBin); err == nil {
		t.Fatalf("build wrote output binary despite CAP_DENIED")
	}
	expectDenied("run", []string{"run"})
	expectDenied("test", []string{"test", "--engine=interp", "--opt=debug"})

	// Granting "clock" to dep allows check, run, and test to succeed (and
	// main_test.kern is unaffected by production capability rules).
	if err := os.WriteFile(filepath.Join(dir, "kern.mod"), []byte(`{
		"entry": "main.kern",
		"caps": {
			"main": ["io", "clock"],
			"dep": ["clock"]
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errb bytes.Buffer
	if code := run([]string{"check"}, strings.NewReader(""), &out, &errb); code != 0 {
		t.Fatalf("check after grant: exit %d\n%s\n%s", code, out.String(), errb.String())
	}
	out.Reset()
	errb.Reset()
	if code := run([]string{"run"}, strings.NewReader(""), &out, &errb); code != 0 {
		t.Fatalf("run after grant: exit %d\n%s\n%s", code, out.String(), errb.String())
	}
	out.Reset()
	errb.Reset()
	if code := run([]string{"test", "--engine=interp", "--opt=debug"}, strings.NewReader(""), &out, &errb); code != 0 {
		t.Fatalf("test after grant: exit %d\n%s\n%s", code, out.String(), errb.String())
	}
}
