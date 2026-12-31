package tests

import (
	"strings"
	"testing"
)

// Identity traps are debug-only. A skipped test must not acquire a
// previous_failure reason alongside a real failure in the next cycle.
func TestSelfhostDevAffectedSkipped(t *testing.T) {
	for _, engine := range []string{"interp", "native"} {
		t.Run(engine, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			const src = `module app
//! expect: trap identity
func test_identity() { trap_kind(identity) }
func test_changed() { expect(value() == 1u64) }
func test_other() {}
func value() -> u64 { return 1u64 }
`
			write("app_test.kern", src)
			dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "--opt=release", "--engine="+engine, "app_test.kern")
			r := dev("test")
			expectSelection(t, r, "full_compile", 2, 0, 0)
			if r.Result.Tests.Skipped != 1 {
				t.Fatal(r.Result.Tests)
			}
			changed := strings.Replace(src, "return 1u64", "return 2u64", 1)
			write("app_test.kern", changed)
			r = dev("test")
			expectSelection(t, r, "affected", 0, 1, 2, "changed")
			if r.Result.Tests.Skipped != 0 {
				t.Fatal(r.Result.Tests)
			}
			write("app_test.kern", strings.Replace(changed, "test_other() {}", "test_other() { expect(true) }", 1))
			r = dev("test")
			expectSelection(t, r, "affected", 1, 1, 1, "changed", "other")
			if r.Result.Selection.Reasons["app.test_changed"].Reason != "previous_failure" {
				t.Fatal(r.Result.Selection)
			}
		})
	}
}
