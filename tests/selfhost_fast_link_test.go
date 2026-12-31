package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSelfhostDevFastLinker(t *testing.T) {
	runSession := func(t *testing.T, mode string, wantFast bool, values ...int) {
		t.Helper()
		t.Setenv("KERN_DEV_LINKER", mode)
		dir, write, _ := selfhostJSONProject(t)
		write("kern.mod", `{"entry":"app.kern"}`)
		dev := nativeDev(t, dir, "--stdio")
		for _, n := range values {
			write("app.kern", fmt.Sprintf("module app\nfunc main() { print_u64(%du64) }\n", n))
			r := dev("run")
			if !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != fmt.Sprint(n) || r.Result.Reused {
				t.Fatalf("mode=%s value=%d: unexpected reply %+v diagnostics %+v", mode, n, r.Result, r.Diagnostics)
			}
			if o := r.Result.Objects; o == nil || o.FastLink != wantFast {
				t.Fatalf("mode=%s value=%d: expected fast_link=%t, got %+v", mode, n, wantFast, o)
			}
		}
	}

	t.Run("lld", func(t *testing.T) {
		worker := os.Getenv("KERN_DEV_LINKER")
		if !filepath.IsAbs(worker) {
			t.Skip("set KERN_DEV_LINKER to the built kern-lld-worker")
		}
		runSession(t, worker, true, 10, 11, 12)
	})
	t.Run("broken", func(t *testing.T) {
		worker := filepath.Join(t.TempDir(), "broken linker")
		if err := os.WriteFile(worker, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
		runSession(t, worker, false, 30, 31)
	})
	t.Run("invalid-output", func(t *testing.T) {
		if !(runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" || runtime.GOOS == "linux" && runtime.GOARCH == "amd64") {
			t.Skip("unsupported host")
		}
		worker := filepath.Join(t.TempDir(), "bad linker")
		// Report success with a truncated executable. The driver must
		// discard it, retry the real linker and retire this child.
		const script = `#!/bin/sh
set -e
read -r magic
test "$magic" = KERNLLD1
read -r size
file=$(dd bs=1 count="$size" 2>/dev/null)
out=$(tr '\000' '\n' < "$file" | awk '$0 == "-o" {getline; print; exit}')
printf bad > "$out"
chmod +x "$out"
printf X >> "$0.calls"
printf 1
`
		if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		runSession(t, worker, false, 40, 41)
		calls, err := os.ReadFile(worker + ".calls")
		if os.IsNotExist(err) {
			t.Skip("toolchain did not produce a supported link job")
		}
		if err != nil || string(calls) != "X" {
			t.Fatalf("expected one bad reply, got %q (%v)", calls, err)
		}
	})
	t.Run("system", func(t *testing.T) {
		runSession(t, "system", false, 20, 21)
	})
}
