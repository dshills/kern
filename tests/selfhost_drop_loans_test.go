package tests

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// Destroying a value is a call no expression names. Each case edits only
// touch, which the destructor calls, so the borrower, the destructor and
// any generic callee survive in the warm session. It must still agree
// with a fresh process. These programs race: check them, never run them.
func TestSelfhostDropLoans(t *testing.T) {
	const header = `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
struct Item nocopy { k: u8 }
impl Item {
    destructor(edit self) { touch() }
    func peek(view self) -> u8 { return self.k }
}
struct Cell[T] nocopy { v: T }
func set(x: edit[u8]) { x = 1u8 }
func make() -> Item { return Item { k: 1u8 } }
func fail() -> Result[u8, u8] { return Err(1u8) }
func give(x: own Item) {}
func pair(x: edit[u8], y: own Item) {}
func discard[T](x: own T) {}
func forward[T](x: own T) { discard(x) }
func identity[T](x: own T) -> T { return x }
func main() {}
`
	// SPAWN lends n to a worker that runs until s joins.
	for _, tc := range []struct {
		name, src string
		conflict  bool
	}{
		{"scope end", "func f() { with s := thread.scope() { SPAWN; x := make() } }", true},
		{"return", "func f() { with s := thread.scope() { SPAWN; x := make(); return } }", true},
		// Only the early exit has both the owner and the loan.
		{"conditional return", "func f() { with s := thread.scope() { x := make(); if other == 1u8 { SPAWN; return }; drop(x) } }", true},
		{"error return", "func f() -> Result[u8, u8] { with s := thread.scope() { x := make(); if other == 1u8 { SPAWN; k := fail()?; exit(1i32) }; drop(x) }; return Ok(1u8) }", true},
		{"return of the owner", "func f() -> Item { with s := thread.scope() { SPAWN; x := make(); return x } }", false},

		{"return joins first", "func f() { x := make(); with s := thread.scope() { SPAWN; return } }", false},
		{"error return joins first", "func f() -> Result[u8, u8] { x := make(); with s := thread.scope() { SPAWN; k := fail()? }; return Ok(1u8) }", false},
		{"after join", "func f() { with s := thread.scope() { SPAWN }; x := make(); return }", false},

		// A spawn that fails destroys its owned arguments on the parent,
		// where only the loans of earlier spawns exist.
		{"failed spawn after loan", "func f() { x := make(); with s := thread.scope() { SPAWN; k := s.spawn(give, x) } }", true},
		{"failed spawn before loan", "func f() { x := make(); with s := thread.scope() { k := s.spawn(give, x); SPAWN } }", false},
		{"failed spawn with its own loan", "func f() { x := make(); with s := thread.scope() { k := s.spawn(pair, n, x) } }", false},

		{"temporary result", "func f() { with s := thread.scope() { SPAWN; make() } }", true},
		{"temporary receiver", "func f() { with s := thread.scope() { SPAWN; k := make().peek() } }", true},
		{"temporary before loan", "func f() { with s := thread.scope() { k := make().peek(); SPAWN } }", false},

		{"generic argument", "func f() { with s := thread.scope() { SPAWN; forward(make()) } }", true},
		{"generic field", "func f() { with s := thread.scope() { SPAWN; x := Cell[Item] { v: make() } } }", true},
		{"generic body", "func hold[T](x: own T) { with s := thread.scope() { SPAWN; drop(x) } }\nfunc f() { hold(make()) }", true},
		{"generic transfer", "func f() { var x: Item; with s := thread.scope() { SPAWN; x = identity(make()) } }", false},
		{"other instantiation", "func g() { forward(make()) }\nfunc f() { with s := thread.scope() { SPAWN; forward(1u8) } }", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, clean := selfhostJSONProject(t)
			write("caller.kern", header+strings.ReplaceAll(tc.src, "SPAWN", "j := s.spawn(set, n)")+"\n")
			edit := func(place string) { write("touch.kern", "module app\nfunc touch() { "+place+" = 2u8 }\n") }
			args := []string{"caller.kern", "touch.kern"}
			edit("other")
			dev := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
			for _, place := range []string{"other", "n", "other"} {
				edit(place)
				checkDropLoan(t, place, tc.conflict && place == "n", "caller.kern", len(header), dev, clean, args...)
			}
		})
	}
}

// The importing module never changes. Whether its drop conflicts depends
// on the imported type having a destructor, on the element that touches,
// and on whether a generic function destroys or returns its argument.
func TestSelfhostDropLoansImported(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	const app = `module app
import "lib"
func main() {
    var kept: Option[lib.Item]
    with s := thread.scope() {
        with w := lib.Head { j := s.spawn(lib.Fill, w) }
        kept = lib.Pass(lib.Make())
    }
}
`
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", app)
	const (
		none    = ""
		inside  = "impl Item { destructor(edit self) { data[1usize] = 3u8 } }"
		outside = "impl Item { destructor(edit self) { data[6usize] = 3u8 } }"
		returns = "return Some(x)"
		drops   = "drop(x); return None"
	)
	edit := func(destructor, pass string) {
		write("lib/lib.kern", `module lib
thread_local data: [8]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
struct Item nocopy { k: u8 }
func Make() -> Item { return Item { k: 1u8 } }
func Fill(x: edit[]u8) { x[0usize] = 2u8 }
func Pass[T](x: own T) -> Option[T] { `+pass+` }
`+destructor+"\n")
	}
	edit(none, drops)
	dev := nativeDev(t, dir, "--stdio")
	for _, tc := range []struct {
		name, destructor, pass string
		conflict               bool
	}{
		{"no destructor", none, drops, false},
		{"destructor added", inside, drops, true},
		{"argument returned", inside, returns, false},
		{"argument destroyed", inside, drops, true},
		{"disjoint destructor", outside, drops, false},
		{"overlapping destructor", inside, drops, true},
		{"destructor removed", none, drops, false},
	} {
		edit(tc.destructor, tc.pass)
		checkDropLoan(t, tc.name, tc.conflict, "app.kern", strings.Index(app, "kept = "), dev, clean)
	}
}

func checkDropLoan(t *testing.T, step string, conflict bool, file string, start int, dev func(string) devReply, clean func(int, any, ...string) []diag.Diagnostic, args ...string) {
	t.Helper()
	status := 0
	if conflict {
		status = 2
	}
	var result struct{ Files []string }
	want := clean(status, &result, append([]string{"check"}, args...)...)
	got := dev("check")
	if got.OK == conflict || !reflect.DeepEqual(got.Diagnostics, want) {
		t.Fatalf("%s: warm %+v, clean %+v", step, got.Diagnostics, want)
	}
	if conflict && (len(want) != 1 || want[0].Code != "ACC_CONFLICT" || want[0].Rule != "5.4.4" || want[0].File != file || want[0].Span.Start < start) {
		t.Fatalf("%s: wanted one conflict in the borrower, got %+v", step, want)
	}
}
