package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGateExamples runs `kern gate` in every example that keeps a
// baseline (specs/cost-gate/SPEC.md R10): the repository gates its own
// examples, on every system its tests run on, with the one committed
// file.
func TestGateExamples(t *testing.T) {
	baselines, err := filepath.Glob(filepath.Join("..", "..", "examples", "*", baselineName))
	if err != nil {
		t.Fatal(err)
	}
	if len(baselines) == 0 {
		t.Fatal("no example keeps a baseline")
	}
	for _, b := range baselines {
		dir := filepath.Dir(b)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			t.Chdir(dir)
			if code, out, _ := invoke(t, "", "gate", "--human"); code != 0 {
				t.Errorf("gate: exit %d\n%s", code, out)
			}
		})
	}
}

// gateRewrite is one of the rewrites examples/gate/README.md walks
// through: the text it replaces in gate.kern, and the lines `kern gate
// --human` then prints.
type gateRewrite struct {
	name  string
	edit  [][2]string
	lines []string
}

var gateRewrites = []gateRewrite{
	{"raw pointers", [][2]string{
		{"func fold(xs: view[]u64, idx: view[]usize) -> u64 {", "contract { requires \"p points at every sample idx selects\" }\nfunc fold(p: RawPtr[u64], idx: view[]usize) -> u64 {"},
		{"        s = s + xs[idx[i]]\n", "        unsafe { s = s + ptr_load(ptr_offset(p, isize(idx[i]))) }\n"},
		{"func checksum(xs: view[]u64, idx: view[]usize, sums: edit[Vec[u64]]) -> u64 {\n    s := fold(xs, idx)\n", "func checksum(p: RawPtr[u64], idx: view[]usize, sums: edit[Vec[u64]]) -> u64 {\n    s := fold(p, idx)\n"},
		{"checksum(data.as_view(), wide, sums)", "checksum(data.ptr_at(0usize), wide, sums)"},
		{"checksum(data.as_view(), narrow, sums)", "checksum(data.ptr_at(0usize), narrow, sums)"},
	}, []string{
		"gate.kern:1153-1191: error [GATE_REGRESSION rule 7.7]: root `gate.checksum` has 2 unsafe operations, baseline 0: gate.fold 27:26 `ptr_load(ptr_offset(p, isize(idx[i])))`, gate.fold 27:35 `ptr_offset(p, isize(idx[i]))`; its counts were proven and are now assumed-unsafe",
	}},
	{"malloc", [][2]string{
		{"extern \"C\" func getpid() -> i32\n", "extern \"C\" func getpid() -> i32\nextern \"C\" func malloc(n: usize) -> RawPtr[u8]\n"},
		{"func checksum(xs: view[]u64, idx: view[]usize, sums: edit[Vec[u64]]) -> u64 {\n    s := fold(xs, idx)\n    sums.push(s)\n", "contract { requires \"the C library is linked\" }\nfunc checksum(xs: view[]u64, idx: view[]usize, sums: edit[Vec[u64]]) -> u64 {\n    s := fold(xs, idx)\n    unsafe {\n        slot := ptr_cast[u64, u8](malloc(8usize))\n        ptr_store(slot, s)\n    }\n"},
	}, []string{
		"gate.kern:1466-1499: error [GATE_REGRESSION rule 7.7]: root `gate.checksum` has 2 unsafe operations, baseline 0: gate.checksum 39:17 `ptr_cast[u64, u8](malloc(8usize))`, gate.checksum 40:9 `ptr_store(slot, s)`; its counts were proven and are now assumed-unsafe",
		"gate.kern:1484-1498: error [GATE_REGRESSION rule 7.7]: root `gate.checksum` has 1 foreign call, baseline 0: gate.checksum 39:35 `malloc(8usize)`; its counts were proven and are now assumed-unsafe",
	}},
}

// TestGateExampleRewrites applies the two rewrites of
// examples/gate/README.md to a copy of the example and requires the gate
// to print what the page shows; and requires the page to hold the
// rewritten lines and the gate's lines, so that the two cannot drift.
func TestGateExampleRewrites(t *testing.T) {
	src := filepath.Join("..", "..", "examples", "gate")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	program, manifest, baseline, readme := read("gate.kern"), read("kern.mod"), read(baselineName), read("README.md")
	for _, line := range []string{
		"root `gate.checksum`: proven; allocations 1, bounds_checks 1, copies 0, unsafe_ops 0, foreign_calls 0, indirect_calls 0",
		"root `gate.stamp`: assumed-unsafe; allocations 0, bounds_checks 0, copies 0, unsafe_ops 0, foreign_calls 1, indirect_calls 0",
	} {
		if !strings.Contains(readme, line+"\n") {
			t.Errorf("README.md does not show the passing line %q", line)
		}
	}
	for _, rw := range gateRewrites {
		changed := program
		for _, e := range rw.edit {
			if strings.Count(changed, e[0]) != 1 {
				t.Fatalf("%s: %q occurs %d times in gate.kern", rw.name, e[0], strings.Count(changed, e[0]))
			}
			changed = strings.Replace(changed, e[0], e[1], 1)
		}
		inProject(t, map[string]string{"kern.mod": manifest, "gate.kern": changed, baselineName: baseline})
		code, out, _ := invoke(t, "", "gate", "--human")
		if want := strings.Join(rw.lines, "\n") + "\n"; code != 2 || out != want {
			t.Errorf("%s: exit %d\n got %s\nwant %s", rw.name, code, out, want)
		}
		for _, line := range rw.lines {
			if !strings.Contains(readme, line+"\n") {
				t.Errorf("%s: README.md does not show the line the gate prints: %s", rw.name, line)
			}
		}
		// the page shows the lines that do the hiding: the first two
		// edits of the pointer rewrite, the two of the malloc one
		shown := rw.edit
		if len(shown) > 2 {
			shown = shown[:2]
		}
		for _, e := range shown {
			for _, l := range strings.Split(strings.TrimSuffix(e[1], "\n"), "\n") {
				if strings.Contains(program, l+"\n") {
					continue // a line the program already has
				}
				if !strings.Contains(readme, l+"\n") {
					t.Errorf("%s: README.md does not show the rewritten line %q", rw.name, l)
				}
			}
		}
	}
}
