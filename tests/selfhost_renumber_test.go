package tests

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Adding or removing a declaration shifts every later function and type.
// A warm session must still reuse most objects, and must report the same
// verdicts, traps and diagnostics as a session that never saw the old code.
func TestSelfhostDevStructuralEdits(t *testing.T) {
	// Count units at one fixed split. Workers use a finer one.
	t.Setenv("KERN_LLVM_WORKER", "")
	t.Setenv("KERN_BACKTRACE", "1")
	dir, write, _ := selfhostJSONProject(t)
	var b strings.Builder
	b.WriteString("module app\nstruct Pair { a: u64; b: u64 }\n")
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "func rule%d(x: u64) -> u64 { p := Pair { a: x, b: %du64 }; return p.a + p.b }\n", i, i)
	}
	b.WriteString("func total(x: u64) -> u64 {\n    n := x\n")
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "    n = n + rule%d(x)\n", i)
	}
	b.WriteString("    return n\n}\nfunc pick(i: usize) -> u64 { a := [1u64, 2u64]; return a[i] }\n")
	// The first allocation in a program declares the allocator in every
	// unit. Include one from the start, like any real program.
	b.WriteString("func bytes() -> usize { v := Vec[u8].new(); v.push(1u8); return v.len() }\n")
	base := b.String()
	write("app.kern", base)
	tests := `module app
func test_total() { expect(total(0u64) >= 19000u64) }
func test_bytes() { expect(bytes() == 1usize) }
func test_pick() { expect(pick(1usize) == 2u64) }
func test_rule() { expect(rule150(1u64) == 151u64) }
`
	write("app_test.kern", tests)
	edit := func(src string, pairs ...string) string {
		t.Helper()
		for i := 0; i < len(pairs); i += 2 {
			if strings.Count(src, pairs[i]) != 1 {
				t.Fatalf("expected one %q", pairs[i])
			}
			src = strings.Replace(src, pairs[i], pairs[i+1], 1)
		}
		return src
	}
	const first = "func rule0(x: u64) -> u64 { "
	rule90 := "func rule90(x: u64) -> u64 { p := Pair { a: x, b: 90u64 }; return p.a + p.b }\n"
	helper := edit(base, first, "func odd(x: u64) -> bool { return x == 77u64 }\n"+first+"if odd(x) { return 0u64 }; ")
	record := edit(base, "struct Pair", "struct Extra { n: u32; p: [3]u16 }\nstruct Pair",
		first, first+"e := Extra { n: 1u32, p: [1u16, 2u16, 3u16] }; if e.n == 2u32 { return 0u64 }; ")
	trap := "pick(1usize) == 2u64"
	args := []string{"--stdio", "--affected", "--explain", "app.kern"}
	dev := nativeDev(t, dir, args...)
	if r := dev("test"); !r.OK || r.Result.Objects == nil || r.Result.Objects.Units != 8 {
		t.Fatalf("expected eight units, got %+v %+v", r.Result, r.Diagnostics)
	}
	for _, step := range []struct {
		name, app, tests string
		// At most this many of the eight units may be compiled again.
		misses int
		failed string
	}{
		{"helper", helper, tests, 3, ""},
		{"helper and trap", helper, edit(tests, trap, "pick(2usize) == 2u64"), 3, "app.test_pick"},
		{"delete before trap", edit(base, rule90, "", "    n = n + rule90(x)\n", ""), edit(tests, trap, "pick(2usize) == 2u64", "19000", "18000"), 5, "app.test_pick"},
		{"revert", base, tests, 5, ""},
		{"record", record, tests, 3, ""},
		{"wrong result", edit(record, "b: 150u64", "b: 149u64"), tests, 3, "app.test_rule"},
		{"generic", edit(base, first, first+"v := Vec[u16].new(); v.push(1u16); if v.len() == 2usize { return 0u64 }; "), tests, 4, ""},
		{"new test", base, tests + "func test_new() { expect(rule3(1u64) == 4u64) }\n", 4, ""},
		{"invalid", edit(helper, "x == 77u64", "77u64"), tests, 0, ""},
		{"repaired", helper, tests, 4, ""},
	} {
		write("app.kern", step.app)
		write("app_test.kern", step.tests)
		warm, cold := dev("test"), nativeDev(t, dir, args...)("test")
		if warm.OK != cold.OK || !reflect.DeepEqual(warm.Diagnostics, cold.Diagnostics) || !reflect.DeepEqual(warm.Result.Failures, cold.Result.Failures) {
			t.Fatalf("%s differs from a clean build:\n%+v %+v\n%+v %+v", step.name, warm.Result, warm.Diagnostics, cold.Result, cold.Diagnostics)
		}
		if step.name == "invalid" {
			if warm.OK || len(warm.Diagnostics) == 0 {
				t.Fatalf("expected a diagnostic, got %+v", warm.Result)
			}
			continue
		}
		fails := warm.Result.Failures
		if warm.OK != (step.failed == "") || (step.failed != "" && (len(fails) != 1 || fails[0].Name != step.failed)) {
			t.Fatalf("%s: want failure %q, got %+v", step.name, step.failed, fails)
		}
		// The names must also match in the callers that were not rebuilt.
		if step.failed == "app.test_pick" && !strings.Contains(fmt.Sprintf("%+v", fails), "app.pick") {
			t.Fatalf("%s: missing frame in %+v", step.name, fails)
		}
		x := warm.Result.Objects
		t.Logf("%s: %d of %d units reused", step.name, x.Hits, x.Units)
		if x.Units != 8 || x.Units-x.Hits > step.misses {
			t.Errorf("%s: reused %d of %d units", step.name, x.Hits, x.Units)
		}
	}
}
