package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Compare the actual stream of guest side effects, including shrink probes,
// rather than inferring the execution order from the final verdict alone.
func TestSelfhostJITPropertyOrder(t *testing.T) {
	jitRunner(t)
	const app = "module app\nfunc main() {}\n"
	const src = `module app
import "std/io"
thread_local seen: bool = false
func record(x: u8) {
    match io.open_append("trace") {
        Ok(f) => {
            data := [x]
            match f.write_all(data) { Ok(u) => {}; Err(e) => trap() }
            match f.close() { Ok(u) => {}; Err(e) => trap() }
        }
        Err(e) => trap()
    }
}
//! prop: cases=23 seed=37
func test_limits(x: u8) {
    expect(!seen)
    seen = true
    match io.read_stdin() {
        Ok(data) => expect(data.len() == 0usize)
        Err(e) => trap()
    }
    record(x)
    expect(x < 17u8)
}
`
	var reference []string
	for _, warm := range []string{"0", "1"} {
		t.Setenv("KERN_DEV_JIT_PREWARM", warm)
		dir, write, dev := jitTests(t, app, src, "--engine=jit", "--jobs=4")
		var got []string
		run := func(pass bool) devReply {
			t.Helper()
			write("trace", "")
			r := dev("test")
			if r.OK != pass || len(r.Diagnostics) != 0 || r.Result.Tests == nil || r.Result.Tests.Pass+r.Result.Tests.Fail != 1 {
				t.Fatalf("unexpected reply: %+v %v", r.Result, r.Diagnostics)
			}
			trace, err := os.ReadFile(filepath.Join(dir, "trace"))
			if err != nil || len(trace) == 0 {
				t.Fatalf("trace %x, err %v", trace, err)
			}
			got = append(got, fmt.Sprintf("%x cases=%d retries=%d saved=%d", trace, r.Result.Cases, r.Result.Retries, r.Result.Regressions))
			if !pass {
				f := r.Result.Failures[0]
				if f.Prop == nil || !reflect.DeepEqual(f.Prop.Counterexample, []uint64{17}) {
					t.Fatalf("unexpected counterexample: %+v", f.Prop)
				}
				got = append(got, fmt.Sprintf("%+v", f.Prop))
			}
			return r
		}
		run(false)
		if r := run(false); r.Result.Retries != 1 {
			t.Fatal("missing retry")
		}
		if r := dev("capture"); !r.OK || len(r.Result.Captured) != 1 {
			t.Fatalf("capture: %+v", r)
		}
		if r := run(false); r.Result.Regressions != 1 {
			t.Fatal("missing regression")
		}
		write("app_test.kern", strings.Replace(src, "x < 17u8", "true", 1))
		if r := run(true); r.Result.Cases != 23 || r.Result.Regressions != 1 {
			t.Fatalf("repair: %+v", r.Result)
		}
		if warm == "0" {
			reference = got
		} else if !reflect.DeepEqual(got, reference) {
			t.Fatalf("startup changed property execution:\n%v\n%v", reference, got)
		}
	}
}

// A helper without the greeting must not consume a case. A helper that
// accepted the request may already have run it, even without a verdict.
func TestSelfhostJITPropertyHandoff(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("macOS arm64 only")
	}
	const app = "module app\nfunc main() {}\n"
	const src = "module app\n//! prop: cases=5 seed=42\nfunc test_x(x: u8) { expect(true) }\n"
	for _, tc := range []struct {
		name, standby string
		submitted     bool
	}{
		{"unsupported", "exit 125", false},
		{"dead", "kill -9 $$", false},
		{"legacy", "printf 1; cat >/dev/null; exit 125", false},
		{"slow link", "printf 1P; sleep 0.12; printf 2; tail -c 1 >> received; exit 125", true},
		{"submitted", "printf 12; tail -c 1 >> received; exit 125", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := filepath.Join(t.TempDir(), "runner")
			script := `#!/bin/sh
if [ "$1" = --kern-standby ]; then
    echo "$KERN_PROP_TAPE" >> standbys
    ` + tc.standby + `
fi
# The program rejects an argument that is not a test, without running one.
if [ "$1" = --kern-jit-supervisor ]; then exit 2; fi
echo "$KERN_PROP_TAPE" >> cases
echo kern-test-ready >&2
exit 0
`
			if err := os.WriteFile(runner, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("KERN_DEV_JIT", runner)
			t.Setenv("KERN_DEV_JIT_PREWARM", "1")
			dir, _, dev := jitTests(t, app, src, "--engine=jit", "--jobs=2")
			r := dev("test")
			if tc.submitted {
				// Launch itself can miss the 50 ms greeting under load.
				// Allow two fresh sessions, but require a real dispatch.
				for attempt := 0; tc.name == "slow link" && r.OK && attempt < 2; attempt++ {
					if r.Result.Cases != 5 {
						t.Fatal(r.Result)
					}
					dir, _, dev = jitTests(t, app, src, "--engine=jit", "--jobs=2")
					r = dev("test")
				}
				// A slow greeting can expire before the request is sent.
				// In that case only cold starts are legal.
				data, err := os.ReadFile(filepath.Join(dir, "received"))
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				if !strings.Contains(string(data), "G") {
					if tc.name == "slow link" {
						t.Fatal("acknowledged link fell back before dispatch")
					}
					if !r.OK || r.Result.Cases != 5 {
						t.Fatal(r)
					}
					t.Log("helper unavailable before dispatch")
					return
				}
				if r.OK || len(r.Diagnostics) != 1 || !strings.Contains(r.Diagnostics[0].Message, "BUILD_LINK") {
					t.Fatal(r)
				}
				if _, err := os.Stat(filepath.Join(dir, "cases")); !os.IsNotExist(err) {
					t.Fatalf("unexpected fallback: %v", err)
				}
				return
			}
			if !r.OK || r.Result.Cases != 5 {
				t.Fatal(r)
			}
			if r = dev("test"); !r.OK || r.Result.Cases != 5 {
				t.Fatal(r)
			}
			data, err := os.ReadFile(filepath.Join(dir, "cases"))
			cases := strings.Fields(string(data))
			if err != nil || len(cases) != 10 || !reflect.DeepEqual(cases[:5], cases[5:]) {
				t.Fatalf("cases %q %v", data, err)
			}
			// A queued spare might be reaped before its script starts.
			idle, err := os.ReadFile(filepath.Join(dir, "standbys"))
			starts := strings.Fields(string(idle))
			if err != nil || len(starts) < 1 || len(starts) > 2 || !slices.Contains(starts, cases[0]) {
				t.Fatalf("standbys %q %v", idle, err)
			}
		})
	}
}
