package tests

import (
	"strings"
	"testing"
)

// A seven-element array copies two records, then the remaining three.
// Changing the last source must disable the prefix optimization.
func TestSelfhostRepeatedArray(t *testing.T) {
	const src = `module main
struct Row { a: u64; b: u64; c: u64 }
func main() {
    r := Row { a: 1u64, b: 2u64, c: 3u64 }
    other := Row { a: 4u64, b: 5u64, c: 6u64 }
    rows := [r, r, r, r, r, r, r]
    rows[0usize].a = 9u64
    for i in 0usize..7usize {
        print_u64(rows[i].a)
        print_u64(rows[i].b)
        print_u64(rows[i].c)
    }
    println()
}
`
	dir, write, _ := selfhostJSONProject(t)
	for _, mixed := range []bool{false, true} {
		program, last := src, "123"
		if mixed {
			program = strings.Replace(src, ", r]", ", other]", 1)
			last = "456"
		}
		write("main.kern", program)
		want := "923" + strings.Repeat("123", 5) + last + "\n"
		for _, mode := range []string{"--opt=debug", "--opt=release", "--engine=interp"} {
			if got := string(sourceCommand(t, dir, nil, 0, "run", mode, "main.kern")); got != want {
				t.Fatalf("%s mixed=%v got %q, want %q", mode, mixed, got, want)
			}
		}
		llvm := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "main.kern"))
		for _, size := range []string{"48", "72"} {
			if strings.Contains(llvm, ", i64 "+size+", i1 false)") == mixed {
				t.Fatalf("mixed=%v unexpected %s-byte copy decision", mixed, size)
			}
		}
	}
}
