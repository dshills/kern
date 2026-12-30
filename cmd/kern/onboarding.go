package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed guide/*.md guide/starter/*
var onboard embed.FS

func newProject(args []string, out io.Writer) int {
	if len(args) != 1 || args[0] == "" || strings.HasPrefix(args[0], "-") {
		return fail(out, "CLI_INVALID_FLAGS", "usage: kern new <new-directory>")
	}
	dir := args[0]
	if err := os.Mkdir(dir, 0755); err != nil {
		return fail(out, "CLI_INVALID_FLAGS", "cannot create project: %v", err)
	}
	for _, name := range []string{"kern.mod", "app.kern", "app_test.kern"} {
		data, err := onboard.ReadFile("guide/starter/" + name)
		if err == nil {
			var f *os.File
			f, err = os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
			if err == nil {
				_, err = f.Write(data)
				if closeErr := f.Close(); err == nil {
					err = closeErr
				}
			}
		}
		if err != nil {
			return fail(out, "CLI_INVALID_FLAGS", "incomplete project in %q: %v", dir, err)
		}
	}
	_, _ = fmt.Fprintf(out, "Created %q. From that directory run kern dev --once and kern run.\n", dir)
	return 0
}

func guideCommand(args []string, out io.Writer) int {
	search := len(args) == 2 && args[0] == "--search" && strings.TrimSpace(args[1]) != ""
	if len(args) > 1 && !search {
		return fail(out, "CLI_INVALID_FLAGS", "usage: kern guide [topic | --search TERM]")
	}
	entries, _ := onboard.ReadDir("guide")
	var matches []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".md")
		data, _ := onboard.ReadFile("guide/" + e.Name())
		body := string(data)
		if len(args) == 1 {
			if args[0] == name {
				_, _ = fmt.Fprint(out, body)
				return 0
			}
			continue
		}
		if search && !strings.Contains(strings.ToLower(name+" "+body), strings.ToLower(args[1])) {
			continue
		}
		title, _, _ := strings.Cut(body, "\n")
		matches = append(matches, fmt.Sprintf("  %-12s  %s", name, strings.TrimPrefix(title, "# ")))
	}
	if len(matches) == 0 {
		return fail(out, "CLI_INVALID_FLAGS", "no matching guide. Run kern guide to list topics")
	}
	_, _ = fmt.Fprintln(out, "Kern offline guide · kern guide start · kern guide --search TERM")
	_, _ = fmt.Fprintln(out, strings.Join(matches, "\n"))
	return 0
}

type doctorReport struct {
	Version string            `json:"version"`
	Host    string            `json:"host"`
	Tools   map[string]string `json:"tools"`
	Targets map[string]bool   `json:"targets"`
}

func doctorCommand(args []string, out io.Writer) int {
	required, jsonMode := "", false
	for _, arg := range args {
		switch arg {
		case "--json":
			jsonMode = true
		case "--target=native", "--target=wasm32", "--target=wasm64":
			if required != "" {
				return fail(out, "CLI_INVALID_FLAGS", "choose one target")
			}
			required = strings.TrimPrefix(arg, "--target=")
		default:
			return fail(out, "CLI_INVALID_FLAGS", "usage: kern doctor [--json] [--target=native|wasm32|wasm64]")
		}
	}
	d := doctorReport{currentIdentity().Version, runtime.GOOS + "/" + runtime.GOARCH, map[string]string{}, map[string]bool{}}
	tools := []string{"clang", "wasm-ld", "lldb", "go", "node", "npm"}
	for _, tool := range tools {
		if path, err := exec.LookPath(tool); err == nil {
			d.Tools[tool] = path
		}
	}
	d.Targets["native"] = d.Tools["clang"] != ""
	if d.Targets["native"] && d.Tools["wasm-ld"] != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if output, err := exec.CommandContext(ctx, d.Tools["clang"], "--print-targets").Output(); err == nil {
			for _, arch := range []string{"wasm32", "wasm64"} {
				d.Targets[arch] = strings.Contains(string(output), arch)
			}
		}
	}
	targets := []string{"native", "wasm32", "wasm64"}
	for _, arch := range targets {
		if _, ok := d.Targets[arch]; !ok {
			d.Targets[arch] = false
		}
	}
	if jsonMode {
		_ = json.NewEncoder(out).Encode(d)
	} else {
		_, _ = fmt.Fprintf(out, "Kern %s · %s\nInterpreter ready. Optional tools on PATH\n", d.Version, d.Host)
		for _, tool := range tools {
			path := d.Tools[tool]
			if path == "" {
				path = "missing"
			}
			_, _ = fmt.Fprintf(out, "  %-10s%s\n", tool, path)
		}
		_, _ = fmt.Fprintln(out, "Tool discovery only. Run kern build to verify linking.")
		for _, arch := range targets {
			note := "tools found"
			if !d.Targets[arch] {
				note = "install Clang"
				if arch != "native" {
					note = "need Clang with " + arch + " and wasm-ld"
				}
			}
			_, _ = fmt.Fprintf(out, "  %-10s%s\n", arch, note)
		}
	}
	if required != "" && !d.Targets[required] {
		return 2
	}
	return 0
}
