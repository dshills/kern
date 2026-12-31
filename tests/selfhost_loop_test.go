package tests

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// Inspect the hint before LLVM chooses whether to unroll. Two live
// functions in one module must have distinct, self-referencing loop IDs.
func TestSelfhostArrayLoopHint(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const program = `module demo
func step(acc: u64, x: u64) -> u64 { return wrapping_add(wrapping_mul(acc ^ x, 5u64), 1u64) }
func fold(xs: view[[8]u64], seed: u64) -> u64 {
    acc := seed
    for i in 0usize..8usize {
        acc = step(step(acc, xs[i]), xs[i])
    }
    return acc
}
func sum(xs: view[[8]u64], seed: u64) -> u64 {
    acc := seed
    for i in 0usize..8usize {
        acc = step(acc, step(xs[i], seed))
    }
    return acc
}
func main() {
    a := [1u64,2u64,3u64,4u64,5u64,6u64,7u64,8u64]
    print_u64(sum(a, sum(a, fold(a, fold(a, 0u64)))))
}
`
	write("main.kern", program)
	llvm := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "main.kern"))
	ids := regexp.MustCompile(`br label %b\d+, !llvm\.loop !(\d+)`).FindAllStringSubmatch(llvm, -1)
	if len(ids) != 2 || ids[0][1] == ids[1][1] {
		t.Fatalf("expected two distinct loop hints, got %v", ids)
	}
	for _, id := range ids {
		node := fmt.Sprintf(`!%s = distinct !{!%s, !{!"llvm.loop.unroll.count", i32 4}}`, id[1], id[1])
		if !strings.Contains(llvm, node) {
			t.Fatalf("missing loop metadata %s", node)
		}
	}
	if debug := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "main.kern")); strings.Contains(debug, "!llvm.loop") {
		t.Fatal("debug loop received release hint")
	}
	step := func(a, b uint64) uint64 { return (a^b)*5 + 1 }
	var want uint64
	for round := 0; round < 4; round++ {
		seed := want
		for x := uint64(1); x <= 8; x++ {
			if round < 2 {
				want = step(step(want, x), x)
			} else {
				want = step(want, step(x, seed))
			}
		}
	}
	if got := string(sourceCommand(t, dir, nil, 0, "run", "--opt=release", "main.kern")); got != fmt.Sprint(want) {
		t.Fatalf("got %q, want %d", got, want)
	}
	for _, change := range [][2]string{
		{"..8usize", "..7usize"},
		{"0usize..", "1usize.."},
		{"xs[i]", "xs[i & 1usize]"},
	} {
		write("main.kern", strings.ReplaceAll(program, change[0], change[1]))
		llvm := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "main.kern"))
		if strings.Contains(llvm, "!llvm.loop") {
			t.Fatalf("unexpected hint after replacing %q with %q", change[0], change[1])
		}
	}
}
