package tests

import (
	"strings"
	"testing"
)

func checkNativeRetry(t *testing.T, r devReply, generated, retries int, previous, replay string) {
	t.Helper()
	x := r.Result
	if x == nil || x.Tests == nil || len(r.Diagnostics) != 0 || x.Cases != generated || x.Retries != retries ||
		r.OK != (replay == "") {
		t.Fatalf("want cases=%d retries=%d replay=%q, got %+v %v", generated, retries, replay, x, r.Diagnostics)
	}
	if replay == "" {
		if x.Tests.Pass == 0 || len(x.Failures) != 0 {
			t.Fatalf("expected passing tests, got %+v", x)
		}
		return
	}
	if x.Tests.Fail != 1 || len(x.Failures) != 1 || x.Failures[0].Prop == nil {
		t.Fatalf("expected one failing property, got %+v", x)
	}
	p := x.Failures[0].Prop
	if p.Previous != previous || p.Replay != replay {
		t.Fatalf("want previous=%q replay=%q, got %+v", previous, replay, p)
	}
}

func TestSelfhostDevRetry(t *testing.T) {
	for _, opt := range []string{"debug", "release"} {
		t.Run(opt, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			const src = "module demo\n//! prop: cases=4\nfunc test_bug(x: u64) { expect(x < 17u64) }\n"
			write("p_test.kern", src)
			dev := nativeDev(t, dir, "--stdio", "--opt="+opt, "p_test.kern")
			checkNativeRetry(t, dev("test"), 2, 0, "", "11")
			r := dev("test")
			checkNativeRetry(t, r, 0, 1, "fail", "11")
			if !r.Result.Reused {
				t.Fatal("retry should reuse the compiled test binary")
			}
			write("p_test.kern", strings.Replace(src, "17u64", "18u64", 1))
			if r := dev("check"); !r.OK {
				t.Fatal(r)
			}
			checkNativeRetry(t, dev("test"), 2, 1, "pass", "12")
			write("p_test.kern", strings.Replace(src, "x < 17u64", "x == x", 1))
			checkNativeRetry(t, dev("test"), 4, 1, "", "")
			checkNativeRetry(t, dev("test"), 4, 0, "", "")
		})
	}
}

func TestSelfhostDevRetryWatch(t *testing.T) {
	dir, _, _ := selfhostJSONProject(t)
	const first = "//! prop: cases=3\nfunc test_first(x: u8) { expect(x < 10u8) }\n"
	const second = "//! prop: cases=3\nfunc test_second(x: u8) { expect(x < 20u8) }\n"
	watchSave(t, dir, "p_test.kern", "module app\n"+first+second)
	read := nativeDev(t, dir, "--json", "p_test.kern")
	r := read("test")
	if r.OK || r.Result == nil || len(r.Result.Failures) != 2 || r.Result.Cases != 4 || r.Result.Retries != 0 {
		t.Fatalf("expected two initial failures, got %+v", r.Result)
	}
	// Reorder both properties. Only the second still fails on its own
	// previous input, which now shrinks further from 20 to 15.
	watchSave(t, dir, "p_test.kern", "module app\n"+strings.Replace(second, "20u8", "15u8", 1)+strings.Replace(first, "x < 10u8", "true", 1))
	r = read("test")
	checkNativeRetry(t, r, 3, 2, "fail", "f")
	if r.Result.Failures[0].Name != "app.test_second" {
		t.Fatal(r.Result.Failures)
	}
}

func TestSelfhostDevRetryIdentity(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	dev := nativeDev(t, dir, "--stdio", "p_test.kern")
	for _, step := range []struct {
		params, options string
		retry           bool
	}{
		{"a: u8, b: u8", "", false},
		{"a: u8, b: u8", "seed=42 range.a=0..=9", true},
		{"b: u8, a: u8", "", false},
		{"b: u8, c: u8", "", false},
		{"b: u8, c: i8", "", false},
		{"b: u8, c: i8", "", true},
	} {
		write("p_test.kern", "module app\n//! prop: cases=2 "+step.options+"\nfunc test_bug("+step.params+") { expect(false) }\n")
		if step.retry {
			checkNativeRetry(t, dev("test"), 0, 1, "fail", "-")
		} else {
			checkNativeRetry(t, dev("test"), 1, 0, "", "-")
		}
	}
	write("p_test.kern", "module app\n//! prop: cases=2 range.b=1..=9\nfunc test_bug(b: u8, c: i8) { expect(b > 0u8) }\n")
	checkNativeRetry(t, dev("test"), 2, 0, "", "")
	write("p_test.kern", "module app\n//! prop: cases=2\nfunc test_bug() { expect(false) }\n")
	for range 2 {
		checkNativeRetry(t, dev("test"), 1, 0, "", "-")
	}
}

func TestSelfhostDevRetryAffected(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const app = "module app\nfunc value() -> u8 { return 1u8 }\n"
	write("app.kern", app)
	write("app_test.kern", `module app
func test_never() {}
func test_change() { expect(value() > 0u8) }
//! prop: cases=3
func test_bug(x: u8) { expect(x < 10u8) }
`)
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "app.kern")
	checkNativeRetry(t, dev("test"), 2, 0, "", "a")
	write("app.kern", strings.Replace(app, "1u8", "false", 1))
	if r := dev("test"); r.OK || len(r.Diagnostics) == 0 {
		t.Fatalf("expected failed compilation, got %+v", r)
	}
	write("app.kern", strings.Replace(app, "1u8", "2u8", 1))
	r := dev("test")
	checkNativeRetry(t, r, 0, 1, "fail", "a")
	expectSelection(t, r, "affected", 1, 1, 1, "change", "bug")
	if r.Result.Selection.Reasons["app.test_bug"].Reason != "previous_failure" {
		t.Fatal(r.Result.Selection)
	}
}

func TestSelfhostDevRetryCorpus(t *testing.T) {
	const bad = "module app\n//! prop: cases=3\nfunc test_bug(x: u8) { expect(x < 10u8) }\n"
	for _, mode := range []string{"manual", "automatic", "replay"} {
		t.Run(mode, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			write("p_test.kern", bad)
			args := []string{"--stdio", "--run=bug"}
			switch mode {
			case "automatic":
				args = append(args, "--capture")
			case "replay":
				args = append(args, "--replay=b")
			}
			dev := nativeDev(t, dir, append(args, "p_test.kern")...)
			if mode == "replay" {
				for range 2 {
					checkNativeRetry(t, dev("test"), 1, 0, "", "b")
				}
				return
			}
			r := dev("test")
			checkNativeRetry(t, r, 2, 0, "", "a")
			if mode == "manual" {
				checkNativeRetry(t, dev("test"), 0, 1, "fail", "a")
				r = dev("capture")
				if !r.OK {
					t.Fatal(r)
				}
			}
			if r.Result == nil || len(r.Result.Captured) != 1 {
				t.Fatalf("missing captured failure %+v", r.Result)
			}
			r = dev("test")
			checkNativeRetry(t, r, 0, 0, "", "a")
			if r.Result.Regressions != 1 {
				t.Fatal(r.Result)
			}
			write("p_test.kern", strings.Replace(bad, "x < 10u8", "true", 1))
			r = dev("test")
			checkNativeRetry(t, r, 3, 0, "", "")
			if r.Result.Regressions != 1 {
				t.Fatal(r.Result)
			}
		})
	}
}
