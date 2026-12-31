package tests

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// Exercise real changes through the shared dev harness, including its
// allocation and scratch directory checks at EOF.
func linkPlanSession(t *testing.T, dir string, write func(string, string)) func(int, bool, bool) {
	t.Helper()
	// Use default driver selection even when tests run from an SDK shell.
	for _, name := range []string{"SDKROOT", "DEVELOPER_DIR", "TOOLCHAINS", "COMPILER_PATH", "LIBRARY_PATH", "CCC_OVERRIDE_OPTIONS", "CLANG_CONFIG_PATH"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	dev := nativeDev(t, dir, "--stdio")
	return func(n int, direct, reused bool) {
		t.Helper()
		write("app.kern", fmt.Sprintf("module app\nfunc main() { print_u64(%du64) }\n", n))
		r := dev("run")
		if !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != fmt.Sprint(n) {
			t.Fatalf("expected output %d, got %+v, diagnostics %+v", n, r.Result, r.Diagnostics)
		}
		o := r.Result.Objects
		if o == nil || o.Planned != direct || o.LinkPlanReused != reused {
			t.Fatalf("edit %d: expected direct=%t reuse=%t, got %+v", n, direct, reused, o)
		}
	}
}

func TestSelfhostDevLinkPlanReuse(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "darwin" {
		if _, err := os.Stat("/usr/bin/clang"); err != nil {
			t.Skip(err)
		}
		t.Setenv("PATH", "/usr/bin:"+os.Getenv("PATH"))
	} else if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("unsupported toolchain")
	}
	t.Setenv("HOME", t.TempDir())
	tools := t.TempDir()
	t.Setenv("PATH", tools+":"+os.Getenv("PATH"))
	t.Setenv("REAL_CLANG", clang)
	run := linkPlanSession(t, dir, write)
	run(10, true, false)
	run(11, true, true)
	if runtime.GOOS == "linux" {
		// Adding a user driver config directory changes Clang's search.
		if err := os.MkdirAll(filepath.Join(os.Getenv("HOME"), ".config", "clang"), 0700); err != nil {
			t.Fatal(err)
		}
		run(99, true, false)
	}
	run(12, true, true)
	// A newly selected script must take charge of all links.
	shadow := filepath.Join(tools, "clang")
	if err := os.WriteFile(shadow, []byte("#!/bin/sh\nexec \"$REAL_CLANG\" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	run(13, false, false)
	if err := os.Remove(shadow); err != nil {
		t.Fatal(err)
	}
	run(14, true, false)
	write("kern.mod", `{"entry":"app.kern","opt":"release"}`)
	run(15, false, false)
	write("kern.mod", `{"entry":"app.kern"}`)
	run(16, true, false)
	run(17, true, true)
}

func TestSelfhostDevLinkPlanRecovery(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("uses native GNU linker")
	}
	dir, write, _ := selfhostJSONProject(t)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	// Add one real object only to the first probe. Removing it makes
	// the next direct link fail without changing the driver itself.
	write("wrapper.c", `#include <unistd.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
int main(int argc, char **argv) {
    char *args[argc+2];
    memcpy(args,argv,argc*sizeof(char *));
    int probe=0, compile=0;
    for(int i=1;i<argc;i++) {
        if(!strcmp(argv[i],"-###")) probe=1;
        if(!strcmp(argv[i],"-c")) compile=1;
    }
    if(!compile) {
        FILE *f=fopen("jobs","a");
        if(!f) return 1;
        fputc(probe?'P':'L',f);
        fclose(f);
    }
    if(probe && !access("extra.o", F_OK)) args[argc++]="extra.o";
    args[argc]=NULL;
    args[0]=getenv("REAL_CLANG");
    execv(args[0],args);
    return 1;
}`)
	write("extra.c", "int link_plan_dummy;\n")
	for _, args := range [][]string{{"wrapper.c", "-o", filepath.Join(tools, "clang")}, {"-c", "extra.c", "-o", "extra.o"}} {
		cmd := exec.Command(clang, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	t.Setenv("REAL_CLANG", clang)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", tools+":"+os.Getenv("PATH"))
	run := linkPlanSession(t, dir, write)
	run(10, true, false)
	run(11, true, true)
	if err := os.Remove(filepath.Join(dir, "extra.o")); err != nil {
		t.Fatal(err)
	}
	run(12, false, false)
	run(13, true, false)
	run(14, true, true)
	if jobs, err := os.ReadFile(filepath.Join(dir, "jobs")); err != nil || string(jobs) != "PLP" {
		t.Fatalf("expected probe, fallback link, probe; got %q (%v)", jobs, err)
	}
}
