package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestOnboarding(t *testing.T) {
	t.Chdir(t.TempDir())
	invoke := func(want int, args ...string) string {
		t.Helper()
		var buf bytes.Buffer
		if code := run(args, strings.NewReader(""), &buf, &buf); code != want {
			t.Fatalf("%v: status %d, %s", args, code, buf.String())
		}
		return buf.String()
	}
	invoke(0, "new", "demo")
	invoke(2, "new", "demo")
	invoke(2, "new", "--help")
	invoke(2, "guide", "../main.go")
	invoke(2, "guide", "--search", "")
	if !strings.Contains(invoke(0, "guide", "--search", "BoUnDs"), "costs") {
		t.Fatal("missing result")
	}
	for _, name := range []string{"start", "ownership", "costs", "testing", "agents", "verification", "performance"} {
		if !strings.Contains(invoke(0, "guide"), name+" ") || !strings.HasPrefix(invoke(0, "guide", name), "# ") {
			t.Fatal(name)
		}
	}
	t.Chdir("demo")
	invoke(0, "check")
	if !strings.Contains(invoke(0, "dev", "--once"), "1 passed") {
		t.Fatal("missing starter test")
	}
	if invoke(0, "run") != "42\n" {
		t.Fatal("unexpected program output")
	}
	if !strings.Contains(invoke(0, "show-reach", "--opt=release", "--root=samples.total", "app.kern"), `"allocations":0`) {
		t.Fatal("unexpected costs")
	}
	if err := os.WriteFile("app.kern", []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	invoke(2, "new", ".")
	if b, _ := os.ReadFile("app.kern"); string(b) != "keep" {
		t.Fatal("overwrote existing file")
	}
	t.Setenv("PATH", t.TempDir())
	invoke(0, "doctor")
	invoke(2, "doctor", "--target=unknown")
	var report doctorReport
	if err := json.Unmarshal([]byte(invoke(2, "doctor", "--json", "--target=wasm32")), &report); err != nil || len(report.Targets) != 3 || report.Targets["native"] || report.Targets["wasm32"] {
		t.Fatalf("%+v %v", report, err)
	}
}
