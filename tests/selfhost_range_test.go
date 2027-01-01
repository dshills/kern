package tests

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

func TestSelfhostRangeSuccessorLimits(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("main.kern", `module app
func main() {
    for i in 253u8..255u8 { print_u64(u64(i)); i = 255u8; continue }
    for i in 125i8..127i8 { print_i64(i64(i)); i = 127i8 }
    for i in 255u8..255u8 { print_str("unexpected") }
    for i in 127i8..-128i8 { print_str("unexpected") }
}
`)
	for _, mode := range []string{"--opt=debug", "--opt=release", "--engine=interp"} {
		if got := string(sourceCommand(t, dir, nil, 0, "run", mode, "main.kern")); got != "253254125126" {
			t.Fatalf("%s: wrong loop bounds or private counter: %q", mode, got)
		}
	}
}

// A range copies its bounds, so a bound may be a projection such as v.get(i).
// Storage read by a bound stays free for the loop body to edit.
func TestSelfhostRangeProjectedBounds(t *testing.T) {
	const src = `module app
struct Network nocopy { offsets: Vec[usize] }
struct Search nocopy { ahead: Network }
impl Search {
    func nearer(view self, at: usize) {
        for e in self.ahead.offsets.get(at)..self.ahead.offsets.get(at + 1usize) { show(e) }
        println()
    }
}
func show(n: usize) { print_u64(u64(n)); print_str(" ") }
func shared[T: Copy](v: view[Vec[usize]], x: T) -> T {
    for e in v.get(0usize)..v.get(1usize) { show(e) }
    println()
    return x
}
func params(lo: view[usize], hi: edit[usize]) {
    for e in lo..hi { show(e) }
    println()
}
func main() {
    offsets := Vec[usize].new()
    offsets.push(2usize)
    offsets.push(5usize)
    offsets.push(5usize)
    s := Search { ahead: Network { offsets: offsets } }
    s.nearer(0usize)
    s.nearer(1usize)
    v := Vec[usize].new()
    v.push(1usize)
    v.push(4usize)
    if shared(v, true) { print_str("generic\n") }
    var lo: usize = 7usize
    var hi: usize = 9usize
    params(lo, hi)
    for e in v.at(0usize)..v.at(1usize) {
        v.at(1usize) = 9usize
        v.push(e)
        e = e + 10usize
        show(e)
    }
    show(v.len())
    println()
    small := Vec[u8].new()
    small.push(3u8)
    for e in 1u8..small.get(0usize) { show(usize(e)) }
    println()
}
`
	const want = "2 3 4 \n\n1 2 3 \ngeneric\n7 8 \n11 12 13 5 \n1 2 \n"
	if out, errb, aborted, late := runNative(t, "main.kern", src); out != want || errb != "" || aborted || late {
		t.Fatalf("Go: expected %q, got %q %q", want, out, errb)
	}
	dir, write, _ := selfhostJSONProject(t)
	write("main.kern", src)
	for _, mode := range []string{"--opt=debug", "--opt=release", "--engine=interp"} {
		if out := sourceCommand(t, dir, nil, 0, "run", mode, "main.kern"); string(out) != want {
			t.Fatalf("%s: expected %q, got %q", mode, want, out)
		}
	}

	const bound = "v.get(2usize)"
	bad := "module app\nfunc main() { v := Vec[usize].new(); v.push(1usize); for e in v.get(0usize).." + bound + " { print_u64(u64(e)) } }\n"
	write("main.kern", bad)
	_, errb, aborted, _ := runNative(t, "main.kern", bad)
	if !aborted {
		t.Fatalf("Go: expected a bounds trap, got %q", errb)
	}
	at := strings.Index(bad, bound)
	for _, mode := range []string{"Go", "--opt=debug", "--opt=release", "--engine=interp"} {
		data := []byte(errb)
		if mode != "Go" {
			data = sourceCommand(t, dir, nil, 134, "run", mode, "main.kern")
		}
		var rec trapRecord
		if err := json.Unmarshal(data, &rec); err != nil || rec.Trap.Kind != "bounds" || rec.Trap.Span.Start != at || rec.Trap.Span.End != at+len(bound) {
			t.Fatalf("%s: expected a bounds trap at the high bound, got %s", mode, data)
		}
	}
}

// Both compilers reject the same bounds, starting at the same place. Go may
// also report the high bound when it has already rejected the low bound.
func TestSelfhostRangeRejectedBounds(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	for _, tc := range []struct{ name, lo, hi, bounds, at string }{
		{"bool", "bool", "bool", "a.get(0usize)..b.get(0usize)", "a.get(0usize)"},
		{"float", "f64", "f64", "a.get(0usize)..b.get(0usize)", "a.get(0usize)"},
		{"vector", "usize", "usize", "a..b", "a"},
		{"bool value", "usize", "usize", "true..b.get(0usize)", "true"},
		{"high bool", "usize", "bool", "a.get(0usize)..b.get(0usize)", "b.get(0usize)"},
		{"mixed width", "usize", "u32", "a.get(0usize)..b.get(0usize)", "b.get(0usize)"},
		{"high width", "u8", "u32", "1u8..b.get(0usize)", "b.get(0usize)"},
		{"low u8", "u8", "u8", "a.get(0usize)..5u8", "a.get(0usize)"},
		{"low i32", "i32", "i32", "a.get(0usize)..b.get(0usize)", "a.get(0usize)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "module app\nfunc main() { a := Vec[" + tc.lo + "].new(); b := Vec[" + tc.hi + "].new(); for e in " + tc.bounds + " { } }\n"
			write("main.kern", src)
			from := strings.Index(src, tc.bounds)
			start := from + strings.Index(tc.bounds, tc.at)
			span := diag.Span{Start: start, End: start + len(tc.at)}
			ref := checkFilesAt([]*source.File{{Name: "main.kern", Bytes: []byte(src)}}, "hosted", "debug")
			ds := run(2, &diag.CheckResult{}, "check", "main.kern")
			if len(ref) == 0 || ref[0].Code != "TYPE_MISMATCH" || ref[0].Span != span {
				t.Fatalf("Go: expected TYPE_MISMATCH at %+v, got %+v", span, ref)
			}
			if len(ds) != 1 || ds[0].Code != "TYPE_MISMATCH" || ds[0].Span != span {
				t.Fatalf("Kern: expected TYPE_MISMATCH at %+v, got %+v", span, ds)
			}
		})
	}
}
