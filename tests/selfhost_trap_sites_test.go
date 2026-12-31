package tests

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func checkTrapSite(t *testing.T, data []byte, src, expr, kind string) {
	t.Helper()
	got := parseTrap(t, string(data)).Trap
	start := strings.Index(src, expr)
	if start < 0 || got.Kind != kind || filepath.Base(got.File) != "main.kern" || got.Span.Start != start || got.Span.End != start+len(expr) {
		t.Fatalf("want %s at %q [%d,%d), got %s", kind, expr, start, start+len(expr), data)
	}
}

func TestSelfhostLibraryTrapSites(t *testing.T) {
	const prelude = `module demo
import "std/time"
func user(n: u64) -> time.Duration { return time.nanos(n + 1u64) }
func apply(f: func(u64) -> time.Duration, n: u64) -> time.Duration { return f(n) }
`
	// Keep the same library function addressable even in the direct case.
	// A user function of the same type must retain its own failure site.
	for _, tc := range []struct{ name, call, expr string }{
		{"direct", "time.seconds(n)", "time.seconds(n)"},
		{"indirect", "apply(make, n)", "f(n)"},
		{"user", "apply(user, n)", "n + 1u64"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			var src strings.Builder
			src.WriteString(prelude)
			// Cross the 32-function threshold for splitting cached builds.
			for i := 0; i < 34; i++ {
				fmt.Fprintf(&src, "func spare%d() {}\n", i)
			}
			fmt.Fprintf(&src, `func main() {
    make := time.seconds
    other := time.micros
    n := 18446744073709551615u64
    d := %s
    print_u64(d.as_nanos())
}
`, tc.call)
			write("main.kern", src.String())
			for _, mode := range []string{"debug", "release"} {
				for _, engine := range []string{"interp", "native"} {
					data := sourceCommand(t, dir, nil, 134, "run", "--engine="+engine, "--opt="+mode, "main.kern")
					checkTrapSite(t, data, src.String(), tc.expr, "overflow")
				}
			}
			exe := filepath.Join(dir, "split")
			sourceCommand(t, dir, nil, 0, "build", "--cache=objects", "--opt=debug", "-o", exe, "main.kern")
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe)
			cmd.Dir = dir
			data, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil {
				t.Fatal(err)
			}
			if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGABRT {
				t.Fatalf("split build: %v, %s", err, data)
			}
			checkTrapSite(t, data, src.String(), tc.expr, "overflow")
		})
	}
}
