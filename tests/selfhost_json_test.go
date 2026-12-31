package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/edit"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/testrun"
)

// Consume the bootstrap driver's responses with the shipping CLI's types.
// Once the compiler has been built, the project needs no Go installation.
func selfhostJSONProject(t *testing.T) (string, func(string, string), func(int, any, ...string) []diag.Diagnostic) {
	t.Helper()
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(status int, target any, args ...string) []diag.Diagnostic {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "TMPDIR="+dir, "KERN_ALLOC_REPORT=0", "KERN_STACK_BYTES=")
		cmd.Dir = dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		data, err := cmd.Output()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status || stderr.Len() != 0 {
			t.Fatalf("%q: %v, want status %d, stdout %.500s stderr %.400s", args, err, status, data, stderr.String())
		}
		var resp struct {
			Version     string `json:"schema_version"`
			OK          bool
			Result      json.RawMessage
			Diagnostics []diag.Diagnostic
		}
		if err := json.Unmarshal(data, &resp); err != nil || resp.Version != diag.SchemaVersion || resp.OK != (status == 0) || resp.Diagnostics == nil {
			t.Fatalf("%q: malformed response %v %.600s", args, err, data)
		}
		if target == nil {
			if string(resp.Result) != "null" {
				t.Fatalf("%q: wanted null, got %.300s", args, resp.Result)
			}
		} else if string(resp.Result) == "null" || json.Unmarshal(resp.Result, target) != nil {
			t.Fatalf("%q: invalid result %.400s", args, resp.Result)
		}
		if (len(resp.Diagnostics) > 0) != (status >= 2) {
			t.Fatalf("%q: unexpected diagnostic count %.400s", args, data)
		}
		for _, d := range resp.Diagnostics {
			info, ok := diag.Registry[d.Code]
			if !ok || d.Rule != info.Rule || d.Severity != "error" || d.Related == nil || d.Message == "" {
				t.Fatalf("invalid diagnostic %+v", d)
			}
		}
		for _, pattern := range []string{"kern-build-*", "kern-tests-*"} {
			if left, _ := filepath.Glob(filepath.Join(dir, pattern)); len(left) > 0 {
				t.Fatalf("%q left %q", args, left)
			}
		}
		return resp.Diagnostics
	}
	return dir, write, run
}

func TestSelfhostJSON(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("app.kern", "module app\n")
	var empty testrun.Result
	run(0, &empty, "test", "app.kern")
	if empty.Tests == nil || len(empty.Tests) != 0 || !reflect.DeepEqual(empty.Configurations, testrun.AllConfigs) || empty.Skipped == nil {
		t.Fatal(empty)
	}
	for _, arg := range []string{"--timeout=0", "--timeout=3601", "--timeout=1s", "--engine=unknown", "--jobs=", "--jobs=0", "--jobs=257", "--jobs=1.5", "--jobs=18446744073709551616", "--run=(", "--run=[z-a]", "--run=a**", "--run=foo{2,1}"} {
		if d := run(2, nil, "test", arg, "app.kern"); d[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatal(d)
		}
	}
	if d := run(2, nil, "check", "missing.kern"); d[0].Code != "API_FILE_NOT_FOUND" || d[0].File != "missing.kern" {
		t.Fatal(d)
	}
	write("kern.mod", "{")
	if d := run(2, nil, "check"); d[0].Code != "PROJECT_INVALID" {
		t.Fatal(d)
	}
	write("kern.mod", "{\"entry\":\"app.kern\"}")
	name := "π:\"line\nbreak.kern"
	src := "module app\nfunc f() -> i32 { return false }\n"
	write(name, "module app\nfunc other() {}\n")
	for _, cmd := range [][]string{{"build", "-o", "invalid", name}, {"run", name}} {
		if ds := run(2, nil, cmd...); len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatal(ds)
		}
	}
	const withNeeds = "module app\ninterface Clock { func read(view self) -> u64 }\ncapability clock: Clock\nfunc main() needs { clock } { print_u64(clock.read()) }"
	write(name, withNeeds+"\n")
	for _, cmd := range [][]string{{"build", "-o", "invalid", name}, {"run", name}} {
		ds := run(2, nil, cmd...)
		if len(ds) != 1 || ds[0].Code != "TYPE_MISMATCH" || ds[0].Span.Start != strings.Index(withNeeds, "func main") || ds[0].Span.End != len(withNeeds) {
			t.Fatal(ds)
		}
	}
	write(name, src)
	if ds := run(2, nil, "show-effects", name); len(ds) != 1 || ds[0].Code != "TYPE_MISMATCH" || ds[0].File != name {
		t.Fatal(ds)
	}
	var checked diag.CheckResult
	d := run(2, &checked, "check", "--json", name)
	if !reflect.DeepEqual(checked.Files, []string{name}) || len(d) != 1 || d[0].File != name || d[0].Code != "TYPE_MISMATCH" || d[0].Span.Start != strings.Index(src, "false") || d[0].Span.End != strings.Index(src, "false")+5 {
		t.Fatal(checked, d)
	}
	for _, tc := range []struct {
		body, code, site string
	}{
		{"import \"std/time\"\nfunc f() { now := time.time_wall_ns }", "TYPE_MISMATCH", "time.time_wall_ns"},
		{"func f() { add := wrapping_add[u8] }", "TYPE_MISMATCH", "wrapping_add[u8]"},
		{"func finish(x: edit[u64]) {}\nfunc open(x: edit[u64]) -> edit[u64] release finish { return x }\nfunc f() { cb := open }", "TYPE_MISMATCH", "open"},
		{"func run(f: closure(), v: own Vec[u8]) { f() }\nfunc f() { a := Vec[u8].new(); run(|| { n := a.len() }, move a) }", "OWN_USE_AFTER_MOVE", "move a"},
		{"func run(v: view[Option[i64]], f: closure()) { f() }\nfunc f() { a := Some(1i64); run(a, || { match a { Some(x) => { x = 2i64 }; None => {} } }) }", "ACC_CONFLICT", "|| { match a { Some(x) => { x = 2i64 }; None => {} } }"},
	} {
		input := "module app\n" + tc.body + "\n"
		write(name, input)
		errs := run(2, &checked, "check", name)
		start := strings.LastIndex(input, tc.site)
		if len(errs) != 1 || string(errs[0].Code) != tc.code || errs[0].File != name || errs[0].Span.Start != start || errs[0].Span.End != start+len(tc.site) {
			t.Fatalf("expected %s on %q, got %v", tc.code, tc.site, errs)
		}
	}
	// Names and node IDs can repeat across files. A type error suppresses
	// ownership checks everywhere. Fixing it should reveal both bad moves.
	one := "module app\nfunc first() { x := 1u64; drop(x); print_u64(x) }\n"
	two := "module app\nfunc second() { y := 1u64; drop(y); print_u64(y) }\n"
	write("one.kern", one)
	write("two.kern", two+"func bad() -> u64 { return true }\n")
	d = run(2, &checked, "check", "one.kern", "two.kern")
	if len(d) != 1 || d[0].File != "two.kern" || d[0].Code != "TYPE_MISMATCH" {
		t.Fatal(d)
	}
	write("two.kern", two)
	d = run(2, &checked, "check", "two.kern", "one.kern")
	if len(d) != 2 {
		t.Fatal(d)
	}
	for i, file := range []string{"one.kern", "two.kern"} {
		start := strings.LastIndex([]string{one, two}[i], ")") - 1
		if d[i].File != file || d[i].Code != "OWN_USE_AFTER_MOVE" || d[i].Span.Start != start || d[i].Span.End != start+1 {
			t.Fatal(d)
		}
	}
	write("one.kern", strings.Replace(one, "drop(x); ", "", 1))
	write("two.kern", strings.Replace(two, "drop(y); ", "", 1))
	run(0, &checked, "check", "one.kern", "two.kern")
	write(name, src)
	write("z.kern", "module app\n@\n")
	write("a.kern", "module app\n$\n")
	d = run(2, &checked, "check", "z.kern", "a.kern")
	if len(d) != 2 || d[0].File != "a.kern" || d[1].File != "z.kern" || d[0].Code != "SYNTAX" || d[1].Code != "SYNTAX" {
		t.Fatal(d)
	}
	write("app_test.kern", "module app\nfunc test_invalid(n: u64) {}\n")
	if d := run(2, &checked, "check"); d[0].Code != "TEST_SIGNATURE" {
		t.Fatal(d)
	}
	if d := run(2, nil, "test"); d[0].Code != "TEST_SIGNATURE" {
		t.Fatal(d)
	}
	write("app_test.kern", "module app\nfunc test_invalid() { unknown() }\n")
	d = run(2, &checked, "check")
	if d[0].File != "app_test.kern" || d[0].Code != "NAME_UNRESOLVED" {
		t.Fatal(d)
	}
	write("app_test.kern", "module app\nfunc test_bad() -> i32 { return false }\n")
	if d := run(2, nil, "test"); d[0].Code != "TYPE_MISMATCH" {
		t.Fatal(d)
	}
	// An imported file sorts before the entry file. Check dispatch too,
	// since sorting just the names can silently run the wrong test.
	if err := os.Mkdir(filepath.Join(dir, "aaa"), 0700); err != nil {
		t.Fatal(err)
	}
	write("aaa/lib.kern", "module aaa\nfunc Value() -> u64 { return 1u64 }\n")
	write("aaa/lib_test.kern", "module aaa\nfunc test_first() { print_str(\"first\") }\n")
	write("app.kern", "module app\nimport \"aaa\"\nfunc val() -> u64 { return aaa.Value() }\n")
	write("app_test.kern", "module app\nfunc setup(n: u64) {}\nfunc test_ok() {}\n")
	if d := run(2, nil, "test"); d[0].Code != "TEST_SIGNATURE" {
		t.Fatal(d)
	}
	write("app_test.kern", `module app
thread_local calls: u64 = 0u64
func setup() { print_str("start"); calls = calls + 1u64 }
func teardown() { expect(calls == 2u64); print_str("end") }
func test_z() { expect(calls == 1u64); calls = 2u64; print_str("ok") }
//! expect: trap explicit
func test_a() { expect(calls == 1u64); trap() }
`)
	var ordered testrun.Result
	run(0, &ordered, "test")
	if !reflect.DeepEqual(ordered.Configurations, testrun.AllConfigs) || ordered.Summary.Pass != 3 || len(ordered.Tests) != 3 {
		t.Fatal(ordered.Summary)
	}
	for i, want := range []string{"aaa.test_first:first", "app.test_z:startokend", "app.test_a:start"} {
		test := ordered.Tests[i]
		if len(test.Runs) != len(testrun.AllConfigs) {
			t.Fatal(test)
		}
		for k, r := range test.Runs {
			cfg := testrun.AllConfigs[k]
			if r.Engine != cfg.Engine || r.Opt != cfg.Opt || test.Name+":"+r.Stdout != want {
				t.Fatalf("want %s, got %+v", want, test)
			}
		}
	}
	// Only selected names enter the driver's ordinal table. A name that
	// sorts first by path may be the last declaration discovered.
	var filtered testrun.Result
	run(0, &filtered, "test", "--jobs=256", `--run=^(?:aaa\.test_first|app\.test_z)$`)
	if len(filtered.Tests) != 2 || !reflect.DeepEqual(filtered.Configurations, ordered.Configurations) {
		t.Fatal(filtered)
	}
	for i, expected := range []string{"first", "startokend"} {
		got := filtered.Tests[i]
		if got.Name != ordered.Tests[i].Name || len(got.Runs) != len(testrun.AllConfigs) {
			t.Fatal(got)
		}
		for _, r := range got.Runs {
			if r.Stdout != expected {
				t.Fatal(got)
			}
		}
	}
	// A missing C companion would fail if an empty selection still linked.
	run(0, &empty, "test", "--run=^no_such_test$", "--c-source=missing.c")
	if len(empty.Tests) != 0 || len(empty.Configurations) != 2 || empty.Summary != (testrun.Summary{}) {
		t.Fatal(empty)
	}
	write("app.kern", "module app\n")
	write("app_test.kern", "module app\nfunc test_hidden(x: u64) {}\n")
	if d := run(2, nil, "test", "--run=visible"); d[0].Code != "TEST_SIGNATURE" {
		t.Fatal(d)
	}
	write("app_test.kern", "module app\n//! expect: trap unknown\nfunc test_hidden() {}\n")
	if d := run(2, nil, "test", "--run=visible"); d[0].Code != "TEST_DIRECTIVE" {
		t.Fatal(d)
	}
	write("app.kern", `module app
interface Meter { func get(view self) -> u64 }
capability meter: Meter
struct One {}
impl Meter for One { func get(view self) -> u64 { return 1u64 } }
`)
	for _, name := range []string{"test_read", "setup", "teardown"} {
		src := "module app\nfunc " + name + "() needs { meter } { expect(meter.get() == 1u64) }"
		write("app_test.kern", src+"\nfunc test_ok() {}\n")
		for _, ds := range [][]diag.Diagnostic{run(2, &checked, "check"), run(2, nil, "test"), run(2, nil, "test", "--run=test_ok")} {
			if len(ds) != 1 || ds[0].Code != "TEST_SIGNATURE" || ds[0].File != "app_test.kern" ||
				ds[0].Span.Start != strings.Index(src, "func ") || ds[0].Span.End != len(src) {
				t.Fatalf("%s: %+v", name, ds)
			}
		}
	}
	write("app_test.kern", `module app
func read() -> u64 needs { meter } { return meter.get() }
func test_read() { provide { meter = One {} } { expect(read() == 1u64) } }
`)
	run(0, &filtered, "test", "--run=test_read")
	if filtered.Summary.Pass != 1 {
		t.Fatal(filtered.Summary)
	}
	write("app.kern", "module app\n")
	names := []string{"test_z", "test_A", "test_a17", "test_π", "test_ππ", "test_東京"}
	var filters strings.Builder
	filters.WriteString("module app\n")
	for _, name := range names {
		fmt.Fprintf(&filters, "func %s() { print_str(%q) }\n", name, name)
	}
	write("app_test.kern", filters.String())
	for _, pattern := range []string{"", `^app\.test_.$`, `(?i)test_a\d*$`, `\A\w+\.test_\w+\z`, `test_[^a-z]$`, `test_π{2}$`, `(東京|[[:digit:]]+)$`, `\W\W$`} {
		re := regexp.MustCompile(pattern)
		var expected []string
		for _, name := range names {
			if re.MatchString("app." + name) {
				expected = append(expected, name)
			}
		}
		run(0, &filtered, "test", "--opt=debug", "--run="+pattern)
		var got []string
		for _, test := range filtered.Tests {
			if len(test.Runs) != 2 || "app."+test.Runs[0].Stdout != test.Name || test.Runs[1].Stdout != test.Runs[0].Stdout {
				t.Fatal(test)
			}
			got = append(got, test.Runs[0].Stdout)
		}
		if !reflect.DeepEqual(got, expected) {
			t.Fatalf("--run=%s selected %q, want %q", pattern, got, expected)
		}
	}
	kinds := strings.Fields("bounds overflow div_zero shift conversion generation vacant identity disjoint oom stack explicit unreachable")
	var source strings.Builder
	source.WriteString("module app\n")
	for _, kind := range kinds {
		fmt.Fprintf(&source, "//! expect: trap %[1]s\nfunc test_%[1]s() { trap_kind(%[1]s) }\n", kind)
	}
	write("app_test.kern", source.String())
	run(0, &checked, "check")
	if !reflect.DeepEqual(checked.Files, []string{"app.kern", "app_test.kern"}) {
		t.Fatal(checked)
	}
	var traps testrun.Result
	run(0, &traps, "test", "--engine=native")
	if traps.Summary != (testrun.Summary{Pass: 13}) || !reflect.DeepEqual(traps.Configurations, testrun.AllConfigs[2:]) || len(traps.Tests) != len(kinds) {
		t.Fatal(traps.Summary, traps.Configurations)
	}
	for i, kind := range kinds {
		test := traps.Tests[i]
		n := 2
		if kind == "identity" {
			n = 1
		}
		start := strings.Index(source.String(), "func test_"+kind+"()")
		end := strings.Index(source.String()[start:], "\n") + start
		if test.Name != "app.test_"+kind || test.Loc.File != "app_test.kern" || test.Loc.Span != (diag.Span{Start: start, End: end}) || test.Expect.Kind != kind || test.Expect.Outcome != "trap" || test.Status != "pass" || len(test.Runs) != n {
			t.Fatalf("%s: %+v", kind, test)
		}
		for j, r := range test.Runs {
			if r.Trap == nil || r.Trap.Kind != kind || r.Trap.File != "app_test.kern" || r.Trap.Span.Start <= start || r.Trap.Span.End >= end || r.Status != 134 || r.Outcome != "trap" || r.Engine != "native" || r.Opt != traps.Configurations[j].Opt {
				t.Fatal(kind, r)
			}
		}
	}
	write("app_test.kern", "module app\n//! expect: trap identity\nfunc test_identity() { trap_kind(identity) }\n")
	var release testrun.Result
	run(0, &release, "test", "--opt=release")
	if release.Summary != (testrun.Summary{Skipped: 1}) || release.Tests[0].Status != "skipped" || release.Tests[0].Runs == nil || len(release.Tests[0].Runs) != 0 {
		t.Fatal(release.Summary)
	}
	write("app_test.kern", `module app
import "std/io"
func test_args() { expect(io.args().len() == 1usize) }
func test_exit() { exit(17i32) }
func test_crash() { exit(134i32) }
func test_explain() { expect_msg(false, "bad \"π\"") }
func long_output() { for i in 0usize..4096usize { print_str("abcdefghijklmnop") } }
func test_different() {
    long_output()
    if size_of[PoolId[u8]]() == 8usize { print_str("a") } else { print_str("b") }
}
func test_same() { long_output(); print_str("end") }
func test_after() { print_str("done\n") }
`)
	var mixed testrun.Result
	run(1, &mixed, "test")
	if mixed.Summary != (testrun.Summary{Pass: 3, Fail: 3, Mismatch: 1}) || len(mixed.Tests) != 7 {
		t.Fatal(mixed.Summary)
	}
	cases := mixed.Tests
	if cases[1].Runs[0].Outcome != "exit" || cases[1].Runs[0].Status != 17 || cases[2].Runs[0].Outcome != "crash" || cases[3].Runs[0].Message != "bad \"π\"" || cases[4].Status != "mismatch" || cases[5].Status != "pass" || cases[6].Runs[1].Stdout != "done\n" {
		t.Fatal("incorrect classifications")
	}
	for _, test := range cases[4:6] {
		for _, r := range test.Runs {
			if !r.StdoutTruncated || r.Stdout != strings.Repeat("abcdefghijklmnop", 4096) {
				t.Fatal(test.Name, len(r.Stdout))
			}
		}
	}
	// Compare the entire report, including overflow bytes and mixed outcomes,
	// across a serial run, parallel workers and the default CPU count.
	untimed := func(result *testrun.Result) {
		for _, test := range result.Tests {
			for i := range test.Runs {
				test.Runs[i].Millis = 0
			}
		}
	}
	untimed(&mixed)
	for _, jobs := range []string{"--jobs=1", "--jobs=8"} {
		var other testrun.Result
		run(1, &other, "test", jobs)
		untimed(&other)
		if !reflect.DeepEqual(other, mixed) {
			t.Fatalf("%s changed the test report", jobs)
		}
	}
	// Each of the first two tests needs its peer to make progress. The
	// third must see a completed rendezvous before it can claim a slot.
	write("app_test.kern", `module app
import "std/io"
import "std/time"
func mark(path: view[]u8) {
    match io.write_file(path, "ok") { Ok(u) => {}; Err(e) => trap() }
}
func wait_for(peer: view[]u8) {
    while !io.exists(peer) { time.sleep(time.millis(2u64)) }
}
func test_first() { mark("one"); wait_for("two"); mark("done1") }
func test_second() { mark("two"); wait_for("one"); mark("done2") }
func test_third() { expect(io.exists("done1") || io.exists("done2")) }
`)
	var rendezvous testrun.Result
	run(0, &rendezvous, "test", "--jobs=2", "--timeout=4", "--opt=debug")
	if rendezvous.Summary.Pass != 3 {
		t.Fatal(rendezvous.Summary)
	}
	write("app_test.kern", `module app
import "std/process"
func test_timeout() {
    print_str("before\n")
    cmd := process.Command.new("/bin/sh")
    cmd.arg("-c")
    cmd.arg("sleep 2; echo leaked > survivor")
    match cmd.status() { Ok(s) => {}; Err(e) => trap() }
}
func test_later() {}
`)
	var slow testrun.Result
	run(1, &slow, "test", "--timeout=1", "--opt=debug")
	if slow.Summary != (testrun.Summary{Pass: 1, Timeout: 1}) || len(slow.Tests) != 2 {
		t.Fatal(slow.Summary)
	}
	if len(slow.Tests[0].Runs) != 2 {
		t.Fatal(slow.Tests[0])
	}
	for _, r := range slow.Tests[0].Runs {
		if r.Status != -1 || r.Outcome != "timeout" || r.Stdout != "before\n" {
			t.Fatal(r)
		}
	}
	time.Sleep(1300 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "survivor")); !os.IsNotExist(err) {
		t.Fatal("timeout left live descendants", err)
	}
}

// Track wire-level parity independently of the inspection command's text.
// Compare the complete list, including recovery after the first finding.
// The wording of messages is compiler-specific.
func TestSelfhostJSONCorpus(t *testing.T) {
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	accepted, rejected, fixes := map[string]int{}, map[string]int{}, map[string]int{}
	for _, path := range fixtures(t) {
		dir := filepath.Dir(path)
		if strings.HasPrefix(dir, "..") {
			continue
		}
		src, _ := loadFixture(t, path)
		h := parseHeader(t, src)
		// The hosted checker has no bare-metal target.
		if h.expect == "reject" && dir != "negative" && dir != "adversarial" {
			continue
		}
		t.Run(path, func(t *testing.T) {
			dir, files := selfhostFixtureFiles(t, path)
			pr := project.Load(dir, files)
			var names []string
			for _, f := range pr.Files {
				names = append(names, f.Name)
			}
			for _, mode := range []string{"debug", "release"} {
				ds := pr.Diags
				if len(ds) == 0 {
					ds = checkFilesAt(pr.Files, "hosted", mode)
				}
				reject := len(ds) > 0
				if mode == "debug" && reject != h.rejectsHosted() {
					t.Fatalf("reference disagrees with fixture: %v", ds)
				}
				status := 0
				if reject {
					rejected[mode]++
					status = 2
					diag.Sort(ds)
				} else {
					accepted[mode]++
				}
				args := append([]string{"check", "--opt=" + mode}, files...)
				cmd := exec.Command(bin, args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_ALLOC_REPORT=0")
				data, err := cmd.CombinedOutput()
				var result diag.CheckResult
				r := diag.Response{Result: &result}
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status || json.Unmarshal(data, &r) != nil || r.SchemaVersion != diag.SchemaVersion || r.OK == reject || r.Diagnostics == nil {
					t.Fatalf("%s: %v %.400s", mode, err, data)
				}
				if !reject {
					if len(r.Diagnostics) != 0 || !reflect.DeepEqual(result.Files, names) {
						t.Fatalf("%s: expected files %q, got %.400s", mode, names, data)
					}
					continue
				}
				if len(r.Diagnostics) != len(ds) {
					t.Errorf("%s: want %d findings %+v, got %d %+v", mode, len(ds), ds, len(r.Diagnostics), r.Diagnostics)
					continue
				}
				for i, want := range ds {
					got := r.Diagnostics[i]
					want.Message, got.Message = "", ""
					if !reflect.DeepEqual(got, want) {
						t.Errorf("%s diagnostic %d: want %+v, got %+v", mode, i, want, got)
						continue
					}
					if got.Fix != nil {
						fixes[mode]++
						if h.fix != "partial" {
							applyFix(t, pr.Files, got.Fix)
						}
					}
				}
			}
		})
	}
	for _, mode := range []string{"debug", "release"} {
		if accepted[mode] == 0 || rejected[mode] == 0 {
			t.Fatal("empty fixture inventory")
		}
		t.Logf("%s: compared JSON file lists on %d accepted fixtures and diagnostics on %d rejected fixtures (%d fixes)", mode, accepted[mode], rejected[mode], fixes[mode])
	}
}

func TestSelfhostExternContractDiagnostic(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const file = "lib.kern"
	const decl = `extern "C" func f(p: RawPtr[u32]) -> u32 { unsafe { return ptr_load(p) } }`
	src := "module lib\n" + decl + "\n"
	write(file, src)
	pr := project.Load(dir, []string{file})
	if len(pr.Diags) != 0 {
		t.Fatal(pr.Diags)
	}
	check := func(ds []diag.Diagnostic) {
		t.Helper()
		if len(ds) != 1 || ds[0].Code != "UNSAFE_MISSING_CONTRACT" || ds[0].Fix != nil ||
			src[ds[0].Span.Start:ds[0].Span.End] != decl || !strings.Contains(ds[0].Message, "helper") {
			t.Fatalf("expected guidance without an invalid extern edit, got %+v", ds)
		}
	}
	check(checkFiles(pr.Files))
	for _, target := range []string{"wasm32", "wasm64"} {
		check(run(2, &diag.CheckResult{}, "check", "--target="+target, file))
	}
	write(file, `module lib
contract { requires "p points to an initialized u32" }
func load(p: RawPtr[u32]) -> u32 { unsafe { return ptr_load(p) } }
extern "C" func f(p: RawPtr[u32]) -> u32 { return load(p) }
`)
	run(0, &diag.CheckResult{}, "check", "--target=wasm32", file)
}

// Round-trip the self-hosted edits through the shipping editor and both
// checkers. The file name and comment exercise JSON escaping and byte offsets.
func TestSelfhostQuickFixes(t *testing.T) {
	const file = "π:\"main\nfile.kern"
	const out = "struct P { x: u64 }\nfunc init_p(p: out P) -> Result[(),u8] { p.x = 1u64; return Ok(()) }\n"
	const atomic = "func f(a: view[Atomic[u32]]) { "
	for _, tc := range []struct{ name, body, other, text string }{
		{"unicode", "func f(値段: u64) -> u64 { return 値断 }", "", "値段"},
		{"two edits", "func f(subtotal: u64) -> u64 { return subtotlz }", "", "subtotal"},
		{"lexical tie", "func f(countz: u64, counta: u64) -> u64 { return countx }", "", "counta"},
		{"scope", "func f() -> u64 { if true { total := 1u64 }; return totl }", "", ""},
		{"other file", "func f() -> u64 { return doubel(2u64) }", "func double(x: u64) -> u64 { return x+x }", "double"},
		{"prelude", "func f() { print_u6(42u64) }", "", "print_u64"},
		{"method", "func f(v: view[Vec[u64]]) -> usize { return (v).lenn() }", "", "len"},
		{"unknown method", "func f(v: view[Vec[u64]]) { v.nosuchmethod() }", "", ""},
		{"move only", "func f(xs: Vec[u8]) {}", "", "own "},
		{"contract", "func f() { unsafe {} }", "", "contract { requires \"TODO: state what the unsafe code relies on\" }\n"},
		{"matching result", out + "func f() -> Result[u32,u8] { var p: P; init_p(out p); return Ok(2u32) }", "", "?"},
		{"wrong result", out + "func f() -> Result[u32,u32] { var p: P; init_p(out p); return Ok(2u32) }", "", ""},
		{"min int", "func f() -> i8 { return -128i64 }", "", "-128i8"},
		{"separators", "func f() -> u16 { return 1_234u32 }", "", "1_234u16"},
		{"out of range", "func f() -> u8 { return 256u32 }", "", ""},
		{"unsigned", "func f() -> u64 { return -1i64 }", "", ""},
		{"fraction", "func f() -> f32 { return -1_024.5f64 }", "", "1_024.5f32"},
		{"float overflow", "func f() -> f32 { return 350000000000000000000000000000000000000.0f64 }", "", ""},
		{"wrong kind", "func f() -> f32 { return 7i32 }", "", ""},
		{"load", atomic + "v := a.load(release) }", "", "acquire"},
		{"store", atomic + "a.store(1u32, acquire) }", "", "release"},
		{"fence", "func f() { fence(relaxed) }", "", "seq_cst"},
		{"compare", atomic + "v := a.compare_exchange(0u32, 1u32, release, acquire) }", "", "relaxed"},
		{"weak", atomic + "v := a.compare_exchange_weak(0u32, 1u32, relaxed, seq_cst) }", "", "relaxed"},
		{"qualified", atomic + "v := a.load(Ordering.release) }", "", ""},
		{"shadow local", atomic + "acquire := 0u32; v := a.load(release) }", "", ""},
		{"shadow global", atomic + "v := a.load(release) }", "const acquire: u32 = 0u32", ""},
		{"dynamic", "func f(a: view[Atomic[u32]], o: Ordering) { v := a.load(o) }", "", ""},
		{"dynamic success", "func f(a: view[Atomic[u32]], o: Ordering) { v := a.compare_exchange(0u32, 1u32, o, release) }", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, run := selfhostJSONProject(t)
			src := "module app\n// 東京\n" + tc.body + "\n"
			write(file, src)
			files := []string{file}
			if tc.other != "" {
				write("other.kern", "module app\n"+tc.other+"\n")
				files = append(files, "other.kern")
			}
			pr := project.Load(dir, files)
			if len(pr.Diags) != 0 {
				t.Fatal(pr.Diags)
			}
			ref := checkFiles(pr.Files)
			if len(ref) != 1 || ref[0].Code == "SYNTAX" {
				t.Fatalf("expected a single semantic reference diagnostic, got %+v", ref)
			}
			args := append([]string{"check"}, files...)
			ds := run(2, &diag.CheckResult{}, args...)
			if len(ds) != 1 || ds[0].Code != ref[0].Code || !reflect.DeepEqual(ds[0].Fix, ref[0].Fix) {
				t.Fatalf("got %+v fix %s, want %+v fix %s", ds, fixText(ds[0].Fix), ref, fixText(ref[0].Fix))
			}
			fix := ds[0].Fix
			if tc.text == "" {
				if fix != nil {
					t.Fatalf("unexpected fix %s", fixText(fix))
				}
				return
			}
			if fix == nil || len(fix.Ops) != 1 || fix.Ops[0].Text != tc.text || fix.Ops[0].File != file {
				t.Fatalf("expected %q, got %s", tc.text, fixText(fix))
			}
			changed, fail := edit.Apply(pr.Files, fix.Ops)
			if fail != nil || len(changed) != 1 {
				t.Fatalf("applying %s: %+v", fixText(fix), fail)
			}
			verifyNativeEdits(t, dir, files, fix.Ops, changed)
			write(file, string(changed[file]))
			run(0, &diag.CheckResult{}, args...)
			fixed := project.Load(dir, files)
			if len(fixed.Diags) != 0 {
				t.Fatal(fixed.Diags)
			}
			if ds := checkFiles(fixed.Files); len(ds) != 0 {
				t.Fatalf("after fix: %+v", ds)
			}
		})
	}
}

// Diagnostics move between ownership passes and are then sorted by path.
// Apply every edit to the original source in a single transaction.
func TestSelfhostQuickFixBatch(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("z.kern", "module app\nfunc consume(items: Vec[u8]) {}\nfunc collect(xs: Vec[u64]) {}\n")
	write("a.kern", `module app
struct Cell { n: u64 }
func init(c: out Cell) -> Result[(),u8] { c.n = 1u64; return Ok(()) }
func g() -> Result[(),u8] { var c: Cell; init(out c); return Ok(()) }
`)
	files := []string{"z.kern", "a.kern"}
	pr := project.Load(dir, files)
	if len(pr.Diags) != 0 {
		t.Fatal(pr.Diags)
	}
	args := append([]string{"check"}, files...)
	ds := run(2, &diag.CheckResult{}, args...)
	if len(ds) != 3 {
		t.Fatalf("expected three suggestions, got %+v", ds)
	}
	var ops []diag.StructuredEditOp
	for i, d := range ds {
		if d.Fix == nil || len(d.Fix.Ops) != 1 || d.Fix.Ops[0].File != d.File {
			t.Fatalf("unpaired diagnostic %d: %+v %s", i, d, fixText(d.Fix))
		}
		ops = append(ops, d.Fix.Ops[0])
	}
	if ops[0].File != "a.kern" || ops[0].Text != "?" || ops[1].Text != "own " || ops[2].Text != "own " {
		t.Fatalf("unexpected order: %+v", ops)
	}
	changed, fail := edit.Apply(pr.Files, ops)
	if fail != nil || len(changed) != 2 {
		t.Fatalf("applying edits: %+v", fail)
	}
	verifyNativeEdits(t, dir, files, ops, changed)
	for path, data := range changed {
		write(path, string(data))
	}
	run(0, &diag.CheckResult{}, args...)
	fixed := project.Load(dir, files)
	if len(fixed.Diags) != 0 {
		t.Fatal(fixed.Diags)
	}
	if ds := checkFiles(fixed.Files); len(ds) != 0 {
		t.Fatalf("after edits: %+v", ds)
	}
}
