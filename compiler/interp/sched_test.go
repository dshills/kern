package interp_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func compileDetMod(t *testing.T, src string) *ir.Module {
	t.Helper()
	prog := resolve.Resolve([]*source.File{{Name: "det.kern", Bytes: []byte(src)}})
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %v", prog.Diags)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %v", ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %v", ds)
	}
	if err := opt.Run(mod, opt.OptionsFor("debug")); err != nil {
		t.Fatalf("opt: %v", err)
	}
	return mod
}

func runDet(mod *ir.Module, seed uint64) (status int, stdout string, deadlocked bool) {
	var out, errb bytes.Buffer
	it := interp.New(mod, "det.kern", &out, &errb)
	it.SetDetSched(seed)
	status = it.Run()
	return status, out.String(), it.Deadlocked()
}

func TestDetSchedReproducible(t *testing.T) {
	const src = `module main
func worker(id: u64, counter: own Shared[Atomic[u64]]) {
    for i in 0u64..4u64 {
        with a := counter.get() {
            v := a.fetch_add(1u64, seq_cst)
            print_u64(id)
            print_str(":")
            print_u64(v)
            print_str(" ")
        }
    }
}
func main() -> i32 {
    c := Shared.new(Atomic.new(0u64))
    c1 := c.clone()
    c2 := c.clone()
    match thread.spawn(worker, 1u64, move c1) {
        Ok(h1) => {
            match thread.spawn(worker, 2u64, move c2) {
                Ok(h2) => {
                    h1.join()
                    h2.join()
                }
                Err(e) => { trap() }
            }
        }
        Err(e) => { trap() }
    }
    return 0i32
}
`
	mod := compileDetMod(t, src)
	s0, out0, dl0 := runDet(mod, 42)
	if s0 != 0 || dl0 {
		t.Fatalf("seed 42: status=%d deadlocked=%v", s0, dl0)
	}
	// Same seed must reproduce the exact interleaving trace every single time.
	for i := 0; i < 8; i++ {
		s, out, dl := runDet(mod, 42)
		if s != 0 || dl || out != out0 {
			t.Fatalf("replay %d diverged: status=%d dl=%v\nwant: %q\ngot:  %q", i, s, dl, out0, out)
		}
	}
	// Different seeds should explore multiple distinct interleavings.
	seen := map[string]bool{out0: true}
	for seed := uint64(1); seed <= 20; seed++ {
		s, out, dl := runDet(mod, seed)
		if s != 0 || dl {
			t.Fatalf("seed %d: status=%d dl=%v", seed, s, dl)
		}
		seen[out] = true
	}
	if len(seen) < 3 {
		t.Fatalf("expected deterministic scheduler to explore multiple interleavings, saw only %d", len(seen))
	}
}

func TestDetSchedFindsLostUpdate(t *testing.T) {
	// Buggy non-atomic increment (load then store instead of fetch_add):
	// deterministic scheduling must expose the lost update reliably and
	// replay it deterministically under the discovered failing seed.
	const src = `module main
func bump(counter: own Shared[Atomic[u64]]) {
    with a := counter.get() {
        cur := a.load(seq_cst)
        a.store(cur + 1u64, seq_cst)
    }
}
func main() -> i32 {
    c := Shared.new(Atomic.new(0u64))
    c1 := c.clone()
    c2 := c.clone()
    match thread.spawn(bump, move c1) {
        Ok(h1) => {
            match thread.spawn(bump, move c2) {
                Ok(h2) => {
                    h1.join()
                    h2.join()
                }
                Err(e) => { trap() }
            }
        }
        Err(e) => { trap() }
    }
    var final: u64 = 0u64
    with a := c.get() { final = a.load(seq_cst) }
    if final != 2u64 { trap() }
    return 0i32
}
`
	mod := compileDetMod(t, src)
	var failSeed uint64
	found := false
	for seed := uint64(1); seed <= 30; seed++ {
		s, _, dl := runDet(mod, seed)
		if dl {
			t.Fatalf("unexpected deadlock on seed %d", seed)
		}
		if s == 134 {
			failSeed = seed
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("deterministic scheduler failed to find lost-update race within 30 seeds")
	}
	// Replaying failSeed must fail 100% of the time.
	for i := 0; i < 5; i++ {
		if s, _, _ := runDet(mod, failSeed); s != 134 {
			t.Fatalf("replaying failing seed %d gave status %d on try %d, want 134", failSeed, s, i)
		}
	}
}

func TestDetSchedDetectsDeadlock(t *testing.T) {
	// Classic AB-BA mutex lock inversion must trigger immediate deterministic
	// deadlock detection instead of blocking until a timeout.
	const src = `module main
struct Pair { a: Mutex[u64]; b: Mutex[u64] }
func lock_ab(p: own Shared[Pair]) {
    with r := p.get() {
        with ga := r.a.lock() {
            yield_now()
            with gb := r.b.lock() {
                ga = ga + gb
            }
        }
    }
}
func lock_ba(p: own Shared[Pair]) {
    with r := p.get() {
        with gb := r.b.lock() {
            yield_now()
            with ga := r.a.lock() {
                gb = gb + ga
            }
        }
    }
}
func main() -> i32 {
    p := Shared.new(Pair { a: Mutex.new(1u64), b: Mutex.new(2u64) })
    p1 := p.clone()
    p2 := p.clone()
    match thread.spawn(lock_ab, move p1) {
        Ok(h1) => {
            match thread.spawn(lock_ba, move p2) {
                Ok(h2) => {
                    h1.join()
                    h2.join()
                }
                Err(e) => { trap() }
            }
        }
        Err(e) => { trap() }
    }
    return 0i32
}
`
	mod := compileDetMod(t, src)
	start := time.Now()
	deadlocked := false
	for seed := uint64(1); seed <= 30; seed++ {
		s, _, dl := runDet(mod, seed)
		if dl {
			if s != 134 {
				t.Fatalf("deadlock returned status %d, want 134", s)
			}
			deadlocked = true
			break
		}
	}
	if !deadlocked {
		t.Fatalf("expected deterministic scheduler to catch AB-BA deadlock within 30 seeds")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("deadlock detection took too long: %v", elapsed)
	}
}

func TestDetSchedChannelAndCondvarPass(t *testing.T) {
	// Properly synchronized producer/consumer using std/sync.Channel must pass
	// cleanly across many deterministic schedules without false deadlocks.
	const src = `module main
import "std/sync"
func producer(ch: own Shared[sync.Channel[u64]]) {
    for i in 1u64..6u64 {
        with c := ch.get() {
            match c.send(i) {
                Ok(u) => { }
                Err(v) => { trap() }
            }
        }
    }
    with c := ch.get() { c.close() }
}
func main() -> i32 {
    ch := Shared.new(sync.Channel[u64].new(2usize))
    p := ch.clone()
    match thread.spawn(producer, move p) {
        Ok(h) => {
            var sum: u64 = 0u64
            while true {
                var got: Option[u64] = None
                with c := ch.get() { got = c.recv() }
                match got {
                    Some(v) => { sum = sum + v }
                    None => { break }
                }
            }
            h.join()
            if sum != 15u64 { trap() }
        }
        Err(e) => { trap() }
    }
    return 0i32
}
`
	mod := compileDetMod(t, src)
	for seed := uint64(1); seed <= 15; seed++ {
		s, _, dl := runDet(mod, seed)
		if s != 0 || dl {
			t.Fatalf("valid channel program failed on seed %d: status=%d deadlocked=%v", seed, s, dl)
		}
	}
}
