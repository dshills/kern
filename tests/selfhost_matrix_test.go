package tests

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/testrun"
)

func TestSelfhostTestMatrix(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern","opt":"release"}`)
	write("app.kern", "module app\n")
	write("app_test.kern", `module app
func test_plain() { print_str("ok") }
//! expect: trap identity
func test_identity() { trap_kind(identity) }
`)
	all := testrun.AllConfigs
	for _, tc := range []struct {
		args string
		want []testrun.Config
	}{
		{"test", all},
		{"test --opt=debug", []testrun.Config{all[0], all[2]}},
		{"test --opt=release", []testrun.Config{all[1], all[3]}},
		{"test --engine=interp", all[:2]},
		{"test --engine=native", all[2:]},
		{"test --engine=interp --opt=release", all[1:2]},
		{"test --engine=native --opt=debug", all[2:3]},
	} {
		var r testrun.Result
		run(0, &r, strings.Fields(tc.args)...)
		if !reflect.DeepEqual(r.Configurations, tc.want) || len(r.Skipped) != 0 || len(r.Tests) != 2 {
			t.Fatalf("%s: %+v", tc.args, r)
		}
		for i, test := range r.Tests {
			var modes []testrun.Config
			for _, m := range tc.want {
				if i == 0 || m.Opt == "debug" {
					modes = append(modes, m)
				}
			}
			if len(test.Runs) != len(modes) || (test.Status == "skipped") != (len(modes) == 0) {
				t.Fatalf("%s: %+v", tc.args, test)
			}
			for j, row := range test.Runs {
				if row.Engine != modes[j].Engine || row.Opt != modes[j].Opt || (i == 0 && row.Stdout != "ok") {
					t.Fatalf("%s: %+v", tc.args, row)
				}
			}
		}
	}
	if ds := run(2, nil, "test", "--test-hooks"); ds[0].Code != "CLI_INVALID_FLAGS" {
		t.Fatal(ds)
	}
	t.Setenv("PATH", t.TempDir())
	var r testrun.Result
	run(0, &r, "test")
	skip := []testrun.Skip{{Engine: "native", Reason: "clang not found on PATH"}}
	if !reflect.DeepEqual(r.Configurations, all[:2]) || !reflect.DeepEqual(r.Skipped, skip) || r.Summary.Pass != 2 {
		t.Fatal(r)
	}
	run(0, &r, "test", "--engine=interp")
	if !reflect.DeepEqual(r.Configurations, all[:2]) || len(r.Skipped) != 0 {
		t.Fatal(r)
	}
	if ds := run(2, nil, "test", "--engine=native", "--run=missing"); ds[0].Code != "CLI_INVALID_FLAGS" {
		t.Fatal(ds)
	}
}

// Deliberately produce the same bytes twice, then change only the tail.
// Comparing adjacent optimization levels alone would miss this difference.
func TestSelfhostTestMatrixOverflow(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("app_test.kern", `module app
import "std/io"
func mark(path: view[]u8) {
    match io.write_file(path, "ok") { Ok(u) => {}; Err(e) => trap() }
}
func test_tail() {
    for i in 0usize..4096usize { print_str("abcdefghijklmnop") }
    if io.exists("second") { print_str("b"); return }
    print_str("a")
    if io.exists("first") { mark("second") } else { mark("first") }
}
`)
	var r testrun.Result
	run(1, &r, "test", "app_test.kern")
	if r.Summary.Mismatch != 1 || len(r.Tests) != 1 || len(r.Tests[0].Runs) != 4 {
		t.Fatal(r.Summary)
	}
	for _, row := range r.Tests[0].Runs {
		if !row.StdoutTruncated || row.Stdout != strings.Repeat("abcdefghijklmnop", 4096) || row.Outcome != "return" {
			t.Fatal(row.Engine, row.Opt)
		}
	}
	// With only release selected, both labels should name release.
	write("app_test.kern", `module app
import "std/io"
func test_tail() {
    if io.exists("third") { print_str("b"); return }
    match io.write_file("third", "ok") { Ok(u) => {}; Err(e) => trap() }
    print_str("a")
}
`)
	human := sourceCommand(t, dir, nil, 1, "test", "--human", "--opt=release", "app_test.kern")
	if !strings.Contains(string(human), "native/release") || !strings.Contains(string(human), "(interp/release return)") {
		t.Fatal(string(human))
	}
}

// Both pipes can exceed their capture limits in the same trial. Preserve
// the launch marker, the end of the error stream and the full comparison.
func TestSelfhostTestMatrixStreams(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("app_test.kern", `module app
import "std/io"
func flood() {
    for i in 0usize..2304usize {
        print_str("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
        match io.write_stderr("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n") {
            Ok(u) => {}
            Err(e) => trap()
        }
    }
}
//! expect: trap bounds
func test_trap() { flood(); trap_kind(bounds) }
func test_shorter() {
    flood()
    if size_of[PoolId[u8]]() != 8usize { print_str("x") }
}
func test_longer() {
    flood()
    if size_of[PoolId[u8]]() == 8usize { print_str("x") }
}
`)
	var r testrun.Result
	run(1, &r, "test", "--jobs=2", "app_test.kern")
	if r.Summary != (testrun.Summary{Pass: 1, Mismatch: 2}) || len(r.Tests) != 3 || r.Tests[0].Status != "pass" {
		t.Fatal(r.Summary)
	}
	for _, test := range r.Tests {
		if len(test.Runs) != 4 {
			t.Fatal(test.Name)
		}
		for _, row := range test.Runs {
			if !row.StdoutTruncated || row.Stdout != strings.Repeat("0123456789abcdef", 4096) {
				t.Fatal(test.Name, row.Engine, row.Opt)
			}
		}
	}
}
