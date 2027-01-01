package tests

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// yamlDriverSource reads framed documents (`<length>\n<bytes>`) from
// standard input and answers each with one line:
//
//	ok <tree> <hex of the text std/yaml writes back>
//	err <reason> <offset> <line> <column>
//
// A tree is N, B0, B1, D<hex>; (a number's text), T<hex>; (a string),
// [items] or {keys and values alternating}.
const yamlDriverSource = `module driver
import "std/io"
import "std/str"
import "std/yaml"

func hex(s: view[]u8, d: edit[str.String]) {
    for b in s {
        d.push_hex(u64(b >> 4u32))
        d.push_hex(u64(b & 15u8))
    }
}

func tree(v: view[yaml.Value], d: edit[str.String]) {
    match v {
        Null => d.push_str("N")
        Bool(b) => { if b { d.push_str("B1") } else { d.push_str("B0") } }
        Number(t) => { d.push_str("D"); hex(t.as_view(), d); d.push_str(";") }
        Text(t) => { d.push_str("T"); hex(t.as_view(), d); d.push_str(";") }
        Sequence(items) => {
            d.push_str("[")
            for x in items.as_view() { tree(x, d) }
            d.push_str("]")
        }
        Mapping(entries) => {
            d.push_str("{")
            for e in entries.as_view() {
                d.push_str("T"); hex(e.key.as_view(), d); d.push_str(";")
                tree(e.value, d)
            }
            d.push_str("}")
        }
    }
}

func name(r: yaml.Reason, d: edit[str.String]) {
    match r {
        InvalidUtf8 => d.push_str("InvalidUtf8")
        InvalidCharacter => d.push_str("InvalidCharacter")
        Syntax => d.push_str("Syntax")
        BadIndentation => d.push_str("BadIndentation")
        TabIndentation => d.push_str("TabIndentation")
        Unterminated => d.push_str("Unterminated")
        BadEscape => d.push_str("BadEscape")
        DuplicateKey => d.push_str("DuplicateKey")
        KeyTooLong => d.push_str("KeyTooLong")
        TooDeep => d.push_str("TooDeep")
        Anchor => d.push_str("Anchor")
        Alias => d.push_str("Alias")
        Tag => d.push_str("Tag")
        Directive => d.push_str("Directive")
        MultipleDocuments => d.push_str("MultipleDocuments")
        ComplexKey => d.push_str("ComplexKey")
        NonStringKey => d.push_str("NonStringKey")
        MultilineScalar => d.push_str("MultilineScalar")
    }
}

func answer(text: view[]u8, d: edit[str.String]) {
    match yaml.parse(text) {
        Ok(v) => {
            d.push_str("ok ")
            tree(v, d)
            d.push_str(" ")
            w := str.String.new()
            match yaml.write(v, w) {
                Ok(u) => hex(w.as_view(), d)
                Err(e) => d.push_str("refused")
            }
        }
        Err(e) => {
            d.push_str("err ")
            name(e.reason, d)
            d.push_str(" ")
            d.push_u64(u64(e.at))
            d.push_str(" ")
            d.push_u64(u64(e.line))
            d.push_str(" ")
            d.push_u64(u64(e.column))
        }
    }
    d.push_str("\n")
}

func main() -> i32 {
    match io.read_stdin() {
        Ok(input) => {
            d := str.String.new()
            with s := input.as_view() {
                at := 0usize
                while at < len(s) {
                    size := 0usize
                    while s[at] != 10u8 {
                        size = size * 10usize + usize(s[at] - 48u8)
                        at = at + 1usize
                    }
                    at = at + 1usize
                    answer(s[at:at + size], d)
                    at = at + size
                }
            }
            match io.write_stdout(d.as_view()) {
                Ok(u) => return 0i32
                Err(e) => return 4i32
            }
        }
        Err(e) => return 3i32
    }
}
`

// yamlReference is the independent reader: Ruby's Psych, a binding of
// libyaml. It takes the same frames and prints the same trees. libyaml
// finds the structure and each scalar's text and style; the core schema is
// applied here with the expressions YAML 1.2.2 §10.3.2 gives, because Psych
// itself resolves by YAML 1.1. What the subset leaves out prints as "other".
// With the argument "strict", it also answers "other" when YAML 1.1 would
// read one of the document's core schema strings as something else.
const yamlReference = `
$stdin.binmode
input = $stdin.read
strict = ARGV[0] == "strict"
scanner = begin
  Psych::ScalarScanner.new(Psych::ClassLoader.new)
rescue ArgumentError
  Psych::ScalarScanner.new(Psych::ClassLoader.new, strict_integer: false)
end
hex = ->(s) { s.b.unpack1("H*") }
tree = lambda do |n|
  raise NotImplementedError if n.is_a?(Psych::Nodes::Alias) || n.anchor || n.tag
  case n
  when Psych::Nodes::Scalar
    v = n.value
    next "T#{hex[v]};" if n.quoted || n.style > Psych::Nodes::Scalar::PLAIN
    case v
    when /\A(null|Null|NULL|~|)\z/ then "N"
    when /\A(true|True|TRUE)\z/ then "B1"
    when /\A(false|False|FALSE)\z/ then "B0"
    when /\A[-+]?[0-9]+\z/, /\A0o[0-7]+\z/, /\A0x[0-9a-fA-F]+\z/,
         /\A[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?\z/,
         /\A[-+]?(\.inf|\.Inf|\.INF)\z/, /\A(\.nan|\.NaN|\.NAN)\z/ then "D#{hex[v]};"
    else
      raise NotImplementedError if strict && (!scanner.tokenize(v).is_a?(String) || v =~ /\A(y|n)\z/i)
      "T#{hex[v]};"
    end
  when Psych::Nodes::Sequence
    "[" + n.children.map(&tree).join + "]"
  when Psych::Nodes::Mapping
    keys = n.children.each_slice(2).map { |k, _| tree[k] }
    raise NotImplementedError if keys.uniq != keys || keys.any? { |k| k[0] != "T" }
    "{" + n.children.map(&tree).join + "}"
  end
end
at = 0
while at < input.bytesize
  nl = input.index("\n".b, at)
  size = input.byteslice(at, nl - at).to_i
  doc = input.byteslice(nl + 1, size).force_encoding("UTF-8")
  at = nl + 1 + size
  puts(begin
    docs = Psych.parse_stream(doc).children
    if docs.empty? then "ok N"
    elsif docs.size > 1 then "other"
    else "ok " + tree[docs[0].children[0]]
    end
  rescue NotImplementedError then "other"
  rescue Psych::SyntaxError, ArgumentError then "err"
  end)
end
`

type yamlAnswer struct {
	ok      bool
	tree    string
	written string // the text std/yaml writes back
	reason  string
	where   string // offset, line and column
	refused bool   // read, but write answers an error
}

func yamlFrames(docs []string) []byte {
	var b bytes.Buffer
	for _, d := range docs {
		fmt.Fprintf(&b, "%d\n%s", len(d), d)
	}
	return b.Bytes()
}

func yamlRun(t *testing.T, cmd *exec.Cmd, docs []string) []string {
	t.Helper()
	cmd.Stdin = bytes.NewReader(yamlFrames(docs))
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s: %v\n%s", filepath.Base(cmd.Path), err, errb.String())
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != len(docs) {
		t.Fatalf("%s: %d answers for %d documents", filepath.Base(cmd.Path), len(lines), len(docs))
	}
	return lines
}

// yamlKern builds the driver and returns a function that parses documents.
func yamlKern(t *testing.T) func([]string) []yamlAnswer {
	t.Helper()
	if !native.Available() {
		t.Skip("native toolchain unavailable")
	}
	bin := filepath.Join(t.TempDir(), "yaml-driver")
	files := []*source.File{{Name: "driver.kern", Bytes: []byte(yamlDriverSource)}}
	ds, err := native.Build(files, bin, native.Options{})
	if err != nil {
		t.Fatalf("native build: %v", err)
	}
	if len(ds) > 0 {
		t.Fatalf("diagnostics:\n%s", render(ds))
	}
	return func(docs []string) []yamlAnswer {
		t.Helper()
		var out []yamlAnswer
		for i, line := range yamlRun(t, exec.Command(bin), docs) {
			kind, rest, _ := strings.Cut(line, " ")
			a, b, _ := strings.Cut(rest, " ")
			if kind == "err" {
				out = append(out, yamlAnswer{reason: a, where: b})
				continue
			}
			if b == "refused" {
				out = append(out, yamlAnswer{ok: true, tree: a, refused: true})
				continue
			}
			w, err := hex.DecodeString(b)
			if err != nil {
				t.Fatalf("document %d %q: write answered %q", i, docs[i], b)
			}
			out = append(out, yamlAnswer{ok: true, tree: a, written: string(w)})
		}
		return out
	}
}

// yamlRuby returns the reference reader, or skips the test without it.
func yamlRuby(t *testing.T) func(docs []string, args ...string) []string {
	t.Helper()
	ruby, err := exec.LookPath("ruby")
	if err != nil {
		t.Skip("no ruby: the libyaml comparison is skipped")
	}
	out, err := exec.Command(ruby, "-rpsych", "-e", "print Psych::LIBYAML_VERSION").CombinedOutput()
	if err != nil {
		t.Skipf("ruby has no psych: %s", out)
	}
	// Older ones, such as the 0.2.1 of macOS, refuse plain scalars with a
	// colon or a question mark in a flow collection.
	var major, minor, patch int
	if _, err := fmt.Sscanf(string(out), "%d.%d.%d", &major, &minor, &patch); err != nil {
		t.Skipf("libyaml version %q: %v", out, err)
	}
	if major == 0 && (minor < 2 || minor == 2 && patch < 5) {
		t.Skipf("libyaml %s is older than 0.2.5: the comparison is skipped", out)
	}
	return func(docs []string, args ...string) []string {
		t.Helper()
		return yamlRun(t, exec.Command(ruby, append([]string{"-rpsych", "-e", yamlReference, "--"}, args...)...), docs)
	}
}

// yamlUnsupported: the reasons that name a YAML feature outside the subset.
var yamlUnsupported = map[string]bool{
	"Anchor": true, "Alias": true, "Tag": true, "Directive": true, "MultipleDocuments": true,
	"ComplexKey": true, "NonStringKey": true, "MultilineScalar": true, "DuplicateKey": true,
}

// yamlAccepted are documents of the subset, one or more for every form
// docs/yaml.md promises.
var yamlAccepted = []string{
	"", "\n\n", "# only a comment\n", "---\n", "--- # c\n...\n", "--- x\n", "--- [a]\n", "--- |\n a\n", "...\n", "\ufeffa: 1\n", "---\na: 1\n...\n# end\n",
	"a: 1\nb:\n  c: x\n  d:\n    e: y\nf: z\n",
	"a:\n- 1\n- 2\nb: 3\n", "a:\n  - 1\n  - 2\nb: 3\n", "- a\n-\n- \n- b: 1\n  c: 2\n-   d: 1\n    e: 2\n- - x\n  - - y\n",
	"-\n  a: 1\n-\n  - b\n", "a:\nb:\n\nc: # comment\n  d: 1\n", "a:\r\n  - b\r\n  - |\r\n    x\r\n    y\r\n",
	"- ~\n- null\n- Null\n- NULL\n- nULL\n- true\n- True\n- TRUE\n- tRUE\n- false\n- False\n- FALSE\n- yes\n- No\n- on\n- y\n",
	"- 0\n- -0\n- +12\n- 007\n- 0o17\n- 0o18\n- 0x1F\n- 0xg\n- 0x\n- -0x1\n- 1_000\n- 0b1\n- 1:30\n- 2026-12-31\n",
	"- 1.\n- .5\n- -.5\n- 1.5e3\n- 1e3\n- 1E-3\n- 1e\n- .\n- .e1\n- 1.2.3\n- .inf\n- -.Inf\n- +.INF\n- .nan\n- -.nan\n- .NaN\n- -\n-  +\n",
	"url: http://x.y/z?a=b#c\ntime: a:b:c\nhash: a#b\npct: 50%\nat: a@b\nflowish: a[0], {b}\ndash: -x\nq: ?x\ncolon: :x\n---x: 1\n",
	"a: b   # comment\nc: 'd' # comment\ne: [1] # comment\nf: |  # comment\n  # not a comment\n  g\n# comment\n  # indented comment\nh: 1\n",
	"a: 'it''s'\nb: ''\nc: ''''\nd: \"\"\ne: 'a\\nb'\n'f g': 1\n\"h: i\": 2\n",
	`"\0\a\b\t\n\v\f\r\e\ \"\/\\\N\_\L\P\x41\u00e9\U0001F600"`, "\"a\tb\"\n", "'a\tb'\n",
	"- |\n  a\n  b\n- |-\n  a\n- |+\n  a\n\n- |\n  a\n\n\n- c\n", "- |\n   x\n    y\n  \n   z\n", "- |2\n    a\n   b\n- |1-\n  c\n- |-1\n  c\n- >+2\n    a\n\n",
	"- >\n  a\n  b\n\n  c\n\n\n  d\n    e\n  f\n\n    g\n\n  h\n", "- >-\n\n  a\n  b\n\n", "- >+\n  a\n\n\n", "- >\n  a\n  \tb\n  c\n", "a: |\nb: >\nc: |+\n\n\nd: |-\n\n", "a: |\n  x", "a: >\n  x\n  y", "a: |+\n  x\n\n  ",
	"--- |\n%!PS-Adobe-2.0\n", // YAML 1.2.2 example 9.5
	"|\n  root\n", ">-\n  root\n  two\n",
	"[]", "{}", "[ ]\n", "[1, [2, {a: b}], {}]", "{a: 1, b: [x, y], c: {d: e}, f: , g}", "[a, b, ]", "{a: 1, }", `{"a":1,"b":[true,null],"c":"x:y"}`, "{'a':b}",
	"a: [\n  1,\n  2 # two\n]\nb: {\n  c: 1,\n  d: 2\n  }\n", "{\n\t\"a\": 1,\n\t\"b\": [\n\t\t2\n\t]\n}\n", "- [a b, c-d, e:f, -1, a#b]\n- [::x, ?y]\n",
	"a: {b: http://x/y}\n", "é: ü\n日本: [語, 😀]\n", "'1': a\n\"true\": b\n\"\": c\n",
	"a:\t1\nb: \t x\t\nc:\t# comment\n  d\n", "a:\n  x\nb:\n    'y'\n", "a : 1\n'b' : 2\n", "a b c: d e f\n", "a: - b\n"[:3] + "-b\n", "a:\n \n \t\n b: 1\n",
}

// yamlRefused are documents std/yaml must refuse, and where.
var yamlRefused = []struct{ doc, reason, where string }{
	{"a: \xff\n", "InvalidUtf8", "3 1 4"}, {"a: \xc0\x80\n", "InvalidUtf8", "3 1 4"}, {"a: \xed\xa0\x80", "InvalidUtf8", "3 1 4"},
	{"a: \x01\n", "InvalidCharacter", "3 1 4"}, {"a: \x00", "InvalidCharacter", "3 1 4"}, {"a\rb\n", "InvalidCharacter", "1 1 2"}, {"a: b\r", "InvalidCharacter", "4 1 5"}, {"é: \ufeff\n", "InvalidCharacter", "4 1 4"}, {"a: \x7f\n", "InvalidCharacter", "3 1 4"}, {"a: \u0081", "InvalidCharacter", "3 1 4"},
	{"a: &x 1\n", "Anchor", "3 1 4"}, {"&x a: 1\n", "Anchor", "0 1 1"}, {"a: &x\n  b: 1\n", "Anchor", "3 1 4"}, {"a: *x\n", "Alias", "3 1 4"}, {"<<: *x\n", "Alias", "4 1 5"}, {"[*x]\n", "Alias", "1 1 2"},
	{"a: !!str 1\n", "Tag", "3 1 4"}, {"!x\na: 1\n", "Tag", "0 1 1"}, {"- !x y\n", "Tag", "2 1 3"},
	{"%YAML 1.2\n---\na: 1\n", "Directive", "0 1 1"}, {"# c\n%TAG ! x\n---\n", "Directive", "4 2 1"},
	{"a: 1\n---\nb: 2\n", "MultipleDocuments", "5 2 1"}, {"---\n---\n", "MultipleDocuments", "4 2 1"}, {"a\n...\nb\n", "MultipleDocuments", "6 3 1"},
	{"? a\n: b\n", "ComplexKey", "0 1 1"}, {"[a]: b\n", "ComplexKey", "0 1 1"}, {"{a: 1}: b\n", "ComplexKey", "0 1 1"}, {"[a: b]\n", "ComplexKey", "2 1 3"}, {"[\"a\":b]\n", "ComplexKey", "4 1 5"}, {"{[a]: b}\n", "ComplexKey", "1 1 2"}, {"{? a : b}\n", "ComplexKey", "1 1 2"},
	{"1: a\n", "NonStringKey", "0 1 1"}, {"a:\n  true: b\n", "NonStringKey", "5 2 3"}, {"~: a\n", "NonStringKey", "0 1 1"}, {": a\n", "NonStringKey", "0 1 1"}, {"{1.5: a}\n", "NonStringKey", "1 1 2"}, {"{: a}\n", "NonStringKey", "1 1 2"},
	{"a: b\n  c\n", "MultilineScalar", "7 2 3"}, {"a\nb\n", "MultilineScalar", "2 2 1"}, {"a: \"b\n  c\"\n", "MultilineScalar", "5 1 6"}, {"a: 'b\n  c'\n", "MultilineScalar", "5 1 6"}, {"[a\n b]\n", "MultilineScalar", "4 2 2"}, {"\"a\\\n b\"\n", "MultilineScalar", "2 1 3"},
	{"a: 1\nb: 2\na: 3\n", "DuplicateKey", "10 3 1"}, {"{a: 1, 'a': 2}\n", "DuplicateKey", "7 1 8"}, {"\"\\x61\": 1\na: 2\n", "DuplicateKey", "10 2 1"}, {"- a:\n  a:\n", "DuplicateKey", "7 2 3"},
	{"\ta: 1\n", "TabIndentation", "0 1 1"}, {"a:\n\tb: 1\n", "TabIndentation", "3 2 1"}, {"a:\n  \tb: 1\n", "TabIndentation", "5 2 3"}, {"-\t- a\n", "TabIndentation", "1 1 2"}, {"- \ta: 1\n", "TabIndentation", "2 1 3"}, {"a: |\n\tb\n", "TabIndentation", "5 2 1"}, {"a: |\n  b\n\t\nc: 1\n", "TabIndentation", "9 3 1"}, {"a: |\n  b\n \t# c\n", "TabIndentation", "10 3 2"},
	{"a: 1\n b: 2\n", "MultilineScalar", "6 2 2"}, {"a:\n  b: 1\n c: 2\n", "BadIndentation", "11 3 2"}, {"- a\n - b\n", "MultilineScalar", "5 2 2"}, {"-  - a\n - b\n", "BadIndentation", "8 2 2"}, {"a: 'x'\n  b: 1\n", "BadIndentation", "9 2 3"}, {" a: 1\nb: 2\n", "Syntax", "6 2 1"}, {"a: |\n    b\n   c\n", "BadIndentation", "14 3 4"}, {"a: |\n     \n  b\n", "BadIndentation", "5 2 1"}, {"a: [1,\n2]\n", "BadIndentation", "7 2 1"}, {"a:\n  b: [\n1]\n", "BadIndentation", "10 3 1"},
	{"- a\nb: 1\n", "Syntax", "4 2 1"}, {"a: 1\n- b\n", "Syntax", "5 2 1"}, {"a: b: c\n", "Syntax", "4 1 5"}, {"a: - b\n", "Syntax", "3 1 4"}, {"a: 1\nb\n", "Syntax", "6 2 2"}, {"'a' b\n", "Syntax", "4 1 5"}, {"'a'#b\n", "Syntax", "3 1 4"}, {"[a] b\n", "Syntax", "4 1 5"}, {"[a]]\n", "Syntax", "3 1 4"}, {"a: @b\n", "Syntax", "3 1 4"}, {"a: `b\n", "Syntax", "3 1 4"}, {"a: %b\n", "Syntax", "3 1 4"}, {"a: ,\n", "Syntax", "3 1 4"}, {"a: ]\n", "Syntax", "3 1 4"},
	{"[a,,b]\n", "Syntax", "3 1 4"}, {"[,]\n", "Syntax", "1 1 2"}, {"[- a]\n", "Syntax", "1 1 2"}, {"[-]\n", "Syntax", "1 1 2"}, {"{a: b: c}\n", "Syntax", "5 1 6"}, {"{a: 1 ]\n", "Syntax", "6 1 7"}, {"{'a' b}\n", "Syntax", "5 1 6"}, {"['a' 'b']\n", "Syntax", "5 1 6"}, {"--- a: 1\n", "Syntax", "5 1 6"}, {"--- - a\n", "Syntax", "4 1 5"}, {"... a\n", "Syntax", "4 1 5"},
	{"a: |x\n", "Syntax", "4 1 5"}, {"a: |0\n", "Syntax", "4 1 5"}, {"a: |++\n", "Syntax", "5 1 6"}, {"a: |12\n", "Syntax", "5 1 6"}, {"a: | b\n", "Syntax", "5 1 6"}, {"| : a\n", "Syntax", "2 1 3"},
	{"a: 'b\n", "Unterminated", "3 1 4"}, {"a: \"b", "Unterminated", "3 1 4"}, {"a: \"b\\", "Unterminated", "3 1 4"}, {"[a, b\n", "Unterminated", "0 1 1"}, {"a: {b: [1}\n", "Syntax", "9 1 10"}, {"{a: 1\n---\n", "Unterminated", "0 1 1"}, {"{a", "Unterminated", "0 1 1"}, {"{a:", "Unterminated", "0 1 1"}, {"[", "Unterminated", "0 1 1"},
	{`"\q"`, "BadEscape", "1 1 2"}, {`"\x4"`, "BadEscape", "1 1 2"}, {`"\ud83d\ude00"`, "BadEscape", "1 1 2"}, {`"\U00110000"`, "BadEscape", "1 1 2"}, {`"\u12"`, "BadEscape", "1 1 2"}, {`"a\'"`, "BadEscape", "2 1 3"},
}

// yamlLax names the limit of libyaml by which it refuses a document that
// std/yaml rightly reads; "" when there is none.
func yamlLax(doc string) string {
	text := strings.TrimSpace(yamlComment.ReplaceAllString(doc, ""))
	switch {
	case strings.Contains(doc, "\t"):
		return "no tab before a token or a comment"
	case strings.HasPrefix(text, "..."):
		return "no end marker without a document"
	case yamlRootBlock.MatchString(text):
		return "no block string at column 0"
	case yamlFlowColon.MatchString(doc):
		return "no plain scalar that begins with : or ? in a flow collection"
	}
	return ""
}

var (
	yamlComment   = regexp.MustCompile(`(?m)^\s*#.*$`)
	yamlFlowColon = regexp.MustCompile(`[\[{](.|\s)*[\[{,:]\s*[:?]`)
	yamlRootBlock = regexp.MustCompile(`^(---\s+)?[|>]`)
)

// yamlStricter names the rule of YAML 1.2, or of docs/yaml.md, by which
// std/yaml refuses a document that libyaml reads; "" when there is none,
// which is a defect in one of them.
func yamlStricter(doc string, a yamlAnswer) string {
	at, _ := strconv.Atoi(strings.Fields(a.where)[0])
	rest := doc[at:]
	switch {
	case a.reason == "InvalidCharacter" && rest[0] == '\r':
		return "a lone CR is refused"
	case a.reason == "InvalidCharacter" && strings.HasPrefix(rest, "\ufeff"):
		return "a byte order mark inside the text is refused"
	case a.reason == "Syntax" && rest[0] == '#':
		return "a comment needs white space before it"
	case a.reason == "Syntax" && (rest[0] == '|' || rest[0] == '>'):
		return "a block string must be indented more than its parent"
	case a.reason == "Syntax" && rest[0] == '-' && len(rest) > 1 && strings.ContainsRune(",[]{}", rune(rest[1])):
		return "- cannot be a flow collection's plain scalar"
	case a.reason == "BadIndentation" && strings.ContainsAny(doc[:at], "[{"):
		return "a flow collection's lines must be indented more than its parent"
	case a.reason == "TabIndentation":
		return "a tab before a continued scalar"
	}
	return ""
}

func TestYAMLSubset(t *testing.T) {
	kern := yamlKern(t)
	accepted := kern(yamlAccepted)
	for i, a := range accepted {
		if !a.ok || a.refused {
			t.Errorf("%q: refused, %s at %s", yamlAccepted[i], a.reason, a.where)
		}
	}
	yamlCheckRewrite(t, kern, yamlAccepted, accepted)
	var docs []string
	for _, c := range yamlRefused {
		docs = append(docs, c.doc)
	}
	for i, a := range kern(docs) {
		if c := yamlRefused[i]; a.reason != c.reason || a.where != c.where {
			t.Errorf("%q: ok=%v %s at %s, want %s at %s", c.doc, a.ok, a.reason, a.where, c.reason, c.where)
		}
	}
}

// yamlCheckRewrite: what std/yaml writes for a document reads back as the
// same tree and is written again as the same bytes.
func yamlCheckRewrite(t *testing.T, kern func([]string) []yamlAnswer, docs []string, got []yamlAnswer) {
	t.Helper()
	var texts []string
	var from []int
	for i, a := range got {
		if a.ok && !a.refused {
			texts, from = append(texts, a.written), append(from, i)
		}
	}
	for k, b := range kern(texts) {
		i := from[k]
		if !b.ok || b.tree != got[i].tree || b.written != texts[k] {
			t.Errorf("%q: written as %q, which reads back ok=%v %s %s and is written as %q", docs[i], texts[k], b.ok, b.reason, b.where, b.written)
		}
	}
}

func TestYAMLLimits(t *testing.T) {
	kern := yamlKern(t)
	seq := func(n int) string { return strings.Repeat("- ", n) + "x\n" }
	flow := func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }
	nest := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(strings.Repeat(" ", i) + "k:\n")
		}
		return b.String()
	}
	var many strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&many, "key%d: %d\n", i, i)
	}
	key := strings.Repeat("é", 1024)
	docs := []string{
		seq(128), seq(129), flow(128), flow(129), nest(128), nest(129), seq(100000), strings.Repeat("{a: ", 100000),
		many.String(), many.String() + "key19999: x\n", many.String() + "'key0': x\n",
		key + ": 1\n", key + "x: 1\n", "'" + key[4:] + "': 1\n", "-" + key[2:] + ": 1\n", strings.Repeat(" \n", 50000) + "a: |\n" + strings.Repeat(" \n", 50000),
	}
	want := []string{"", "TooDeep", "", "TooDeep", "", "TooDeep", "TooDeep", "TooDeep", "", "DuplicateKey", "DuplicateKey", "", "KeyTooLong", "", "", ""}
	got := kern(docs)
	for i, a := range got {
		if a.reason != want[i] {
			t.Errorf("document %d (%.20q): %q at %s, want %q", i, docs[i], a.reason, a.where, want[i])
		}
		// the one key that fits only without the quotes the writer gives it
		if a.refused != (i == 14) {
			t.Errorf("document %d (%.20q): write refused it: %v", i, docs[i], a.refused)
		}
	}
	yamlCheckRewrite(t, kern, docs, got)
}

// yamlGen writes random documents of the subset in every style it has.
type yamlGen struct {
	r  *rand.Rand
	nl string
}

func (g *yamlGen) pick(xs ...string) string { return xs[g.r.Intn(len(xs))] }

var yamlPlain = []string{"a", "b c", "no", "null", "~", "true", "False", "0", "-12", "0x1F", "0o7", "1.5e3", ".inf", "-.5", ".nan", "1:30", "a:b", "a#b", "x/y?z=1", "é", "-x", "2026-12-31", "it's", "a\"b", "12e", "+1", "0o8", "<<", "=", "a\\n", "::a", "日本"}

func (g *yamlGen) quoted() string {
	if g.r.Intn(2) == 0 {
		return g.pick(`''`, `'a'`, `'it''s'`, `'# no'`, `'a: b'`, `' x '`, `'\n'`, `'1'`, `'[x]'`, `'é'`)
	}
	return g.pick(`""`, `"a\nb"`, `"\x41\u00e9"`, `"a\tb"`, `"\0\e\N\L"`, `"a\n\n"`, `" x\n y"`, `"x \ny"`, `"\n"`, `"a\n# b\n"`, `"true"`, `"- a"`, `"k: v"`, `"\U0001F600"`, `"a\r\nb"`, `"a\n\tb"`, `"a\\b\"c"`, `"---\n..."`, `"y"`, `"\ufeff"`, `"a\n\u2028b"`)
}

func (g *yamlGen) flow(depth int) string {
	sp := func() string {
		if g.r.Intn(8) == 0 {
			return g.nl + strings.Repeat(" ", 40)
		}
		return g.pick("", " ", " ")
	}
	k := g.r.Intn(6)
	if depth > 2 {
		k = g.r.Intn(4)
	}
	switch {
	case k < 2:
		// libyaml refuses a plain scalar that begins with a colon here
		return strings.TrimPrefix(yamlPlain[g.r.Intn(len(yamlPlain))], "::")
	case k < 4:
		return g.quoted()
	}
	var b strings.Builder
	n := g.r.Intn(4)
	b.WriteString([]string{"[", "{"}[k-4] + sp())
	for i := range n {
		if k == 5 {
			if g.r.Intn(3) == 0 {
				fmt.Fprintf(&b, `"k%d":%s`, i, g.pick("", " "))
			} else {
				fmt.Fprintf(&b, "k%d: ", i)
			}
		}
		b.WriteString(g.flow(depth+1) + sp())
		if i < n-1 || g.r.Intn(4) == 0 {
			b.WriteString("," + sp())
		}
	}
	return b.String() + []string{"]", "}"}[k-4]
}

// eol ends a line. libyaml takes no tab after a `-`, so none is written
// where there may be one.
func (g *yamlGen) eol(b *strings.Builder) {
	b.WriteString(g.pick("", "", "", " ", " # note", "  # 'x") + g.nl)
	g.gap(b)
}

func (g *yamlGen) gap(b *strings.Builder) {
	for g.r.Intn(6) == 0 {
		b.WriteString(g.pick("", "  ", "# c: d", "      # [") + g.nl)
	}
}

// block writes a node after `key:` or `-`, its collection's lines
// indented by indent.
func (g *yamlGen) block(b *strings.Builder, indent, depth int, item bool) {
	k := g.r.Intn(12)
	if depth > 3 {
		k = g.r.Intn(8)
	}
	switch {
	case k == 0:
		g.eol(b)
	case k < 3:
		b.WriteString(" " + yamlPlain[g.r.Intn(len(yamlPlain))])
		g.eol(b)
	case k < 5:
		b.WriteString(" " + g.quoted())
		g.eol(b)
	case k < 6:
		b.WriteString(" " + g.flow(0))
		g.eol(b)
	case k < 8:
		in := indent + 1 + g.r.Intn(4)
		explicit := ""
		if g.r.Intn(4) == 0 {
			explicit = strconv.Itoa(in - indent)
		}
		b.WriteString(" " + g.pick("|", ">") + g.pick(explicit+"-", explicit+"+", "+"+explicit, explicit) + g.nl)
		lead := g.r.Intn(3) == 0
		begun := explicit != "" // the first line of text sets the indentation
		for i := range 1 + g.r.Intn(6) {
			if i == 0 && !lead || g.r.Intn(3) > 0 {
				text := g.pick("text", "# text", "a: b", "- c", "é", "x  ", "---")
				if begun {
					text = g.pick("", "", "", " ", "   ", "\t") + text
				}
				begun = true
				b.WriteString(strings.Repeat(" ", in) + text)
			} else {
				b.WriteString(strings.Repeat(" ", g.r.Intn(in+1)))
			}
			b.WriteString(g.nl)
		}
	default:
		in := indent + 1 + g.r.Intn(4)
		seq := k >= 10
		if item && g.r.Intn(2) == 0 {
			// compact: begins on the line of the dash, in any column
			pad := 1 + g.r.Intn(3)
			in = indent + 1 + pad
			b.WriteString(strings.Repeat(" ", pad))
		} else {
			g.eol(b)
			if seq && !item && g.r.Intn(2) == 0 {
				in = indent
			}
			b.WriteString(strings.Repeat(" ", in))
		}
		g.entries(b, in, depth+1, seq)
	}
}

func (g *yamlGen) entries(b *strings.Builder, in, depth int, seq bool) {
	for i := range 1 + g.r.Intn(4) {
		if i > 0 {
			b.WriteString(strings.Repeat(" ", in))
		}
		if seq {
			b.WriteString("-")
		} else {
			fmt.Fprintf(b, g.pick("k%d:", "key %d:", "'q%d':", "\"%d\":", "no%d :", "-%dx:"), i)
		}
		g.block(b, in, depth, seq)
	}
}

func (g *yamlGen) document() string {
	g.nl = "\n"
	if g.r.Intn(8) == 0 {
		g.nl = "\r\n"
	}
	var b strings.Builder
	g.gap(&b)
	if g.r.Intn(5) == 0 {
		b.WriteString("---" + g.nl)
	}
	if g.r.Intn(10) == 0 {
		b.WriteString(g.flow(0) + g.nl)
	} else {
		g.entries(&b, 0, 0, g.r.Intn(3) == 0)
	}
	if g.r.Intn(8) == 0 {
		b.WriteString("..." + g.nl)
	}
	return b.String()
}

func (g *yamlGen) mutate(doc string) string {
	b := []byte(doc)
	for n := 1 + g.r.Intn(2); n > 0 && len(b) > 0; n-- {
		at := g.r.Intn(len(b))
		extra := g.pick(" ", "\n", "\t", ":", ": ", "- ", "#", " #", "[", "]", "{", "}", ",", "'", "\"", "|", ">", "&a ", "*a", "!t ", "? ", "%", "@", "\\", "  ", "\n\n", "---\n", "\n...\n", "a", "1")
		switch g.r.Intn(3) {
		case 0:
			b = append(b[:at:at], b[at+1:]...)
		case 1:
			b = append(append(b[:at:at], extra...), b[at:]...)
		default:
			b = append(append(b[:at:at], extra...), b[at+1:]...)
		}
	}
	return string(b)
}

// TestYAMLReference compares std/yaml with libyaml over the curated
// documents and random ones, whole and mutated. A document std/yaml reads
// must be the same tree to libyaml; one it refuses as YAML must be refused
// by libyaml too, unless listed above; and the text std/yaml writes must
// be the same tree to libyaml, with no string that YAML 1.1 would retype.
func TestYAMLReference(t *testing.T) {
	ruby := yamlRuby(t)
	kern := yamlKern(t)
	g := &yamlGen{r: rand.New(rand.NewSource(12))}
	docs := append([]string(nil), yamlAccepted...)
	for _, c := range yamlRefused {
		docs = append(docs, c.doc)
	}
	whole := len(docs)
	for range 4000 {
		docs = append(docs, g.document())
	}
	mutated := len(docs)
	for range 12000 {
		docs = append(docs, g.mutate(g.document()))
	}
	got, ref := kern(docs), ruby(docs)
	var texts []string
	var from []int
	read, refused, stricter, lax := 0, 0, map[string]int{}, map[string]int{}
	for i, a := range got {
		if i >= whole && i < mutated && !a.ok {
			t.Errorf("a generated document is refused, %s at %s:\n%s", a.reason, a.where, docs[i])
		}
		switch {
		case a.ok:
			read++
			if rule := yamlLax(docs[i]); ref[i] == "err" && rule != "" {
				lax[rule]++
			} else if ref[i] != "ok "+a.tree {
				t.Errorf("%q:\nkern    ok %s\nlibyaml %s", docs[i], a.tree, ref[i])
			}
			texts, from = append(texts, a.written), append(from, i)
		case yamlUnsupported[a.reason]:
			refused++
		default:
			refused++
			if strings.HasPrefix(ref[i], "ok") {
				rule := yamlStricter(docs[i], a)
				if rule == "" {
					t.Errorf("%q: refused, %s at %s, but libyaml reads %s", docs[i], a.reason, a.where, ref[i])
				}
				stricter[rule]++
			}
		}
	}
	for k, r := range ruby(texts, "strict") {
		if i := from[k]; r != "ok "+got[i].tree {
			t.Errorf("%q: written as %q\nkern    ok %s\nlibyaml %s", docs[i], texts[k], got[i].tree, r)
		}
	}
	yamlCheckRewrite(t, kern, docs, got)
	t.Logf("%d documents read, %d refused; refused by a rule libyaml does not have: %v; read despite a limit of libyaml: %v", read, refused, stricter, lax)
	if read < 8000 || refused < 4000 {
		t.Errorf("%d documents read and %d refused; want at least 8000 and 4000", read, refused)
	}
}
