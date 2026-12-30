package testrun

import (
	"slices"
	"testing"
	"time"
)

func TestPropertyRangeDiagnostics(t *testing.T) {
	for _, spec := range []string{"range.x=0..4", "range.x=2..=1", "range.x=-129..=0", "range.x=1..=128", "range.x=1..=2 range.x=2..=4", "range.z=0..=1", "range.b=0..=1", "range.y=-1..=1", "range.y=0..=18446744073709551616"} {
		ds := StaticDiags(srcs(map[string]string{"a_test.kern": "module m\n//! prop: " + spec + "\nfunc test_range(x: i8, y: u64, b: bool) {}\n"}))
		if len(ds) != 1 || ds[0].Code != "TEST_DIRECTIVE" {
			t.Errorf("%s: %v", spec, ds)
		}
	}
}

func TestPropertyRangeExtremes(t *testing.T) {
	tests, ds := find(t, map[string]string{"a_test.kern": `module m
//! prop: range.a=-128..=-8 range.b=7..=49 range.c=-9223372036854775808..=9223372036854775807 range.d=18446744073709551601..=18446744073709551615
func test_range(a: i8, b: u32, c: i64, d: u64) {}
`})
	if len(ds) != 0 || len(tests) != 1 {
		t.Fatal(ds)
	}
	p := tests[0]
	for k := uint64(0); k < 1000; k++ {
		v := p.trial(42, k)
		if int8(v[0]) > -8 || v[1] < 7 || v[1] > 49 || v[3] < 18446744073709551601 || p.outsideRange(v) != "" {
			t.Fatal(k, v)
		}
	}
	want := []uint64{248, 7, 0, 18446744073709551601}
	if got := p.trial(42, 0); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	initial := []uint64{128, 49, 1 << 63, ^uint64(0)}
	best, _ := p.shrink(initial, func(tape []uint64) bool {
		if name := p.outsideRange(tape); name != "" {
			t.Fatalf("outside %s: %v", name, tape)
		}
		return true
	}, 256)
	if !slices.Equal(best, want) {
		t.Fatal(best)
	}
}

func TestPropertyRangeShrinkAndReplay(t *testing.T) {
	const body = `//! prop: cases=3 range.x=-70..=-10 range.y=5..=90
func test_range(x: i8, y: u16) {
    expect(x >= -70i8 && x <= -10i8 && y >= 5u16 && y <= 90u16)
    expect(x > -19i8)
}
`
	tr := runAuto(t, body, "")[0]
	if tr.Status != "fail" || tr.Prop.Replay != "ed,5" || tr.Prop.Passed != 2 {
		t.Fatalf("%s %+v", tr.Status, tr.Prop)
	}
	files := srcs(map[string]string{"a_test.kern": "module m\n" + body})
	opts := Options{Configs: AllConfigs[:1], Timeout: time.Second, Replay: tr.Prop.Replay}
	res, ds, err := Execute(files, opts)
	if err != nil || len(ds) != 0 || res.Summary.Fail != 1 {
		t.Fatal(res, ds, err)
	}
	opts.Replay = "-"
	if _, ds, err := Execute(files, opts); err != nil || len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
		t.Fatal(ds, err)
	}
	opts.Replay = ""
	opts.Regressions = []Regression{{File: "case.json", Test: "m.test_range", Replay: "ff,5", Arguments: []Argument{{"x", "i8", "-1"}, {"y", "u16", "5"}}}}
	if _, ds, err := Execute(files, opts); err != nil || len(ds) != 1 || ds[0].Code != "TEST_REGRESSION" {
		t.Fatal(ds, err)
	}
}
