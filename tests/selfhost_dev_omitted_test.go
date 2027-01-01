package tests

import (
	"fmt"
	"testing"
)

// A longer omitted body after the last live source span should not replace
// the executable. The same extra line before live code must move its frame.
func TestSelfhostDevOmittedSourceLines(t *testing.T) {
	t.Setenv("KERN_BACKTRACE", "")
	dir, write, _ := selfhostJSONProject(t)
	edit := func(before, after string) {
		write("app.kern", fmt.Sprintf("module app\nfunc before() { %s }\nfunc live() { trap() }\nfunc after() { %s }\n", before, after))
	}
	edit("", "")
	write("app_test.kern", "module app\nfunc test_live() { live() }\n")
	dev := nativeDev(t, dir, "--stdio", "--backtrace", "app.kern")
	check := func(line int, reused bool) {
		t.Helper()
		r := dev("test")
		if r.OK || r.Result == nil || r.Result.Reused != reused || len(r.Result.Failures) != 1 || len(r.Result.Failures[0].Runs) != 1 {
			t.Fatalf("want reused=%v and one failure, got %+v diagnostics %+v", reused, r.Result, r.Diagnostics)
		}
		frames := r.Result.Failures[0].Runs[0].Backtrace.Frames
		if len(frames) != 2 || frames[0].Function != "app.live" || frames[0].Line != line {
			t.Fatalf("want app.live at line %d, got %+v", line, frames)
		}
	}
	check(3, false)
	const extra = "\n    expect(true)"
	edit("", extra)
	check(3, true)
	edit(extra, extra)
	check(4, false)
	edit(extra, "")
	check(4, true)
}
