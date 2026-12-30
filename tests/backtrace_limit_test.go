package tests

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// The entry wrapper shares main's name but has a distinct location row.
// Only the user frames count toward the limit, including recursive calls.
func TestBacktraceLimit(t *testing.T) {
	for _, depth := range []int{63, 64, 65} {
		t.Run(fmt.Sprint(depth), func(t *testing.T) {
			src := fmt.Sprintf(`module app
func descend(i: u64) -> u64 {
    if i == 0u64 { trap() }
    return descend(i - 1u64) + 1u64
}
func main() { print_u64(descend(%du64)) }
`, depth-2)
			files := []*source.File{{Name: "app.kern", Bytes: []byte(src)}}
			dir, write, _ := selfhostJSONProject(t)
			write("app.kern", src)
			t.Setenv("KERN_BACKTRACE", "")
			check := func(engine, output string) {
				t.Helper()
				rec, _ := parseBacktrace(t, output)
				bt := rec.Backtrace
				if len(bt.Frames) != min(64, depth) || bt.Truncated != (depth > 64) {
					t.Errorf("%s: %d frames, truncated=%v for depth %d", engine, len(bt.Frames), bt.Truncated, depth)
				}
				for i, f := range bt.Frames {
					want, line := "app.descend", 2
					if i == depth-1 {
						want, line = "app.main", 6
					}
					if f.Function != want || f.Line != line || !strings.HasSuffix(f.File, "app.kern") {
						t.Fatalf("%s: frame %d: %+v", engine, i, f)
					}
				}
			}
			check("interpreter", interpTrap(t, files, "debug", true))
			check("Go native", nativeTrap(t, files, native.Options{Backtrace: true}))
			check("Kern native", string(sourceCommand(t, dir, nil, 134, "run", "--opt=debug", "--backtrace", "--trim-paths", "app.kern")))
		})
	}
}
