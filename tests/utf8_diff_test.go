package tests

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// TestUTF8Differential checks std/str's utf8_valid and utf8_count against
// Go's unicode/utf8 (specs/std-gaps §4 item 6), which follows the same
// Unicode Table 3-7: one kern program over 600 byte strings from a fixed
// seed, two thirds near-valid sequences of lead and continuation bytes,
// a third well-formed strings of random scalar values, run in the
// interpreter and compared line by line.
func TestUTF8Differential(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	var cases [][]byte
	// near-valid strings: chunks of a lead byte (every lead from 0xC0 up,
	// the special ones E0, ED, F0 and F4 included) followed by one fewer,
	// as many or one more continuation bytes than it announces, each drawn
	// from the whole 0x80-0xBF range, so overlong forms, surrogates, values
	// above U+10FFFF, cut-off and over-long sequences all occur; with
	// ASCII and arbitrary bytes between the chunks
	leads := []byte{0xC0, 0xC1, 0xC2, 0xDF, 0xE0, 0xE1, 0xEC, 0xED, 0xEE, 0xEF, 0xF0, 0xF1, 0xF3, 0xF4, 0xF5, 0xF8, 0xFF}
	announce := func(lead byte) int {
		switch {
		case lead >= 0xF0:
			return 3
		case lead >= 0xE0:
			return 2
		}
		return 1
	}
	for len(cases) < 400 {
		var b []byte
		for k := 1 + r.Intn(3); k > 0; k-- {
			switch c := r.Intn(10); {
			case c < 2:
				b = append(b, byte(0x20+r.Intn(0x5F)))
			case c < 3:
				b = append(b, byte(r.Intn(256)))
			default:
				lead := leads[r.Intn(len(leads))]
				b = append(b, lead)
				for n := announce(lead) + r.Intn(3) - 1; n > 0; n-- {
					b = append(b, byte(0x80+r.Intn(0x40)))
				}
			}
		}
		cases = append(cases, b)
	}
	edges := []rune{0, 0x7F, 0x80, 0x7FF, 0x800, 0xD7FF, 0xE000, 0xFFFF, 0x10000, 0x10FFFF}
	for len(cases) < 600 {
		var b []byte
		for k := r.Intn(5); k >= 0; k-- {
			var c rune
			switch r.Intn(3) {
			case 0:
				c = edges[r.Intn(len(edges))]
			case 1:
				c = rune(r.Intn(0x80))
			default:
				c = rune(r.Intn(0x110000))
				if c >= 0xD800 && c <= 0xDFFF {
					c = 0xFFFD
				}
			}
			b = utf8.AppendRune(b, c)
		}
		cases = append(cases, b)
	}
	var src, want strings.Builder
	src.WriteString("module t\nimport \"std/str\"\nfunc report(s: view[]u8) {\n    if str.utf8_valid(s) { print_str(\"valid \") } else { print_str(\"invalid \") }\n    match str.utf8_count(s) {\n        Some(n) => print_u64(u64(n))\n        None => print_str(\"none\")\n    }\n    println()\n}\nfunc main() -> i32 {\n    s := str.String.new()\n")
	valid, invalid := 0, 0
	for _, b := range cases {
		src.WriteString("    s.clear()\n")
		for _, x := range b {
			fmt.Fprintf(&src, "    s.push(%du8)\n", x)
		}
		src.WriteString("    report(s.as_view())\n")
		if utf8.Valid(b) {
			fmt.Fprintf(&want, "valid %d\n", utf8.RuneCount(b))
			valid++
		} else {
			want.WriteString("invalid none\n")
			invalid++
		}
	}
	src.WriteString("    return 0i32\n}\n")
	if valid < 50 || invalid < 50 {
		t.Fatalf("%d valid and %d invalid strings; want at least 50 of each", valid, invalid)
	}
	got, exp := strings.Split(utf8Interp(t, src.String()), "\n"), strings.Split(want.String(), "\n")
	if len(got) != len(exp) {
		t.Fatalf("%d output lines, want %d", len(got), len(exp))
	}
	for i := range exp {
		if got[i] != exp[i] {
			t.Errorf("string %d % x: kern %q, Go %q", i, cases[i], got[i], exp[i])
		}
	}
}

// utf8Interp runs src in the interpreter and returns what it printed.
func utf8Interp(t *testing.T, src string) string {
	t.Helper()
	files := []*source.File{{Name: "utf8.kern", Bytes: []byte(src)}}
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
	if status := interp.New(mod, "utf8.kern", &out, &errb).Run(); status != 0 {
		t.Fatalf("interpreter status %d: %s", status, errb.String())
	}
	return out.String()
}

// utf8BoundaryCorpus is the texts TestUTF8CursorDifferential walks: the
// first and last scalar of each encoded length and of each range a lead byte
// limits, every truncation of them, and each special lead byte with a second,
// third or fourth byte just inside and just outside what may follow it.
func utf8BoundaryCorpus() [][]byte {
	corpus := [][]byte{{}}
	add := func(parts ...[]byte) { corpus = append(corpus, bytes.Join(parts, nil)) }

	var all []byte
	for _, c := range []rune{
		0, 0x7F, 0x80, 0x7FF, 0x800, 0xFFF, 0x1000, 0xCFFF, 0xD000, 0xD7FF, 0xE000,
		0xFFFD, 0xFFFF, 0x10000, 0x3FFFF, 0x40000, 0xFFFFF, 0x100000, 0x10FFFF,
	} {
		b := utf8.AppendRune(nil, c)
		all = append(all, b...)
		add(b)
		for n := 1; n < len(b); n++ {
			add(b[:n])                      // cut off by the end
			add(b[:n], []byte("a"))         // by ASCII
			add(b[:n], b)                   // by another scalar
			add([]byte("a"), b[n:])         // its lead lost
			add(b, b[len(b)-n:], []byte{0}) // continuations left over
		}
	}
	add(all)

	seconds := []byte{0x7F, 0x80, 0x8F, 0x90, 0x9F, 0xA0, 0xBF, 0xC0}
	for _, lead := range []byte{0xC0, 0xC1, 0xC2, 0xDF, 0xE0, 0xE1, 0xEC, 0xED, 0xEE, 0xEF, 0xF0, 0xF1, 0xF3, 0xF4, 0xF5, 0xFF} {
		for _, second := range seconds {
			switch {
			case lead < 0xE0:
				add([]byte{lead, second})
			case lead < 0xF0:
				add([]byte{lead, second, 0x80})
			default:
				add([]byte{lead, second, 0x80, 0xBF})
			}
		}
	}
	for _, last := range []byte{0x7F, 0x80, 0xBF, 0xC0} {
		add([]byte{0xE1, 0x80, last})
		add([]byte{0xF1, 0x80, last, 0x80})
		add([]byte{0xF1, 0x80, 0x80, last})
	}

	// more continuation bytes than any scalar has, and every byte value
	add(bytes.Repeat([]byte{0x80}, 6))
	add([]byte("a"), bytes.Repeat([]byte{0xBF}, 6), []byte("\u00e9"))
	every := make([]byte, 256)
	for i := range every {
		every[i] = byte(i)
	}
	add(every)
	return corpus
}

// The texts lie end to end in one table, so a step that read outside its
// view would see the bytes of the text beside it.
const utf8CursorProgram = `
func num(v: usize) { print_str(" "); print_u64(u64(v)) }

func step(r: Result[Option[utf8.Scalar], utf8.Malformed], after: usize) {
    match r {
        Ok(found) => match found {
            Some(c) => { print_str("scalar"); num(usize(c.code)); num(c.lo); num(c.hi) }
            None => print_str("end")
        }
        Err(e) => { print_str("bad"); num(e.at) }
    }
    print_str(" at")
    num(after)
    println()
}

func report(s: view[]u8) {
    at := 0usize
    while at <= len(s) {
        cur := utf8.Cursor.new(at)
        forward := cur.next(s)
        step(forward, cur.at)
        cur = utf8.Cursor.new(at)
        back := cur.prev(s)
        step(back, cur.at)
        at = at + 1usize
    }
    index := 0usize
    while index <= len(s) + 1usize {
        match utf8.offset(s, index) {
            Ok(found) => match found {
                Some(o) => { print_str("offset"); num(o) }
                None => print_str("none")
            }
            Err(e) => { print_str("bad"); num(e.at) }
        }
        println()
        index = index + 1usize
    }
}

func main() -> i32 {
    lo := 0usize
    i := 0usize
    while i < len(ends) {
        hi := ends[i]
        report(data[lo:hi])
        lo = hi
        i = i + 1usize
    }
    return 0i32
}
`

// TestUTF8CursorDifferential checks std/utf8's Cursor.next, Cursor.prev and
// offset against Go's unicode/utf8 over utf8BoundaryCorpus: both steps from
// every byte position, positions inside a scalar included, with the cursor
// after each, and the offset of every scalar index to past the end. One kern
// program runs in the interpreter and natively, compared line by line.
func TestUTF8CursorDifferential(t *testing.T) {
	corpus := utf8BoundaryCorpus()
	var data, ends, want strings.Builder
	var calls []string // what each line of want is the answer to
	outcomes := map[string]int{}
	expect := func(call, outcome, format string, args ...any) {
		calls = append(calls, call)
		outcomes[outcome]++
		fmt.Fprintf(&want, format+"\n", args...)
	}
	total := 0
	for _, b := range corpus {
		for _, x := range b {
			fmt.Fprintf(&data, "%du8, ", x)
		}
		total += len(b)
		fmt.Fprintf(&ends, "%dusize, ", total)

		// Go gives RuneError of width 1 for a malformed byte, and of width
		// 3 for a well-formed U+FFFD.
		for at := 0; at <= len(b); at++ {
			call := fmt.Sprintf("next(% x) from %d", b, at)
			switch c, n := utf8.DecodeRune(b[at:]); {
			case n == 0:
				expect(call, "next end", "end at %d", at)
			case c == utf8.RuneError && n == 1:
				expect(call, "next bad", "bad %d at %d", at, at)
			default:
				expect(call, "next scalar", "scalar %d %d %d at %d", c, at, at+n, at+n)
			}
			call = fmt.Sprintf("prev(% x) from %d", b, at)
			switch c, n := utf8.DecodeLastRune(b[:at]); {
			case n == 0:
				expect(call, "prev end", "end at %d", at)
			case c == utf8.RuneError && n == 1:
				expect(call, "prev bad", "bad %d at %d", at-1, at)
			default:
				expect(call, "prev scalar", "scalar %d %d %d at %d", c, at-n, at, at-n)
			}
		}
		for index := 0; index <= len(b)+1; index++ {
			call := fmt.Sprintf("offset(% x, %d)", b, index)
			at, left, bad := 0, index, false
			for left > 0 && at < len(b) && !bad {
				c, n := utf8.DecodeRune(b[at:])
				if bad = c == utf8.RuneError && n == 1; !bad {
					at += n
					left--
				}
			}
			switch {
			case bad:
				expect(call, "offset bad", "bad %d", at)
			case left > 0:
				expect(call, "offset none", "none")
			default:
				expect(call, "offset found", "offset %d", at)
			}
		}
	}
	for _, o := range []string{"next end", "next bad", "next scalar", "prev end", "prev bad", "prev scalar", "offset bad", "offset none", "offset found"} {
		if outcomes[o] < 50 {
			t.Errorf("%d calls with outcome %q, want at least 50", outcomes[o], o)
		}
	}
	t.Logf("%d texts, %d bytes, %d calls: %v", len(corpus), total, len(calls), outcomes)

	src := fmt.Sprintf("module t\nimport \"std/utf8\"\nconst data: [%d]u8 = [%s]\nconst ends: [%d]usize = [%s]\n%s",
		total, strings.TrimSuffix(data.String(), ", "), len(corpus), strings.TrimSuffix(ends.String(), ", "), utf8CursorProgram)
	compare := func(t *testing.T, out string) {
		t.Helper()
		got, exp := strings.Split(out, "\n"), strings.Split(want.String(), "\n")
		if len(got) != len(exp) {
			t.Errorf("%d output lines, want %d", len(got), len(exp))
		}
		if last := got[len(got)-1]; last != "" {
			t.Errorf("output ends in an unfinished line %q", last)
		}
		differ := 0
		for i := range min(len(got), len(calls)) {
			if got[i] == exp[i] {
				continue
			}
			if differ++; differ <= 10 {
				t.Errorf("%s: kern %q, Go %q", calls[i], got[i], exp[i])
			}
		}
		if differ > 10 {
			t.Errorf("%d calls differ in all", differ)
		}
	}
	t.Run("interpreter", func(t *testing.T) { compare(t, utf8Interp(t, src)) })
	t.Run("native", func(t *testing.T) {
		out, errb, aborted, timedOut := runNative(t, "utf8.kern", src)
		if aborted || timedOut || errb != "" {
			t.Errorf("native run: aborted %v, timed out %v, stderr %q", aborted, timedOut, errb)
		}
		compare(t, out)
	})
}
