package resolve

import (
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func TestStdModuleDiagnostics(t *testing.T) {
	// Supply malformed modules without embedding broken sources in std.
	const name = "testbrokenstd"
	const path = "std/" + name + ".kern"
	const app = "module app\nimport \"std/" + name + "\"\nfunc main() {}\n"
	for _, tc := range []struct {
		name, body, file string
		code             diag.Code
	}{
		{"missing", "", "t.kern", "NAME_UNRESOLVED"},
		{"dependency", "import \"std/testmissingdependency\"", path, "NAME_UNRESOLVED"},
		{"lex", "func bad() { \x01 }", path, "SYNTAX"},
		{"parse", "func bad(", path, "SYNTAX"},
		{"declaration", "func bad(a: Missing) {}", path, "NAME_UNRESOLVED"},
		{"body", "func bad() { missing() }", path, "NAME_UNRESOLVED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.body != "" {
				stdLexCache.Store(name, lexStd(name, []byte("module "+name+"\n"+tc.body+"\n")))
				t.Cleanup(func() { stdLexCache.Delete(name) })
			}
			for range 2 {
				p := resolveSrc(t, app)
				if len(p.Diags) != 1 || p.Diags[0].Code != tc.code || p.Diags[0].File != tc.file || p.Diags[0].Span.Start == 0 {
					t.Fatalf("got %+v, want %s at %s", p.Diags, tc.code, tc.file)
				}
			}
		})
	}
}
