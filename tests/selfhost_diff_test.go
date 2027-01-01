package tests

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// genLoopExits checks every prefix of a digit sequence. The expected
// decimal numbers come from the generator, independently of both compilers.
// Different prefixes leave the same loop by return or by initializing
// answer on a break. A nested break must never reach the outer exit.
func genLoopExits(r *rand.Rand) string {
	var src, checks strings.Builder
	src.WriteString(`module demo
func prefix(stop: usize) -> u64 {
    var answer: u64
    i := 0usize
    n := 0u64
    while (true) {
        i = i + 1usize
`)
	// Shuffle all three exit shapes into every program.
	exits := []int{0, 1, 2, 0, 1, 2, r.Intn(3), r.Intn(3)}
	r.Shuffle(len(exits), func(i, j int) { exits[i], exits[j] = exits[j], exits[i] })
	n := 0
	for step, exit := range exits {
		i := step + 1
		digit := 1 + r.Intn(9)
		n = n*10 + digit
		fmt.Fprintf(&checks, "    expect(prefix(%dusize) == %du64)\n", i, n)
		fmt.Fprintf(&src, "        if i == %dusize {\n", i)
		update := fmt.Sprintf("n = n * 10u64 + %du64", digit)
		if r.Intn(2) == 0 {
			update = "while true { " + update + "; break }"
		}
		fmt.Fprintf(&src, "            %s\n", update)
		switch exit {
		case 0:
			src.WriteString("            if stop == i { return n }; continue\n")
		case 1:
			src.WriteString("            if stop != i { continue }; answer = n; break\n")
		case 2:
			src.WriteString("            if stop == i { answer = n; break } else { continue }\n")
		}
		src.WriteString("        }\n")
	}
	src.WriteString("        trap()\n    }\n    return answer\n}\nfunc main() {\n")
	src.WriteString(checks.String())
	src.WriteString("}\n")
	return src.String()
}

// Exercise expanded helper chains at a loop call site. A mutable counter
// checks argument evaluation and repeated early returns test the new joins.
// Compute every expected value here, independently of either lowerer.
func genInlineGuards(r *rand.Rand) string {
	var src strings.Builder
	n, cutoff, offset := 2+r.Intn(8), r.Intn(8), r.Intn(3)
	fallback, special, scale := r.Intn(100), r.Intn(100), 1+r.Intn(10)
	fmt.Fprintf(&src, `module demo
func visit(i: usize, count: edit[u64]) -> usize {
    count = count + 1u64
    return i + %dusize
}
func pick(xs: view[]u64, j: usize) -> u64 {
    if j >= len(xs) { return %du64 }
    if j < %dusize { return %du64 }
    return xs[j]
}
func scaled(xs: view[]u64, j: usize) -> u64 {
    return pick(xs, j) * %du64
}
func main() {
    xs := [`, offset, fallback, cutoff, special, scale)
	values := make([]int, n)
	for i := range values {
		values[i] = r.Intn(1000)
		if i > 0 {
			src.WriteString(",")
		}
		fmt.Fprintf(&src, "%du64", values[i])
	}
	fmt.Fprintf(&src, `]
    count := 0u64
    for i in 0usize..%dusize {
        value := scaled(xs, visit(i, count))
`, n+1)
	for i := 0; i <= n; i++ {
		j, want := i+offset, fallback
		if j < n {
			want = values[j]
			if j < cutoff {
				want = special
			}
		}
		fmt.Fprintf(&src, "        if i == %dusize { expect(value == %du64) }\n", i, want*scale)
	}
	fmt.Fprintf(&src, "    }\n    expect(count == %du64)\n    print_u64(count)\n}\n", n+1)
	return src.String()
}

// The initial cursor is unchecked. Each subsequent value either
// decreases or wraps into a fixed array. Check the order of the reads
// independently of the interpreter, including zero trips with a bad index.
func genCursorGuards(r *rand.Rand) string {
	var src strings.Builder
	n := 2 << r.Intn(3)
	stride := 1 + r.Intn(n+1)
	update := fmt.Sprintf("(k + %dusize) %% %dusize", stride, n)
	if r.Intn(2) == 0 {
		update = fmt.Sprintf("(k + %dusize) & %dusize", stride, n-1)
	}
	fmt.Fprintf(&src, `module demo
func walk(xs: view[[%d]u64], start: usize, count: usize) -> u64 {
    k := start
    v := 0u64
    for step in 0usize..count {
        digit := xs[k]
        v = v * 10u64 + digit
        k = %s
    }
    return v
}
func reverse(xs: view[]u64, start: usize, stop: usize) -> u64 {
    k := start
    v := 0u64
    while k > stop {
        digit := xs[k - 1usize]
        v = v * 10u64 + digit
        k = k - 1usize
    }
    return v
}
func main() {
    xs := [`, n, update)
	digits := make([]int, n)
	for i := range digits {
		digits[i] = 1 + r.Intn(9)
		if i > 0 {
			src.WriteString(",")
		}
		fmt.Fprintf(&src, "%du64", digits[i])
	}
	fmt.Fprintf(&src, "]\n    expect(walk(xs, %dusize, 0usize) == 0u64)\n", n+1)
	fmt.Fprintf(&src, "    expect(reverse(xs, %dusize, %dusize) == 0u64)\n", n+2, n+2)
	for i := range digits {
		steps := 1 + r.Intn(12)
		var forward, backward uint64
		for j := 0; j < steps; j++ {
			forward = forward*10 + uint64(digits[(i+j*stride)%n])
		}
		for j := n - 1; j >= i; j-- {
			backward = backward*10 + uint64(digits[j])
		}
		fmt.Fprintf(&src, "    expect(walk(xs, %dusize, %dusize) == %du64)\n", i, steps, forward)
		fmt.Fprintf(&src, "    expect(reverse(xs, %dusize, %dusize) == %du64)\n", n, i, backward)
	}
	src.WriteString("}\n")
	return src.String()
}

// Exercise the independent Kern lowerer and emitter with seeded programs.
// A failing subtest names its seed.
func TestSelfhostDifferential(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := frontBinary(t)
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	count, start := 4, int64(1)
	if s := os.Getenv("KERN_DIFF_PROGRAMS"); s != "" {
		count, err = strconv.Atoi(s)
		if err != nil || count <= 0 {
			t.Fatalf("KERN_DIFF_PROGRAMS=%q", s)
		}
	}
	if s := os.Getenv("KERN_DIFF_SEED"); s != "" {
		start, err = strconv.ParseInt(s, 10, 64)
		if err != nil {
			t.Fatalf("KERN_DIFF_SEED=%q", s)
		}
	}
	for _, mode := range []string{"-O0", "-O2"} {
		obj := filepath.Join(t.TempDir(), "rt.o")
		if log, err := exec.Command("clang", mode, "-c", "../runtime/hosted/src/kern_rt.c", "-o", obj).CombinedOutput(); err != nil {
			t.Fatalf("runtime: %v %s", err, log)
		}
		for _, group := range []struct {
			name    string
			gen     func(*rand.Rand) string
			canTrap bool
		}{
			{"arithmetic", genArith, true}, {"bounds", genProgram, true}, {"loop exits", genLoopExits, false},
			{"inline guards", genInlineGuards, false}, {"cursor guards", genCursorGuards, false},
		} {
			for i := range count {
				seed := start + int64(i)
				t.Run(fmt.Sprintf("%s/seed%d/%s", group.name, seed, mode), func(t *testing.T) {
					t.Parallel()
					src := group.gen(rand.New(rand.NewSource(seed)))
					defer func() {
						if t.Failed() || os.Getenv("KERN_DIFF_DUMP") != "" {
							t.Log(src)
						}
					}()
					dir := t.TempDir()
					path := filepath.Join(dir, "main.kern")
					if err := os.WriteFile(path, []byte(src), 0600); err != nil {
						t.Fatal(err)
					}
					prog := resolve.Resolve([]*source.File{{Name: path, Bytes: []byte(src)}})
					if len(prog.Diags) != 0 {
						t.Fatal(render(prog.Diags))
					}
					if ds := check.Check(prog); len(ds) != 0 {
						t.Fatal(ds)
					}
					mod, ds := lower.Lower(prog)
					if len(ds) != 0 {
						t.Fatal(ds)
					}
					if err := opt.Run(mod, opt.Options{}); err != nil {
						t.Fatal(err)
					}
					var out, diag bytes.Buffer
					status := interp.New(mod, path, &out, &diag).Run()
					if status != 0 && (status != 134 || !group.canTrap) {
						t.Fatalf("unexpected interpreter exit %d: %s", status, diag.String())
					}
					args := []string{"emit-llvm", "--std", std}
					if mode == "-O2" {
						args = append(args, "--release")
					}
					cmd := exec.Command(bin, append(args, path)...)
					cmd.Dir = dir
					var stderr bytes.Buffer
					cmd.Stderr = &stderr
					llvm, err := cmd.Output()
					if err != nil || stderr.Len() != 0 {
						t.Fatalf("emit: %v %.450s", err, stderr.String())
					}
					ll, exe := filepath.Join(dir, "out.ll"), filepath.Join(dir, "app")
					if err := os.WriteFile(ll, llvm, 0600); err != nil {
						t.Fatal(err)
					}
					if log, err := exec.Command("clang", "-Wno-override-module", mode, ll, obj, "-lpthread", "-lm", "-o", exe).CombinedOutput(); err != nil {
						t.Fatalf("clang: %v %.500s", err, log)
					}
					nativeCompare(t, exe, nil, nil, out.Bytes(), diag.Bytes(), status)
				})
			}
		}
	}
}

// Exercise all 32 subsets of live fields, once for direct Err and once
// for propagation. Both implementations must agree with the trace itself.
func TestSelfhostOutputMatrix(t *testing.T) {
	const src = `module demo
struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
struct Packet nocopy { a: Item; b: Item; c: Item; d: Item; e: Item; tag: u8 }
impl Packet { destructor(edit self) { print_str("P") } }
union E { Bad }
func fail() -> Result[(), E] { return Err(Bad) }
func write(p: out Packet, n: u64) -> Result[(), E] {
    if (n & 1u64) != 0u64 { p.d = Item { id: 1u64 } }
    if (n & 2u64) != 0u64 { p.b = Item { id: 2u64 } }
    if (n & 4u64) != 0u64 { p.a = Item { id: 3u64 } }
    if (n & 8u64) != 0u64 { p.c = Item { id: 4u64 } }
    if (n & 16u64) != 0u64 { p.e = Item { id: 5u64 } }
    p.c = Item { id: 6u64 }
    p.a = Item { id: 7u64 }
    if n < 32u64 { return Err(Bad) }
    fail()?
    p.b = Item { id: 8u64 }
    p.d = Item { id: 9u64 }
    p.e = Item { id: 0u64 }
    p.tag = 1u8
    return Ok(())
}
func main() {
    for n in 0u64..64u64 {
        var p: Packet
        match write(out p, n) { Ok(u) => drop(p); Err(e) => println() }
    }
}
`
	var want bytes.Buffer
	for n := 0; n < 64; n++ {
		// Replacing c, then a, destroys their old values immediately.
		if n&8 != 0 {
			want.WriteByte('4')
		}
		if n&4 != 0 {
			want.WriteByte('3')
		}
		// Failure unwinds the remaining fields in reverse write order.
		want.WriteString("76")
		if n&16 != 0 {
			want.WriteByte('5')
		}
		if n&2 != 0 {
			want.WriteByte('2')
		}
		if n&1 != 0 {
			want.WriteByte('1')
		}
		want.WriteByte('\n')
	}
	checkOutputTrace(t, src, want.Bytes())
}

// Four writes to three fields give 81 different paths through the loop.
// The live fields never change, but their cleanup order does.
func TestSelfhostOutputLoop(t *testing.T) {
	const src = `module demo
struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
struct Packet nocopy { a: Item; b: Item; c: Item; tag: u8 }
impl Packet { destructor(edit self) { print_str("P") } }
union E { Bad }
func write(p: out Packet, n: u64) -> Result[(), E] {
    p.a = Item { id: 5u64 }
    p.b = Item { id: 6u64 }
    p.c = Item { id: 7u64 }
    k := n
    for i in 1u64..5u64 {
        next := k % 3u64
        k = k / 3u64
        if next == 0u64 { p.a = Item { id: i }; continue }
        if next == 1u64 { p.b = Item { id: i } } else { p.c = Item { id: i } }
    }
    return Err(Bad)
}
func main() {
    for n in 0u64..81u64 {
        var p: Packet
        match write(out p, n) { Ok(u) => drop(p); Err(e) => println() }
    }
}
`
	var want bytes.Buffer
	for n := 0; n < 81; n++ {
		k := n
		live := [3]byte{'5', '6', '7'}
		for id := byte('1'); id <= '4'; id++ {
			want.WriteByte(live[k%3])
			live[k%3] = id
			k /= 3
		}
		// The initial writes precede all four replacements. Walk
		// backwards through this timeline, ignoring retired values.
		for _, id := range []byte("4321765") {
			if bytes.IndexByte(live[:], id) >= 0 {
				want.WriteByte(id)
			}
		}
		want.WriteByte('\n')
	}
	checkOutputTrace(t, src, want.Bytes())
}

// A callback in a table can refer back to the enclosing record through
// either side of its signature without increasing the size of the record.
func TestSelfhostRecursiveCallback(t *testing.T) {
	checkOutputTrace(t, `module demo
struct State { value: u64; step: [1]func(edit[State]) -> u64; reset: func() -> State }
func advance(s: edit[State]) -> u64 { s.value = s.value + 2u64; return s.value }
func build() -> State { return State { value: 40u64, step: [advance], reset: build } }
func main() {
    first := build()
    s := first.reset()
    f := s.step[0usize]
    print_u64(f(s))
}
`, []byte("42"))
}

func TestSelfhostScopedMutex(t *testing.T) {
	checkOutputTrace(t, `module demo
func bump(m: view[Mutex[u64]]) { with g := m.lock() { g = g + 1u64 } }
func run(m: view[Mutex[u64]]) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        j := s.spawn(bump, m)?
        with g := m.lock() { g = g + 1u64 }
    }
    return Ok(())
}
func main() {
    m := Mutex[u64].new(40u64)
    match run(m) { Ok(done) => {}; Err(e) => { trap() } }
    with g := m.lock() { print_u64(copy(g)) }
}
`, []byte("42"))
}

func checkOutputTrace(t *testing.T, src string, want []byte) {
	t.Helper()
	if !native.Available() {
		t.Skip("clang not available")
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	bin := frontBinary(t)
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "main.kern")
			if err := os.WriteFile(path, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			exe := filepath.Join(dir, "seed")
			ds, err := native.Build([]*source.File{{Name: path, Bytes: []byte(src)}}, exe, native.Options{Opt: mode})
			nativeCompare(t, exe, ds, err, want, nil, 0)
			cmd := exec.Command(bin, "run", "--opt="+mode, path)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_ALLOC_REPORT=0")
			got, err := cmd.CombinedOutput()
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("selfhost run: %v, got %q, want %q", err, got, want)
			}
		})
	}
}

// Iteration must keep the projection through the guard, and break must
// release it before the next loop acquires the same mutex.
func TestSelfhostGuardArrayIteration(t *testing.T) {
	checkOutputTrace(t, `module t
struct Pair { n: u64; items: [2][2]u64 }
func bump(v: edit[u64]) { v = v + 1u64 }
func main() {
    m := Mutex[Pair].new(Pair { n: 99u64, items: [[2u64, 3u64], [5u64, 7u64]] })
    for x in m.lock().items[1usize] { bump(x); break }
    for v in m.lock().items[1usize] { print_u64(v) }
}
`, []byte("67"))
}
