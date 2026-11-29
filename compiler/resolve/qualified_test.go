package resolve

import (
	"testing"

	"github.com/dshills/kern/compiler/source"
)

// resolveModules resolves files given as name, text pairs; a file's
// directory is its module's.
func resolveModules(t *testing.T, pairs ...string) *Program {
	t.Helper()
	var files []*source.File
	for i := 0; i+1 < len(pairs); i += 2 {
		files = append(files, &source.File{Name: pairs[i], Bytes: []byte(pairs[i+1])})
	}
	prog := Resolve(files)
	for _, d := range prog.Diags {
		t.Errorf("%s: %s: %s", d.File, d.Code, d.Message)
	}
	return prog
}

func typeDecl(t *testing.T, prog *Program, module, name string) *TypeDecl {
	t.Helper()
	m := prog.Modules[module]
	if m == nil {
		t.Fatalf("no module %s", module)
	}
	td := m.Types[name]
	if td == nil || td.Module != module {
		t.Fatalf("module %s declares no type %s", module, name)
	}
	return td
}

// A type name that two modules of a program declare prints with its
// module, so that everything keyed on a type's printed name tells the two
// apart; a name only one module declares prints as it always did.
func TestQualifiedTypeNames(t *testing.T) {
	const app = "module app\nimport \"a\"\nimport \"b\"\nfunc main() -> i32 { return 0i32 }\n"
	t.Run("two modules of the program", func(t *testing.T) {
		prog := resolveModules(t,
			"a/a.kern", "module a\nstruct Acc { Sum: u64 }\nstruct Only { X: u64 }\nstruct Pair[T] { L: T; R: T }\n",
			"b/b.kern", "module b\nstruct Acc { Lo: u8 }\nstruct Pair[T] { L: T }\n",
			"app.kern", app)
		a, b := typeDecl(t, prog, "a", "Acc"), typeDecl(t, prog, "b", "Acc")
		if got := (&Named{Decl: a}).String(); got != "a.Acc" {
			t.Errorf("a's Acc prints %q, want a.Acc", got)
		}
		if got := (&Named{Decl: b}).String(); got != "b.Acc" {
			t.Errorf("b's Acc prints %q, want b.Acc", got)
		}
		if got := (&Named{Decl: typeDecl(t, prog, "a", "Only")}).String(); got != "Only" {
			t.Errorf("a's Only prints %q, want Only", got)
		}
		u64 := &Prim{Name: "u64"}
		if got := (&Named{Decl: typeDecl(t, prog, "b", "Pair"), Args: []Type{&Named{Decl: a}}}).String(); got != "b.Pair[a.Acc]" {
			t.Errorf("b's Pair of a's Acc prints %q, want b.Pair[a.Acc]", got)
		}
		if got := (&Named{Decl: prog.Core.Types["Vec"], Args: []Type{u64}}).String(); got != "Vec[u64]" {
			t.Errorf("the prelude's Vec prints %q, want Vec[u64]", got)
		}
	})
	t.Run("the program and a library module", func(t *testing.T) {
		prog := resolveModules(t, "app.kern", "module app\nimport \"std/regex\"\nstruct Span { A: u64 }\nstruct Mine { A: u64 }\nfunc main() -> i32 { return 0i32 }\n")
		if td := typeDecl(t, prog, "app", "Span"); td.QualName() != "app.Span" {
			t.Errorf("the program's Span prints %q, want app.Span", td.QualName())
		}
		if td := typeDecl(t, prog, "regex", "Span"); td.QualName() != "Span" {
			t.Errorf("the library's Span prints %q, want Span", td.QualName())
		}
		if td := typeDecl(t, prog, "app", "Mine"); td.QualName() != "Mine" {
			t.Errorf("the program's Mine prints %q, want Mine", td.QualName())
		}
	})
	t.Run("two library modules", func(t *testing.T) {
		prog := resolveModules(t, "app.kern", "module app\nimport \"std/io\"\nimport \"std/regex\"\nfunc main() -> i32 { return 0i32 }\n")
		if td := typeDecl(t, prog, "io", "ErrKind"); td.QualName() != "io.ErrKind" {
			t.Errorf("std/io's ErrKind prints %q, want io.ErrKind", td.QualName())
		}
		if td := typeDecl(t, prog, "regex", "ErrKind"); td.QualName() != "regex.ErrKind" {
			t.Errorf("std/regex's ErrKind prints %q, want regex.ErrKind", td.QualName())
		}
		if td := typeDecl(t, prog, "regex", "Regex"); td.QualName() != "Regex" {
			t.Errorf("std/regex's Regex prints %q, want Regex", td.QualName())
		}
	})
	t.Run("one library module alone", func(t *testing.T) {
		prog := resolveModules(t, "app.kern", "module app\nimport \"std/regex\"\nfunc main() -> i32 { return 0i32 }\n")
		if td := typeDecl(t, prog, "regex", "ErrKind"); td.QualName() != "ErrKind" {
			t.Errorf("std/regex's ErrKind prints %q, want ErrKind", td.QualName())
		}
	})
	t.Run("the program and the prelude", func(t *testing.T) {
		prog := resolveModules(t, "app.kern", "module app\nstruct Vec { A: u64 }\nfunc main() -> i32 { return 0i32 }\n")
		if td := typeDecl(t, prog, "app", "Vec"); td.QualName() != "app.Vec" {
			t.Errorf("the program's Vec prints %q, want app.Vec", td.QualName())
		}
		if td := prog.Core.Types["Vec"]; td.QualName() != "Vec" {
			t.Errorf("the prelude's Vec prints %q, want Vec", td.QualName())
		}
	})
}
