package testrun

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/incremental"
)

// All callers share the same callback signature. An edit to the dispatcher
// reaches both sides, an edit to a target only its own callers.
func TestSessionAffectedCallbacks(t *testing.T) {
	files := srcs(map[string]string{
		"a.kern": `module t
func leaf(x: u64) -> u64 { return x + 1u64 }
func east(x: u64) -> u64 { return leaf(x) }
func west(x: u64) -> u64 { return x + 3u64 }
func apply(f: func(u64) -> u64) -> u64 { return f(0u64) }
func relay(f: func(u64) -> u64) -> u64 { return apply(f) }
func choose() -> func(u64) -> u64 { return east }
func invoke(f: closure(u64) -> u64) -> u64 { return f(5u64) }
`,
		"a_test.kern": `module t
func test_a() { expect(relay(east) == 1u64) }
func test_b() { expect(relay(west) == 3u64) }
func test_c() { print_u64(relay(choose())) }
func test_d() { k := 8u64; print_u64(invoke(|x| east(x) + k)) }
func test_e() { print_u64(invoke(|x| west(x))) }
func test_f() {
    match thread.spawn(east, 0u64) {
        Ok(task) => print_u64(task.join())
        Err(e) => trap()
    }
}
func test_g() { expect(true) }
// A reference counts even when the last execution took the other branch.
func test_i() { if false { print_u64(relay(east)) } }
`,
		"b_test.kern": `module t
func setup() { print_u64(apply(west)) }
func test_h() { expect(true) }
`,
	})
	var session Session
	var checks incremental.Session
	run := func(from, to, want, failures string) {
		t.Helper()
		if from != "" {
			old := string(files[0].Bytes)
			if strings.Count(old, from) != 1 {
				t.Fatalf("bad edit %q", from)
			}
			files[0].Bytes = []byte(strings.Replace(old, from, to, 1))
		}
		p, ds, err := session.Prepare(&checks, files, incremental.Config{}, nil, Options{Timeout: 3 * time.Second})
		if err != nil || len(ds) > 0 {
			t.Fatalf("prepare: %v %v", ds, err)
		}
		r, ds, err := p.RunAffected()
		if err != nil || len(ds) > 0 {
			t.Fatalf("run: %v %v", ds, err)
		}
		var names, failed []string
		for _, test := range r.Tests {
			id := strings.TrimPrefix(test.Name, "t.test_")
			names = append(names, id)
			if test.Status != "pass" {
				failed = append(failed, id)
			}
		}
		slices.Sort(names)
		slices.Sort(failed)
		if strings.Join(names, "") != want || strings.Join(failed, "") != failures || p.Omitted != 9-len(want) {
			t.Fatalf("edit %q (%s): selected %v, failed %v, omitted %d, want %q failing %q", from, p.Function, names, failed, p.Omitted, want, failures)
		}
	}
	run("", "", "abcdefghi", "")
	run("x + 1u64", "x + 2u64", "acdfi", "a")
	run("x + 3u64", "x + 4u64", "abeh", "ab") // retain previous failure
	run("x + 2u64", "x + 1u64", "abcdfi", "b")
	run("x + 4u64", "x + 3u64", "beh", "")
	run("return f(0u64)", "return f(1u64)", "abchi", "ab")
	run("return f(1u64)", "return f(0u64)", "abchi", "")
	run("return east", "return west", "c", "") // rewire on the next edit
	run("x + 1u64", "x + 2u64", "adfi", "a")
	run("x + 2u64", "x + 1u64", "adfi", "")
	run("x + 3u64", "x + 4u64", "bceh", "b")
}

// A closure belongs to one enclosing function. Replace its captures and
// dependencies together, without retaining stale closures in the IR.
func TestSessionAffectedClosureEdits(t *testing.T) {
	files := srcs(map[string]string{
		"a.kern": `module t
func apply(f: closure(u64) -> u64) -> u64 { return f(1u64) }
func east(x: u64) -> u64 { return x + 1u64 }
func west(x: u64) -> u64 { return x + 2u64 }
func other() -> u64 { return apply(|x| east(x)) }
func edited() -> u64 { k := 3u64; return apply(|x| east(x) + k) }
`,
		"a_test.kern": `module t
func test_edited() { print_u64(edited()) }
func test_other() { print_u64(other()) }
func test_plain() { expect(true) }
`,
	})
	var session Session
	var checks incremental.Session
	run := func(from, to, edited, other string, rebuilt int) {
		t.Helper()
		if from != "" {
			old := string(files[0].Bytes)
			if strings.Count(old, from) != 1 {
				t.Fatal(from)
			}
			files[0].Bytes = []byte(strings.Replace(old, from, to, 1))
		}
		p, ds, err := session.Prepare(&checks, files, incremental.Config{}, nil, Options{Timeout: 3 * time.Second})
		if err != nil || len(ds) != 0 {
			t.Fatalf("prepare: %v %v", ds, err)
		}
		r, ds, err := p.RunAffected()
		if err != nil || len(ds) != 0 || !r.OK() {
			t.Fatalf("run: %+v %v %v", r, ds, err)
		}
		if rebuilt > 0 && (p.IR.Hits == 0 || p.IR.Functions-p.IR.Hits != rebuilt || p.IR.Functions != len(session.level.mod.Funcs)) {
			t.Fatalf("edit %q: expected %d rebuilt, got %+v", from, rebuilt, p.IR)
		}
		want := map[string]string{}
		if edited != "" {
			want["t.test_edited"] = edited
		}
		if other != "" {
			want["t.test_other"] = other
		}
		if rebuilt == 0 {
			want["t.test_plain"] = ""
		}
		if len(r.Tests) != len(want) || p.Omitted != 3-len(want) {
			t.Fatalf("edit %q: %+v", from, r.Tests)
		}
		for _, test := range r.Tests {
			if out, ok := want[test.Name]; !ok || test.Runs[0].Stdout != out {
				t.Fatalf("edit %q: %+v, expected %v", from, test, want)
			}
		}
	}
	run("", "", "5", "2", 0)
	total := len(session.level.mod.Funcs)
	run("east(x) + k", "west(x) + k", "6", "", 2)
	run("x + 1u64", "x + 4u64", "", "5", 1)
	run("west(x) + k", "apply(|y| west(y) + x + k)", "7", "", 3)
	run("x + 2u64", "x + 3u64", "8", "", 1)
	run("apply(|x| apply(|y| west(y) + x + k))", "k", "3", "", 1)
	if got := len(session.level.mod.Funcs); got != total-1 {
		t.Fatalf("stale closure: %d functions, want %d", got, total-1)
	}
	run("return k", "return apply(|x| east(x) + k)", "8", "", 2)
	run("", "", "8", "5", 0)
}
