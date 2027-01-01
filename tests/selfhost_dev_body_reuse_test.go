package tests

import (
	"fmt"
	"reflect"
	"testing"
)

// Calls in untouched files must still find their method after edits move
// the declaring file's absolute node offsets. Cross the snapshot refresh
// boundary and check that neither stale code nor failed edits are retained.
func TestSelfhostDevBodyReuse(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	write("b_test.kern", "module app\nfunc test_current() { expect(Value.read() == 7u64) }\n")
	write("c.kern", "module app\nstruct Value { x: u64 }\nimpl Value { func read() -> u64 { return current() } }\n")
	args := []string{"a.kern", "b_test.kern", "c.kern"}
	edit := func(body string) { write("a.kern", "module app\nfunc current() -> u64 { "+body+" }\n") }
	edit("return 7u64")
	session := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
	for i := 0; i < 20; i++ {
		pad := ""
		if i%2 != 0 {
			pad = fmt.Sprintf("if %du64 == 0u64 { return 1u64 }; ", i)
		}
		edit(pad + "return 7u64")
		r := session("test")
		if !r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Pass != 1 {
			t.Fatalf("step %d: %+v diagnostics %+v", i, r.Result, r.Diagnostics)
		}
	}
	edit("return 8u64")
	if r := session("test"); r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Fail != 1 {
		t.Fatalf("stale result: %+v diagnostics %+v", r.Result, r.Diagnostics)
	}
	edit("return true")
	r := session("test")
	want := clean(2, nil, append([]string{"test"}, args...)...)
	if r.OK || len(want) == 0 || !reflect.DeepEqual(r.Diagnostics, want) {
		t.Fatalf("warm %+v, clean %+v", r.Diagnostics, want)
	}
	edit("return 7u64")
	if r := session("test"); !r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Pass != 1 {
		t.Fatalf("repair: %+v diagnostics %+v", r.Result, r.Diagnostics)
	}
}

// The body references a constant in another file. Its backing storage must
// be known at the same point during incremental and full checking.
func TestSelfhostDevBodyAccessReturn(t *testing.T) {
	for _, action := range []string{"check", "test"} {
		t.Run(action, func(t *testing.T) {
			dir, write, clean := selfhostJSONProject(t)
			write("later.kern", "module app\nconst Text: view[]u8 = \"abc\"\n")
			write("use_test.kern", "module app\nfunc test_current() { expect(true) }\n")
			args := []string{"first.kern", "later.kern", "use_test.kern"}
			edit := func(src string) {
				write("first.kern", "module app\nfunc pick(x: view[]u8) -> view[]u8 { with w := "+src+" { return w } }\n")
			}
			edit("x[0usize:1usize]")
			session := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
			if r := session(action); !r.OK {
				t.Fatalf("initial: %+v", r.Diagnostics)
			}
			edit("Text")
			r := session(action)
			var result any
			if action == "check" {
				result = new(struct{ Files []string })
			}
			want := clean(2, result, append([]string{action}, args...)...)
			if r.OK || len(want) != 1 || want[0].Code != "ACC_ESCAPE_RETURN" || !reflect.DeepEqual(r.Diagnostics, want) {
				t.Fatalf("warm %+v, clean %+v", r.Diagnostics, want)
			}
		})
	}
}

// Distinct captures can reach the same global through different ranges.
// Checking only the first path would miss a conflict with the second.
func TestSelfhostDevBodyCapturePaths(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	write("store.kern", `module app
thread_local data: [12]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
const Middle: edit[]u8 = data[4usize:8usize]
const Tail: edit[]u8 = data[8usize:12usize]
`)
	write("use_test.kern", "module app\nfunc test_current() { run() }\n")
	args := []string{"first.kern", "store.kern", "use_test.kern"}
	edit := func(name string) {
		write("first.kern", fmt.Sprintf(`module app
func use(x: edit[]u8, f: closure()) { x[0usize] = 1u8; f() }
func run() {
    use(Head, || {
        with a := Tail { a[0usize] = 2u8 }
        with b := %s { b[0usize] = 3u8 }
    })
}
`, name))
	}
	for _, action := range []string{"check", "test"} {
		t.Run(action, func(t *testing.T) {
			edit("Middle")
			session := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
			if r := session(action); !r.OK {
				t.Fatalf("disjoint: %+v", r.Diagnostics)
			}
			edit("Head")
			r := session(action)
			var result any
			if action == "check" {
				result = new(struct{ Files []string })
			}
			want := clean(2, result, append([]string{action}, args...)...)
			if r.OK || len(want) != 1 || want[0].Code != "ACC_CONFLICT" || !reflect.DeepEqual(r.Diagnostics, want) {
				t.Fatalf("warm %+v, clean %+v", r.Diagnostics, want)
			}
		})
	}
}

func TestSelfhostClosureGlobalPaths(t *testing.T) {
	_, write, clean := selfhostJSONProject(t)
	const prelude = `module app
thread_local data: [8]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
func use(x: edit[]u8, f: closure()) { f() }
func run(f: closure()) { f() }
func main() { use(Head, || { %s }) }
`
	for _, tc := range []struct {
		body     string
		conflict bool
	}{
		{"data[1usize] = 2u8", true},
		{"data[5usize] = 2u8", false},
		{"x := data[1usize]", true},
		{"x := data[5usize]", false},
		{"run(|| { data[1usize] = 2u8 })", true},
		{"run(|| { data[5usize] = 2u8 })", false},
	} {
		write("main.kern", fmt.Sprintf(prelude, tc.body))
		status := 0
		if tc.conflict {
			status = 2
		}
		var result struct{ Files []string }
		ds := clean(status, &result, "check", "main.kern")
		if tc.conflict && (len(ds) != 1 || ds[0].Code != "ACC_CONFLICT") {
			t.Fatalf("%s: %+v", tc.body, ds)
		}
	}
}

// A call can change both its target and its argument mode while preserving
// every node offset. The unchanged caller must use the new result.
func TestSelfhostDevBodySameShape(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("a.kern", "module app\nfunc left(x: view[u64]) -> u64 { return x }\nfunc plus(x: edit[u64]) -> u64 { x = x + 1u64; return x }\n")
	write("c_test.kern", "module app\nfunc test_current() { expect(current() == 7u64) }\n")
	edit := func(name string) {
		write("b.kern", "module app\nfunc current() -> u64 { n := 7u64; return "+name+"(n) }\n")
	}
	edit("left")
	session := nativeDev(t, dir, "--stdio", "a.kern", "b.kern", "c_test.kern")
	for _, name := range []string{"left", "plus", "left", "plus", "left"} {
		edit(name)
		r := session("test")
		if r.Result == nil || r.Result.Tests == nil || r.OK != (name == "left") ||
			(name == "left" && r.Result.Tests.Pass != 1) || (name == "plus" && r.Result.Tests.Fail != 1) {
			t.Fatalf("%s: %+v diagnostics %+v", name, r.Result, r.Diagnostics)
		}
	}
}

// An unchanged caller between edits has a different displacement from
// the untouched test and helper following the last edit.
func TestSelfhostDevBodyShiftedSuffix(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	args := []string{"a.kern", "b.kern", "c.kern", "d.kern", "e_test.kern"}
	write("b.kern", "module app\nfunc middle() -> u64 { return first() * 10u64 }\n")
	write("d.kern", "module app\nfunc last() -> u64 { return middle() + second() }\n")
	write("e_test.kern", "module app\nfunc test_result() { print_u64(last()); expect(false) }\n")
	edit := func(a, c string) {
		write("a.kern", "module app\nfunc first() -> u64 { return "+a+" }\n")
		write("c.kern", "module app\nfunc second() -> u64 { return "+c+" }\n")
	}
	edit("1u64", "2u64")
	session := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
	for i, step := range [][2]string{
		{"1u64", "2u64"},
		{"1u64 + 2u64", "3u64 + 4u64"},
		{"1u64", "2u64 + 4u64 + 8u64"},
		{"1u64 + 8u64", "true"},
		{"1u64 + 8u64", "2u64"},
		{"1u64", "2u64"},
	} {
		edit(step[0], step[1])
		want := 1
		if step[1] == "true" {
			want = 2
		}
		if got := bodyParity(t, fmt.Sprintf("step %d", i), session("test"), clean, append([]string{"test"}, args...)); got != want {
			t.Fatalf("step %d: status %d, want %d", i, got, want)
		}
	}
}
