package tests

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/std"
)

// The prelude is implicit. Every other embedded module needs one table row.
func TestStdlibDocsModuleTable(t *testing.T) {
	doc, err := os.ReadFile("../docs/stdlib.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "\n## Modules\n")
	if !ok {
		t.Fatal("docs/stdlib.md is missing the Modules section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	rows := make(map[string]int)
	for line := range strings.SplitSeq(section, "\n") {
		if rest, ok := strings.CutPrefix(line, "| `std/"); ok {
			name, _, _ := strings.Cut(rest, "`")
			rows[name]++
		}
	}
	for _, name := range std.Names() {
		if name == "core" {
			continue
		}
		if rows[name] != 1 {
			t.Errorf("docs/stdlib.md has %d rows for std/%s, want 1", rows[name], name)
		}
		delete(rows, name)
	}
	for name := range rows {
		t.Errorf("unexpected module in docs/stdlib.md: std/%s", name)
	}
}

// Check the guide's fenced Kern examples exactly as a reader would copy them.
func TestStdlibDocsExamples(t *testing.T) {
	doc, err := os.ReadFile("../docs/stdlib.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(doc), "\n")
	examples := 0
	for i := 0; i < len(lines); i++ {
		fence := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(fence, "```") {
			continue
		}
		start := i + 1
		ticks := fence[:len(fence)-len(strings.TrimLeft(fence, "`"))]
		for i++; i < len(lines); i++ {
			line := strings.TrimSpace(lines[i])
			if strings.HasPrefix(line, ticks) && strings.Trim(line, "`") == "" {
				break
			}
		}
		if i == len(lines) {
			t.Fatalf("docs/stdlib.md:%d: unclosed code fence", start)
		}
		if strings.TrimSpace(fence[len(ticks):]) != "kern" {
			continue
		}
		examples++
		code := strings.Join(lines[start:i], "\n") + "\n"
		t.Run(fmt.Sprintf("line_%d", start+1), func(t *testing.T) {
			file := &source.File{Name: "example.kern", Bytes: []byte(code)}
			if ds := checkFiles([]*source.File{file}); len(ds) != 0 {
				t.Fatalf("docs/stdlib.md:%d:\n%s", start+1, render(ds))
			}
		})
	}
	if examples == 0 {
		t.Fatal("docs/stdlib.md has no fenced Kern examples")
	}
}
