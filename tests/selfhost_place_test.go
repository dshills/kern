package tests

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

// A subscript is an expression with its own ownership effects. Check the
// expected source range independently of whether the two compilers agree.
func TestSelfhostPlaceEvaluation(t *testing.T) {
	const prelude = `module demo
func idx(a: own [2]u64) -> usize { return 0usize }
func init(a: out [2]u64) -> usize { a = [1u64,2u64]; return 0usize }
func see(xs: view[]u64) {}
func read(x: view[u64]) {}
func write(x: edit[u64]) {}
func build(a: out [2][2]u64) -> usize {
    a = [[1u64,2u64],[3u64,4u64]]
    return 0usize
}
`
	const local = "func f() { a := [1u64,2u64]; "
	for _, tc := range []struct {
		name, body, site string
	}{
		{"read", "x := a[idx(move a)]", "a[idx(move a)]"},
		{"store", "a[idx(move a)] = 3u64", "a[idx(move a)]"},
		{"low", "see(a[idx(move a):])", "a[idx(move a):]"},
		{"high", "see(a[:idx(move a)])", "a[:idx(move a)]"},
		{"view", "read(a[idx(move a)])", "a[idx(move a)]"},
		{"edit", "write(a[idx(move a)])", "a[idx(move a)]"},
		{"replace", "x := replace(a[idx(move a)], 2u64)", "a[idx(move a)]"},
		{"take", "x := take(a[idx(move a)])", "a[idx(move a)]"},
		{"copy", "x := copy(a[idx(move a)])", "a[idx(move a)]"},
		{"branch", "if true { a[idx(move a)] = 1u64; return }", "a[idx(move a)]"},
		{"loop", "while true { x := a[idx(move a)]; break }", "a[idx(move a)]"},
		{"moved before read", "drop(a); x := a[init(out a)]", "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, write, run := selfhostJSONProject(t)
			src := prelude + local + tc.body + " }\n"
			write("main.kern", src)
			start := len(prelude+local) + strings.Index(tc.body, "a[")
			want := diag.Span{Start: start, End: start + len(tc.site)}
			for _, mode := range []string{"debug", "release"} {
				files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}}
				ref := checkFilesAt(files, "hosted", mode)
				var result diag.CheckResult
				kern := run(2, &result, "check", "--opt="+mode, "main.kern")
				for name, ds := range map[string][]diag.Diagnostic{"Go": ref, "Kern": kern} {
					if len(ds) != 1 || ds[0].Code != "OWN_USE_AFTER_MOVE" || ds[0].Span != want {
						t.Errorf("%s %s: want OWN_USE_AFTER_MOVE at %v, got %v", name, mode, want, ds)
					}
				}
			}
		})
	}

	// A store only requires the destination at store time. Evaluate its
	// index once, after the RHS, even if it restores moved storage.
	dir, write, _ := selfhostJSONProject(t)
	src := prelude + `func rhs() -> u64 { print_u64(7u64); return 3u64 }
func reset(a: out [2]u64) -> usize { print_u64(8u64); return init(out a) }
func main() {
    var a: [2]u64
    a[reset(out a)] = rhs()
    print_u64(a[0usize])
    drop(a)
    a[reset(out a)] = 4u64
    print_u64(a[0usize])
    b := [5u64,6u64]
    print_u64(a[idx(move b)])
    var matrix: [2][2]u64
    matrix[1usize][build(out matrix)] = 9u64
    print_u64(matrix[1usize][0usize])
}`
	write("main.kern", src)
	for _, mode := range []string{"debug", "release"} {
		files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}}
		if ds := checkFilesAt(files, "hosted", mode); len(ds) != 0 {
			t.Fatalf("Go %s: %v", mode, ds)
		}
		if got := sourceCommand(t, dir, nil, 0, "run", "--opt="+mode, "main.kern"); string(got) != "7838449" {
			t.Fatalf("Kern %s: got %q, want 7838449", mode, got)
		}
	}

	// An earlier bounds trap must win over the later subscript's trap.
	const bad = prelude + `func stop(a: out [2][2]u64) -> usize { trap() }
func main() {
    var matrix: [2][2]u64
    matrix[2usize][stop(out matrix)] = 9u64
}`
	write("main.kern", bad)
	for _, mode := range []string{"debug", "release"} {
		data := sourceCommand(t, dir, nil, 134, "run", "--opt="+mode, "main.kern")
		var rec trapRecord
		const subscript = "matrix[2usize]"
		start := strings.Index(bad, subscript)
		if json.Unmarshal(data, &rec) != nil || rec.Trap.Kind != "bounds" || rec.Trap.Span.Start != start || rec.Trap.Span.End != start+len(subscript) {
			t.Fatalf("%s: wanted bounds trap at first subscript, got %s", mode, data)
		}
	}
}
