package tests

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Debug builds on macOS can compile LLVM IR without Clang's front end. The
// executable must not show it. A script named clang keeps Clang in charge of
// every object, so its output is the reference.
func TestSelfhostDebugBackend(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("needs macOS on Apple silicon")
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang not available")
	}
	clang, err = filepath.EvalSymlinks(clang)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(clang, "/opt/homebrew/Cellar/llvm/") {
		t.Skip("needs Homebrew Clang")
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	front := frontBinary(t)
	dir := t.TempDir()
	scratch := filepath.Join(dir, "scratch")
	wrapper := filepath.Join(dir, "bin")
	for _, path := range []string{scratch, wrapper} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\necho run >> \"$CLANG_LOG\"\nexec " + clang + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(wrapper, "clang"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "log")
	build := func(source, override string, wrapped bool, status int) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		// The linker derives the signature's identifier from this name.
		product := filepath.Join(dir, "product")
		cmd := exec.CommandContext(ctx, front, "build", "--human", "--opt=debug", "--trim-paths", "-o", product, filepath.Base(source))
		cmd.Dir = filepath.Dir(source)
		path := filepath.Dir(clang) + ":/usr/bin:/bin"
		if wrapped {
			path = wrapper + ":/usr/bin:/bin"
		}
		cmd.Env = append(os.Environ(), "PATH="+path, "KERN_ROOT="+root, "TMPDIR="+scratch, "CLANG_LOG="+log,
			"CCC_OVERRIDE_OPTIONS="+override, "KERN_CODEGEN_JOBS=4", "KERN_NO_RUNTIME_CACHE=")
		out, _ := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status {
			t.Fatalf("%s: %v %.400s", source, cmd.ProcessState, out)
		}
		if files, err := os.ReadDir(scratch); err != nil || len(files) != 0 {
			t.Fatalf("leftover files %v %v", files, err)
		}
		if status != 0 {
			return nil
		}
		data, err := os.ReadFile(product)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	// One program stays in a single unit and the other splits.
	for _, source := range []string{"examples/hello/hello.kern", "examples/ksort/ksort.kern"} {
		source = filepath.Join(root, source)
		plain := build(source, "", false, 0)
		if !bytes.Equal(plain, build(source, "", true, 0)) {
			t.Errorf("%s: executable differs from Clang's", source)
		}
		// This changes the generated code, so only Clang may compile it.
		const override = "#+-mllvm +-global-isel=0"
		changed := build(source, override, false, 0)
		if bytes.Equal(plain, changed) {
			t.Errorf("%s: ignored an option from the environment", source)
		}
		if !bytes.Equal(changed, build(source, override, true, 0)) {
			t.Errorf("%s: executable differs from Clang's with an override", source)
		}
	}
	// Script wrappers disable speculative work. Use a real executable
	// here so a premature probe or runtime compilation leaves evidence.
	proxy := filepath.Join(wrapper, "clang")
	if err := os.Remove(proxy); err != nil {
		t.Fatal(err)
	}
	cc := exec.Command(clang, "-x", "c", "-", "-o", proxy)
	cc.Stdin = strings.NewReader(`#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>
int main(int argc, char **argv) {
    FILE *log = fopen(getenv("CLANG_LOG"), "a");
    if (!log) return 2;
    fputs("run", log);
    fclose(log);
    execv("` + clang + `", argv);
    return 2;
}`)
	if out, err := cc.CombinedOutput(); err != nil {
		t.Fatalf("build logging proxy: %v %s", err, out)
	}
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.kern")
	for _, body := range []string{`func main() -> i32 { return "text" }`, "func helper() {}"} {
		if err := os.WriteFile(bad, []byte("module bad\n"+body+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		build(bad, "", true, 1)
		if _, err := os.Stat(log); !os.IsNotExist(err) {
			t.Errorf("ran Clang for %s", body)
		}
	}
	build(filepath.Join(root, "examples/hello/hello.kern"), "", true, 0)
	if data, err := os.ReadFile(log); err != nil || len(data) == 0 {
		t.Fatalf("logging proxy did not run on valid input: %v", err)
	}
}
