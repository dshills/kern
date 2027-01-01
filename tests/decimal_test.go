package tests

import (
	"bytes"
	"fmt"
	"math/big"
	"math/rand"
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

const decMaxScale = 38

var (
	decMaxMag = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1))
	decPow10  = func() []*big.Int {
		t := make([]*big.Int, 80)
		t[0] = big.NewInt(1)
		ten := big.NewInt(10)
		for i := 1; i < len(t); i++ {
			t[i] = new(big.Int).Mul(t[i-1], ten)
		}
		return t
	}()
)

// refDecimal is an independent arbitrary-precision decimal reference built on
// Go's math/big.Int and math/big.Rat (no binary floating point).
type refDecimal struct {
	coeff *big.Int // signed integer coefficient
	scale int      // 0..=38
}

func refParse(s string) (refDecimal, string) {
	if len(s) == 0 {
		return refDecimal{}, "syntax"
	}
	i := 0
	neg := false
	switch s[0] {
	case '-':
		neg = true
		i = 1
	case '+':
		i = 1
	}
	intStart := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == intStart {
		return refDecimal{}, "syntax"
	}
	intPart := s[intStart:i]
	fracPart := ""
	if i < len(s) {
		if s[i] != '.' {
			return refDecimal{}, "syntax"
		}
		i++
		fracStart := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == fracStart || i != len(s) {
			return refDecimal{}, "syntax"
		}
		fracPart = s[fracStart:i]
	}
	if len(fracPart) > decMaxScale {
		return refDecimal{}, "overflow"
	}
	mag, ok := new(big.Int).SetString(intPart+fracPart, 10)
	if !ok {
		return refDecimal{}, "syntax"
	}
	if mag.Cmp(decMaxMag) > 0 {
		return refDecimal{}, "overflow"
	}
	if neg && mag.Sign() != 0 {
		mag.Neg(mag)
	}
	return refDecimal{coeff: mag, scale: len(fracPart)}, ""
}

func refFormat(d refDecimal) string {
	neg := d.coeff.Sign() < 0
	mag := new(big.Int).Abs(d.coeff)
	digits := mag.String()
	if d.scale == 0 {
		if neg {
			return "-" + digits
		}
		return digits
	}
	var body string
	if len(digits) <= d.scale {
		body = "0." + strings.Repeat("0", d.scale-len(digits)) + digits
	} else {
		split := len(digits) - d.scale
		body = digits[:split] + "." + digits[split:]
	}
	if neg {
		return "-" + body
	}
	return body
}

func (d refDecimal) rat() *big.Rat {
	return new(big.Rat).SetFrac(new(big.Int).Set(d.coeff), decPow10[d.scale])
}

func refRoundRat(r *big.Rat, scale int, mode string) (string, string) {
	if scale < 0 || scale > decMaxScale {
		return "", "invalid_scale"
	}
	scaled := new(big.Rat).Mul(r, new(big.Rat).SetInt(decPow10[scale]))
	neg := scaled.Sign() < 0
	absRat := new(big.Rat).Abs(scaled)
	num := absRat.Num()
	den := absRat.Denom()
	q, rem := new(big.Int).QuoRem(num, den, new(big.Int))

	inc := false
	if rem.Sign() != 0 {
		twiceRem := new(big.Int).Lsh(rem, 1)
		cmpHalf := twiceRem.Cmp(den)
		switch mode {
		case "TowardZero":
			inc = false
		case "AwayFromZero":
			inc = true
		case "Floor":
			inc = neg
		case "Ceiling":
			inc = !neg
		case "HalfEven":
			inc = cmpHalf > 0 || (cmpHalf == 0 && q.Bit(0) == 1)
		case "HalfAwayFromZero":
			inc = cmpHalf >= 0
		case "HalfTowardZero":
			inc = cmpHalf > 0
		default:
			panic("unknown rounding mode: " + mode)
		}
	}
	if inc {
		q.Add(q, big.NewInt(1))
	}
	if q.Cmp(decMaxMag) > 0 {
		return "", "overflow"
	}
	if neg && q.Sign() != 0 {
		q.Neg(q)
	}
	return refFormat(refDecimal{coeff: q, scale: scale}), ""
}

func refAdd(a, b refDecimal) (string, string) {
	scale := a.scale
	if b.scale > scale {
		scale = b.scale
	}
	sum := new(big.Rat).Add(a.rat(), b.rat())
	// Exact sum at max(a.scale, b.scale): multiply by 10^scale (always exact integer).
	scaled := new(big.Rat).Mul(sum, new(big.Rat).SetInt(decPow10[scale]))
	if !scaled.IsInt() {
		panic("non-integer sum at max scale")
	}
	coeff := scaled.Num()
	if new(big.Int).Abs(coeff).Cmp(decMaxMag) > 0 {
		return "", "overflow"
	}
	return refFormat(refDecimal{coeff: coeff, scale: scale}), ""
}

func refSub(a, b refDecimal) (string, string) {
	nb := refDecimal{coeff: new(big.Int).Neg(b.coeff), scale: b.scale}
	return refAdd(a, nb)
}

func refMul(a, b refDecimal) (string, string) {
	scale := a.scale + b.scale
	if scale > decMaxScale {
		return "", "overflow"
	}
	coeff := new(big.Int).Mul(a.coeff, b.coeff)
	if new(big.Int).Abs(coeff).Cmp(decMaxMag) > 0 {
		return "", "overflow"
	}
	return refFormat(refDecimal{coeff: coeff, scale: scale}), ""
}

func refMulRescaled(a, b refDecimal, scale int, mode string) (string, string) {
	prod := new(big.Rat).Mul(a.rat(), b.rat())
	return refRoundRat(prod, scale, mode)
}

func refDiv(a, b refDecimal, scale int, mode string) (string, string) {
	if scale < 0 || scale > decMaxScale {
		return "", "invalid_scale"
	}
	if b.coeff.Sign() == 0 {
		return "", "div_zero"
	}
	quot := new(big.Rat).Quo(a.rat(), b.rat())
	return refRoundRat(quot, scale, mode)
}

func refRescale(a refDecimal, scale int, mode string) (string, string) {
	return refRoundRat(a.rat(), scale, mode)
}

func genDecimalText(r *rand.Rand) string {
	neg := r.Intn(2) == 0
	var digits string
	switch r.Intn(8) {
	case 0:
		digits = "0"
	case 1:
		digits = fmt.Sprintf("%d", r.Int63n(1000))
	case 2:
		// Half-tie-prone digits ending in 5 or 50 or 500
		digits = fmt.Sprintf("%d5%s", r.Int63n(10000), strings.Repeat("0", r.Intn(4)))
	case 3:
		// Just past half: ...500...1
		digits = fmt.Sprintf("%d5%s1", r.Int63n(1000), strings.Repeat("0", r.Intn(8)))
	case 4:
		// Large 64-128 bit values, including >= 2^127
		hi := r.Uint64()
		if r.Intn(2) == 0 {
			hi |= 1 << 63
		}
		lo := r.Uint64()
		v := new(big.Int).Or(new(big.Int).Lsh(new(big.Int).SetUint64(hi), 64), new(big.Int).SetUint64(lo))
		digits = v.String()
	case 5:
		// Near 2^128 - 1
		delta := big.NewInt(r.Int63n(1000))
		v := new(big.Int).Sub(decMaxMag, delta)
		digits = v.String()
	default:
		// Random decimal length 1..38
		n := 1 + r.Intn(38)
		var b strings.Builder
		b.WriteByte(byte('1' + r.Intn(9)))
		for i := 1; i < n; i++ {
			b.WriteByte(byte('0' + r.Intn(10)))
		}
		digits = b.String()
	}
	scale := 0
	switch r.Intn(5) {
	case 0:
		scale = 0
	case 1:
		scale = 1 + r.Intn(4)
	case 2:
		scale = 5 + r.Intn(15)
	case 3:
		scale = 20 + r.Intn(19) // up to 38
	default:
		scale = r.Intn(39)
	}
	if scale > decMaxScale {
		scale = decMaxScale
	}
	sign := ""
	if neg {
		sign = "-"
	} else if r.Intn(6) == 0 {
		sign = "+"
	}
	if scale == 0 {
		return sign + digits
	}
	if len(digits) <= scale {
		return sign + "0." + strings.Repeat("0", scale-len(digits)) + digits
	}
	split := len(digits) - scale
	return sign + digits[:split] + "." + digits[split:]
}

// TestDecimalDifferential validates std/decimal against an independent
// math/big.Int + math/big.Rat reference across deterministic adversarial and
// randomized cases covering mixed scales, negative ties, zeros, >=2^127
// divisors, 256-bit cancellation, overflow, divide-by-zero, and all 7
// rounding modes, verifying both the interpreter and native debug/release.
func TestDecimalDifferential(t *testing.T) {
	rng := rand.New(rand.NewSource(20261231))
	modes := []string{
		"HalfEven",
		"HalfAwayFromZero",
		"HalfTowardZero",
		"TowardZero",
		"AwayFromZero",
		"Floor",
		"Ceiling",
	}

	edgeTexts := []string{
		"0", "-0", "+0", "0.00", "-0.00", "0.00000000000000000000000000000000000000",
		"1", "-1", "2", "-2", "3", "-3", "0.5", "-0.5", "1.5", "-1.5", "2.5", "-2.5", "3.5", "-3.5",
		"0.05", "-0.05", "0.15", "-0.15", "0.25", "-0.25", "2.50000000000000000001", "-2.50000000000000000001",
		"0.00000000000000000000000000000000000001", "-0.00000000000000000000000000000000000001",
		"18446744073709551615", "-18446744073709551616",
		"170141183460469231731687303715884105727",
		"170141183460469231731687303715884105728",
		"170141183460469231731687303715884105729",
		"340282366920938463463374607431768211455",
		"-340282366920938463463374607431768211455",
		"3.40282366920938463463374607431768211455",
		"-3.40282366920938463463374607431768211455",
		"34028236692093846346337460743176821146",
		"-34028236692093846346337460743176821145.5",
		"238197656844656924424362225202237748019",
		"0.7",
	}

	pool := make([]string, 0, len(edgeTexts)+120)
	pool = append(pool, edgeTexts...)
	for len(pool) < len(edgeTexts)+120 {
		pool = append(pool, genDecimalText(rng))
	}

	type checkCase struct {
		desc string
		want string
	}
	var expected []checkCase
	var src strings.Builder
	src.WriteString(`module t
import "std/decimal"

func print_err(e: decimal.Error) {
    match e {
        Syntax => print_str("syntax")
        Overflow => print_str("overflow")
        InvalidScale => print_str("invalid_scale")
        DivideByZero => print_str("div_zero")
    }
}

func emit(r: Result[decimal.Decimal, decimal.Error]) {
    match r {
        Ok(d) => { print_str("ok "); print_str(decimal.format(d).as_view()) }
        Err(e) => { print_str("err "); print_err(e) }
    }
    println()
}

func must(s: view[]u8) -> decimal.Decimal {
    match decimal.parse(s) {
        Ok(d) => return d
        Err(e) => trap()
    }
}

func main() -> i32 {
`)

	addWant := func(desc, val, errStr string) {
		if errStr != "" {
			expected = append(expected, checkCase{desc: desc, want: "err " + errStr})
		} else {
			expected = append(expected, checkCase{desc: desc, want: "ok " + val})
		}
	}

	// 1. Parse + format on every pool entry plus invalid/overflow texts.
	invalidTexts := []string{
		"", "+", "-", ".", ".5", "5.", "1.2.3", "1_000", "1,000", " 1", "1 ",
		"1e3", "NaN", "Inf", "--1",
		"340282366920938463463374607431768211456",
		"-340282366920938463463374607431768211456",
		"0." + strings.Repeat("0", 39),
		"999999999999999999999999999999999999999999x",
	}
	for _, s := range append(append([]string{}, pool...), invalidTexts...) {
		d, errStr := refParse(s)
		if errStr != "" {
			addWant("parse "+s, "", errStr)
		} else {
			addWant("parse "+s, refFormat(d), "")
		}
		fmt.Fprintf(&src, "    emit(decimal.parse(%q))\n", s)
	}

	parsedPool := make([]refDecimal, len(pool))
	for i, s := range pool {
		d, errStr := refParse(s)
		if errStr != "" {
			t.Fatalf("pool[%d]=%q failed refParse: %s", i, s, errStr)
		}
		parsedPool[i] = d
	}

	// 2. Compare, add, sub, mul across 250 mixed pairs.
	for i := 0; i < 250; i++ {
		ia := rng.Intn(len(pool))
		ib := rng.Intn(len(pool))
		if i < 40 {
			ia = i % len(edgeTexts)
			ib = (i*7 + 3) % len(edgeTexts)
		}
		sa, sb := pool[ia], pool[ib]
		a, b := parsedPool[ia], parsedPool[ib]

		// compare
		c := a.rat().Cmp(b.rat())
		expected = append(expected, checkCase{desc: fmt.Sprintf("cmp(%s,%s)", sa, sb), want: fmt.Sprintf("%d", c)})
		fmt.Fprintf(&src, "    print_i64(i64(decimal.compare(must(%q), must(%q)))); println()\n", sa, sb)

		// add
		v, e := refAdd(a, b)
		addWant(fmt.Sprintf("add(%s,%s)", sa, sb), v, e)
		fmt.Fprintf(&src, "    emit(decimal.add(must(%q), must(%q)))\n", sa, sb)

		// sub
		v, e = refSub(a, b)
		addWant(fmt.Sprintf("sub(%s,%s)", sa, sb), v, e)
		fmt.Fprintf(&src, "    emit(decimal.sub(must(%q), must(%q)))\n", sa, sb)

		// mul
		v, e = refMul(a, b)
		addWant(fmt.Sprintf("mul(%s,%s)", sa, sb), v, e)
		fmt.Fprintf(&src, "    emit(decimal.mul(must(%q), must(%q)))\n", sa, sb)
	}

	// 3. Rescale across 140 cases covering all 7 rounding modes.
	for i := 0; i < 140; i++ {
		ia := rng.Intn(len(pool))
		if i < len(edgeTexts) {
			ia = i
		}
		sa := pool[ia]
		a := parsedPool[ia]
		target := rng.Intn(decMaxScale + 1)
		if i%3 == 0 {
			target = 0
		} else if i%3 == 1 && a.scale > 0 {
			target = rng.Intn(a.scale)
		}
		mode := modes[i%len(modes)]
		v, e := refRescale(a, target, mode)
		addWant(fmt.Sprintf("rescale(%s,%d,%s)", sa, target, mode), v, e)
		fmt.Fprintf(&src, "    emit(decimal.rescale(must(%q), %du32, decimal.Rounding.%s))\n", sa, target, mode)
	}

	// 4. mul_rescaled across 140 cases covering all 7 rounding modes.
	for i := 0; i < 140; i++ {
		ia := rng.Intn(len(pool))
		ib := rng.Intn(len(pool))
		sa, sb := pool[ia], pool[ib]
		a, b := parsedPool[ia], parsedPool[ib]
		target := rng.Intn(decMaxScale + 1)
		switch i % 4 {
		case 0:
			target = 0
		}
		mode := modes[i%len(modes)]
		v, e := refMulRescaled(a, b, target, mode)
		addWant(fmt.Sprintf("mul_rescaled(%s,%s,%d,%s)", sa, sb, target, mode), v, e)
		fmt.Fprintf(&src, "    emit(decimal.mul_rescaled(must(%q), must(%q), %du32, decimal.Rounding.%s))\n", sa, sb, target, mode)
	}

	// 5. div across 210 cases covering all 7 rounding modes, mixed scales,
	//    large >=2^127 divisors, negative ties, div-by-zero, and overflow.
	for i := 0; i < 210; i++ {
		ia := rng.Intn(len(pool))
		ib := rng.Intn(len(pool))
		if i < 35 {
			ia = i % len(edgeTexts)
			ib = (i*5 + 1) % len(edgeTexts)
		}
		sa, sb := pool[ia], pool[ib]
		a, b := parsedPool[ia], parsedPool[ib]
		target := rng.Intn(decMaxScale + 1)
		switch i % 4 {
		case 0:
			target = 0
		case 1:
			target = decMaxScale
		}
		mode := modes[i%len(modes)]
		v, e := refDiv(a, b, target, mode)
		addWant(fmt.Sprintf("div(%s,%s,%d,%s)", sa, sb, target, mode), v, e)
		fmt.Fprintf(&src, "    emit(decimal.div(must(%q), must(%q), %du32, decimal.Rounding.%s))\n", sa, sb, target, mode)
	}

	src.WriteString("    return 0i32\n}\n")

	files := []*source.File{{Name: "decimal_diff.kern", Bytes: []byte(src.String())}}
	prog := resolve.Resolve(files)
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %s", prog.Diags[0].Message)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %s", ds[0].Message)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %s", ds[0].Message)
	}
	if err := opt.Run(mod, opt.Options{}); err != nil {
		t.Fatalf("opt: %v", err)
	}

	var out, errb bytes.Buffer
	if status := interp.New(mod, "decimal_diff.kern", &out, &errb).Run(); status != 0 {
		t.Fatalf("interpreter status %d: %s", status, errb.String())
	}

	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != len(expected) {
		t.Fatalf("got %d output lines, want %d", len(lines), len(expected))
	}
	mismatches := 0
	for i, tc := range expected {
		if lines[i] != tc.want {
			if mismatches < 20 {
				t.Errorf("case %d (%s): got %q, want %q", i, tc.desc, lines[i], tc.want)
			}
			mismatches++
		}
	}
	if mismatches > 0 {
		t.Fatalf("%d/%d differential mismatches", mismatches, len(expected))
	}
	t.Logf("verified %d differential decimal operations against math/big.Rat", len(expected))

	if native.Available() {
		for _, level := range []string{"debug", "release"} {
			t.Run("native_"+level, func(t *testing.T) {
				nativeRunOpt(t, files, header{}, out.Bytes(), errb.Bytes(), 0, level)
			})
		}
	}
}
