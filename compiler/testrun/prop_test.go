package testrun_test

import (
	"testing"
	"time"

	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/testrun"
)

func TestPropAndDetSchedDirectives(t *testing.T) {
	src := &source.File{Name: "p_test.kern", Bytes: []byte(`module m
//! prop: cases=50 seed=7
func test_prop_ok() { }

//! det_sched: runs=8 seed=3
func test_det_ok() { }

//! prop: bogus=1
func test_prop_bad() { }

//! prop: cases=5
func not_a_test() { }
`)}
	ds := testrun.StaticDiags([]*source.File{src})
	if len(ds) != 2 {
		t.Fatalf("want 2 TEST_DIRECTIVE diagnostics, got %v", ds)
	}
	for _, d := range ds {
		if d.Code != "TEST_DIRECTIVE" {
			t.Errorf("unexpected code %s: %v", d.Code, d)
		}
	}
}

func TestPropertyShrinkingAndReplay(t *testing.T) {
	src := &source.File{Name: "prop_test.kern", Bytes: []byte(`module m
import "std/prop"

//! prop: cases=30 seed=9
func test_addition_commutes() {
    g := prop.Gen.new()
    a := g.u64_range(0u64, 1000u64)
    b := g.u64_range(0u64, 1000u64)
    if a + b != b + a { trap() }
}

//! prop: cases=40 seed=5
func test_threshold_shrinks() {
    g := prop.Gen.new()
    x := g.u64_range(0u64, 500u64)
    if x >= 17u64 { trap() }
}

//! prop: cases=40 seed=11
func test_signed_shrinks_toward_zero() {
    g := prop.Gen.new()
    x := g.i64_range(-500i64, 500i64)
    if x <= -6i64 { trap() }
}

//! prop: cases=60 seed=3
func test_vec_shrinks() {
    g := prop.Gen.new()
    v := g.vec_u64(12usize, 100u64)
    if v.len() >= 2usize {
        var big: usize = 0usize
        for i in 0usize..v.len() {
            if v.get(i) >= 10u64 { big = big + 1usize }
        }
        if big >= 2usize { trap() }
    }
}
`)}
	cfgs := []testrun.Config{{"interp", "debug"}, {"native", "debug"}}
	res, ds, err := testrun.Execute([]*source.File{src}, testrun.Options{
		Configs: cfgs,
		Timeout: 10 * time.Second,
		Jobs:    2,
	})
	if err != nil || len(ds) > 0 {
		t.Fatalf("Execute failed: err=%v ds=%v", err, ds)
	}
	byName := map[string]testrun.TestResult{}
	for _, tr := range res.Tests {
		byName[tr.Name] = tr
	}

	// 1. Passing property passes in both interp and native.
	pass := byName["m.test_addition_commutes"]
	if pass.Status != "pass" || pass.Prop == nil || pass.Prop.Passed != 30 {
		t.Fatalf("test_addition_commutes = %+v, want pass with 30/30", pass)
	}

	// 2. Threshold x >= 17 shrinks all the way down to [17] ("11" in hex).
	thr := byName["m.test_threshold_shrinks"]
	if thr.Status != "fail" || thr.Prop == nil {
		t.Fatalf("test_threshold_shrinks = %+v, want fail with PropResult", thr)
	}
	if len(thr.Prop.Counterexample) != 1 || thr.Prop.Counterexample[0] != 17 {
		t.Fatalf("threshold shrunk to %v (replay=%q), want [17]", thr.Prop.Counterexample, thr.Prop.Replay)
	}
	// Replay reproduces the exact failure in both interp and native.
	repRes, rds, rerr := testrun.Execute([]*source.File{src}, testrun.Options{
		Configs: cfgs,
		Timeout: 10 * time.Second,
		Replay:  thr.Prop.Replay,
	})
	if rerr != nil || len(rds) > 0 {
		t.Fatalf("replay failed: err=%v ds=%v", rerr, rds)
	}
	for _, tr := range repRes.Tests {
		if tr.Name == "m.test_threshold_shrinks" && tr.Status != "fail" {
			t.Fatalf("replayed threshold test gave status %q, want fail", tr.Status)
		}
	}

	// 3. Signed x <= -6 shrinks toward 0: zigzag maps -6 to choice 12.
	sg := byName["m.test_signed_shrinks_toward_zero"]
	if sg.Status != "fail" || sg.Prop == nil || len(sg.Prop.Counterexample) != 1 || sg.Prop.Counterexample[0] != 12 {
		t.Fatalf("signed shrunk to %+v, want counterexample [12] (i64 = -6)", sg.Prop)
	}

	// 4. Vector with >= 2 elements >= 10 shrinks to [2, 10, 10].
	vc := byName["m.test_vec_shrinks"]
	if vc.Status != "fail" || vc.Prop == nil {
		t.Fatalf("test_vec_shrinks = %+v, want fail", vc)
	}
	wantVec := []uint64{2, 10, 10}
	if len(vc.Prop.Counterexample) != len(wantVec) ||
		vc.Prop.Counterexample[0] != 2 || vc.Prop.Counterexample[1] != 10 || vc.Prop.Counterexample[2] != 10 {
		t.Fatalf("vec shrunk to %v, want %v", vc.Prop.Counterexample, wantVec)
	}
}

func TestDetSchedRunnerFindsRaceAndDeadlock(t *testing.T) {
	src := &source.File{Name: "conc_test.kern", Bytes: []byte(`module m

func bump(c: own Shared[Atomic[u64]]) {
    with a := c.get() {
        cur := a.load(seq_cst)
        a.store(cur + 1u64, seq_cst)
    }
}

//! det_sched: runs=25 seed=1
func test_lost_update() {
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
    var v: u64 = 0u64
    with a := c.get() { v = a.load(seq_cst) }
    if v != 2u64 { trap() }
}

struct Pair { a: Mutex[u64]; b: Mutex[u64] }
func ab(p: own Shared[Pair]) {
    with r := p.get() {
        with ga := r.a.lock() {
            yield_now()
            with gb := r.b.lock() { ga = ga + gb }
        }
    }
}
func ba(p: own Shared[Pair]) {
    with r := p.get() {
        with gb := r.b.lock() {
            yield_now()
            with ga := r.a.lock() { gb = gb + ga }
        }
    }
}

//! det_sched: runs=25 seed=1
func test_deadlock() {
    p := Shared.new(Pair { a: Mutex.new(1u64), b: Mutex.new(2u64) })
    p1 := p.clone()
    p2 := p.clone()
    match thread.spawn(ab, move p1) {
        Ok(h1) => {
            match thread.spawn(ba, move p2) {
                Ok(h2) => {
                    h1.join()
                    h2.join()
                }
                Err(e) => { trap() }
            }
        }
        Err(e) => { trap() }
    }
}
`)}
	res, ds, err := testrun.Execute([]*source.File{src}, testrun.Options{
		Configs: []testrun.Config{{"interp", "debug"}},
		Timeout: 10 * time.Second,
	})
	if err != nil || len(ds) > 0 {
		t.Fatalf("Execute failed: err=%v ds=%v", err, ds)
	}
	byName := map[string]testrun.TestResult{}
	for _, tr := range res.Tests {
		byName[tr.Name] = tr
	}

	lu := byName["m.test_lost_update"]
	if lu.Status != "fail" || lu.DetSched == nil || lu.DetSched.FailingSeed == nil || lu.DetSched.Deadlock {
		t.Fatalf("test_lost_update = %+v, want fail with FailingSeed and no deadlock", lu)
	}
	// Pinning DetSeed reproduces the failure in 1 run.
	rep, rds, rerr := testrun.Execute([]*source.File{src}, testrun.Options{
		Configs: []testrun.Config{{"interp", "debug"}},
		Timeout: 10 * time.Second,
		DetSeed: lu.DetSched.FailingSeed,
	})
	if rerr != nil || len(rds) > 0 {
		t.Fatalf("det replay failed: err=%v ds=%v", rerr, rds)
	}
	for _, tr := range rep.Tests {
		if tr.Name == "m.test_lost_update" && (tr.Status != "fail" || tr.DetSched == nil || tr.DetSched.Runs != 1) {
			t.Fatalf("det replay of lost update = %+v, want fail with 1 run", tr)
		}
	}

	dl := byName["m.test_deadlock"]
	if dl.Status != "fail" || dl.DetSched == nil || dl.DetSched.FailingSeed == nil || !dl.DetSched.Deadlock {
		t.Fatalf("test_deadlock = %+v, want fail with Deadlock=true", dl)
	}
}
