package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
)

func TestSelfhostDevTargetEdits(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	manifest := func(target string) {
		write("kern.mod", fmt.Sprintf(`{"entry":"app.kern","target":%q}`, target))
	}
	host := native.HostTriple()
	foreign := "x86_64-unknown-linux-gnu"
	if host == foreign {
		foreign = "aarch64-unknown-linux-gnu"
	}
	manifest(host)
	write("app.kern", "module app\nfunc main() { print_u64(42u64) }\n")
	write("app_test.kern", "module app\nfunc test_ok() { expect(true) }\n")
	dev := nativeDev(t, dir, "--stdio", "-o", "demo")
	verify := func(want string) {
		t.Helper()
		if r := dev("check"); !r.OK || r.Result == nil || r.Result.Modules != 1 {
			t.Fatalf("check: %+v %v", r.Result, r.Diagnostics)
		}
		if r := dev("test"); !r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Pass != 1 {
			t.Fatalf("test: %+v %v", r.Result, r.Diagnostics)
		}
		if r := dev("run"); !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != want {
			t.Fatalf("run: %+v %v", r.Result, r.Diagnostics)
		}
	}
	verify("42")
	// A manifest edit invalidates both snapshots before either the
	// previous executable or the newly edited application can run.
	manifest(foreign)
	write("app.kern", "module app\nfunc main() { print_u64(43u64) }\n")
	for _, action := range []string{"run", "build", "check", "test"} {
		r := dev(action)
		if r.OK || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "PROJECT_INVALID" || r.Diagnostics[0].File != "kern.mod" ||
			r.Result == nil || r.Result.Modules != 0 || r.Result.Reused || r.Result.Run != nil || r.Result.Tests != nil {
			t.Fatalf("%s: %+v %v", action, r.Result, r.Diagnostics)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "demo")); !os.IsNotExist(err) {
		t.Fatalf("foreign build published output: %v", err)
	}
	manifest(host)
	verify("43")
	if r := dev("build"); !r.OK || r.Result == nil || !r.Result.Reused || r.Result.Output != "demo" {
		t.Fatalf("repaired build: %+v %v", r.Result, r.Diagnostics)
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	// Recheck after the manifest edit. The implicit host now produces
	// exactly the same link inputs as the explicit host.
	if r := dev("run"); !r.OK || r.Result == nil || !r.Result.Reused || len(r.Result.Rechecked) != 1 ||
		r.Result.Rechecked[0] != "app" || r.Result.Run == nil || r.Result.Run.Stdout != "43" {
		t.Fatalf("removed target: %+v %v", r.Result, r.Diagnostics)
	}
	write("app.kern", "module app\nfunc main() { print_u64(44u64) }\n")
	if r := dev("run"); !r.OK || r.Result == nil || r.Result.Reused || r.Result.Run == nil || r.Result.Run.Stdout != "44" {
		t.Fatalf("implicit target source edit: %+v %v", r.Result, r.Diagnostics)
	}
}

func TestSelfhostDevTargetNamedFile(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("app.kern", "module app\nfunc main() {}\n")
	write("kern.mod", `{"target":"wasm32"}`)
	ds := run(2, &struct{}{}, "dev", "--json", "--once", "--check-only", "app.kern")
	if len(ds) != 1 || ds[0].Code != "WASM_ENTRY" || ds[0].File != "app.kern" {
		t.Fatalf("named entry ignored manifest target: %v", ds)
	}
	ds = run(2, nil, "dev", "--json", "--once", "--check-only", "--target="+native.HostTriple(), "app.kern")
	if len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
		t.Fatalf("unexpected dev target flag: %v", ds)
	}
}
