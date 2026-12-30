package lower_test

import (
	"testing"

	"github.com/dshills/kern/compiler/ir"
)

func TestOwnedArrayCopyUsesOneLoop(t *testing.T) {
	m := lowerClean(t, `module t
func duplicate(xs: view[[8192]Box[u64]]) -> [8192]Box[u64] { return copy(xs) }`)
	fn := m.Func("t.duplicate")
	if fn == nil {
		t.Fatal("missing duplicate")
	}
	calls := 0
	for _, b := range fn.Blocks {
		for _, inst := range b.Instrs {
			switch x := inst.(type) {
			case *ir.Call:
				if x.Callee == "" {
					t.Fatal("array copy fell back to the untyped clone intrinsic")
				}
				calls++
			case *ir.MakeArray:
				t.Fatal("unrolled array copy")
			}
		}
	}
	if calls != 1 {
		t.Fatalf("got %d calls, want one element clone site", calls)
	}
}
