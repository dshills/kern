package testrun

import (
	"strings"
	"testing"
	"time"
)

const stackProperty = `import "std/stateful"

struct Stack {
    slots: [2]u64
    depth: usize
}

impl Stack {
    func push(edit self, x: u64) {
        self.slots[self.depth] = x
        self.depth = self.depth + 1usize
    }

    func pop(edit self) -> u64 {
        self.depth = self.depth - 1usize
        return self.slots[0usize]
    }
}

struct State {
    actual: Stack
    model: Vec[u64]
    matched: bool
}

func step(s: edit[State], op: usize, arg: u64) {
    if op == 0usize {
        if s.model.len() < 2usize {
            s.actual.push(arg)
            s.model.push(arg)
        }
    } else {
        match s.model.pop() {
            Some(x) => { s.matched = s.actual.pop() == x }
            None => {}
        }
    }
}

func valid(s: view[State]) -> bool {
    return s.matched && s.actual.depth == s.model.len()
}

//! prop: cases=20 seed=42
func test_stack() {
    empty := Stack { slots: [0u64, 0u64], depth: 0usize }
    s := State { actual: empty, model: Vec[u64].new(), matched: true }
    stateful.run(s, 16usize, "push pop", step, valid)
}
`

func TestStatefulStack(t *testing.T) {
	// A wrong pop is observable only after pushing two different values.
	// Prefixes stop at the end of the replay, even when max_steps is larger.
	check := func(test TestResult) {
		t.Helper()
		if test.Status != "fail" || test.Prop.Replay != "1,3,2" {
			t.Fatalf("%s %+v", test.Status, test.Prop)
		}
		for _, r := range test.Runs {
			if r.Message != "stateful step 3 [push(0), push(1), pop(0)]" {
				t.Fatal(r)
			}
		}
	}
	found := runAuto(t, stackProperty, "")[0]
	check(found)
	if found.Prop.ShrinkSteps == 0 {
		t.Fatal("expected to reduce the generated sequence")
	}
	check(runAuto(t, stackProperty, found.Prop.Replay)[0])
	fixed := strings.Replace(stackProperty, "return self.slots[0usize]", "return self.slots[self.depth]", 1)
	if got := runAuto(t, fixed, found.Prop.Replay)[0]; got.Status != "pass" {
		t.Fatal(got)
	}
}

func TestStatefulSequenceBoundaries(t *testing.T) {
	const body = `module m
import "std/stateful"
import "std/prop"

struct Counter { n: usize }
func add(c: edit[Counter], op: usize, arg: u64) {
    c.n = c.n + 1usize
}
func valid(c: view[Counter]) -> bool { return c.n < 2usize }

//! prop:
func test_initial() {
    c := Counter { n: 2usize }
    stateful.run(c, 0usize, "add", add, valid)
}
//! prop:
func test_labels() {
    c := Counter { n: 0usize }
    stateful.run(c, 1usize, "  ", add, valid)
}
//! prop:
func test_with() {
    g := prop.Gen.new()
    c := Counter { n: g.usize_range(0usize, 1usize) }
    stateful.run_with(g, c, 1usize, " alpha  beta ", add, valid)
}
`
	for _, tc := range []struct{ tape, message string }{
		{"1,4", "stateful step 1 [beta(1)]"}, // argument follows the initial choice
		{"1,0,4", ""},                        // zero stops before the next command
		{"0,4,4", ""},                        // limit of one command
		{"1", ""},                            // no more choices
	} {
		res, ds, err := Execute(srcs(map[string]string{"a_test.kern": body}), Options{Configs: AllConfigs[:1], Timeout: 5 * time.Second, Replay: tc.tape})
		if err != nil || len(ds) > 0 || len(res.Tests) != 3 {
			t.Fatalf("%v %v", err, ds)
		}
		for i, want := range []string{"stateful initial invariant failed", "stateful.run requires at least one operation", tc.message} {
			test := res.Tests[i]
			if (want == "" && test.Status != "pass") || (want != "" && test.Status != "fail") || test.Runs[0].Message != want {
				t.Errorf("tape %s: %+v", tc.tape, test)
			}
		}
	}
}
