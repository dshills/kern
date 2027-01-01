package tests

import (
	"strings"
	"testing"
)

// Only a fresh allocation is already zero. Empty vectors can still own
// dirty capacity, and a reallocation must preserve the old prefix.
func TestSelfhostZeroResize(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("main.kern", `module test
func main() {
    v := Vec[u64].new()
    v.resize(0usize, 0u64)
    v.resize(17usize, 0u64)
    for x in v.as_view() { expect(x == 0u64) }
    with x := v.at(0usize) { x = 41u64 }
    with x := v.at(16usize) { x = 12u64 }
    v.resize(2usize, 0u64)
    v.resize(17usize, 0u64)
    expect(v.get(0usize) == 41u64)
    expect(v.get(16usize) == 0u64)
    v.resize(4096usize, 0u64)
    expect(v.get(0usize) == 41u64)
    expect(v.get(4095usize) == 0u64)
    v.clear()
    v.resize(8usize, 0u64)
    for x in v.as_view() { expect(x == 0u64) }
    v.resize(32usize, 9u64)
    print_u64(v.get(31usize))
}`)
	run(0, new(any), "check", "main.kern")
	for _, opt := range []string{"debug", "release"} {
		if got := string(sourceCommand(t, dir, nil, 0, "run", "--engine=native", "--opt="+opt, "main.kern")); got != "9" {
			t.Fatalf("%s: %q", opt, got)
		}
	}
	ir := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "main.kern"))
	if !strings.Contains(ir, "call void @kern_sysalloc_alloc_zeroed(") || !strings.Contains(ir, "br i1 %fresh") {
		t.Fatal("zero-initialized vectors still take the ordinary fill path")
	}
}

func TestSelfhostZeroResizeRecord(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("main.kern", `module test
struct Entry { active: bool; count: usize; weight: f64 }
func main() {
    v := Vec[Entry].new()
    v.resize(4096usize, zero[Entry]())
    for e in v.as_view() { expect(!e.active && e.count == 0usize && e.weight == 0.0f64) }
    with e := v.at(0usize) { e.active = true; e.count = 17usize }
    with e := v.at(4095usize) { e.weight = 1.5f64 }
    v.resize(1usize, zero[Entry]())
    v.resize(8192usize, zero[Entry]())
    expect(v.get(0usize).active && v.get(0usize).count == 17usize)
    expect(v.get(4095usize).weight == 0.0f64)
    v.clear()
    v.resize(1usize, zero[Entry]())
    expect(!v.get(0usize).active && v.get(0usize).count == 0usize)
    w := Vec[Entry].new()
    w.resize(2usize, Entry { active: true, count: 9usize, weight: 2.0f64 })
    expect(w.get(1usize).weight == 2.0f64)
    print_u64(u64(w.get(1usize).count))
}`)
	for _, opt := range []string{"debug", "release"} {
		if got := string(sourceCommand(t, dir, nil, 0, "run", "--engine=native", "--opt="+opt, "main.kern")); got != "9" {
			t.Fatalf("%s: %q", opt, got)
		}
	}
	ir := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "main.kern"))
	if got := strings.Count(ir, "br i1 %fresh"); got != 4 {
		t.Fatalf("got %d fresh-storage checks, want four zero fills", got)
	}
}
