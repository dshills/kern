package tests

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// The source report, semantic IR and generated branches must all agree.
// Keep each function addressable so even the release build has to analyze
// the original parameters rather than specializing a convenient caller.
func TestSelfhostBoundsTerms(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	type access struct {
		start, end int
		traps      bool
	}
	var src strings.Builder
	src.WriteString("module demo\n")
	var checks []access
	add := func(guard, intervening, index string, traps bool) {
		fmt.Fprintf(&src, "func case%d(xs: view[]u64, a: usize, b: usize, c: bool) -> u64 {\n", len(checks))
		src.WriteString("    i := a\n")
		if guard != "" {
			fmt.Fprintf(&src, "    if %s >= len(xs) { return 0u64 }\n", guard)
		}
		fmt.Fprintf(&src, "    %s\n    return ", intervening)
		start := src.Len()
		fmt.Fprintf(&src, "xs[%s]", index)
		checks = append(checks, access{start, src.Len(), traps})
		src.WriteString("\n}\n")
	}
	for _, expr := range []string{
		"i * 6usize + 5usize", "i * b", "i + b", "i - b", "i / b", "i % b",
		"i ^ b", "i | b", "i << 1u32", "i >> 1u32", "wrapping_add(i, b)",
		"usize(truncate[u8](i))", "usize(u32(i))", "(i * b) ^ (i + b)",
	} {
		add(expr, "if c { print_str(\"guarded\") }", expr, false)
	}
	add("i * b", "if c { i = i + 1usize }", "i * b", true)
	add("i * b", "i = i + 1usize", "i * b", true)
	add("i * b", "", "i * 3usize", true)
	add("i * b", "", "i + b", true)
	add("i / b", "", "b / i", true)
	add("wrapping_add(i, b)", "", "wrapping_sub(i, b)", true)
	add("usize(truncate[u8](i))", "", "usize(truncate[u16](i))", true)
	add("", "if c { if i * b >= len(xs) { return 0u64 } }", "i * b", true)
	// Enough independent literals to fill the graph. The final guard
	// must still be usable, and must never prove a different subscript.
	prefix := strings.Repeat("print_u64(42u64)\n    ", 160) + "if i * b >= len(xs) { return 0u64 }"
	add("", prefix, "i * b", false)
	add("", prefix, "i * 2usize", true)
	src.WriteString("func main() {\n")
	for i := range checks {
		fmt.Fprintf(&src, "    keep%d := case%d\n", i, i)
	}
	src.WriteString("}\n")
	write("main.kern", src.String())
	for _, mode := range []string{"debug", "release"} {
		args := []string{"--std", std}
		if mode == "release" {
			args = append(args, "--release")
		}
		args = append(args, "main.kern")
		llvm := string(sourceCommand(t, dir, nil, 0, append([]string{"emit-llvm"}, args...)...))
		ir := string(sourceCommand(t, dir, nil, 0, append([]string{"emit-ir"}, args...)...))
		var report struct{ Result diag.ShowBoundsChecksResult }
		data := sourceCommand(t, dir, nil, 0, "show-bounds-checks", "--opt="+mode, "main.kern")
		if err := json.Unmarshal(data, &report); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(ir, "\n")
		for i, site := range checks {
			trap := fmt.Sprintf("call void @kern_trap(i32 0, i64 %d, i64 %d,", site.start, site.end)
			want := diag.LabelProven
			if site.traps {
				want = diag.LabelRuntimeChecked
			}
			found := false
			for _, row := range report.Result.Checks {
				if row.Kind == diag.CheckBounds && row.Loc.Span.Start == site.start && row.Loc.Span.End == site.end {
					found = row.Label == want
				}
			}
			tag := fmt.Sprintf("; %d..%d", site.start, site.end)
			irMatch := false
			for _, line := range lines {
				if strings.Contains(line, tag) && strings.Contains(line, "checked.index") {
					irMatch = strings.Contains(line, "proven.checked.index") != site.traps
				}
			}
			if !found || !irMatch || strings.Contains(llvm, trap) != site.traps {
				t.Errorf("%s case%d %s: want trap=%t, got report match=%t IR match=%t LLVM trap=%t", mode, i,
					src.String()[site.start:site.end], site.traps, found, irMatch, strings.Contains(llvm, trap))
			}
		}
	}
}

func TestSelfhostBoundsTermBackEdge(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const src = `module demo
func scan(xs: view[]u64, a: usize, step: usize) -> u64 {
    i := a
    if i * step >= len(xs) { return 0u64 }
    s := 0u64
    for j in 0usize..2usize {
        s = s + xs[i * step]
        i = i + 1usize
    }
    return s
}
func main() { xs := [1u64,2u64,3u64]; print_u64(scan(xs, 1usize, 2usize)) }
`
	write("main.kern", src)
	const expr = "xs[i * step]"
	start := strings.Index(src, expr)
	for _, mode := range []string{"debug", "release"} {
		data := sourceCommand(t, dir, nil, 134, "run", "--opt="+mode, "main.kern")
		var rec trapRecord
		if json.Unmarshal(data, &rec) != nil || rec.Trap.Kind != "bounds" || rec.Trap.Span.Start != start || rec.Trap.Span.End != start+len(expr) {
			t.Fatalf("%s: expected second iteration to trap at %s: %s", mode, expr, data)
		}
	}
}
