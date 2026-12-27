package analysis_test

import "testing"

func TestWave2EffectsAccuracy(t *testing.T) {
	// 1. Dropping a struct whose field holds a Vec runs Vec.destructor (unsafe).
	// 2. Float unary negation (-x, -1.0f64) must not report overflow trap.
	// 3. User-defined release function's effects propagate to its caller.
	mod := lowerPlain(t, `module t
struct Wrap nocopy { v: Vec[i64] }
func drop_wrap(w: own Wrap) {}
func neg_float(x: f64) -> f64 { return -x + -1.0f64 }
struct Boxed { x: i64 }
func release_trap(b: view[Boxed]) { trap() }
impl Boxed {
    func borrow(view self) -> view[i64] release release_trap {
        return self.x
    }
}
func use_borrow(b: view[Boxed]) -> i64 {
    with x := b.borrow() { return x }
}
`)
	if !effectsOf(t, mod, "t.drop_wrap").Unsafe {
		t.Errorf("drop_wrap drops Wrap containing Vec (whose destructor uses unsafe), expected Unsafe=true")
	}
	nf := effectsOf(t, mod, "t.neg_float")
	if nf.Traps {
		t.Errorf("neg_float only negates/adds floats, expected Traps=false, got kinds=%v", nf.TrapKinds)
	}
	if !effectsOf(t, mod, "t.use_borrow").Traps {
		t.Errorf("use_borrow triggers release_trap on with exit, expected Traps=true")
	}
}
