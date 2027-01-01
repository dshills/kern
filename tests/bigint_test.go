package tests

import (
	"bytes"
	"context"
	"fmt"
	"math/big"
	"math/rand"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// bigintProgram prints every operation on one pair of texts. bigintExpected
// prints the same from math/big.
const bigintProgram = `module t
import "std/bigint"

func say(v: view[bigint.BigInt]) {
    text := bigint.format(v)
    print_str(text.as_view())
    print_str(" ")
    if v.is_negative() { print_str("n") }
    if v.is_zero() { print_str("z") }
    print_str(" ")
}

func pair(s: view[]u8, t: view[]u8) {
    match bigint.parse(s) {
        Ok(a) => match bigint.parse(t) {
            Ok(b) => both(a, b)
            Err(e) => print_str("second operand refused")
        }
        Err(e) => match e {
            NoDigits => print_str("no digits")
            InvalidByte(at) => { print_str("invalid "); print_u64(u64(at)) }
        }
    }
    println()
}

func both(a: view[bigint.BigInt], b: view[bigint.BigInt]) {
    say(a)
    match a.to_i64() {
        Some(x) => print_i64(x)
        None => print_str("-")
    }
    print_str(" ")
    match a.to_u64() {
        Some(x) => print_u64(x)
        None => print_str("-")
    }
    print_str(" ")
    print_i64(i64(a.compare(b)))
    print_str(" ")
    sum := a.add(b)
    say(sum)
    difference := a.sub(b)
    say(difference)
    product := a.mul(b)
    say(product)
    negated := a.neg()
    say(negated)
    match a.div_rem(b) {
        Parts(q, r) => { say(q); say(r) }
        DivideByZero => print_str("zero divisor")
    }
}

func main() -> i32 {
`

var bigintText = regexp.MustCompile(`^[+-]?[0-9]+$`)

func bigintExpected(s, t string) string {
	if !bigintText.MatchString(s) {
		if s == "" || s == "+" || s == "-" {
			return "no digits"
		}
		at := 0
		if s[0] == '+' || s[0] == '-' {
			at = 1
		}
		for s[at] >= '0' && s[at] <= '9' {
			at++
		}
		return fmt.Sprintf("invalid %d", at)
	}
	a, _ := new(big.Int).SetString(s, 10)
	b, _ := new(big.Int).SetString(t, 10)
	var w strings.Builder
	say := func(v *big.Int) {
		w.WriteString(v.String() + " " + map[int]string{-1: "n", 0: "z", 1: ""}[v.Sign()] + " ")
	}
	say(a)
	i, u := "-", "-"
	if a.IsInt64() {
		i = a.String()
	}
	if a.IsUint64() {
		u = a.String()
	}
	fmt.Fprintf(&w, "%s %s %d ", i, u, a.Cmp(b))
	say(new(big.Int).Add(a, b))
	say(new(big.Int).Sub(a, b))
	say(new(big.Int).Mul(a, b))
	say(new(big.Int).Neg(a))
	if b.Sign() == 0 {
		w.WriteString("zero divisor")
	} else {
		q, r := new(big.Int).QuoRem(a, b, new(big.Int)) // truncated, unlike DivMod
		say(q)
		say(r)
	}
	return w.String()
}

// bigintCases is the operand pairs, the same on every run.
func bigintCases() [][2]string {
	r := rand.New(rand.NewSource(11))
	var cases [][2]string
	add := func(a, b *big.Int) { cases = append(cases, [2]string{a.String(), b.String()}) }

	// every pair of values beside a limb, i64 or u64 boundary, and zero
	var edges []*big.Int
	for _, shift := range []uint{0, 31, 32, 63, 64} {
		p := new(big.Int).Lsh(big.NewInt(1), shift)
		for d := int64(-1); d <= 1; d++ {
			v := new(big.Int).Add(p, big.NewInt(d))
			edges = append(edges, v, new(big.Int).Neg(v))
		}
	}
	for _, a := range edges {
		for _, b := range edges {
			if r.Intn(4) == 0 {
				add(a, b)
			}
		}
	}

	// Random limbs seldom make long division correct its estimate, so most
	// limbs here are at or beside the ends of their range or its middle.
	magnitude := func(limbs int) *big.Int {
		v := new(big.Int)
		for range limbs {
			limb := r.Uint32()
			if r.Intn(3) > 0 {
				limb = []uint32{0, 1, 1<<31 - 1, 1 << 31, 1<<31 + 1, 1<<32 - 2, 1<<32 - 1}[r.Intn(7)]
			}
			v.Or(v.Lsh(v, 32), big.NewInt(int64(limb)))
		}
		return v
	}
	signed := func(v *big.Int) *big.Int {
		if r.Intn(2) == 0 {
			return v.Neg(v)
		}
		return v
	}
	for range 250 {
		add(signed(magnitude(1+r.Intn(12))), signed(magnitude(1+r.Intn(8))))
	}
	// dividends just below, at and just above a multiple of the divisor
	for range 100 {
		b := magnitude(1 + r.Intn(6))
		a := new(big.Int).Mul(b, magnitude(1+r.Intn(6)))
		a.Add(a, big.NewInt(int64(r.Intn(3)-1)))
		add(signed(a), signed(b))
	}
	for _, limbs := range [][2]int{{60, 30}, {64, 1}, {33, 32}, {5, 50}} {
		add(signed(magnitude(limbs[0])), signed(magnitude(limbs[1])))
	}

	// decimal texts that are not canonical, or not numbers
	for n := range 25 {
		zeros := strings.Repeat("0", n)
		digits := strings.Repeat("9", n)
		cases = append(cases, [2]string{"-" + zeros + "1" + zeros, "+" + zeros + "3"}, [2]string{"+0" + digits, "-0" + zeros})
	}
	const alphabet = "+-0199 _a"
	for range 100 {
		b := make([]byte, r.Intn(6))
		for i := range b {
			b[i] = alphabet[r.Intn(len(alphabet))]
		}
		cases = append(cases, [2]string{string(b), "-7"})
	}
	return cases
}

// TestBigIntDifferential checks std/bigint against math/big: one program
// over a fixed set of pairs, run in the interpreter and as debug and
// release native builds, compared line by line.
func TestBigIntDifferential(t *testing.T) {
	cases := bigintCases()
	var src strings.Builder
	src.WriteString(bigintProgram)
	want := make([]string, len(cases))
	refused := 0
	for i, c := range cases {
		fmt.Fprintf(&src, "    pair(%q, %q)\n", c[0], c[1])
		want[i] = bigintExpected(c[0], c[1])
		if !bigintText.MatchString(c[0]) {
			refused++
		}
	}
	src.WriteString("    return 0i32\n}\n")
	t.Logf("%d pairs, %d with a text to refuse", len(cases), refused)
	if refused < 40 || refused > 90 {
		t.Errorf("%d texts to refuse, want 40 to 90 of the 100 drawn", refused)
	}

	compare := func(t *testing.T, out string) {
		t.Helper()
		got := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if len(got) != len(want) {
			t.Errorf("%d output lines, want %d", len(got), len(want))
		}
		differ := 0
		for i := range min(len(got), len(want)) {
			if got[i] == want[i] {
				continue
			}
			if differ++; differ <= 5 {
				t.Errorf("pair(%q, %q):\nkern %s\nGo   %s", cases[i][0], cases[i][1], got[i], want[i])
			}
		}
		if differ > 5 {
			t.Errorf("%d pairs differ in all", differ)
		}
	}
	t.Run("interpreter", func(t *testing.T) { compare(t, utf8Interp(t, src.String())) })
	for _, level := range []string{"debug", "release"} {
		t.Run(level, func(t *testing.T) {
			if !native.Available() {
				t.Skip("clang not available")
			}
			exe := filepath.Join(t.TempDir(), "bigint")
			file := &source.File{Name: "bigint.kern", Bytes: []byte(src.String())}
			ds, err := native.Build([]*source.File{file}, exe, native.Options{Opt: level})
			if err != nil || len(ds) > 0 {
				t.Fatalf("native build: %v\n%s", err, render(ds))
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var out, errb bytes.Buffer
			cmd := exec.CommandContext(ctx, exe)
			cmd.Stdout, cmd.Stderr = &out, &errb
			if err := cmd.Run(); err != nil || errb.Len() > 0 {
				t.Fatalf("native run: %v\n%s", err, errb.String())
			}
			compare(t, out.String())
		})
	}
}
