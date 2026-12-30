package tests

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/lexer"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/source"
)

// Test the compiler entry point separately from the example's compatibility
// interface. KERN_FRONT lets the bootstrap verify the exact published binary.
func frontBinary(t *testing.T) string {
	t.Helper()
	return frontBinaryAt(t, "release")
}

func frontBinaryAt(t *testing.T, level string) string {
	t.Helper()
	bin := os.Getenv("KERN_FRONT")
	if bin == "" {
		if !native.Available() {
			t.Skip("clang not available")
		}
		bin = selfhostBinAt(t, filepath.Join("..", "selfhost"), level)
	}
	path, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSelfhostFront(t *testing.T) {
	bin := frontBinary(t)
	run := func(name string, input []byte, status int, out, stderr string, args ...string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Stdin = bytes.NewReader(input)
		var stdout, errors bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &errors
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status {
			t.Fatalf("%s %v: expected status %d, got %v: %.300s", name, args, status, err, errors.String())
		}
		for _, pair := range [][2]string{{out, stdout.String()}, {stderr, errors.String()}} {
			if pair[0] != pair[1] {
				i := firstDiff(pair[0], pair[1])
				t.Fatalf("%s %v: mismatch at %d: want %q, got %q", name, args, i, around(pair[0], i), around(pair[1], i))
			}
		}
	}
	files, count := 0, 0
	check := func(name string, src []byte, bodyless bool) {
		t.Helper()
		tokens, errs := lexer.Lex(src)
		var want strings.Builder
		if len(errs) > 0 {
			want.WriteString("-:")
			for _, e := range errs {
				fmt.Fprintf(&want, "%d:%d %s\n", e.Start, e.End, e.Msg)
			}
			run(name, src, 1, "", want.String(), "lex", "-")
		} else {
			for _, tok := range tokens {
				fmt.Fprintf(&want, "%d:%d %s\t%x\n", tok.Start, tok.End, tok.Kind, tok.Text)
			}
			run(name, src, 0, want.String(), "", "lex", "-")
			count += len(tokens)
		}
		args := []string{"parse", "--spans"}
		if bodyless {
			args = append(args, "--bodyless")
		}
		args = append(args, "-")
		f, ds := parser.ParseWith(&source.File{Name: name, Bytes: src}, parser.Options{AllowBodyless: bodyless})
		if len(ds) > 0 {
			msgs, _ := goLines(name, src, bodyless)
			run(name, src, 1, "", "-:"+msgs, args...)
		} else {
			run(name, src, 0, ast.DumpSpans(f), "", args...)
		}
	}
	for _, dir := range selfhostDirs {
		err := filepath.WalkDir(filepath.Join("..", dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".kern") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			check(path, src, dir == "std")
			files++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 400 {
		t.Fatalf("only %d corpus files", files)
	}
	t.Logf("%d files, %d tokens on lexically valid inputs", files, count)
	for _, src := range []string{
		"", "module λ\nconst Α٢: u64 = 1u64\nfunc 東京() { π := Α٢ }",
		"module m\r\n// κόσμος\r\nconst 字: view[]u8 = \"\\x00\\xff\\0\\n\\t\\\\\\\"\"",
		"module m\nconst Δ: u64 = 12u64λ", "module ١\n", "module \U00010400\nfunc _٧() {}",
		"module e\u0301\n", "module \u00a0☃\u200b\U000e0001\n",
		"module \xff\xc0\x80\xed\xa0\x80\n", "module m\nfunc main() { x := \"\\q\"; @ }",
	} {
		check(fmt.Sprintf("%q", src), []byte(src), false)
	}
	// Only the matching Unicode release can be the oracle for every
	// transition. Other Go versions still exercise the fixed cases above.
	if unicode.Version == "17.0.0" {
		words, invalid := unicodeBoundaries()
		check("identifier boundaries", words, false)
		check("non-identifier boundaries", invalid, false)
	}
	run("index", []byte("module hi\nimport \"foo\"\nfunc f() {}\nconst X: i32 = 1i32\n"), 0, "hi imports=1 declarations=2\n10:22 import \"foo\"\n23:34 func f\n35:54 const X\n", "", "index", "-")
	run("bodyless", []byte("module hi\nfunc f()\n"), 0, "", "", "syntax", "--bodyless", "-")
	bad := filepath.Join(t.TempDir(), "two words.kern")
	if err := os.WriteFile(bad, []byte("module m\nfunc ("), 0o600); err != nil {
		t.Fatal(err)
	}
	msgs, _ := goLines(bad, []byte("module m\nfunc ("), false)
	run("batch", nil, 1, "", bad+":"+msgs, "syntax", bad, "../selfhost/main.kern")
	missing := bad + ".missing"
	run("missing", nil, 2, "", missing+": I/O error\n", "syntax", missing)
}

// Sample both edges of every non-ASCII range. Decimal digits must be
// accepted after an identifier start and rejected in the leading position.
func unicodeBoundaries() ([]byte, []byte) {
	var words, invalid bytes.Buffer
	class := func(r rune) [3]bool {
		return [3]bool{unicode.IsLetter(r), unicode.IsDigit(r), unicode.IsPrint(r)}
	}
	for r := rune(128); r <= unicode.MaxRune; r++ {
		if r >= 0xd800 && r <= 0xdfff {
			continue
		}
		c := class(r)
		if r != 128 && r != unicode.MaxRune && c == class(r-1) && c == class(r+1) {
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if unicode.IsDigit(r) {
				words.WriteByte('x')
			}
			words.WriteRune(r)
			words.WriteByte(' ')
		}
		if !unicode.IsLetter(r) {
			invalid.WriteRune(r)
			invalid.WriteByte(' ')
		}
	}
	return words.Bytes(), invalid.Bytes()
}

// Rule 6.11 applies only to Wasm libraries. Run those fixtures through
// hosted type and JSON acceptance checks, while TestFixtures checks the
// requested target's diagnostic. Native IR requires its own main.
func (h header) rejectsHosted() bool {
	if h.env == "wasm" && strings.HasPrefix(h.code, "WASM_") {
		return false
	}
	return h.expect == "reject"
}
