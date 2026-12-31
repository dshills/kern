package tests

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func TestSelfhostDevFreestanding(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const image = `{"entry":"app.kern","env":"freestanding","board":"board.c","heap_bytes":32768}`
	const good = "module app\nimport \"std/time\"\nfunc clock() -> u64 { return 1u64 }\nfunc main() { print_u64(clock()) }\n"
	const bad = "module app\nimport \"std/time\"\nfunc clock() -> u64 { return time.wall_nanos() }\nfunc main() { print_u64(clock()) }\n"
	write("kern.mod", image)
	write("app.kern", good)
	write("app_test.kern", "module app\nimport \"std/time\"\nfunc test_host() { print_u64(time.wall_nanos()) }\n")
	t.Setenv("KERN_FRONT", frontBinaryAt(t, "debug"))
	t.Setenv("PATH", t.TempDir())
	run(0, new(any), "dev", "--once", "--check-only", "--json")
	dev := nativeDev(t, dir, "--stdio", "-o", "image")
	check := func(action string, code diag.Code) devReply {
		t.Helper()
		r := dev(action)
		if r.Result == nil || r.Result.Tests != nil || r.Result.Run != nil || r.Result.Reused ||
			(code == "" && (!r.OK || len(r.Diagnostics) != 0)) ||
			(code != "" && (r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != code)) {
			t.Fatalf("%s: want %s, got %+v %v", action, code, r.Result, r.Diagnostics)
		}
		return r
	}
	check("check", "")
	if r := check("check", ""); r.Result.Hits != 1 {
		t.Fatalf("unchanged image missed cache: %+v", r.Result)
	}
	for _, action := range []string{"test", "run", "build"} {
		check(action, "CLI_INVALID_FLAGS")
	}
	if _, err := os.Stat(filepath.Join(dir, "image")); !os.IsNotExist(err) {
		t.Fatalf("unexpected image: %v", err)
	}
	traced := nativeDev(t, dir, "--stdio", "--backtrace")
	if r := traced("check"); r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "CLI_INVALID_FLAGS" {
		t.Fatalf("accepted freestanding backtrace: %v", r.Diagnostics)
	}
	// A change to a helper must recheck availability through unchanged
	// production callers. Test-only hosted calls are allowed.
	write("app.kern", bad)
	want := run(2, new(any), "check")
	for range 2 {
		if r := check("check", "ENV_HOSTED_ONLY"); !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("dev diagnostics %v, standalone check %v", r.Diagnostics, want)
		}
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	check("check", "")
	write("kern.mod", `{"entry":"app.kern","env":"freestanding","target":"x86_64-unknown-none-elf","opt":"release"}`)
	check("check", "ENV_HOSTED_ONLY")
	write("app.kern", good)
	check("check", "")
	write("kern.mod", `{"entry":"app.kern","env":"freestanding","target":"x86_64-unknown-linux-gnu"}`)
	check("check", "CLI_INVALID_FLAGS")
	write("kern.mod", image)
	check("check", "")
}
