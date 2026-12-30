package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func TestSelfhostCaptureRecovery(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	const src = `module app
func run(fn: closure()) { fn() }
func alias(x: edit[u8]) -> edit[u8] { return x }
func fill(x: out u8) { x = 1 }
func f() {
    x := 1u8
    with a := alias(x) { run(|| { fill(out x) }) }
}
`
	write("main.kern", src)
	// Capturing x conflicts with the enclosing borrow. Independently,
	// the callback cannot pass an initialized capture as an out argument.
	for _, mode := range []string{"debug", "release"} {
		ds := run(2, &diag.CheckResult{}, "check", "--opt="+mode, "main.kern")
		if len(ds) != 2 {
			t.Fatalf("%s: expected capture and argument conflicts, got %+v", mode, ds)
		}
		for i, token := range []string{"|| { fill(out x) }", "out x"} {
			start := strings.Index(src, token)
			if d := ds[i]; d.Code != "ACC_CONFLICT" || d.Span.Start != start || d.Span.End != start+len(token) {
				t.Errorf("%s: expected conflict on %q, got %+v", mode, token, d)
			}
		}
	}
}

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
