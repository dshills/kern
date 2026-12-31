package tests

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A compiled wrapper reaches the driver probe. Script wrappers are tested
// separately by objectSession, which requires the ordinary Clang path.
func TestSelfhostDevLinkFallback(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	write("main.kern", "module app\nfunc main() { print_u64(42u64) }\n")
	write("wrapper.c", `#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
int main(int argc, char **argv) {
    const char *input = NULL, *output = NULL;
    int compile = 0, preferred = 0;
    for (int i = 1; i < argc; i++) {
        if (!strcmp(argv[i], "-###") && i+1 < argc) input = argv[i+1];
        if (!strcmp(argv[i], "-o") && i+1 < argc) output = argv[i+1];
        if (!strcmp(argv[i], "-c")) compile = 1;
        if (!strncmp(argv[i], "--ld-path=", 10)) preferred = 1;
    }
    if (!compile) {
        FILE *f = fopen("jobs", "a");
        if (!f) return 1;
        fputs(input ? "probe\n" : "link\n", f);
        fclose(f);
    }
    if (input && output) {
        fprintf(stderr, " \"/usr/bin/ld\" \"-o\" \"%s\" \"%s\" \"--kern-invalid-option\"\n", output, input);
        return 0;
    }
    // A failed direct link must retry with the unmodified driver.
    if (preferred) return 1;
    argv[0] = getenv("REAL_CLANG");
    execv(argv[0], argv);
    return 1;
}
`)
	if out, err := exec.Command(clang, filepath.Join(dir, "wrapper.c"), "-o", filepath.Join(dir, "clang")).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, frontBinary(t), "dev", "--stdio", "main.kern")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "REAL_CLANG="+clang, "PATH="+dir+":"+os.Getenv("PATH"), "KERN_ALLOC_REPORT=0")
	cmd.Stdin = strings.NewReader("run\n")
	data, err := cmd.CombinedOutput()
	var reply struct {
		OK     bool
		Result struct {
			Run     struct{ Stdout string }
			Objects *struct {
				Planned bool `json:"planned_link"`
			}
		}
	}
	if err != nil || json.Unmarshal(data, &reply) != nil || !reply.OK || reply.Result.Objects == nil || reply.Result.Objects.Planned || reply.Result.Run.Stdout != "42" {
		t.Fatalf("fallback failed: %v %.600s", err, data)
	}
	if jobs, err := os.ReadFile(filepath.Join(dir, "jobs")); err != nil || string(jobs) != "probe\nlink\n" {
		t.Fatalf("expected a probe and one fallback, got %q (%v)", jobs, err)
	}
}
