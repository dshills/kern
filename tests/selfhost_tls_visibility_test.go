package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/project"
)

// T.1 exports functions and constants, but never the thread_local they reach.
func TestSelfhostTLSVisibility(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write("lib/storage.kern", `module lib
thread_local N: u8 = 1u8
thread_local n: u8 = 2u8
thread_local Data: [8]u8 = zero()
const Head: edit[]u8 = Data[0usize:4usize]
`)
	write("lib/access.kern", "module lib\nfunc Read() -> u8 { return N + n }\n")
	for _, tc := range []struct {
		body, token string
		code        diag.Code
	}{
		{"lib.N = 2u8", "lib.N", "NAME_PRIVATE"},
		{"x := lib.N", "lib.N", "NAME_PRIVATE"},
		{"x := lib.n", "lib.n", "NAME_PRIVATE"},
		{"lib.N()", "lib.N", "NAME_PRIVATE"},
		{"x := lib.Data[0usize]", "lib.Data", "NAME_PRIVATE"},
		{"x := lib.Absent", "lib.Absent", "NAME_UNRESOLVED"},
		{"x := lib.Read(); with w := lib.Head { w[0usize] = x }", "", ""},
	} {
		t.Run(tc.body, func(t *testing.T) {
			src := "module app\nimport \"lib\"\nfunc main() { " + tc.body + " }\n"
			write("app.kern", src)
			pr := project.Load(dir, []string{"app.kern"})
			if len(pr.Diags) != 0 {
				t.Fatal(pr.Diags)
			}
			status := 0
			if tc.code != "" {
				status = 2
			}
			ref := checkFilesAt(pr.Files, "hosted", "debug")
			native := run(status, &diag.CheckResult{}, "check", "app.kern")
			for engine, ds := range map[string][]diag.Diagnostic{"Go": ref, "Kern": native} {
				if tc.code == "" {
					if len(ds) != 0 {
						t.Fatalf("%s: %+v", engine, ds)
					}
					continue
				}
				at := strings.Index(src, tc.token)
				want := diag.Span{Start: at, End: at + len(tc.token)}
				if len(ds) != 1 || ds[0].Code != tc.code || ds[0].Rule != "T.1" || ds[0].File != "app.kern" || ds[0].Span != want {
					t.Fatalf("%s: want %s at %+v, got %+v", engine, tc.code, want, ds)
				}
			}
		})
	}
}
