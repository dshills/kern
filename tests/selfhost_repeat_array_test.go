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
		release := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "main.kern"))
		if strings.Contains(release, "%repeat.") {
			t.Fatal("odd-length array used a two-half shuffle")
		}
		for _, size := range []string{"48", "72"} {
			if strings.Contains(llvm, ", i64 "+size+", i1 false)") == mixed {
				t.Fatalf("mixed=%v unexpected %s-byte copy decision", mixed, size)
			}
		}
	}
}

// Three words per element exercises a non-power-of-two shuffle. Read all
// lanes after changing the first record to check both halves independently.
func TestSelfhostRepeatedArrayShuffle(t *testing.T) {
	const src = `module main
struct Row { a: u64; b: i64; c: u64 }
func fill(r: Row, other: Row) -> [8]Row {
    return [r, r, r, r, r, r, r, r]
}
func main() {
    rows := fill(Row { a: 1u64, b: -2i64, c: 3u64 }, Row { a: 4u64, b: -5i64, c: 6u64 })
    rows[0usize].a = 9u64
    for i in 0usize..8usize {
        print_u64(rows[i].a)
        print_i64(rows[i].b)
        print_u64(rows[i].c)
    }
    println()
}
`
	checkRepeatedShuffle(t, src, "9-23", "1-23", "4-56", "", "store <12 x i64> %repeat.")
}

// The array alone is exactly 128 bytes. Only the enclosing record uses
// a bulk return. Check that both surrounding fields survive the stores.
func TestSelfhostRepeatedArrayNested(t *testing.T) {
	const src = `module main
struct Pair { a: u64; b: i64 }
struct Block { first: u64; rows: [8]Pair; last: u64 }
func fill(r: Pair, other: Pair) -> Block {
    return Block { first: 7u64, rows: [r, r, r, r, r, r, r, r], last: 8u64 }
}
func main() {
    block := fill(Pair { a: 1u64, b: -2i64 }, Pair { a: 3u64, b: -4i64 })
    block.rows[0usize].a = 9u64
    print_u64(block.first)
    for i in 0usize..8usize {
        print_u64(block.rows[i].a)
        print_i64(block.rows[i].b)
    }
    print_u64(block.last)
    println()
}
`
	checkRepeatedShuffle(t, src, "79-2", "1-2", "3-4", "8", "store <8 x i64> %repeat.")
}

func checkRepeatedShuffle(t *testing.T, src, first, pair, other, end, store string) {
	t.Helper()
	dir, write, _ := selfhostJSONProject(t)
	for _, mixed := range []bool{false, true} {
		program, last := src, pair
		if mixed {
			program = strings.Replace(src, ", r]", ", other]", 1)
			last = other
		}
		write("main.kern", program)
		want := first + strings.Repeat(pair, 6) + last + end + "\n"
		for _, mode := range []string{"--opt=debug", "--opt=release", "--engine=interp"} {
			if got := string(sourceCommand(t, dir, nil, 0, "run", mode, "main.kern")); got != want {
				t.Fatalf("%s mixed=%v got %q, want %q", mode, mixed, got, want)
			}
		}
		for _, args := range [][]string{{"emit-llvm", "main.kern"}, {"emit-llvm", "--release", "main.kern"}} {
			llvm := string(sourceCommand(t, dir, nil, 0, args...))
			wantStores := 0
			if !mixed && args[1] == "--release" {
				wantStores = 2
			}
			if got := strings.Count(llvm, store); got != wantStores {
				t.Fatalf("%v mixed=%v got %d shuffle stores, want %d", args, mixed, got, wantStores)
			}
		}
	}
}
