package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/project"
)

// Inherent methods belong to the defining module, even across files.
// A local interface may also be implemented for a foreign type.
func TestSelfhostImplScope(t *testing.T) {
	const header = `module app
import "lib"
import "std/str"
interface Mark { func mark(view self) -> u8 }
impl Local[T] { func mark(view self) -> u8 { return 0u8 } }
`
	for _, kind := range []string{"inherent", "interface"} {
		t.Run(kind, func(t *testing.T) {
			dir, write, run := selfhostJSONProject(t)
			if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
				t.Fatal(err)
			}
			write("lib/lib.kern", "module lib\nstruct Point { X: u64 }\nstruct Pair[T] { Data: T }\n")
			write("own.kern", "module app\nstruct Local[T] { Data: T }\n")
			var src strings.Builder
			src.WriteString(header)
			var want []diag.Span
			for _, target := range []string{"u8", "bool", "Vec[T]", "Option[T]", "lib.Point", "lib.Pair[T]", "str.String"} {
				src.WriteString("impl ")
				if kind == "interface" {
					src.WriteString("Mark for ")
				} else {
					want = append(want, diag.Span{Start: src.Len(), End: src.Len() + len(target)})
				}
				src.WriteString(target + " { func mark(view self) -> u8 { return 1u8 } }\n")
			}
			write("app.kern", src.String())
			pr := project.Load(dir, []string{"app.kern", "own.kern"})
			if len(pr.Diags) != 0 {
				t.Fatal(pr.Diags)
			}
			status := 0
			if len(want) > 0 {
				status = 2
			}
			for _, mode := range []string{"debug", "release"} {
				ref := checkFilesAt(pr.Files, "hosted", mode)
				native := run(status, &diag.CheckResult{}, "check", "--opt="+mode, "app.kern", "own.kern")
				for engine, ds := range map[string][]diag.Diagnostic{"Go": ref, "Kern": native} {
					if len(ds) != len(want) {
						t.Fatalf("%s %s: want %d diagnostics, got %+v", engine, mode, len(want), ds)
					}
					for i, d := range ds {
						if d.File != "app.kern" || d.Code != "NAME_PRIVATE" || d.Span != want[i] {
							t.Fatalf("%s %s: want NAME_PRIVATE at %+v, got %+v", engine, mode, want[i], d)
						}
					}
				}
			}
		})
	}
}

func TestSelfhostDuplicateImpl(t *testing.T) {
	const dtor = "destructor(edit self) {}"
	for _, tc := range []struct {
		name, impl, token string
		code              diag.Code
	}{
		{"same block", "impl A { " + dtor + " " + dtor + " }", "destructor", "SYNTAX"},
		{"two blocks", "impl A { " + dtor + " }\nimpl A { " + dtor + " }", dtor, "NAME_DUPLICATE"},
		{"empty interface", "impl Tag for A {}\nimpl Tag for A {}", "Tag", "NAME_DUPLICATE"},
		{"primitive", "impl Tag for u32 {}\nimpl Tag for u32 {}", "Tag", "NAME_DUPLICATE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "module demo\nstruct A { x: u8 }\ninterface Tag {}\n" + tc.impl + "\n"
			at := strings.LastIndex(src, tc.token)
			checkFlowFindings(t, src, []flowFinding{{tc.code, diag.Span{Start: at, End: at + len(tc.token)}}})
		})
	}
}
