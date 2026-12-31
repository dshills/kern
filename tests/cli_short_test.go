package tests

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/testrun"
)

// TestCLIShortNameTraps: each std/cli constructor accepts a one-byte short
// name and traps explicit, at the caller's call, on a longer one, whether
// that is two letters or one character of two bytes. The try_ forms trap
// too: their Err is only for a failed allocation. Generate all eight cases in one
// test module so every engine checks the message and exact call span.
func TestCLIShortNameTraps(t *testing.T) {
	var src strings.Builder
	src.WriteString("module t\nimport \"std/cli\"\n")
	var calls []string
	for _, ctor := range []string{"flag", "value", "try_flag", "try_value"} {
		for _, short := range []string{"no", "é"} {
			call := fmt.Sprintf("cli.%s(%du64, %q, \"name\")", ctor, len(calls), short)
			fmt.Fprintf(&src, `//! expect: trap explicit
func test_%d() {
    valid := cli.%s(9u64, "n", "name")
    print_str("one byte")
    bad := %s
    print_str("not reached")
}
`, len(calls), ctor, call)
			calls = append(calls, call)
		}
	}
	configs := testrun.AllConfigs
	if !native.Available() {
		configs = configs[:2] // the interpreter's
	}
	res, ds, err := testrun.Execute([]*source.File{
		{Name: "a.kern", Bytes: []byte("module t\nfunc main() -> i32 { return 0i32 }\n")},
		{Name: "a_test.kern", Bytes: []byte(src.String())},
	}, testrun.Options{Configs: configs, Timeout: 20 * time.Second})
	if err != nil || len(ds) > 0 {
		t.Fatalf("err %v, diagnostics:\n%s", err, render(ds))
	}
	if len(res.Tests) != len(calls) {
		t.Fatalf("%d tests ran, want %d", len(res.Tests), len(calls))
	}
	for i, call := range calls {
		got := res.Tests[i]
		if got.Status != "pass" || len(got.Runs) != len(configs) {
			t.Errorf("%s: status %s: %+v", call, got.Status, got.Runs)
			continue
		}
		start := strings.Index(src.String(), call)
		for _, r := range got.Runs {
			if r.Message != "a short option name is one byte" || r.Stdout != "one byte" {
				t.Errorf("%s: %s %s: message %q, output %q", call, r.Engine, r.Opt, r.Message, r.Stdout)
			}
			if r.Trap == nil || r.Trap.File != "a_test.kern" || r.Trap.Span.Start != start || r.Trap.Span.End != start+len(call) {
				t.Errorf("%s: %s %s: trap at %+v, want the call at %d", call, r.Engine, r.Opt, r.Trap, start)
			}
		}
	}
}
