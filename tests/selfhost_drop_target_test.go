package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func TestSelfhostDropTarget(t *testing.T) {
	// A subsequent write can fulfill the output obligation, but it
	// cannot make the parameter an owned local for an explicit drop.
	for _, tc := range []struct{ name, signature, body string }{
		{"output", "out u64", "p = 1u64; drop(p); p = 2u64"},
		{"unreachable", "out u64", "p = 1u64; return; drop(p)"},
		{"edit", "edit[u64]", "drop(p)"},
		{"view", "view[u64]", "drop(p)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "module demo\nfunc f(p: " + tc.signature + ") { " + tc.body + " }\n"
			at := strings.Index(src, "drop(p)")
			checkFlowFindings(t, src, []flowFinding{{"NAME_UNRESOLVED", diag.Span{Start: at, End: at + len("drop(p)")}}})
		})
	}

	// An initialized output can still be moved into an owned local.
	// Both that owner and the new output must be destroyed exactly once.
	const src = `module demo
struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
func consume(x: own Item, y: u64) { drop(x); drop(y) }
func fill(p: out Item) {
    p = Item { id: 4u64 }
    v := move p
    drop(v)
    p = Item { id: 5u64 }
}
func main() {
    var v: Item
    fill(out v)
    consume(move v, 0u64)
}
`
	checkOutputTrace(t, src, []byte("45"))
}
