package main

import (
	"os"
	"strings"
	"testing"
)

// Both forms used to compile to true in native code and panic in the interpreter.
func TestSliceEqualityRejectedBeforeExecution(t *testing.T) {
	const src = `module e
func same(a: view[]u8, b: view[]u8) -> bool { return a == b }
func main() -> i32 {
    if same("at", "cu") { print_str("wrong 1\n") }
    if "at" == "cu" { print_str("wrong 2\n") }
    return 0i32
}
`
	inProject(t, map[string]string{"e.kern": src})
	for _, args := range [][]string{
		{"build", "-o", "e", "e.kern"},
		{"build", "--opt=release", "-o", "e", "e.kern"},
		{"run", "e.kern"},
	} {
		code, resp, stderr := runWith(t, args, "")
		if code != 2 || stderr != "" || len(resp.Diagnostics) != 2 {
			t.Fatalf("%v: exit %d, %+v, stderr %q", args, code, resp, stderr)
		}
		for i, expr := range []string{"a == b", `"at" == "cu"`} {
			d := resp.Diagnostics[i]
			start := strings.Index(src, expr)
			if d.Code != "TYPE_MISMATCH" || d.Span.Start != start || d.Span.End != start+len(expr) || !strings.Contains(d.Message, "str.equal") {
				t.Errorf("%v: expected byte slice diagnostic for %s, got %+v", args, expr, d)
			}
		}
		if _, err := os.Stat("e"); !os.IsNotExist(err) {
			t.Fatalf("%v: expected no executable, stat returned %v", args, err)
		}
	}
}
