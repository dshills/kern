package tests

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/testrun"
)

func TestSelfhostProperties(t *testing.T) {
	// A plain go test invocation only needs to bootstrap the compiler once.
	t.Setenv("KERN_FRONT", frontBinary(t))
	t.Run("reference", compareProperties)
	t.Run("directives", propertyErrors)
	t.Run("saved", propertyCorpus)
	t.Run("capture", propertyCapture)
	t.Run("persistence", propertyCaptureErrors)
}

// Compare the published fields, including the exact trap sites and the
// final trial's output. Only elapsed time can differ.
func compareProperties(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	compare := func(src string, opts testrun.Options, flags ...string) []testrun.TestResult {
		t.Helper()
		write("main_test.kern", src)
		opts.Configs = testrun.AllConfigs
		opts.Timeout = 5 * time.Second
		want, ds, err := testrun.Execute([]*source.File{{Name: "main_test.kern", Bytes: []byte(src)}}, opts)
		if err != nil || len(ds) > 0 || want == nil {
			t.Fatalf("reference: %v %v", err, ds)
		}
		status := 0
		if !want.OK() {
			status = 1
		}
		var got testrun.Result
		run(status, &got, append(append([]string{"test"}, flags...), "main_test.kern")...)
		if got.Summary != want.Summary || len(got.Tests) != len(want.Tests) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		for i, test := range got.Tests {
			for j := range want.Tests[i].Runs {
				want.Tests[i].Runs[j].Millis = 0
			}
			for j := range test.Runs {
				test.Runs[j].Millis = 0
			}
			a, _ := json.Marshal(test)
			b, _ := json.Marshal(want.Tests[i])
			if string(a) != string(b) {
				t.Errorf("%s\ngot  %s\nwant %s", test.Name, a, b)
			}
		}
		return got.Tests
	}
	// Exercise the first deep tape under every engine. The final draw
	// before exhaustion must agree with the Go generator.
	compare(`module m
import "std/prop"
//! prop: cases=9 seed=1
func test_deep() {
    g := prop.Gen.new()
    for i in 0usize..239usize { word := g.next_u64() }
    print_u64(g.next_u64())
    expect(g.next_u64() == 0u64)
}
`, testrun.Options{})
	modulo := compare(`module m
import "std/prop"
//! prop: cases=3
func test_modulo() {
    g := prop.Gen.new()
    expect(g.next_u64() % 6u64 != 3u64)
}
`, testrun.Options{})
	if p := modulo[0].Prop; p == nil || p.Replay != "3" {
		t.Fatalf("modulo shrink: %+v", p)
	}
	tests := compare(`module m
func setup() { print_str("s") }
func teardown() { print_str("e") }
//! prop: cases=10
func test_threshold(x: u64) {
    if x == 1u64 { trap() }
    expect(x < 17u64)
}
//! prop: cases=8
func test_negative(x: i8) { expect(x > -6i8) }
//! prop: cases=3
func test_zero(x: bool) { expect(x) }
//! prop: cases=10 range.x=-128..=-60
func test_range(x: i8) { expect(x >= -128i8 && x <= -60i8) }
func test_basic() { expect(true) }
`, testrun.Options{})
	for i, replay := range []string{"11", "fa", "-"} {
		if p := tests[i].Prop; p == nil || p.Replay != replay {
			t.Fatalf("expected replay %q, got %+v", replay, p)
		}
	}
	const replay = "8000000000000000,ffffffffffffffff,0,1"
	compare(`module m
//! prop:
func test_limits(x: i64, y: u64, z: i16, b: bool) { expect(!b) }
`, testrun.Options{Replay: replay}, "--replay="+replay)
	max := ^uint64(0)
	compare(`module m
//! prop: cases=1 seed=7 range.y=-77..=31
func test_generated(x: u64, y: i16, z: bool) {
    print_u64(x)
    print_i64(i64(y))
    if z { print_str("yes") }
}
//! prop: range.x=-9223372036854775808..=9223372036854775807 range.y=18446744073709551613..=18446744073709551615
func test_full_width(x: i64, y: u64) {
    expect(y >= 18446744073709551613u64)
    print_i64(x)
    print_u64(y)
}
`, testrun.Options{Cases: 23, Seed: &max}, "--cases=23", "--seed=18446744073709551615")
	write("main_test.kern", `module m
import "std/prop"
//! prop: cases=30 seed=4
func test_small_limit() {
    g := prop.Gen.new()
    x := g.u64_range(0u64, 200u64)
    if x >= 12u64 { trap() }
}
`)
	var res testrun.Result
	run(1, &res, "test", "main_test.kern")
	if p := res.Tests[0].Prop; p == nil || p.Replay != "c" || p.ShrinkSteps == 0 {
		t.Fatalf("manual generator: %+v", p)
	}
	res = testrun.Result{}
	run(0, &res, "test", "--replay=5", "--seed=0", "main_test.kern")
	if p := res.Tests[0].Prop; p == nil || p.Passed != 1 || p.Seed != 0 || p.Replay != "" {
		t.Fatal(p)
	}
}

func propertyErrors(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("main_test.kern", `module m
//! prop: range.x=-3..=5
func test_limit(x: i8) {}
func test_plain() {}
`)
	for _, args := range [][]string{{"--replay=aa"}, {"--run=plain", "--replay=-"}, {"--cases=2", "--replay=1"}, {"--replay=,"}, {"--replay=10000000000000000"}, {"--cases=0"}, {"--cases=100001"}, {"--seed=18446744073709551616"}} {
		ds := run(2, nil, append(append([]string{"test"}, args...), "main_test.kern")...)
		if len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatal(args, ds)
		}
	}
	write("main_test.kern", `module m
//! prop:
func test_unsupported(x: f32) {}
func test_missing_directive(x: u32) {}
`)
	if ds := run(2, new(json.RawMessage), "check", "main_test.kern"); len(ds) != 2 || ds[0].Code != "TEST_SIGNATURE" || ds[1].Code != "TEST_SIGNATURE" {
		t.Fatal(ds)
	}
	for _, tc := range []struct{ decl, code string }{
		{"//! prop:\nfunc test_bad(x: f32) {}", "TEST_SIGNATURE"},
		{"//! prop: seed=x\nfunc test_bad() {}", "TEST_DIRECTIVE"},
		{"//! prop: range.x=-129..=0\nfunc test_bad(x: i8) {}", "TEST_DIRECTIVE"},
		{"//! prop: range.x=0..=1\nfunc test_bad(x: bool) {}", "TEST_DIRECTIVE"},
		{"//! prop: range.y=1..=2\nfunc test_bad(x: u32) {}", "TEST_DIRECTIVE"},
		{"//! prop: range.x=2..=1\nfunc test_bad(x: u32) {}", "TEST_DIRECTIVE"},
		{"//! prop:\n//! prop:\nfunc test_bad() {}", "TEST_DIRECTIVE"},
	} {
		write("main_test.kern", "module m\n"+tc.decl+"\n")
		ds := run(2, new(json.RawMessage), "check", "main_test.kern")
		if len(ds) != 1 || string(ds[0].Code) != tc.code {
			t.Errorf("%s: %+v", tc.decl, ds)
		}
	}
}

func propertyCorpus(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"main.kern"}`)
	write("main.kern", "module m\n")
	write("main_test.kern", `module m
//! prop: cases=2 range.x=-32..=64
func test_bound(x: i8) { expect(x != 19i8) }
func test_other() { expect(true) }
`)
	const corpus = "kern.regressions"
	const pass = `{"test":"m.test_bound","replay":"-","arguments":[{"name":"x","type":"i8","value":"0"}]}`
	const fail = `{"arguments":[{"value":"19","type":"i8","name":"x"}],"replay":"13","test":"m.test_bound"}`
	if err := os.Mkdir(filepath.Join(dir, corpus), 0700); err != nil {
		t.Fatal(err)
	}
	write(corpus+"/b.json", fail)
	write(corpus+"/a.json", pass)
	write(corpus+"/.capture-tmp", "ignored")
	var result testrun.Result
	run(1, &result, "test")
	if p := result.Tests[0].Prop; p == nil || p.Regressions != 2 || p.Regression != corpus+"/b.json" || p.Replay != "13" || p.ShrinkSteps != 0 || p.Passed != 0 || len(p.Arguments) != 1 || p.Arguments[0].Value != "19" {
		t.Fatalf("saved case: %+v", p)
	}
	result = testrun.Result{}
	run(0, &result, "test", "--run=bound", "--replay=-")
	if p := result.Tests[0].Prop; p.Regressions != 0 || p.Passed != 1 || p.Regression != "" {
		t.Fatalf("explicit replay: %+v", p)
	}
	const bad = corpus + "/b.json"
	for _, data := range []string{
		pass, fail + "{}", strings.Replace(fail, `"13"`, `"013"`, 1),
		strings.Replace(fail, "i8", "i16", 1), strings.Replace(fail, "19", "17", 1),
		strings.Replace(fail, `"x"`, `"y"`, 1), strings.Replace(fail, "bound", "missing", 1),
		strings.Replace(fail, "bound", "other", 1), strings.Replace(fail, "arguments", "args", 1),
		`{"test":"m.test_bound","replay":"41","arguments":[{"name":"x","type":"i8","value":"65"}]}`,
	} {
		write(bad, data)
		ds := run(2, nil, "test", "--opt=debug")
		if len(ds) != 1 || ds[0].Code != "TEST_REGRESSION" || ds[0].File != bad {
			t.Fatalf("%s: %+v", data, ds)
		}
	}
	result = testrun.Result{}
	run(0, &result, "test", "--run=other")
	write(bad, strings.Replace(fail, "bound", "missing", 1))
	result = testrun.Result{}
	run(0, &result, "test", "main_test.kern")
	if p := result.Tests[0].Prop; p.Regressions != 1 || p.Passed != 2 || p.Cases != 2 {
		t.Fatalf("partial selection: %+v", p)
	}
	if err := os.Symlink("a.json", filepath.Join(dir, corpus, "c.json")); err != nil {
		t.Fatal(err)
	}
	if ds := run(2, nil, "test", "--run=other"); len(ds) != 1 || ds[0].Code != "TEST_REGRESSION" {
		t.Fatal(ds)
	}
	result = testrun.Result{}
	run(0, &result, "test", "--replay=1")
}

func propertyCapture(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("main_test.kern", `module m
//! prop: cases=3
func test_overflow(x: u8) {
    for i in 0usize..4096usize { print_str("abcdefghijklmnop") }
    print_u64(u64(x))
    expect(x < 7u8)
}
//! prop: cases=3
func test_mismatch(x: u8) {
    if x >= 4u8 && size_of[PoolId[u8]]() == 8usize { print_str("different") }
}
`)
	var result testrun.Result
	run(1, &result, "test", "--capture", "main_test.kern")
	if result.Summary != (testrun.Summary{Fail: 1, Mismatch: 1}) {
		t.Fatal(result.Summary)
	}
	for _, test := range result.Tests {
		if len(test.Runs) != len(testrun.AllConfigs) {
			t.Fatalf("%s: incomplete replay after shrinking", test.Name)
		}
	}
	for _, r := range result.Tests[0].Runs {
		if !r.StdoutTruncated || len(r.Stdout) != 65536 {
			t.Fatalf("%s/%s: probe did not exercise overflow", r.Engine, r.Opt)
		}
	}
	for i, test := range result.Tests {
		p := test.Prop
		if p == nil || p.Replay != []string{"7", "4"}[i] || p.Captured == "" || p.Regression != "" {
			t.Fatalf("capture: %+v", p)
		}
		want, err := json.MarshalIndent(testrun.Regression{Test: test.Name, Replay: p.Replay, Arguments: p.Arguments}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, '\n')
		sum := sha256.Sum256(want)
		if p.Captured != fmt.Sprintf("kern.regressions/%s-%x.json", strings.TrimPrefix(test.Name, "m."), sum[:12]) {
			t.Fatal(p.Captured)
		}
		data, err := os.ReadFile(filepath.Join(dir, p.Captured))
		if err != nil || string(data) != string(want) {
			t.Fatalf("%v: %s", err, data)
		}
	}
	var saved testrun.Result
	run(1, &saved, "test", "--capture", "main_test.kern")
	for i, test := range saved.Tests {
		if p := test.Prop; p.Regression != result.Tests[i].Prop.Captured || p.Captured != "" || p.Regressions != 1 {
			t.Fatal(p)
		}
	}
	var replay testrun.Result
	run(1, &replay, "test", "--capture", "--run=mismatch", "--replay=4", "main_test.kern")
	if p := replay.Tests[0].Prop; p.Captured != result.Tests[1].Prop.Captured || p.Regressions != 0 {
		t.Fatal(p)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "kern.regressions"))
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
}

func propertyCaptureErrors(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("main_test.kern", `module m
import "std/time"
//! prop: cases=1
func test_slow(x: i8) { time.sleep(time.millis(2500u64)) }
`)
	var slow testrun.Result
	run(1, &slow, "test", "--opt=debug", "--capture", "--timeout=1", "main_test.kern")
	if p := slow.Tests[0].Prop; slow.Summary.Timeout != 1 || p == nil || p.ShrinkSteps != 0 || p.Replay != "-" || p.Captured != "" {
		t.Fatal(p)
	}
	if _, err := os.Stat(filepath.Join(dir, "kern.regressions")); !os.IsNotExist(err) {
		t.Fatal("saved timeout", err)
	}
	// Simulate persistence becoming unavailable between discovery and publication.
	write("main_test.kern", `module m
import "std/io"
//! prop: cases=1
func test_write() {
    match io.write_file("kern.regressions","keep") { Ok(u) => {}; Err(e) => trap() }
    expect(false)
}
`)
	var failed testrun.Result
	ds := run(2, &failed, "test", "--opt=debug", "--capture", "main_test.kern")
	if len(ds) != 1 || ds[0].Code != "TEST_REGRESSION" || failed.Summary.Fail != 1 || failed.Tests[0].Prop.Replay != "-" {
		t.Fatal(ds, failed)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "kern.regressions")); err != nil || string(data) != "keep" {
		t.Fatal(err, string(data))
	}
}
