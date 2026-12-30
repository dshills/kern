package llvm_test

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

func matchProgram(arm string) string {
	var arms, calls strings.Builder
	for i := 0; i < 8; i++ {
		fmt.Fprintf(&arms, "O%d => { %s }\n", i, strings.ReplaceAll(arm, "N", fmt.Sprintf("%du64", i+1)))
		fmt.Fprintf(&calls, "print_u64(eval(Op.O%d, 8u64))\n", i)
	}
	return fmt.Sprintf(`module t
union Op { O0; O1; O2; O3; O4; O5; O6; O7; }
func eval(op: Op, x: u64) -> u64 {
    r := 0u64
    match op {
        %s
    }
    return r
}
func main() -> i32 {
    %s
    return 0i32
}
`, arms.String(), calls.String())
}

const diamond = `tmp := wrapping_add(x, N)
if (tmp & 1u64) == 0u64 {
    r = tmp
} else {
    r = tmp ^ 1u64
}
r = wrapping_add(r, 1u64)`

func TestShareArms(t *testing.T) {
	for _, tc := range []struct {
		name, arm string
		want      int
	}{
		{"diamond", diamond, 4},
		{"straight", "r = wrapping_add(x, N)", 4},
		{"overflow", "r = x + N", 0},
		{"two constants", "r = wrapping_add(x, N) ^ N", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := matchProgram(tc.arm)
			for _, opts := range []llvm.Options{
				{Release: true}, {}, {Release: true, Freestanding: true},
				{Release: true, Sources: map[string][]byte{"t.kern": []byte(src)}},
			} {
				opts.Triple = native.HostTriple()
				body := emitWith(t, src, opts)
				want := 0
				if opts.Release && !opts.Freestanding && opts.Sources == nil {
					want = tc.want
				}
				if got := strings.Count(body, "select i1"); got != want {
					t.Fatalf("release=%v freestanding=%v DWARF=%v: got %d selects, want %d\n%s", opts.Release, opts.Freestanding, opts.Sources != nil, got, want, body)
				}
			}
		})
	}
}

func TestSharedArmValues(t *testing.T) {
	if !native.Available() {
		t.Skip("no clang")
	}
	src := matchProgram(diamond)
	exe := filepath.Join(t.TempDir(), "match")
	ds, err := native.Build([]*source.File{{Name: "t.kern", Bytes: []byte(src)}}, exe, native.Options{Opt: "release"})
	if err != nil || len(ds) != 0 {
		t.Fatalf("build: %v %v", err, ds)
	}
	if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != "911111313151517" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// These pairs look alike until the join, a second destination, or a check.
// Each unmatched pair must keep its original labels, even when a different
// pair of the same switch can be shared.
func TestArmDifferences(t *testing.T) {
	opts := llvm.Options{Triple: native.HostTriple(), Release: true}
	base := matchProgram(diamond)
	other := strings.Replace(base, "r := 0u64", "r := 0u64\n    s := 0u64", 1)
	for _, tc := range []struct {
		name, src string
		want      int
	}{
		{"join", strings.Replace(base, "wrapping_add(r, 1u64)", "wrapping_add(r, 2u64)", 1), 3},
		{"write", strings.Replace(other, "r = tmp\n", "s = tmp\n", 1), 3},
		{"different condition", strings.Replace(base, "== 0u64", "!= 0u64", 1), 3},
		{"runtime check", strings.Replace(matchProgram("r = wrapping_add(x, N) ^ buf[usize(x)]"), "r := 0u64", "var buf: [2]u64 = zero()\n    r := 0u64", 1), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := emitWith(t, tc.src, opts)
			if got := strings.Count(body, "select i1"); got != tc.want {
				t.Fatalf("got %d selects, want %d", got, tc.want)
			}
		})
	}
}

func TestArmLiveOut(t *testing.T) {
	src := matchProgram("r = wrapping_add(x, N)")
	src = strings.Replace(src, "r := 0u64", "r := 0u64\n    s := 0u64", 1)
	src = strings.Replace(src, "r = wrapping_add(x, 1u64)", "s = wrapping_add(x, 1u64)", 1)
	src = strings.Replace(src, "return r", "return r ^ s", 1)
	body := emitWith(t, src, llvm.Options{Triple: native.HostTriple(), Release: true})
	if got := strings.Count(body, "select i1"); got != 3 {
		t.Fatalf("got %d selects, want 3", got)
	}
}
