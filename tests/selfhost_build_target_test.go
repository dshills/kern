package tests

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
)

// A successful host build alone cannot distinguish a forwarded target
// from Clang's default. Check every job, including cache probes on hits.
func TestSelfhostBuildTarget(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	write("clang", `#!/bin/sh
printf '%s\n' "$*" >> jobs
exec "$REAL_CLANG" "$@"
`)
	if err := os.Chmod(filepath.Join(dir, "clang"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REAL_CLANG", clang)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KERN_NO_RUNTIME_CACHE", "")
	host := native.HostTriple()
	write("app.kern", "module demo\nfunc main() { print_u64(42u64) }\n")
	manifest := func(triple string) {
		write("kern.mod", fmt.Sprintf(`{"entry":"app.kern","target":%q,"output":"app"}`, triple))
	}
	build := func(want string, flags ...string) {
		t.Helper()
		write("jobs", "")
		sourceCommand(t, dir, nil, 0, append([]string{"build"}, flags...)...)
		log, err := os.ReadFile(filepath.Join(dir, "jobs"))
		if err != nil {
			t.Fatal(err)
		}
		var jobs []string
		for line := range strings.Lines(string(log)) {
			args := " " + strings.TrimSpace(line) + " "
			count := strings.Count(args, " -target ") + strings.Count(args, " --target=")
			if count != 1 || (!strings.Contains(args, " -target "+host+" ") && !strings.Contains(args, " --target="+host+" ")) {
				t.Fatalf("%v: expected only target %s in %q", flags, host, args)
			}
			job := "link"
			switch {
			case strings.Contains(args, " -E "):
				job = "preprocess"
			case strings.Contains(args, " -x ir "):
				job = "ir"
			case strings.Contains(args, " -x cpp-output "):
				job = "runtime"
			}
			if strings.Contains(args, " -### ") {
				job = "probe-" + job
			}
			jobs = append(jobs, job)
		}
		slices.Sort(jobs) // LLVM and C compilation can overlap.
		if strings.Join(jobs, " ") != want {
			t.Fatalf("%v: got %v, want %s\n%s", flags, jobs, want, log)
		}
		if out, err := exec.CommandContext(t.Context(), filepath.Join(dir, "app")).Output(); err != nil || string(out) != "42" {
			t.Fatalf("%v: executable returned %q, %v", flags, out, err)
		}
	}
	manifest(host)
	build("link", "--env=hosted")
	// The explicit target must replace the manifest target in every job.
	other := "aarch64-unknown-linux-gnu"
	if other == host {
		other = "x86_64-unknown-linux-gnu"
	}
	manifest(other)
	flags := []string{"--target=" + host, "--env=hosted", "--cache=objects"}
	build("ir link preprocess probe-ir probe-runtime runtime", flags...)
	build("link preprocess probe-ir probe-runtime", flags...)
}

func TestSelfhostBuildTargetErrors(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("app.kern", "module demo\nfunc main() {}\n")
	previous := map[string]string{"app": "old executable", "app.ll": "old LLVM"}
	for name, contents := range previous {
		write(name, contents)
	}
	reject := func(target string, flags ...string) {
		t.Helper()
		write("kern.mod", fmt.Sprintf(`{"entry":"app.kern","target":%q}`, target))
		ds := run(2, nil, append([]string{"build", "-o", "app", "--emit-llvm=app.ll"}, flags...)...)
		if len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatalf("target %q %v: expected CLI_INVALID_FLAGS, got %v", target, flags, ds)
		}
		for name, want := range previous {
			if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
				t.Fatalf("target %q %v changed %s: %v", target, flags, name, err)
			}
		}
	}
	reject(native.HostTriple(), "--target=")
	reject(native.HostTriple(), "--env=freestanding")
	for _, target := range []string{"invalid", "wasm32-wasi", "wasm64-wasi"} {
		reject(native.HostTriple(), "--target="+target)
		reject(target)
	}
}
