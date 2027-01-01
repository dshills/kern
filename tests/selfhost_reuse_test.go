package tests

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// A cached object must never outlive a change to something it only reaches
// through a name: a nested type, a destructor, a callback or a trap row.
// Every state must behave like a clean build, in one long session that
// returns to the original source after each edit.
func TestSelfhostDevReuseMatchesClean(t *testing.T) {
	t.Setenv("KERN_LLVM_WORKER", "")
	t.Setenv("KERN_BACKTRACE", "1")
	dir, write, _ := selfhostJSONProject(t)
	var pad strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&pad, "func pad%d(x: u64) -> u64 { return x + %du64 }\n", i, i)
	}
	// Unreachable functions keep absolute trap spans, so a longer name above
	// them would rebuild their objects. Call every one.
	pad.WriteString("func pads() -> u64 {\n    n := 0u64\n")
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&pad, "    n = n + pad%d(1u64)\n", i)
	}
	pad.WriteString("    return n\n}\n")
	// far reads a field after an inline child, so its offset depends on a
	// type that the function never names. It is long enough to stay out of
	// the first object, which every edit rebuilds. Tests print what they
	// saw and then fail, which puts their output and frames in the reply.
	base := `module app
import "std/str"
struct Leaf { a: u64 }
struct Node { leaf: Leaf; b: u64 }
struct Tok nocopy { id: u64 }
impl Tok { destructor(edit self) { print_str("drop "); print_u64(self.id); println() } }
struct Held nocopy { tok: Tok; n: u64 }
func node() -> Node { return Node { leaf: Leaf { a: 3u64 }, b: 4u64 } }
func far(n: view[Node]) -> u64 {
    x := n.b * 3u64 + n.b * 5u64 + n.b * 7u64
    return x / 15u64 + n.b - n.b
}
func held(n: u64) -> Held { return Held { tok: Tok { id: n }, n: n } }
func replaced() -> u64 { h := held(1u64); h = held(2u64); return h.n }
func twice(x: u64) -> u64 { return x * 2u64 }
func apply(f: func(u64) -> u64, x: u64) -> u64 { return f(x) }
func through() -> u64 { return apply(twice, 21u64) }
func with_env(f: closure(u64) -> u64) -> u64 { return f(5u64) }
func capture(k: u64) -> u64 { return with_env(|x| x + k) }
func count[T](x: own T) -> usize { v := Vec[T].new(); v.push(x); return v.len() * size_of[T]() }
func sizes() -> usize { return count[Node](node()) }
func pick(i: usize) -> u64 { a := [1u64, 2u64]; return a[i] }
func outer(i: usize) -> u64 { return pick(i) + 1u64 }
` + pad.String()
	write("app_test.kern", `module app
func test_far() { n := node(); print_u64(far(n)); println(); expect(pads() == 0u64) }
func test_drop() { print_u64(replaced()); println(); expect(false) }
func test_calls() { print_u64(through()); println(); print_u64(capture(6u64)); println(); expect(false) }
func test_sizes() { print_u64(u64(sizes())); println(); expect(false) }
func test_trap() { print_u64(outer(2usize)); println() }
`)
	edit := func(pairs ...string) string {
		t.Helper()
		src := base
		for i := 0; i < len(pairs); i += 2 {
			if !strings.Contains(src, pairs[i]) {
				t.Fatalf("missing %q", pairs[i])
			}
			src = strings.ReplaceAll(src, pairs[i], pairs[i+1])
		}
		return src
	}
	const dtor = `impl Tok { destructor(edit self) { print_str("drop "); print_u64(self.id); println() } }` + "\n"
	const twice = "func twice(x: u64) -> u64 { return x * 2u64 }\n"
	original := map[string]string{"far": "4\n", "drop": "drop 1\ndrop 2\n2\n", "calls": "42\n11\n", "sizes": "16\n"}
	type state struct {
		name, src string
		want      map[string]string
	}
	for _, group := range []struct {
		name  string
		steps []state
	}{
		{"types", []state{
			// Nothing in far changes except the definition of a nested type.
			{"nested field", edit("struct Leaf { a: u64 }", "struct Leaf { z: [3]u64; a: u64 }", "Leaf { a: 3u64 }", "Leaf { z: [7u64, 8u64, 9u64], a: 3u64 }"),
				map[string]string{"far": "4\n", "sizes": "40\n"}},
			{"nested size", edit("struct Leaf { a: u64 }", "struct Leaf { z: u64; a: u64 }", "Leaf { a: 3u64 }", "Leaf { z: 7u64, a: 3u64 }"),
				map[string]string{"far": "4\n", "sizes": "24\n"}},
			{"rename types", edit("Leaf", "Twig", "Node", "Bough", "Tok", "Mark"), original},
			{"swap types", edit("struct Leaf { a: u64 }\n", "", "struct Tok nocopy { id: u64 }\n", "struct Tok nocopy { id: u64 }\nstruct Extra { x: u8 }\nstruct Leaf { a: u64 }\n"), original},
			{"instances", edit("return count[Node](node())", "return count[Node](node()) + count[Leaf](Leaf { a: 1u64 }) + count[u16](1u16)"), map[string]string{"sizes": "26\n"}},
			{"other instance", edit("return count[Node](node())", "return count[Held](held(8u64))"), map[string]string{"sizes": "drop 8\n16\n"}},
		}},
		{"owners", []state{
			{"no destructor", edit(dtor, ""), map[string]string{"drop": "2\n"}},
			{"destructor body", edit(`print_str("drop ")`, `print_str("gone ")`), map[string]string{"drop": "gone 1\ngone 2\n2\n"}},
			{"new destructor", edit("func node()", "impl Held { destructor(edit self) { print_str(\"held \") } }\nfunc node()"),
				map[string]string{"drop": "held drop 1\nheld drop 2\n2\n"}},
			{"owned layout", edit("struct Tok nocopy { id: u64 }", "struct Tok nocopy { pad: u32; id: u64 }", "Tok { id: n }", "Tok { pad: 9u32, id: n }"), original},
		}},
		{"functions", []state{
			{"callback body", edit("x * 2u64", "x * 3u64"), map[string]string{"calls": "63\n11\n"}},
			{"callback target", edit(twice, twice+"func thrice(x: u64) -> u64 { return x * 3u64 }\n", "apply(twice", "apply(thrice"), map[string]string{"calls": "63\n11\n"}},
			{"rename callback", edit("twice", "double"), original},
			{"callback signature", edit("f: func(u64) -> u64, x: u64) -> u64 { return f(x)", "f: func(u32) -> u64, x: u64) -> u64 { return f(truncate[u32](x))", "twice(x: u64) -> u64 { return x ", "twice(x: u32) -> u64 { return u64(x) "), original},
			{"captures", edit("{ return with_env(|x| x + k) }", "{ m := 100u32; return with_env(|x| x + k + u64(m)) }"), map[string]string{"calls": "42\n111\n"}},
			// The same trap moves down by lines and by location rows.
			{"rows before a trap", edit("func pick(i: usize) -> u64 { a", "// 1\n// 2\nfunc early(x: u64) -> u64 { return x }\nfunc pick(i: usize) -> u64 {\n    a", "a[i] }", "a[i]\n}"), original},
			{"rename trap", edit("pick", "choose"), original},
			{"trap in added helper", edit("func pick(i: usize) -> u64 { a", "func pick(i: usize) -> u64 { return added(i) + 1u64 }\nfunc added(i: usize) -> u64 { a"), original},
			{"delete before trap", edit("func pad7(x: u64) -> u64 { return x + 7u64 }\n", "", "    n = n + pad7(1u64)\n", "", twice, "", "apply(twice, 21u64)", "42u64"), original},
		}},
	} {
		t.Run(group.name, func(t *testing.T) {
			args := []string{"--stdio", "app.kern"}
			write("app.kern", base)
			dev := nativeDev(t, dir, args...)
			// This is also the first build of the session under test.
			clean := dev("test")
			hits := 0
			check := func(name, src string, want map[string]string) {
				t.Helper()
				write("app.kern", src)
				warm, cold := dev("test"), clean
				if src != base {
					cold = nativeDev(t, dir, args...)("test")
				}
				if len(warm.Diagnostics) != 0 || len(warm.Result.Failures) != 5 {
					t.Fatalf("%s: %+v %+v", name, warm.Diagnostics, warm.Result)
				}
				if !reflect.DeepEqual(warm.Result.Failures, cold.Result.Failures) {
					t.Errorf("%s differs from a clean build:\n%+v\n%+v", name, warm.Result.Failures, cold.Result.Failures)
				}
				for _, f := range warm.Result.Failures {
					short := strings.TrimPrefix(f.Name, "app.test_")
					if out, ok := want[short]; ok && f.Runs[0].Stdout != out {
						t.Errorf("%s: %s printed %q, want %q", name, short, f.Runs[0].Stdout, out)
					}
					if short == "trap" && !strings.Contains(fmt.Sprintf("%+v", f.Runs[0]), "app.outer") {
						t.Errorf("%s: missing caller in %+v", name, f.Runs[0])
					}
					if short == "trap" && name == "trap in added helper" && !strings.Contains(fmt.Sprintf("%+v", f.Runs[0]), "app.added") {
						t.Errorf("%s: missing new location in %+v", name, f.Runs[0])
					}
				}
				x := warm.Result.Objects
				if x == nil || x.Units != 8 {
					t.Fatalf("%s: expected eight units, got %+v", name, x)
				}
				t.Logf("%s: %d of %d units reused", name, x.Hits, x.Units)
				hits += x.Hits
			}
			for _, step := range group.steps {
				check(step.name, step.src, step.want)
				check(step.name+" reverted", base, original)
			}
			// The comparison proves nothing if every object is compiled again.
			if hits < 6*len(group.steps) {
				t.Errorf("only %d units reused in %d edits", hits, len(group.steps))
			}
		})
	}
}
