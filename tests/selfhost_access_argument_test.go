package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/project"
)

func TestSelfhostAccessArguments(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	for _, tc := range []struct{ name, body, invalid string }{
		{"view slice", "func main() { v := Vec[view[]u8].new(); print_u64(u64(v.len())) }", "view[]u8"},
		{"edit slice", "func main() { v := Vec[edit[]u8].new() }", "edit[]u8"},
		{"slice parameter", "func compose(arena: []u8) -> u8 { return arena[0usize] }", "[]u8"},
		{"slice result", "func make() -> []u8 { while true {} }", "[]u8"},
		{"slice field", "struct Item { bytes: []u8 }", "[]u8"},
		{"slice callback", "func apply(cb: func([]u8) -> u64) {}", "[]u8"},
		{"unsized", "func main() { v := Vec[[]u8].new() }", "[]u8"},
		{"nested", "func main() { v := Vec[Option[edit[u64]]].new() }", "edit[u64]"},
		{"field", "struct Item { list: Vec[view[u8]] }", "view[u8]"},
		{"array", "struct Item { list: [3]edit[u8] }", "edit[u8]"},
		{"function", "func f[T]() {}\nfunc main() { f[view[]u8]() }", "view[]u8"},
		{"map", "import \"std/map\"\nfunc main() { m := map.Map[u64, view[u64]].new() }", "view[u64]"},
		{"deque", "import \"std/deque\"\nfunc main() { d := deque.Deque[view[]u8].new(); match d.pop_front() { Some(x) => {} ; None => {} } }", "view[]u8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "module main\n" + tc.body + "\n"
			write("main.kern", src)
			start := strings.Index(src, tc.invalid)
			// Both parsers end access spans at the element type.
			want := diag.Span{Start: start, End: start + len(strings.TrimSuffix(tc.invalid, "]"))}
			pr := project.Load(dir, []string{"main.kern"})
			for name, ds := range map[string][]diag.Diagnostic{
				"Go":    checkFiles(pr.Files),
				"check": run(2, &diag.CheckResult{}, "check", "main.kern"),
				"build": run(2, nil, "build", "-o", "out", "main.kern"),
			} {
				if len(ds) != 1 || ds[0].Code != "ACC_ESCAPE_STORE" || ds[0].Span != want {
					t.Errorf("%s: expected ACC_ESCAPE_STORE at %+v, got %+v", name, want, ds)
				}
			}
		})
	}
	const valid = "module main\nfunc f(v: view[[]u8]) {}\nfunc main() { v := Vec[func(view[]u8) -> u64].new() }\n"
	write("main.kern", valid)
	if ds := checkFiles(project.Load(dir, []string{"main.kern"}).Files); len(ds) != 0 {
		t.Fatalf("Go rejected valid signatures: %+v", ds)
	}
	run(0, &diag.CheckResult{}, "check", "main.kern")
}

func TestSelfhostSliceEquality(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	for _, tc := range []struct {
		params, expr string
		bytes        bool
	}{
		{"a: view[]u8, b: view[]u8", "a == b", true},
		{"a: edit[]u8", `a != "once"`, true},
		{"", `"foo" == "once"`, true},
		{"a: view[]u32, b: view[]u32", "a != b", false},
	} {
		src := "module main\nfunc same(" + tc.params + ") -> bool { return " + tc.expr + " }\nfunc main() {}\n"
		write("main.kern", src)
		start := strings.Index(src, tc.expr)
		want := diag.Span{Start: start, End: start + len(tc.expr)}
		for name, ds := range map[string][]diag.Diagnostic{
			"Go":    checkFiles(project.Load(dir, []string{"main.kern"}).Files),
			"check": run(2, &diag.CheckResult{}, "check", "main.kern"),
			"build": run(2, nil, "build", "-o", "out", "main.kern"),
		} {
			if len(ds) != 1 || ds[0].Code != "TYPE_MISMATCH" || ds[0].Span != want || strings.Contains(ds[0].Message, "str.equal") != tc.bytes {
				t.Errorf("%s %s: want TYPE_MISMATCH at %+v, got %+v", name, tc.expr, want, ds)
			}
		}
	}
	write("main.kern", `module main
import "std/str"
func same(a: [2]u8, b: [2]u8) -> bool { return a == b }
func main() { expect(!str.equal("foo", "once")) }
`)
	if ds := checkFiles(project.Load(dir, []string{"main.kern"}).Files); len(ds) != 0 {
		t.Fatal(ds)
	}
	run(0, &diag.CheckResult{}, "check", "main.kern")
}
