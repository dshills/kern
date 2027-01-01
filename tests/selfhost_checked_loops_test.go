package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A second index expression must still trap even if its result is unused.
// Matching by operand count alone can mistake one repeated read for two
// distinct bounds checks, or interpret a scalar parameter as a slice.
func TestSelfhostCheckedLoops(t *testing.T) {
	bin := frontBinary(t)
	const program = `module checked
func apply(dst: edit[]i32, a: view[]i32, c: view[]i32, k: i32) {
    for i in 0usize..len(a) {
        BODY
    }
}
func main() {
    var dst: [65]i32 = zero()
    var a: [65]i32 = zero()
    var c: [20]i32 = zero()
    a[55usize] = 7i32
    a[64usize] = 7i32
    apply(dst[:], a[:], c[:], 2i32)
    apply(dst[:], a[:], c[:], 5i32)
    print_i64(i64(dst[64usize]))
}
`
	for _, tc := range []struct {
		name, body, want string
		vector           bool
	}{
		{"repeated", "x := a[i]\n        c[i]\n        dst[i] = x + x", "bounds", false},
		{"unused", "y := c[i]\n        dst[i] = a[i] + k", "bounds", false},
		{"scalar", "dst[i] = a[i] + k", "12", true},
		{"overflow", "dst[i] = a[i] + 2147483647i32", "overflow", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkNativeLoop(t, bin, strings.Replace(program, "BODY", tc.body, 1), tc.want, tc.vector)
		})
	}
}

// The zero-trip path must skip the first subtraction. A nonempty scan
// still checks the first indexed element before entering the loop.
func TestSelfhostCheckedScan(t *testing.T) {
	bin := frontBinary(t)
	const src = `module checked
func scan(xs: view[[4]u64], start: usize) -> usize {
    i := start
    while i > 0usize && xs[i - 1usize] == 0u64 { i = i - 1usize }
    return i
}
func main() {
    var xs: [4]u64 = zero()
    xs[1] = 7u64
    print_u64(u64(scan(xs, 0usize)))
    print_str(" ")
    print_u64(u64(scan(xs, START)))
}
`
	for _, tc := range []struct{ start, want string }{
		{"1usize", "0 0"}, {"4usize", "0 2"}, {"5usize", "bounds"},
	} {
		t.Run(tc.start, func(t *testing.T) {
			checkNativeLoop(t, bin, strings.Replace(src, "START", tc.start, 1), tc.want, false)
		})
	}
}

// The final mathematical sum fits. The first prefix that exceeds the
// type's range must still trap, including after a full vector chunk.
func TestSelfhostCheckedSum(t *testing.T) {
	bin := frontBinary(t)
	const src = `module checked
func sum(a: view[]i32, start: i32) -> i32 {
    total := start
    for x in a { total = total + x }
    return total
}
func main() {
    var a: [1025]i32 = zero()
    a[519usize] = 1i32
    a[520usize] = -1i32
    a[1024usize] = -1i32
    print_i64(i64(sum(a[:], START)))
}
`
	t.Run("prefix overflow", func(t *testing.T) {
		checkNativeLoop(t, bin, strings.Replace(src, "START", "2147483647i32", 1), "overflow", true)
	})
	t.Run("tail", func(t *testing.T) {
		checkNativeLoop(t, bin, strings.Replace(src, "START", "13i32", 1), "12", true)
	})
}

func checkNativeLoop(t *testing.T, bin, program, want string, vector bool) {
	t.Helper()
	// KERN_FRONT may point to a compiler built outside the checkout.
	t.Setenv("KERN_ROOT", selfhostRoot(t))
	dir := t.TempDir()
	src := filepath.Join(dir, "main.kern")
	if err := os.WriteFile(src, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	ir, err := exec.Command(bin, "emit-llvm", "--release", src).CombinedOutput()
	if err != nil {
		t.Fatalf("emit: %v %.500s", err, ir)
	}
	if bytes.Contains(ir, []byte("cv.loop.")) != vector {
		t.Fatalf("expected vector loop = %v", vector)
	}
	var baseline []byte
	for _, opt := range []string{"debug", "release"} {
		exe := filepath.Join(dir, opt)
		if out, err := exec.Command(bin, "build", "--opt="+opt, "-o", exe, src).CombinedOutput(); err != nil {
			t.Fatalf("build: %v %.500s", err, out)
		}
		out, err := exec.Command(exe).CombinedOutput()
		if want != "bounds" && want != "overflow" {
			if err != nil || string(out) != want {
				t.Fatalf("%s: %v %q", opt, err, out)
			}
		} else if err == nil || !bytes.Contains(out, []byte(`"kind":"`+want+`"`)) {
			t.Fatalf("%s: %v %q", opt, err, out)
		}
		if opt == "release" && !bytes.Equal(baseline, out) {
			t.Fatalf("debug %q release %q", baseline, out)
		}
		baseline = out
	}
}
