package tests

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// One call site runs twice, first returning the entire payload and then
// the empty arm. Inspect the ordering before LLVM optimizes the local cell.
func TestSelfhostInlineAtomicVariant(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const src = `module demo
func poll_cell(cell: view[Atomic[u64]], replacement: u64) -> Option[u64] {
    v := cell.load(acquire)
    if v == 0u64 { return None }
    cell.store(replacement, release)
    return Some(v)
}
func main() {
    a := Atomic[u64].new(18446744073709551615u64)
    for i in 0usize..2usize {
        match poll_cell(a, 0u64) {
            Some(n) => { print_u64(n) }
            None => { print_str(" empty") }
        }
    }
}
`
	for _, tc := range []struct{ load, store, llvmLoad, llvmStore string }{
		{"acquire", "release", "acquire", "release"},
		{"relaxed", "relaxed", "monotonic", "monotonic"},
		{"seq_cst", "seq_cst", "seq_cst", "seq_cst"},
	} {
		t.Run(tc.load, func(t *testing.T) {
			write("main.kern", strings.NewReplacer("acquire", tc.load, "release", tc.store).Replace(src))
			ir := string(sourceCommand(t, dir, nil, 0, "emit-ir", "--opt=release", "main.kern"))
			if strings.Contains(ir, "call @demo.poll_cell(") {
				t.Fatal("single-site atomic helper remained out of line")
			}
			llvm := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "main.kern"))
			ops := regexp.MustCompile(`(load|store) atomic i64[^\n]+ (\w+), align`).FindAllStringSubmatch(llvm, -1)
			if len(ops) != 2 || ops[0][1] != "load" || ops[0][2] != tc.llvmLoad || ops[1][1] != "store" || ops[1][2] != tc.llvmStore {
				t.Fatalf("unexpected atomic instructions %q", ops)
			}
			if regexp.MustCompile(`call %t\d+ @make\.`).MatchString(llvm) || !strings.Contains(llvm, "freeze i64 %v") {
				t.Fatal("expected an inlined word payload and a direct empty tag")
			}
			if got := string(sourceCommand(t, dir, nil, 0, "run", "--opt=release", "main.kern")); got != "18446744073709551615 empty" {
				t.Fatalf("unexpected payload or store result %q", got)
			}
		})
	}
}

func TestSelfhostInlineVariantLayout(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	// The signed payload belongs to tag 1. A narrow integer, an equally
	// sized record and two alternative payloads require normal helpers.
	const src = `module demo
struct Boxed { x: i64 }
union Value { %s; Number(%s) }
func choose(ok: bool) -> Value {
    if ok { return Number(%s) }
    return %s
}
func main() {
    for i in 0usize..2usize {
        match choose(i == 1usize) {
            %s => { print_str("empty ") }
            Number(n) => { print_i64(%s) }
        }
    }
}
`
	for _, tc := range []struct {
		name, empty, ty, expr, other, pattern, value string
		scalar                                       bool
	}{
		{"signed", "Empty", "i64", "-31i64", "Empty", "Empty", "n", true},
		{"narrow", "Empty", "i32", "-31i32", "Empty", "Empty", "i64(n)", false},
		{"record", "Empty", "Boxed", "Boxed { x: -31i64 }", "Empty", "Empty", "n.x", false},
		{"two payloads", "Empty(u64)", "i64", "-31i64", "Empty(4u64)", "Empty(v)", "n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write("main.kern", fmt.Sprintf(src, tc.empty, tc.ty, tc.expr, tc.other, tc.pattern, tc.value))
			llvm := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "main.kern"))
			if regexp.MustCompile(`call %t\d+ @make\.`).MatchString(llvm) == tc.scalar {
				t.Fatal("wrong constructor path")
			}
			if got := string(sourceCommand(t, dir, nil, 0, "run", "--opt=release", "main.kern")); got != "empty -31" {
				t.Fatalf("unexpected result %q", got)
			}
		})
	}
}

func TestSelfhostInlineSharedAtomic(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("main.kern", `module demo
func read_cell(cell: view[Atomic[u64]]) -> u64 {
    return cell.load(relaxed)
}
func main() {
    a := Atomic[u64].new(9u64)
    print_u64(read_cell(a))
    print_u64(read_cell(a))
}
`)
	ir := string(sourceCommand(t, dir, nil, 0, "emit-ir", "--opt=release", "main.kern"))
	if strings.Count(ir, "call @demo.read_cell(") != 2 {
		t.Fatal("duplicated a shared atomic helper")
	}
}
