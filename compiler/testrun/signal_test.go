package testrun

import (
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestInterpreterSignalIsolation(t *testing.T) {
	const src = `module t
import "std/signal"
import "std/time"
func test_catch() {
    with sigs := signal.catch(signal.Signal.User1) {
        time.sleep(time.millis(50u64))
        signal.raise(signal.Signal.User1)
        match sigs.wait_timeout(time.seconds(1u64)) {
            Some(s) => expect(signal.number(s) == signal.number(signal.Signal.User1))
            None => expect(false)
        }
    }
}
func test_ignore() {
    signal.ignore(signal.Signal.User1)
    signal.raise(signal.Signal.User1)
    signal.reset(signal.Signal.User1)
}
func test_exit() { exit(143i32) }
func test_terminate() { signal.raise(signal.Signal.Terminate) }
func boom(ms: u64) -> u64 {
    time.sleep(time.millis(ms))
    trap_kind(explicit)
}
//! expect: trap explicit
func test_timed() {
    with sigs := signal.catch(signal.Signal.User2) {
        t := thread.spawn(boom, 30u64)
        match sigs.wait_timeout(time.seconds(10u64)) {
            Some(s) => print_str("some")
            None => print_str("none")
        }
        match move t { Ok(h) => { done := h.join() }; Err(e) => {} }
    }
}
//! expect: trap explicit
func test_wait() {
    with sigs := signal.catch(signal.Signal.User2) {
        t := thread.spawn(boom, 30u64)
        print_u64(u64(signal.number(sigs.wait())))
        match move t { Ok(h) => { done := h.join() }; Err(e) => {} }
    }
}
`
	ss := srcs(map[string]string{"a.kern": "module t\nfunc main() -> i32 { return 0i32 }\n", "a_test.kern": src})
	result, ds, err := Execute(ss, Options{Configs: []Config{{"interp", "debug"}, {"interp", "release"}}, Timeout: 3 * time.Second, Jobs: 12})
	if err != nil || len(ds) > 0 {
		t.Fatalf("execute: %v %+v", err, ds)
	}
	if result.Summary.Pass != 4 || result.Summary.Fail != 2 || len(result.Tests) != 6 {
		t.Fatalf("unexpected results: %+v", result)
	}
	for _, test := range result.Tests {
		if len(test.Runs) != 2 {
			t.Fatalf("%s: missing configuration", test.Name)
		}
		for _, run := range test.Runs {
			if strings.HasSuffix(test.Name, "test_exit") && (run.Outcome != "exit" || run.Status != 143) {
				t.Errorf("wrong explicit exit: %+v", run)
			}
			if run.Stdout != "" {
				t.Errorf("execution continued after fatal signal or trap: %+v", run)
			}
			if strings.HasSuffix(test.Name, "test_terminate") && (run.Outcome != "crash" || run.Status != 128+int(syscall.SIGTERM)) {
				t.Errorf("wrong signal status: %+v", run)
			}
		}
	}
}
