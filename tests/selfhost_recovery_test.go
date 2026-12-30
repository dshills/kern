package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// A prior error must neither poison a valid borrow through a record nor
// suppress independent errors inside later expressions and match arms.
func TestSelfhostDiagnosticRecovery(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	const src = `module app
struct Row { xs: Vec[u8] }
func read(b: view[]u8) {}
func wrong() -> u64 { return false }
func good() { r := Row { xs: Vec[u8].new() }; read(r.xs.as_view()) }
func bad_match(m: Option[bool]) { match m { Some(x) => expect(2u64); None => {} } }
func bad_record() { r := Row { xs: false }; fence(relaxed) }
`
	write("a.kern", src)
	got := run(2, &diag.CheckResult{}, "check", "a.kern")
	want := []struct {
		code  diag.Code
		token string
		start int
	}{
		{"TYPE_MISMATCH", "false", strings.Index(src, "false")},
		{"TYPE_MISMATCH", "2u64", strings.Index(src, "2u64")},
		{"TYPE_MISMATCH", "false", strings.LastIndex(src, "false")},
		{"ATOMIC_INVALID_ORDERING", "relaxed", strings.Index(src, "relaxed")},
	}
	if len(got) != len(want) {
		t.Fatalf("expected %d diagnostics, got %+v", len(want), got)
	}
	for i, w := range want {
		if d := got[i]; d.Code != w.code || d.Span.Start != w.start || d.Span.End != w.start+len(w.token) {
			t.Errorf("wanted %s on %q at %d, got %+v", w.code, w.token, w.start, d)
		}
	}
}
