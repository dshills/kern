package tests

import (
	"bytes"
	"context"
	"encoding/binary"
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

// Apple's linker derives LC_UUID from the paths of its temporary inputs, so
// it changes on every build. Clear it, and the signature's hash of its page.
func maskBuildID(t *testing.T, data []byte) []byte {
	t.Helper()
	data = bytes.Clone(data)
	const headerSize, uuidCommand, signatureCommand = 32, 0x1b, 0x1d
	at, signature := headerSize, 0
	for range binary.LittleEndian.Uint32(data[16:]) {
		switch binary.LittleEndian.Uint32(data[at:]) {
		case uuidCommand:
			clear(data[at+8 : at+24])
		case signatureCommand:
			signature = int(binary.LittleEndian.Uint32(data[at+8:]))
		}
		at += int(binary.LittleEndian.Uint32(data[at+4:]))
	}
	if signature == 0 {
		t.Fatal("executable is not signed")
	}
	offset := bytes.Index(data[signature:], []byte{0xfa, 0xde, 0x0c, 0x02})
	if offset < 0 {
		t.Fatal("signature has no code directory")
	}
	directory := signature + offset
	hashes := directory + int(binary.BigEndian.Uint32(data[directory+16:]))
	clear(data[hashes : hashes+32])
	return data
}

// The same check for the clang that ships with macOS developer tools. Kern
// starts Apple's compiler without its driver there.
func TestSelfhostAppleDebugBackend(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("needs macOS on Apple silicon")
	}
	if err := exec.Command("/usr/bin/clang", "--version").Run(); err != nil {
		t.Skip("Apple Clang not available")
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
	if err := os.WriteFile(filepath.Join(wrapper, "clang"), []byte("#!/bin/sh\nexec /usr/bin/clang \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var diagnostics []byte
	build := func(source, override, path string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		product := filepath.Join(dir, "product")
		cmd := exec.CommandContext(ctx, front, "build", "--human", "--opt=debug", "--trim-paths", "-o", product, filepath.Base(source))
		cmd.Dir = filepath.Dir(source)
		cmd.Env = append(os.Environ(), "PATH="+path, "KERN_ROOT="+root, "TMPDIR="+scratch,
			"CCC_OVERRIDE_OPTIONS="+override, "KERN_CODEGEN_JOBS=4", "KERN_NO_RUNTIME_CACHE=")
		out, err := cmd.CombinedOutput()
		diagnostics = out
		if err != nil {
			t.Fatalf("%s: %v %.400s", source, err, out)
		}
		if files, err := os.ReadDir(scratch); err != nil || len(files) != 0 {
			t.Fatalf("leftover files %v %v", files, err)
		}
		data, err := os.ReadFile(product)
		if err != nil {
			t.Fatal(err)
		}
		return maskBuildID(t, data)
	}
	const system = "/usr/bin:/bin"
	for _, source := range []string{"examples/hello/hello.kern", "examples/ksort/ksort.kern"} {
		source = filepath.Join(root, source)
		// A driver diagnostic must survive the speculative compilation.
		// Warm each runtime cache first. A cold C compilation can
		// independently issue the same warning.
		const warn = "#+-I/tmp"
		build(source, warn, system)
		build(source, warn, wrapper+":"+system)
		build(source, warn, wrapper+":"+system)
		want := bytes.Count(diagnostics, []byte("-Wunused-command-line-argument"))
		build(source, warn, system)
		if got := bytes.Count(diagnostics, []byte("-Wunused-command-line-argument")); got != want {
			t.Errorf("%s: got %d unused argument warnings, want %d", source, got, want)
		}
		var plain []byte
		for _, override := range []string{"", "#+-mllvm +-global-isel=0"} {
			// On a busy machine Apple's linker can order import stubs
			// differently for the same objects. Different objects never
			// give equal executables, however often we link them.
			same := false
			var direct []byte
			for range 5 {
				direct = build(source, override, system)
				if same = bytes.Equal(direct, build(source, override, wrapper+":"+system)); same {
					break
				}
			}
			if !same {
				t.Errorf("%s: executable differs from Clang's with override %q", source, override)
			}
			if override == "" {
				plain = direct
			} else if bytes.Equal(plain, direct) {
				t.Errorf("%s: ignored an option from the environment", source)
			}
		}
	}
}
