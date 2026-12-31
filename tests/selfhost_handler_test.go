package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The selected handler owns the output, even with backtraces enabled.
// A second trap inside it must stop immediately.
func TestSelfhostTrapHandler(t *testing.T) {
	t.Setenv("KERN_BACKTRACE", "1")
	t.Run("restore default", func(t *testing.T) {
		dir, write, _ := selfhostJSONProject(t)
		write("app.kern", `module app
func report(info: view[TrapInfo]) { print_str("unexpected handler") }
func main() {
    original := trap.set_handler(report)
    replaced := trap.set_handler(original)
    trap()
}
`)
		out := sourceCommand(t, dir, nil, 134, "run", "--opt=debug", "--trim-paths", "app.kern")
		interpreted := sourceCommand(t, dir, nil, 134, "run", "--engine=interp", "--opt=debug", "--trim-paths", "app.kern")
		if !bytes.Equal(interpreted, out) {
			t.Fatalf("restored handler differs in interpreter: %s vs native: %s", interpreted, out)
		}
		bt, _ := parseBacktrace(t, string(out))
		if parseTrap(t, string(out)).Trap.Kind != "explicit" || functions(bt) != "app.main" {
			t.Fatalf("default handler did not resume: %s", out)
		}
	})
	for _, name := range []string{"handler_nested", "handler_overflow", "handler_previous", "handler_nested_ok", "handler_overflow_ok"} {
		src, err := os.ReadFile(filepath.Join("trap", name+".kern"))
		if err != nil {
			t.Fatal(err)
		}
		status, want := 134, ""
		switch name {
		case "handler_nested":
			want = "in handler\n"
		case "handler_overflow":
			want = fmt.Sprintf("handler: overflow\n%d\n", bytes.Index(src, []byte("x + 1u8")))
		case "handler_previous":
			want = "the first handler\n"
		case "handler_nested_ok":
			status, want = 0, "2\n"
		case "handler_overflow_ok":
			status, want = 0, "255\n"
		}
		for _, level := range []string{"debug", "release"} {
			t.Run(name+"/"+level, func(t *testing.T) {
				dir, write, _ := selfhostJSONProject(t)
				write("app.kern", string(src))
				out := sourceCommand(t, dir, nil, status, "run", "--backtrace", "--opt="+level, "app.kern")
				interpreted := sourceCommand(t, dir, nil, status, "run", "--engine=interp", "--backtrace", "--opt="+level, "app.kern")
				if string(interpreted) != want {
					t.Errorf("interpreter handler output %q, want %q", interpreted, want)
				}
				if string(out) != want {
					t.Fatalf("handler output %q, want %q", out, want)
				}
			})
		}
	}
}
