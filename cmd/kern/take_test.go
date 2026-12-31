package main

import (
	"os"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func TestTakeDefaults(t *testing.T) {
	inProject(t, map[string]string{"kern.mod": `{"entry":"app.kern"}`})
	cache := "--cache=" + t.TempDir()
	const shared = "module app\nfunc work() {}\nfunc reset[T](x: edit[T]) -> T { return take(x) }\n"
	for _, tc := range []struct {
		src   string
		valid bool
	}{
		{shared + "func main() { x := 2u8; v := reset(x) }", true},
		{shared + "func main() { x := work; v := reset(x) }", false},
		{shared + "func main() { x := Vec[u8].new(); v := reset(x) }", true},
		{shared + "func main() { x := Box[u8].new(1u8); v := reset(x) }", false},
		{"module app\nfunc f(x: edit[Box[u8]]) { v := take(x) }", false},
		{"module app\nfunc f(x: edit[Option[func()]]) { v := take(x) }", true},
	} {
		if err := os.WriteFile("app.kern", []byte(tc.src+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"check"}, {"check", cache}, {"check", cache}, {"emit-ir"}} {
			code, out, _ := invoke(t, "", args...)
			if tc.valid {
				if code != 0 {
					t.Fatalf("%v: %d %s", args, code, out)
				}
				continue
			}
			ds := response(t, out).Diagnostics
			start := strings.Index(tc.src, "take(x)")
			if code != 2 || len(ds) != 1 || ds[0].Code != "CONSTRAINT_UNSATISFIED" || ds[0].Span != (diag.Span{Start: start, End: start + len("take(x)")}) {
				t.Fatalf("%v: %d %s", args, code, out)
			}
		}
	}
}

func TestGenericZero(t *testing.T) {
	inProject(t, map[string]string{"kern.mod": `{"entry":"app.kern"}`})
	cache := "--cache=" + t.TempDir()
	for _, expr := range []string{"zero[T]()", "zero()"} {
		const head = "module app\nstruct Hooks { run: func() }\nfunc clear[T:Copy]() -> T { return "
		for _, typ := range []string{"func()", "Option[func()]", "[2]Hooks", "RawPtr[Hooks]", "[2]Option[u8]"} {
			src := head + expr + " }\nfunc main() { x := clear[" + typ + "]() }\n"
			if err := os.WriteFile("app.kern", []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"check"}, {"check", cache}, {"emit-ir"}} {
				code, out, _ := invoke(t, "", args...)
				if typ == "RawPtr[Hooks]" || typ == "[2]Option[u8]" {
					if code != 0 {
						t.Fatalf("%s %v: %d %s", typ, args, code, out)
					}
					continue
				}
				ds := response(t, out).Diagnostics
				if code != 2 || len(ds) != 1 || ds[0].Code != "CONSTRAINT_UNSATISFIED" || ds[0].Span != (diag.Span{Start: len(head), End: len(head) + len(expr)}) {
					t.Fatalf("%s %v: %d %s", typ, args, code, out)
				}
			}
		}
	}
}

func TestDeepCopyChecks(t *testing.T) {
	inProject(t, map[string]string{"kern.mod": `{"entry":"app.kern"}`})
	cache := "--cache=" + t.TempDir()
	for _, expr := range []string{"copy(x)", "x.clone()"} {
		head := "module app\nimport \"std/io\"\nstruct Row { guard: Mutex[u8] }\nfunc dup[T](x: view[Vec[T]]) -> Vec[T] { return "
		for _, ty := range []string{"Shared[Mutex[u8]]", "Mutex[u8]", "Box[Row]", "Option[[2]io.File]", "Pool[u8]", "Atomic[u64]"} {
			src := head + expr + " }\nfunc main() { x := Vec[" + ty + "].new(); y := dup(x) }\n"
			if err := os.WriteFile("app.kern", []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"check"}, {"check", cache}, {"check", cache}, {"emit-ir"}} {
				code, out, _ := invoke(t, "", args...)
				if ty == "Shared[Mutex[u8]]" || ty == "Atomic[u64]" {
					if code != 0 {
						t.Fatalf("%s %v: %d %s", ty, args, code, out)
					}
					continue
				}
				ds := response(t, out).Diagnostics
				if code != 2 || len(ds) != 1 || ds[0].Code != "CONSTRAINT_UNSATISFIED" || ds[0].File != "app.kern" || ds[0].Span != (diag.Span{Start: len(head), End: len(head) + len(expr)}) {
					t.Fatalf("%s %v: %d %s", ty, args, code, out)
				}
			}
		}
	}
}
