package testrun

import (
	"slices"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
)

func TestAutoPropertyDiscovery(t *testing.T) {
	for _, tc := range []struct {
		decl    string
		invalid bool
	}{
		{"func test_plain(x: i32) {}", true},
		{"func setup(x: i32) {}", true},
		{"//! prop:\nfunc test_float(x: f32) {}", true},
		{"//! prop:\nfunc test_result(x: i8) -> i8 { return x }", true},
		{"//! prop:\nfunc test_auto(n: usize, b: bool) {}", false},
		{"//! prop:\nfunc test_manual() {}", false},
	} {
		ds := StaticDiags(srcs(map[string]string{"a_test.kern": "module m\n" + tc.decl + "\n"}))
		if tc.invalid && (len(ds) != 1 || ds[0].Code != "TEST_SIGNATURE") || !tc.invalid && len(ds) > 0 {
			t.Errorf("%s: %v", tc.decl, ds)
		}
	}
}

func TestAutoPropertyTrials(t *testing.T) {
	tests, ds := find(t, map[string]string{"a_test.kern": "module m\n//! prop:\nfunc test_inputs(x: i8, y: u16, z: bool) {}\n"})
	if len(ds) > 0 || len(tests) != 1 {
		t.Fatal(ds)
	}
	p := tests[0]
	for k, want := range [][]uint64{{0, 0, 0}, {127, 65535, 1}, {128, 0, 0}, {1, 1, 1}, {255, 65535, 1}, {0, 65535, 0}, {127, 0, 1}} {
		if got := p.trial(42, uint64(k)); !slices.Equal(got, want) {
			t.Errorf("trial %d: %v", k, got)
		}
	}
	changed := false
	for k := uint64(7); k < 100; k++ {
		a := p.trial(42, k)
		if !slices.Equal(a, p.trial(42, k)) || !slices.Equal(a, p.arguments(a)) {
			t.Fatal(k, a)
		}
		changed = changed || !slices.Equal(a, p.trial(43, k))
	}
	if !changed {
		t.Fatal("seed ignored")
	}
}

func runAuto(t *testing.T, body, replay string) []TestResult {
	t.Helper()
	configs := AllConfigs[:2]
	if native.Available() {
		configs = AllConfigs
	}
	res, ds, err := Execute(srcs(map[string]string{"a_test.kern": "module m\n" + body}), Options{Configs: configs, Timeout: 5 * time.Second, Jobs: 2, Replay: replay})
	if err != nil || len(ds) > 0 || res == nil || len(res.Tests) == 0 {
		t.Fatalf("%v %v", err, ds)
	}
	for _, test := range res.Tests {
		if len(test.Runs) != len(configs) || test.Prop == nil {
			t.Fatal(test)
		}
	}
	return res.Tests
}

func TestAutoPropertyShrink(t *testing.T) {
	tests := runAuto(t, `//! prop: cases=10
func test_threshold(x: u64) {
    if x == 1u64 { trap() }
    expect(x < 17u64)
}
//! prop: cases=10
func test_negative(x: i8) { expect(x > -6i8) }
//! prop:
func test_zero(x: bool) { expect(x) }
`, "")
	want := []struct {
		value, replay string
		passed        int
	}{{"17", "11", 1}, {"-6", "fa", 2}, {"false", "-", 0}}
	if len(tests) != len(want) {
		t.Fatal(tests)
	}
	for i, test := range tests {
		p := test.Prop
		if test.Status != "fail" || len(p.Arguments) != 1 || p.Arguments[0].Value != want[i].value || p.Replay != want[i].replay || p.Passed != want[i].passed {
			t.Errorf("%s %s %+v", test.Name, test.Status, p)
		}
	}
}

func TestAutoPropertyReplay(t *testing.T) {
	const body = `func setup() { print_str("s") }
func teardown() { print_str("e") }
//! prop:
func test_all(a: i8, b: i16, c: i32, d: i64, e: isize, f: u8, g: u16, h: u32, i: u64, j: usize, k: bool) {
    expect(a < 0i8 && b < 0i16 && c < 0i32 && d < 0i64 && e < 0isize)
    expect(f == 255u8 && g == 65535u16 && h == 4294967295u32)
    expect(i == 18446744073709551615u64 && j == 18446744073709551615usize && k)
    print_i64(d)
}
`
	test := runAuto(t, body, "80,8000,80000000,8000000000000000,8000000000000000,1ff,ffff,ffffffff,ffffffffffffffff,ffffffffffffffff,3")[0]
	if test.Status != "pass" || test.Prop.Passed != 1 {
		t.Fatal(test)
	}
	for _, r := range test.Runs {
		if r.Stdout != "s-9223372036854775808e" {
			t.Fatal(r)
		}
	}
}

// A new process can see different external state even for the same input.
// A passing rerun must never erase the failure we actually observed.
func TestAutoPropertyOneShotFailure(t *testing.T) {
	t.Chdir(t.TempDir())
	files := srcs(map[string]string{"a_test.kern": `module m
import "std/io"

//! prop:
func test_once(x: u8) {
    if !io.exists("seen") {
        match io.write_file("seen", "yes") {
            Ok(u) => { expect(false) }
            Err(e) => { trap() }
        }
    }
}
`})
	for _, want := range []string{"fail", "pass"} {
		res, ds, err := Execute(files, Options{Configs: AllConfigs[:1], Timeout: time.Second})
		if err != nil || len(ds) > 0 || len(res.Tests) != 1 || res.Tests[0].Status != want {
			t.Fatalf("want %s, got %+v %v %v", want, res, ds, err)
		}
	}
}
