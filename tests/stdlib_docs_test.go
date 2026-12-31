package tests

import (
	"os"
	"strings"
	"testing"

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
