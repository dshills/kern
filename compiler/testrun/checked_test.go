package testrun

import (
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// A cached import's destructor runs before teardown. Omitting ownership
// annotations on a diagnostics hit would lose that observable side effect.
func TestExecuteCheckedMissingDrops(t *testing.T) {
	files := []*source.File{
		{Name: "a_test.kern", Bytes: []byte(`module t
import "lib"
func setup() { print_str("setup ") }
func teardown() { print_str("teardown") }
func test_drop() { lib.Use() }
func test_excluded() { expect(false) }
`)},
		{Name: "lib/lib.kern", Bytes: []byte(`module lib
struct Item nocopy { value: u64 }
impl Item {
	destructor(edit self) { print_str("drop ") }
}
func Use() {
	x := Item { value: 7u64 }
	print_u64(x.value)
}
`)},
	}
	var session incremental.Session
	o := Options{Timeout: time.Second, Filter: regexp.MustCompile("drop$")}
	for i, hits := range []int{0, 1, 2} {
		if i == 1 {
			// An edit to the test module reuses lib's diagnostics without
			// regenerating its ownership annotations.
			files[0] = &source.File{Name: files[0].Name, Bytes: []byte(string(files[0].Bytes) + "\n")}
		}
		ds, stats, err := session.Check(files, incremental.Config{Opt: "debug", Env: "hosted"})
		if err != nil || len(ds) > 0 || stats.Hits != hits {
			t.Fatalf("step %d: stats %+v, diagnostics %v, error %v", i, stats, ds, err)
		}
		res, ds, err := ExecuteChecked(files, session.Program(), stats.Rechecked, o)
		if err != nil || len(ds) > 0 {
			t.Fatalf("diagnostics %v, error %v", ds, err)
		}
		if !slices.Equal(res.Configurations, []Config{{"interp", "debug"}}) || res.Summary != (Summary{Pass: 1}) {
			t.Fatalf("unexpected results %+v", res)
		}
		if got := res.Tests[0].Runs[0].Stdout; got != "setup 7drop teardown" {
			t.Fatalf("output %q", got)
		}
	}
}

func TestExecuteCheckedFreshRuns(t *testing.T) {
	files := srcs(map[string]string{"a_test.kern": `module t
thread_local n: u64 = 0u64
//! prop: cases=3 seed=9
func test_reset() { n = n + 1u64; expect(n == 1u64) }
//! det_sched: runs=2 seed=7
func test_deterministic() { expect(n == 0u64) }
func test_failure() { expect_msg(false, "rerun me") }
`})
	prog := resolve.Resolve(files)
	for i := 0; i < 2; i++ {
		res, ds, err := ExecuteChecked(files, prog, nil, Options{Timeout: time.Second, Jobs: 2})
		if err != nil || len(ds) > 0 {
			t.Fatalf("diagnostics %v, error %v", ds, err)
		}
		if res.Summary != (Summary{Pass: 2, Fail: 1}) || res.Tests[0].Prop.Passed != 3 ||
			res.Tests[1].DetSched.Passed != 2 || res.Tests[2].Runs[0].Message != "rerun me" {
			t.Fatalf("run %d: %+v", i, res)
		}
	}
}

func TestExecuteCheckedEmpty(t *testing.T) {
	for _, files := range [][]*source.File{
		srcs(map[string]string{"a.kern": "module t\n"}),
		srcs(map[string]string{"a_test.kern": "module t\nfunc test_ok() {}\n"}),
	} {
		res, ds, err := ExecuteChecked(files, nil, nil, Options{Filter: regexp.MustCompile("missing")})
		if err != nil || len(ds) != 0 || !res.OK() || res.Tests == nil || len(res.Tests) != 0 || res.Skipped == nil {
			t.Fatalf("empty: %+v %v %v", res, ds, err)
		}
	}
}

func TestExecuteCheckedIgnoresStaleProgram(t *testing.T) {
	before := srcs(map[string]string{"a_test.kern": "module t\nfunc test_old() {}\n"})
	after := srcs(map[string]string{"a_test.kern": "module t\nfunc test_new() { unknown() }\n"})
	res, ds, err := ExecuteChecked(after, resolve.Resolve(before), []string{"t"}, Options{Timeout: time.Second})
	if err != nil || res != nil || len(ds) == 0 {
		t.Fatalf("expected new diagnostic, got %+v %v %v", res, ds, err)
	}
}

// Measure the complete in-process check and test cycle after an edit, with
// and without passing the session's resolution through to the test runner.
func BenchmarkCheckAndTestEdit(b *testing.B) {
	for _, mode := range []string{"fresh", "reuse"} {
		b.Run(mode, func(b *testing.B) {
			test := &source.File{Name: "a_test.kern", Bytes: []byte("module t\nfunc test_value() { expect(value() > 0u64) }\n")}
			versions := []*source.File{
				{Name: "a.kern", Bytes: []byte("module t\nfunc value() -> u64 { return 1u64 }\n")},
				{Name: "a.kern", Bytes: []byte("module t\nfunc value() -> u64 { return 2u64 }\n")},
			}
			var session incremental.Session
			cfg := incremental.Config{Opt: "debug", Env: "hosted"}
			o := Options{Timeout: time.Second, Configs: []Config{{"interp", "debug"}}}
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				files := []*source.File{versions[i%2], test}
				ds, stats, err := session.Check(files, cfg)
				if err != nil || len(ds) != 0 {
					b.Fatalf("check: %v %v", ds, err)
				}
				var res *Result
				if mode == "reuse" {
					res, ds, err = ExecuteChecked(files, session.Program(), stats.Rechecked, o)
				} else {
					res, ds, err = Execute(files, o)
				}
				if err != nil || len(ds) != 0 || res.Summary != (Summary{Pass: 1}) {
					b.Fatalf("tests: %+v %v %v", res, ds, err)
				}
			}
		})
	}
}
