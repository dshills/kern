package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSelfhostOnboarding(t *testing.T) {
	// Resolve the executable before simulating a machine without tools.
	t.Setenv("KERN_FRONT", frontBinary(t))
	dir := t.TempDir()
	write := func(path, data string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	write(filepath.Join(dir, "kern.mod"), "broken", 0600)
	run := func(status int, args ...string) string {
		t.Helper()
		return string(sourceCommand(t, dir, nil, status, args...))
	}
	for _, args := range [][]string{
		{"new"}, {"new", ""}, {"new", "-x"}, {"new", "a", "b"}, {"new", "."},
		{"guide", "../main.go"}, {"guide", "--search", " \t"}, {"guide", "--search", "nothing_here"},
		{"doctor", "--target=other"}, {"doctor", "--target=native", "--target=wasm64"},
	} {
		if got := run(2, args...); !json.Valid([]byte(got)) || !strings.Contains(got, "\"CLI_INVALID_FLAGS\"") {
			t.Errorf("%v: invalid diagnostic %s", args, got)
		}
	}
	assets := filepath.Join("..", "cmd", "kern", "guide")
	index := run(0, "guide")
	topics, err := filepath.Glob(filepath.Join(assets, "*.md"))
	if err != nil || len(topics) == 0 {
		t.Fatalf("guide topics: %v (%v)", topics, err)
	}
	for _, path := range topics {
		name := strings.TrimSuffix(filepath.Base(path), ".md")
		body := read(path)
		title, _, _ := strings.Cut(string(body), "\n")
		row := fmt.Sprintf("  %-12s  %s\n", name, strings.TrimPrefix(title, "# "))
		if !strings.Contains(index, row) || run(0, "guide", name) != string(body) {
			t.Errorf("missing or stale topic %q", name)
		}
	}
	if got := run(0, "guide", "--search", "BoUnDs"); !strings.Contains(got, "costs") || strings.Contains(got, "ownership") {
		t.Fatalf("unexpected guide search %s", got)
	}
	const name = "my project"
	project := filepath.Join(dir, name)
	run(0, "new", name)
	for _, file := range []string{"kern.mod", "app.kern", "app_test.kern"} {
		if !bytes.Equal(read(filepath.Join(project, file)), read(filepath.Join(assets, "starter", file))) {
			t.Errorf("starter mismatch for %s", file)
		}
	}
	sourceCommand(t, project, nil, 0, "check")
	if got := sourceCommand(t, project, nil, 0, "dev", "--once"); !bytes.Contains(got, []byte("1 passed")) {
		t.Fatalf("starter test: %s", got)
	}
	if got := string(sourceCommand(t, project, nil, 0, "run")); got != "42\n" {
		t.Fatalf("starter output: %q", got)
	}
	t.Run("without Clang", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		advice := string(sourceCommand(t, project, nil, 0, "doctor"))
		if !strings.Contains(advice, "install Clang") || !strings.Contains(advice, "kern dev --once --engine=interp") || !strings.Contains(advice, "kern run --engine=interp") {
			t.Fatalf("unexpected doctor advice %s", advice)
		}
		if got := sourceCommand(t, project, nil, 0, "dev", "--once", "--engine=interp"); !bytes.Contains(got, []byte("1 passed")) {
			t.Fatalf("interpreted starter test: %s", got)
		}
		if got := string(sourceCommand(t, project, nil, 0, "run", "--engine=interp")); got != "42\n" {
			t.Fatalf("interpreted starter output: %q", got)
		}
	})
	app := filepath.Join(project, "app.kern")
	write(app, "keep", 0600)
	run(2, "new", name)
	if err := os.Symlink(project, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	run(2, "new", "link")
	if string(read(app)) != "keep" || string(read(filepath.Join(dir, "kern.mod"))) != "broken" {
		t.Fatal("new overwrote an existing project")
	}

	tools := t.TempDir()
	t.Setenv("PATH", tools)
	check := func(status int, target string, native, wasm32 bool) {
		t.Helper()
		var report struct {
			Version string
			Host    string
			Tools   map[string]string
			Targets map[string]bool
		}
		got := run(status, "doctor", "--json", "--target="+target)
		if err := json.Unmarshal([]byte(got), &report); err != nil || report.Version != "devel" ||
			report.Host != runtime.GOOS+"/"+runtime.GOARCH || report.Tools == nil ||
			len(report.Targets) != 3 || report.Targets["native"] != native ||
			report.Targets["wasm32"] != wasm32 || report.Targets["wasm64"] {
			t.Fatalf("bad doctor report: %s (%v)", got, err)
		}
		if native && report.Tools["clang"] != filepath.Join(tools, "clang") {
			t.Fatalf("wrong clang path %s", got)
		}
	}
	check(2, "native", false, false)
	write(filepath.Join(tools, "clang"), "#!/bin/sh\n[ \"$1\" = --print-targets ] || exit 1\necho wasm32\n", 0700)
	check(0, "native", true, false)
	write(filepath.Join(tools, "wasm-ld"), "#!/bin/sh\nexit 1\n", 0700)
	check(0, "wasm32", true, true)
	check(2, "wasm64", true, true)
	write(filepath.Join(tools, "clang"), "#!/bin/sh\necho wasm32\nexit 1\n", 0700)
	check(2, "wasm32", true, false)
}
