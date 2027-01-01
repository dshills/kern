package tests

import (
	"testing"

	"github.com/dshills/kern/compiler/testrun"
)

func TestSelfhostVirtualClock(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("clock_test.kern", `module m
import "std/time"
import "std/sync"
func advance() { time.sleep(time.seconds(30u64)) }
func test_shared() {
    expect(now_ns() == 17u64)
    match thread.spawn(advance) {
        Ok(child) => {
            time.sleep(time.nanos(3u64))
            child.join()
        }
        Err(e) => trap()
    }
    expect(time.wall_nanos() == 30000000020u64)
    expect(now_ns() == time.wall_nanos())
}
func test_reset() { expect(time.wall_nanos() == 17u64) }
func test_channel_timeout() {
    ch := sync.Channel[u64].new(1usize)
    match ch.recv_ns(1000000u64) {
        Some(v) => trap()
        None => {}
    }
}
//! prop: cases=3 seed=42
func test_prop(x: u64) {
    expect(now_ns() == 17u64)
    time.sleep(time.nanos(1u64))
    expect(now_ns() == 18u64)
}
`)
	var got testrun.Result
	run(0, &got, "test", "--clock-ns=17", "--timeout=3", "--jobs=2", "clock_test.kern")
	if got.Summary.Pass != 4 || len(got.Configurations) != 2 || got.Configurations[0].Engine != "interp" || got.Configurations[1].Engine != "interp" {
		t.Fatal(got)
	}
	run(0, &got, "test", "--engine=interp", "--clock-ns=17", "--timeout=3", "--det-runs=4", "--run=test_shared", "clock_test.kern")
	if got.Tests[0].DetSched.Passed != 4 {
		t.Fatal(got)
	}
	write("clock_test.kern", `module m
import "std/time"
//! expect: trap overflow
func test_limit() {
    expect(time.wall_nanos() == 18446744073709551615u64)
    time.sleep(time.nanos(1u64))
}
`)
	run(0, &got, "test", "--clock-ns=18446744073709551615", "clock_test.kern")
	if got.Summary.Pass != 1 {
		t.Fatal(got)
	}
	write("clock_test.kern", `module m
func test_spin() { while now_ns() == 0u64 { yield_now() } }
func test_next() { expect(now_ns() == 0u64) }
`)
	run(1, &got, "test", "--clock-ns=0", "--timeout=1", "--opt=debug", "--jobs=1", "clock_test.kern")
	if got.Tests[0].Status != "timeout" || got.Tests[1].Status != "pass" {
		t.Fatal(got)
	}
	for _, opts := range [][]string{{"--engine=native", "--clock-ns=0"}, {"--clock-ns=0", "--engine=native"}, {"--clock-ns=-1"}, {"--clock-ns=18446744073709551616"}, {"--clock-ns=0", "--clock-ns=1"}, {"--clock-ns="}} {
		if d := run(2, nil, append([]string{"test"}, opts...)...); d[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatal(opts, d)
		}
	}
}
