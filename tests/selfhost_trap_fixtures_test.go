package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSelfhostTrapFixtures(t *testing.T) {
	// Zero exactly the array, even through an unaligned field address.
	// Exercise a whole out parameter in the same program.
	t.Run("zero array destinations", func(t *testing.T) {
		dir, write, _ := selfhostJSONProject(t)
		write("app.kern", `module app
struct Packet packed { before: u8; data: [5]u64; after: u8 }
func init(o: out [5]u64) { o = zero() }
contract { requires "unaligned access is supported by the target" }
func main() {
    p := Packet { before: 9u8, data: [1u64, 2u64, 3u64, 4u64, 5u64], after: 7u8 }
    var a: [5]u64
    init(out a)
    unsafe {
        p.data = zero()
        print_u64(u64(p.before))
        for i in 0usize..5usize { print_u64(p.data[i]); print_u64(a[i]) }
        print_u64(u64(p.after))
    }
}
`)
		for _, level := range []string{"debug", "release"} {
			if out := sourceCommand(t, dir, nil, 0, "run", "--opt="+level, "app.kern"); string(out) != "900000000007" {
				t.Fatalf("%s array contents and adjacent bytes: %q", level, out)
			}
		}
	})
	t.Setenv("KERN_BACKTRACE", "1")
	t.Setenv("KERN_STACK_BYTES", "8388608")
	for _, name := range []string{"stack_big_frame", "stack_big_frame_ok", "shared_overflow"} {
		path := filepath.Join("trap", name+".kern")
		entry, _ := loadFixture(t, path)
		h := parseHeader(t, entry)
		for _, level := range nativeLevels(h) {
			t.Run(name+"/"+level, func(t *testing.T) {
				dir, write, _ := selfhostJSONProject(t)
				write("app.kern", string(entry.Bytes))
				args := []string{"run", "--backtrace", "--trim-paths", "--opt=" + level}
				if h.testHooks {
					args = append(args, "--test-hooks")
				}
				args = append(args, "app.kern")
				if name == "stack_big_frame_ok" {
					want, err := os.ReadFile(expectedOutput(path, name))
					if err != nil {
						t.Fatal(err)
					}
					if got := sourceCommand(t, dir, nil, 0, args...); !bytes.Equal(got, want) {
						t.Fatalf("bounded recursion printed %q, want %q", got, want)
					}
					return
				}
				out := string(sourceCommand(t, dir, nil, 134, args...))
				tr := parseTrap(t, out).Trap
				bt, _ := parseBacktrace(t, out)
				if tr.Kind != h.code || tr.File != "app.kern" || len(bt.Backtrace.Frames) == 0 {
					t.Fatalf("wrong trap or missing backtrace: %s", out)
				}
				if name == "shared_overflow" {
					call := []byte("s.clone()")
					start := bytes.Index(entry.Bytes, call)
					if tr.Span.Start != start || tr.Span.End != start+len(call) {
						t.Fatalf("overflow should point to clone: %s", out)
					}
				}
			})
		}
	}
}
