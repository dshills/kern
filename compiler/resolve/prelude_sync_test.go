package resolve

import (
	"sort"
	"testing"

	"github.com/dshills/kern/std"
)

// TestStdModulesEmbedded verifies that every file embedded in std/*.kern is
// either the implicit prelude ("core") or listed in StdModules, and that
// every listed module is embedded and non-empty.
func TestStdModulesEmbedded(t *testing.T) {
	want := append([]string{"core"}, StdModules...)
	sort.Strings(want)
	got := std.Names()
	if len(got) != len(want) {
		t.Fatalf("embedded std modules = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("embedded std modules = %v, want %v", got, want)
		}
		if b, ok := StdSource(want[i]); !ok || len(b) == 0 {
			t.Fatalf("StdSource(%q) missing or empty", want[i])
		}
	}
}
