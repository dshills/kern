package tests

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// Exercise the LLVM call-site budget without relying on LLVM version,
// optimizer timings or function IDs. The last call runs inside the loop.
func TestSelfhostEntryCallBudget(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const prefix = `module demo
func step(x: u64) -> u64 { return wrapping_add(x ^ 1u64, 3u64) }
func other(x: u64) -> u64 { return wrapping_add(x ^ 2u64, 3u64) }
func main() {
    x := 0u64
`
	const call = "    x = step(x)\n"
	const branch = "    if x == 0u64 { x = 1u64 }\n"
	for _, tc := range []struct {
		name, setup string
		branches    int
		loop        bool
		want        int
	}{
		{"repeated", strings.Repeat(call, 8), 128, true, 4},
		{"short", strings.Repeat(call, 7), 128, true, 0},
		{"mixed", strings.Repeat(call, 8) + strings.Repeat("    x = other(x)\n", 2), 128, true, 0},
		{"small", strings.Repeat(call, 8), 1, true, 0},
		{"straight", strings.Repeat(call, 8), 128, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.Repeat(branch, tc.branches) + call
			if tc.loop {
				body = "    for i in 0usize..2usize {\n" + body + "    }\n"
			}
			write("main.kern", prefix+tc.setup+body+"    print_u64(x)\n}\n")
			llvm := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "main.kern"))
			if got := strings.Count(llvm, ") noinline"); got != tc.want {
				t.Fatalf("got %d retained calls, want %d", got, tc.want)
			}
			if tc.want == 0 {
				return
			}
			debug := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "main.kern"))
			if strings.Contains(debug, ") noinline") {
				t.Fatal("release budget affected debug emission")
			}
			if got := string(sourceCommand(t, dir, nil, 0, "run", "--opt=release", "main.kern")); got != "40" {
				t.Fatalf("expected ten calls, got %q", got)
			}
		})
	}
}

// The caller already has a closure and a similarly named local. The
// copied environment must still refer to the helper's own mutable slot
// and its scalar parameter, with the original lexical name in effects.
func TestSelfhostInlineScalarCaptures(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("main.kern", `module demo
func apply(f: closure(u64) -> u64, x: u64) -> u64 { return f(x) }
func compute(scale: u64) -> u64 {
    total := 3u64
    value := apply(|x| {
        total = total + x * scale
        return total + 1u64
    }, 4u64)
    return total * 100u64 + value
}
func main() {
    total := 7u64
    scale := apply(|x| total + x, 2u64)
    print_u64(compute(scale))
    print_str(" ")
    print_u64(total)
}
`)
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			opt := "--opt=" + mode
			if got := string(sourceCommand(t, dir, nil, 0, "run", opt, "main.kern")); got != "3940 7" {
				t.Fatalf("captured values: %q", got)
			}
			ir := string(sourceCommand(t, dir, nil, 0, "emit-ir", opt, "main.kern"))
			if strings.Contains(ir, "call @demo.compute(") != (mode == "debug") || strings.Count(ir, "closure @") != 2 {
				t.Fatalf("unexpected closure expansion:\n%s", ir)
			}
			var names []string
			for _, f := range effectReport(t, frontBinary(t), dir, opt, "main.kern").Functions {
				if strings.Contains(f.Name, "$closure") {
					names = append(names, f.Name)
				}
			}
			if got := strings.Join(names, " "); got != "demo.compute$closure1 demo.main$closure2" {
				t.Fatalf("lexical closure names: %q", got)
			}
		})
	}
}

// Use an interior pointer only after the final push. The vector stays
// live and unchanged while the helper reads its three remaining elements.
func TestSelfhostInlineScalarPointerLoop(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("main.kern", `module demo
contract { requires "p points at n initialized u64 values" }
func digits(p: RawPtr[u64], n: usize) -> u64 {
    value := 0u64
    for i in 0usize..n {
        unsafe { value = value * 10u64 + ptr_load(ptr_offset(p, isize(i))) }
    }
    return value
}
func main() {
    data := Vec[u64].new()
    data.push(9u64)
    data.push(4u64)
    data.push(7u64)
    data.push(2u64)
    print_u64(digits(data.ptr_at(1usize), 3usize))
    print_str(" ")
    print_u64(data.get(0usize))
}
`)
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			opt := "--opt=" + mode
			if got := string(sourceCommand(t, dir, nil, 0, "run", opt, "main.kern")); got != "472 9" {
				t.Fatalf("pointer loop: %q", got)
			}
			ir := string(sourceCommand(t, dir, nil, 0, "emit-ir", opt, "main.kern"))
			if strings.Contains(ir, "call @demo.digits(") != (mode == "debug") {
				t.Fatalf("unexpected loop expansion:\n%s", ir)
			}
			name := "demo.digits"
			if mode == "release" {
				name = "demo.main"
			}
			_, tail, _ := strings.Cut(ir, "func @"+name+"(")
			body, _, _ := strings.Cut(tail, "\n}")
			offset := regexp.MustCompile(`(%v[0-9]+) : %t[0-9]+ = ptr_offset %v[0-9]+, %v[0-9]+`).FindStringSubmatch(body)
			if len(offset) != 2 || !strings.Contains(body, " = ptr_load "+offset[1]+" ") {
				t.Fatalf("load must use the offset computed in %s:\n%s", name, body)
			}
		})
	}
}

// Inlining exposes both lengths. The loop reads element zero twice in
// every variant, so only the final access can fail. Both the gate and
// executable must agree on the original check, even two calls deep.
func TestSelfhostInlineScalarBounds(t *testing.T) {
	const program = `module demo
func helper(xs: view[]u64, idx: view[]usize) -> u64 {
    sum := 0u64
    i := 0usize
    while i < len(idx) {
        sum = sum + xs[idx[i]]
        i = i + 1usize
    }
    return sum // EDIT
}
func hot(xs: view[]u64, idx: view[]usize) -> u64 { return helper(xs, idx) }
func main() {
    xs := [%s]
    idx := [0usize, 0usize]
    print_u64(hot(xs, idx))
}
`
	const expr = "xs[len(idx)]"
	for n := 1; n <= 3; n++ {
		for _, mode := range []string{"debug", "release"} {
			t.Run(fmt.Sprintf("%s/%d", mode, n), func(t *testing.T) {
				dir, write, run := selfhostJSONProject(t)
				write("kern.mod", `{"entry":"main.kern"}`)
				src := fmt.Sprintf(program, strings.Repeat("1u64, ", n-1)+"1u64")
				write("main.kern", src)
				opt := "--opt=" + mode
				var result map[string]any
				run(0, &result, "gate", "--update", opt, "--root=demo.hot")
				src = strings.Replace(src, "// EDIT", "+ "+expr, 1)
				write("main.kern", src)
				start := strings.Index(src, expr)
				span := diag.Span{Start: start, End: start + len(expr)}
				ir := string(sourceCommand(t, dir, nil, 0, "emit-ir", opt, "main.kern"))
				for _, fn := range []string{"hot", "helper"} {
					if strings.Contains(ir, "call @demo."+fn+"(") != (mode == "debug") {
						t.Fatalf("unexpected expansion of %s: %s", fn, ir)
					}
				}
				if n == 3 && mode == "release" {
					run(0, &result, "gate")
				} else {
					ds := run(2, nil, "gate")
					if len(ds) != 1 || ds[0].Code != "GATE_REGRESSION" || ds[0].Span != span || !strings.Contains(ds[0].Message, expr) {
						t.Fatalf("wrong gate diagnostic: %+v", ds)
					}
				}
				if n == 3 {
					if got := string(sourceCommand(t, dir, nil, 0, "run", opt, "main.kern")); got != "3" {
						t.Fatalf("sum: %s", got)
					}
				} else {
					data := sourceCommand(t, dir, nil, 134, "run", opt, "main.kern")
					var r trapRecord
					if err := json.Unmarshal(data, &r); err != nil || r.Trap.Kind != "bounds" || r.Trap.Span.Start != span.Start || r.Trap.Span.End != span.End || !strings.HasSuffix(r.Trap.File, "/main.kern") {
						t.Fatalf("trap: %s", data)
					}
				}
			})
		}
	}
}

func TestSelfhostInlineScalarLimits(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const src = `module demo
func walk(n: u64) -> u64 {
    sum := 0u64
    for i in 0u64..n { sum = sum + i }
%s    return sum
}
func main() { %s }
`
	for _, tc := range []struct {
		name, main   string
		extra, calls int
	}{
		{"large single use", "print_u64(walk(3u64))", 30, 0},
		{"caller loop", "for i in 1u64..4u64 { print_u64(walk(i)) }", 0, 1},
		{"function value", "f := walk; print_u64(walk(3u64))", 0, 1},
		{"multiple calls", "print_u64(walk(2u64) + walk(3u64))", 0, 2},
		{"caller size limit", "print_u64(walk(3u64))", 600, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write("main.kern", fmt.Sprintf(src, strings.Repeat("    sum = sum + 1u64\n", tc.extra), tc.main))
			ir := string(sourceCommand(t, dir, nil, 0, "emit-ir", "--opt=release", "main.kern"))
			if got := strings.Count(ir, "call @demo.walk("); got != tc.calls {
				t.Fatalf("got %d calls, want %d", got, tc.calls)
			}
		})
	}
}

// Keep calls to a second helper and calls following the match eligible.
// The last comparison and fallthrough have no next test to bound the arm.
func TestSelfhostInlineMatchBudget(t *testing.T) {
	for _, tc := range []struct {
		name                string
		arms, repeats, want int
	}{
		{"wide", 24, 4, 22*4 - 4},
		{"few arms", 12, 12, 0},
		{"few calls", 24, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			var src strings.Builder
			src.WriteString("module demo\nunion Op {\n")
			for i := 0; i < tc.arms; i++ {
				fmt.Fprintf(&src, "    V%d(arg: u64)\n", i)
			}
			src.WriteString(`}
func step(x: u64) -> u64 { return wrapping_add(x ^ 1u64, 3u64) }
func other(x: u64, y: u64) -> u64 { return wrapping_add(x, y) }
func work(op: view[Op]) -> u64 {
    a := 0u64
    match op {
`)
			for i := 0; i < tc.arms; i++ {
				fmt.Fprintf(&src, "        V%d(n) => {\n", i)
				src.WriteString(strings.Repeat("            a = step(a)\n", tc.repeats))
				src.WriteString("            a = other(a, n)\n        }\n")
			}
			fmt.Fprintf(&src, `    }
    return step(a)
}
func main() {
    first := Op.V0(0u64)
    middle := Op.V8(0u64)
    last := Op.V%d(0u64)
    print_u64(work(first) + work(middle) + work(last))
}
`, tc.arms-1)
			write("main.kern", src.String())
			llvm := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "main.kern"))
			if got := strings.Count(llvm, ") noinline"); got != tc.want {
				t.Fatalf("got %d retained calls, want %d", got, tc.want)
			}
			if tc.want == 0 {
				return
			}
			if regexp.MustCompile(`call i64 @f\.\d+\(i64 [^,)]+, i64 [^)]+\) noinline`).MatchString(llvm) {
				t.Fatal("also retained the second helper")
			}
			if strings.Contains(string(sourceCommand(t, dir, nil, 0, "emit-llvm", "main.kern")), ") noinline") {
				t.Fatal("debug build limited inlining")
			}
			if got := string(sourceCommand(t, dir, nil, 0, "run", "--opt=release", "main.kern")); got != "60" {
				t.Fatalf("wrong match result %q", got)
			}
		})
	}
}

func TestSelfhostInlineRecordBudget(t *testing.T) {
	const prefix = `module demo
struct A { x: u64; y: u64 }
struct B { x: u64; y: u64; z: u64 }
func makeA(x: u64) -> A { return A { x: x + 1u64, y: x } }
func makeB(x: u64) -> B { return B { x: x + 1u64, y: x, z: x } }
func main() {
    x := 0u64
`
	for _, tc := range []struct {
		name        string
		mixed, loop bool
		count, want int
	}{
		{"mixed", true, false, 40, 36},
		{"homogeneous", false, false, 40, 0},
		{"loop", true, true, 40, 0},
		{"short", true, false, 15, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			var src strings.Builder
			src.WriteString(prefix)
			if tc.loop {
				src.WriteString("    for j in 0usize..2usize {\n")
			}
			for i := 0; i < tc.count; i++ {
				fn := "makeA"
				if tc.mixed && i%2 == 1 {
					fn = "makeB"
				}
				fmt.Fprintf(&src, "    rec%d := %s(x)\n    x = rec%d.x\n", i, fn, i)
				src.WriteString("    if x == 0u64 { x = 1u64 }\n")
			}
			if tc.loop {
				src.WriteString("    }\n")
			}
			src.WriteString("    print_u64(x)\n}\n")
			write("main.kern", src.String())
			llvm := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "main.kern"))
			if got := strings.Count(llvm, ") noinline"); got != tc.want {
				t.Fatalf("got %d retained calls, want %d", got, tc.want)
			}
			if tc.want == 0 {
				return
			}
			if strings.Contains(string(sourceCommand(t, dir, nil, 0, "emit-llvm", "main.kern")), ") noinline") {
				t.Fatal("debug build limited inlining")
			}
			if got := string(sourceCommand(t, dir, nil, 0, "run", "--opt=release", "main.kern")); got != "40" {
				t.Fatalf("wrong record result %q", got)
			}
		})
	}
}

func TestSelfhostInlineVectorLoop(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const src = `module demo
func sum(xs: view[Vec[u64]], count: usize) -> u64 {
    n := 0u64
    for i in 0usize..count { n = n + xs.get(i) }
    return n
}
func main() {
    xs := Vec[u64].new()
    xs.push(11u64)
    xs.push(13u64)
    %s
}
`
	const call = "print_u64(sum(xs, 2usize))"
	for _, tc := range []struct {
		body  string
		calls int
	}{
		{call + "; " + call, 0},
		{"for i in 0usize..2usize { " + call + "; " + call + " }", 2},
		{strings.Repeat(call+"; ", 5), 5},
		{"f := sum; " + call, 1},
	} {
		write("main.kern", fmt.Sprintf(src, tc.body))
		ir := string(sourceCommand(t, dir, nil, 0, "emit-ir", "--opt=release", "main.kern"))
		if got := strings.Count(ir, "call @demo.sum("); got != tc.calls {
			t.Fatalf("%s: got %d calls, want %d", tc.body, got, tc.calls)
		}
	}
	write("main.kern", fmt.Sprintf(src, call+"; "+call))
	if got := string(sourceCommand(t, dir, nil, 0, "run", "--opt=release", "main.kern")); got != "2424" {
		t.Fatalf("sum: %s", got)
	}
	bad := fmt.Sprintf(src, "print_u64(sum(xs, 3usize)); "+call)
	write("main.kern", bad)
	start := strings.Index(bad, "xs.get(i)")
	data := sourceCommand(t, dir, nil, 134, "run", "--opt=release", "main.kern")
	var r trapRecord
	if err := json.Unmarshal(data, &r); err != nil || r.Trap.Kind != "bounds" || r.Trap.Span.Start != start || r.Trap.Span.End != start+len("xs.get(i)") {
		t.Fatalf("trap: %s", data)
	}
}
