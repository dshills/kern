package tests

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// tomlGen generates valid TOML 1.0 documents from a fixed seed, covering
// bare/quoted/dotted keys, tables, arrays of tables, inline tables, arrays,
// strings (basic, literal, multiline), booleans, ints, floats, datetimes and
// comments.
type tomlGen struct {
	r *rand.Rand
}

func (g *tomlGen) keySegment() (raw string, formatted string) {
	switch g.r.Intn(5) {
	case 0, 1:
		names := []string{"a", "b", "c", "host", "port", "k_1", "x-y", "123"}
		k := names[g.r.Intn(len(names))]
		return k, k
	case 2:
		raws := []string{"a.b", "with space", "q\"uote", "tab\there", "café", ""}
		k := raws[g.r.Intn(len(raws))]
		var b strings.Builder
		b.WriteByte('"')
		for i := 0; i < len(k); i++ {
			switch k[i] {
			case '"':
				b.WriteString(`\"`)
			case '\\':
				b.WriteString(`\\`)
			case '\t':
				b.WriteString(`\t`)
			default:
				b.WriteByte(k[i])
			}
		}
		b.WriteByte('"')
		return k, b.String()
	case 3:
		raws := []string{"lit.key", `c:\path`, "", "s p"}
		k := raws[g.r.Intn(len(raws))]
		return k, "'" + k + "'"
	default:
		k := fmt.Sprintf("k%d", g.r.Intn(12))
		return k, k
	}
}

func (g *tomlGen) stringVal() string {
	switch g.r.Intn(4) {
	case 0:
		samples := []string{
			`""`,
			`"hello"`,
			`"line1\nline2\t\"q\"\\"`,
			`"\b\f\r\u0041\U0001F600"`,
			`"café 日本語"`,
		}
		return samples[g.r.Intn(len(samples))]
	case 1:
		samples := []string{`''`, `'plain'`, `'C:\Users\kern'`, `'a"b'`}
		return samples[g.r.Intn(len(samples))]
	case 2:
		samples := []string{
			"\"\"\"\nhello\nworld\"\"\"",
			"\"\"\"\\\n   joined\t\"q\"\"\"\"\"",
			"\"\"\"\r\ncrlf\r\nline\"\"\"",
		}
		return samples[g.r.Intn(len(samples))]
	default:
		samples := []string{
			"'''\nraw \\n 'q' ''two'''''",
			"'''\r\nwin\r\nend'''",
		}
		return samples[g.r.Intn(len(samples))]
	}
}

func (g *tomlGen) scalarVal() string {
	switch g.r.Intn(6) {
	case 0:
		if g.r.Intn(2) == 0 {
			return "true"
		}
		return "false"
	case 1:
		ints := []string{
			"0", "+0", "-0", "42", "-17", "1_000_000",
			"9223372036854775807", "-9223372036854775808",
			"0xdead_beef", "0o755", "0b1101_0110", "0x00ff",
		}
		return ints[g.r.Intn(len(ints))]
	case 2:
		floats := []string{
			"0.0", "-0.0", "+0.0", "3.14", "-1_000.25", "1e06",
			"5e+22", "-2E-2", "inf", "+inf", "-inf", "nan", "+nan", "-nan",
			"1e500", "-1e500",
		}
		return floats[g.r.Intn(len(floats))]
	case 3, 4:
		return g.stringVal()
	default:
		dts := []string{
			"1979-05-27T07:32:00Z",
			"1979-05-27t07:32:00.5z",
			"1979-05-27 07:32:00-07:00",
			"1979-05-27T07:32:00.123456+05:30",
			"1979-05-27T07:32:00",
			"1979-05-27 07:32:00.25",
			"2000-02-29",
			"07:32:00",
			"23:59:59.000123",
		}
		return dts[g.r.Intn(len(dts))]
	}
}

func (g *tomlGen) value(depth int) string {
	if depth >= 2 {
		return g.scalarVal()
	}
	switch g.r.Intn(5) {
	case 0, 1, 2:
		return g.scalarVal()
	case 3:
		n := g.r.Intn(4)
		var b strings.Builder
		b.WriteByte('[')
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString(", ")
			}
			if g.r.Intn(4) == 0 {
				b.WriteString("\n  # elem comment\n  ")
			}
			b.WriteString(g.value(depth + 1))
		}
		if n > 0 && g.r.Intn(3) == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(']')
		return b.String()
	default:
		n := g.r.Intn(3)
		used := map[string]bool{}
		var b strings.Builder
		b.WriteByte('{')
		count := 0
		for i := 0; i < n; i++ {
			raw, fmtKey := g.keySegment()
			if used[raw] {
				continue
			}
			used[raw] = true
			if count > 0 {
				b.WriteString(", ")
			}
			count++
			b.WriteString(fmtKey)
			b.WriteString(" = ")
			b.WriteString(g.value(depth + 1))
		}
		b.WriteByte('}')
		return b.String()
	}
}

func (g *tomlGen) doc() string {
	var b strings.Builder
	nl := "\n"
	if g.r.Intn(4) == 0 {
		nl = "\r\n"
	}
	if g.r.Intn(2) == 0 {
		b.WriteString("# generated TOML 1.0 document" + nl)
	}
	rootUsed := map[string]bool{}
	for i := 0; i < g.r.Intn(4); i++ {
		raw, fmtKey := g.keySegment()
		if rootUsed[raw] {
			continue
		}
		rootUsed[raw] = true
		b.WriteString(fmtKey + " = " + g.value(0))
		if g.r.Intn(3) == 0 {
			b.WriteString(" # trailing comment")
		}
		b.WriteString(nl)
	}
	// Dotted keys under a fresh namespace
	if g.r.Intn(2) == 0 {
		ns := "dot_ns"
		if !rootUsed[ns] {
			rootUsed[ns] = true
			b.WriteString(ns + ".x = " + g.scalarVal() + nl)
			b.WriteString(ns + ".y.z = " + g.scalarVal() + nl)
		}
	}
	// Standard tables (including implicit super-table opened afterward)
	for i := 0; i < g.r.Intn(3); i++ {
		tname := fmt.Sprintf("tbl_%d", i)
		if rootUsed[tname] {
			continue
		}
		rootUsed[tname] = true
		if g.r.Intn(2) == 0 {
			b.WriteString(nl + "[" + tname + ".sub]" + nl)
			b.WriteString("leaf = " + g.value(1) + nl)
		}
		b.WriteString(nl + "[" + tname + "]" + nl)
		tused := map[string]bool{"sub": true}
		for j := 0; j < g.r.Intn(3); j++ {
			raw, fmtKey := g.keySegment()
			if tused[raw] {
				continue
			}
			tused[raw] = true
			b.WriteString(fmtKey + " = " + g.value(1) + nl)
		}
	}
	// Array of tables
	if g.r.Intn(2) == 0 && !rootUsed["items"] {
		rootUsed["items"] = true
		cnt := 1 + g.r.Intn(3)
		for i := 0; i < cnt; i++ {
			b.WriteString(nl + "[[items]]" + nl)
			if i%2 == 0 {
				b.WriteString("name = " + g.stringVal() + nl)
				b.WriteString("[items.meta]" + nl)
				b.WriteString("idx = " + fmt.Sprintf("%d", i) + nl)
			}
		}
	}
	return b.String()
}

type pyOracleResp struct {
	OK      bool   `json:"ok"`
	Orig    any    `json:"orig,omitempty"`
	SerOK   bool   `json:"ser_ok,omitempty"`
	Ser     any    `json:"ser,omitempty"`
	Matches bool   `json:"matches,omitempty"`
	Err     string `json:"err,omitempty"`
}

// runPythonTOMLOracle asks Python's tomllib, which reads TOML 1.0 from
// Python 3.11 and TOML 1.1 from 3.15. Python is optional: without it, or
// with an older one, only the calling subtest is skipped.
func runPythonTOMLOracle(t *testing.T, inputs [][]byte, kernOK []bool, kernSer [][]byte) []pyOracleResp {
	t.Helper()
	name := os.Getenv("PYTHON")
	if name == "" {
		name = "python3"
	}
	py, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("no Python, so no comparison with tomllib: %v", err)
	}
	if out, err := exec.Command(py, "-I", "-c", "import tomllib").CombinedOutput(); err != nil {
		t.Skipf("%s has no tomllib (Python 3.11), so no comparison with it: %v\n%s", py, err, out)
	}
	type reqItem struct {
		SrcB64 string `json:"src_b64"`
		KernOK bool   `json:"kern_ok"`
		SerB64 string `json:"ser_b64"`
	}
	req := make([]reqItem, len(inputs))
	for i := range inputs {
		req[i] = reqItem{
			SrcB64: base64.StdEncoding.EncodeToString(inputs[i]),
			KernOK: kernOK[i],
			SerB64: base64.StdEncoding.EncodeToString(kernSer[i]),
		}
	}
	payload, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	script := `
import base64, datetime, json, math, sys, tomllib

def norm(v):
    if isinstance(v, bool):
        return ["bool", v]
    if isinstance(v, int):
        return ["int", v]
    if isinstance(v, float):
        if math.isnan(v):
            return ["float", "nan"]
        if math.isinf(v):
            return ["float", "+inf" if v > 0 else "-inf"]
        if v == 0.0:
            # Distinguish -0.0 and +0.0
            return ["float", "-0.0" if math.copysign(1.0, v) < 0 else "0.0"]
        return ["float", repr(v)]
    if isinstance(v, str):
        return ["str", v]
    if isinstance(v, datetime.datetime):
        off = None
        if v.tzinfo is not None:
            td = v.utcoffset()
            off = int(td.total_seconds()) // 60
        return ["datetime", v.year, v.month, v.day, v.hour, v.minute, v.second, v.microsecond, off]
    if isinstance(v, datetime.date):
        return ["date", v.year, v.month, v.day]
    if isinstance(v, datetime.time):
        return ["time", v.hour, v.minute, v.second, v.microsecond]
    if isinstance(v, list):
        return ["array", [norm(x) for x in v]]
    if isinstance(v, dict):
        return ["table", [[k, norm(v[k])] for k in sorted(v.keys())]]
    raise TypeError(type(v))

items = json.loads(sys.stdin.read())
out = []
for it in items:
    raw = base64.b64decode(it["src_b64"])
    try:
        orig_text = raw.decode("utf-8")
        orig_val = tomllib.loads(orig_text)
        orig_ok = True
        orig_err = ""
    except Exception as e:
        orig_ok = False
        orig_val = None
        orig_err = str(e)
    entry = {"ok": orig_ok, "err": orig_err}
    if it["kern_ok"]:
        ser_raw = base64.b64decode(it["ser_b64"])
        try:
            ser_val = tomllib.loads(ser_raw.decode("utf-8"))
            entry["ser_ok"] = True
            if orig_ok:
                entry["matches"] = (norm(orig_val) == norm(ser_val))
        except Exception as e:
            entry["ser_ok"] = False
            entry["err"] = f"ser parse failed: {e}"
    out.append(entry)
print(json.dumps(out))
`
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("python oracle failed: %v\nstderr: %s", err, stderr.String())
	}
	var res []pyOracleResp
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("decode oracle json: %v\nraw: %s", err, stdout.String())
	}
	return res
}

type kernTOMLResult struct {
	OK         bool
	Serialized []byte
	Idempotent bool
	ErrSummary string
}

// tomlBatchSource is a program that parses every input, writes each document
// back, reads that and writes it again, and prints one line for each.
func tomlBatchSource(inputs [][]byte) string {
	var src strings.Builder
	src.WriteString(`module t
import "std/str"
import "std/toml"

func hex_nibble(b: u8) -> u8 {
    if b >= 48u8 && b <= 57u8 { return b - 48u8 }
    if b >= 97u8 && b <= 102u8 { return b - 87u8 }
    return b - 55u8
}

func push_hex_bytes(src: view[]u8, dst: edit[str.String]) {
    var i: usize = 0usize
    n := len(src)
    while i + 1usize < n {
        hi := hex_nibble(src[i])
        lo := hex_nibble(src[i + 1usize])
        dst.push((hi << 4u32) | lo)
        i = i + 2usize
    }
}

func print_hex(src: view[]u8) {
    buf := str.String.new()
    for b in src {
        hi := b >> 4u32
        lo := b & 15u8
        if hi < 10u8 { buf.push(hi + 48u8) } else { buf.push(hi + 87u8) }
        if lo < 10u8 { buf.push(lo + 48u8) } else { buf.push(lo + 87u8) }
    }
    print_str(buf.as_view())
}

func run_case(s: view[]u8) {
    with r := toml.parse(s) {
        match r {
            Ok(doc) => {
                out1 := doc.to_string()
                var idem: bool = false
                with r2 := toml.parse(out1.as_view()) {
                    match r2 {
                        Ok(doc2) => {
                            out2 := doc2.to_string()
                            idem = str.equal(out1.as_view(), out2.as_view())
                        }
                        Err(e2) => idem = false
                    }
                }
                if idem { print_str("OK1 ") } else { print_str("OK0 ") }
                print_hex(out1.as_view())
            }
            Err(e) => {
                print_str("ERR ")
                msg := e.to_string()
                print_str(msg.as_view())
            }
        }
    }
    println()
}

func main() -> i32 {
    s := str.String.new()
`)
	for _, inp := range inputs {
		h := hex.EncodeToString(inp)
		fmt.Fprintf(&src, "    s.clear()\n")
		if len(h) > 0 {
			fmt.Fprintf(&src, "    push_hex_bytes(%q, s)\n", h)
		}
		src.WriteString("    run_case(s.as_view())\n")
	}
	src.WriteString("    return 0i32\n}\n")

	return src.String()
}

// interpretProgram runs a program on the Go compiler's interpreter.
func interpretProgram(t *testing.T, name, src string) []byte {
	t.Helper()
	prog := resolve.Resolve([]*source.File{{Name: name, Bytes: []byte(src)}})
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve:\n%s", render(prog.Diags))
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check:\n%s", render(ds))
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower:\n%s", render(ds))
	}
	if err := opt.Run(mod, opt.Options{}); err != nil {
		t.Fatalf("opt: %v", err)
	}
	var out, errb bytes.Buffer
	if status := interp.New(mod, name, &out, &errb).Run(); status != 0 {
		t.Fatalf("interpreter status %d: %s", status, errb.String())
	}
	return out.Bytes()
}

func runKernTOMLBatch(t *testing.T, inputs [][]byte) []kernTOMLResult {
	t.Helper()
	out := interpretProgram(t, "toml_diff.kern", tomlBatchSource(inputs))
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != len(inputs) {
		t.Fatalf("got %d lines, want %d", len(lines), len(inputs))
	}
	results := make([]kernTOMLResult, len(inputs))
	for i, line := range lines {
		if rest, ok := strings.CutPrefix(line, "OK1 "); ok {
			b, err := hex.DecodeString(rest)
			if err != nil {
				t.Fatalf("case %d: decode hex: %v", i, err)
			}
			results[i] = kernTOMLResult{OK: true, Serialized: b, Idempotent: true}
		} else if rest, ok := strings.CutPrefix(line, "OK0 "); ok {
			b, err := hex.DecodeString(rest)
			if err != nil {
				t.Fatalf("case %d: decode hex: %v", i, err)
			}
			results[i] = kernTOMLResult{OK: true, Serialized: b, Idempotent: false}
		} else if rest, ok := strings.CutPrefix(line, "ERR "); ok {
			results[i] = kernTOMLResult{OK: false, ErrSummary: rest}
		} else {
			t.Fatalf("case %d: unexpected output line %q", i, line)
		}
	}
	return results
}

type tomlCase struct {
	name      string
	src       []byte
	wantValid bool
	// oracleDiffers is true where tomllib may answer differently: it has no
	// i64 range, depth limit or year 0000, and reads TOML 1.1 from Python
	// 3.15 (inline trailing commas and newlines, \e, \xHH, HH:MM).
	oracleDiffers bool
}

// tomlNest is open repeated n times, a 7, and close repeated n times.
func tomlNest(open, close string, n int) string {
	return strings.Repeat(open, n) + "7" + strings.Repeat(close, n)
}

// tomlCorpus is the curated cases, 180 generated valid documents and 70
// generated documents with one byte changed.
func tomlCorpus() (inputs [][]byte, labels []string, expectValid []int, skipOracleCheck []bool) {
	curated := []tomlCase{
		// Valid TOML 1.0 cases
		{"empty", []byte(""), true, false},
		{"comments_only", []byte("# a\n  # b\r\n"), true, false},
		{"bare_keys", []byte("a = 1\nA_Z-09 = 2\n1234 = 3\n"), true, false},
		{"quoted_keys", []byte("\"\" = 1\n\"a.b\" = 2\n'c.d' = 3\n\"a\\\"b\" = 4\n"), true, false},
		{"dotted_keys", []byte("a.b.c = 1\na.b.d = 2\n3.14159 = \"pi\"\nsite.\"google.com\" = true\n"), true, false},
		{"implicit_super_then_explicit", []byte("[a.b]\nc = 1\n[a]\nd = 2\n"), true, false},
		{"dotted_inside_implicit", []byte("[a.b.c]\nx = 1\n[a]\nb.d = 2\n"), true, false},
		{"dotted_then_subtable", []byte("a.b = 1\n[a.c]\nd = 2\n"), true, false},
		{"aot_nested", []byte("[[a]]\n[a.b]\nc = 1\n[[a]]\n[a.b]\nc = 2\n[[a.d]]\ne = 3\n"), true, false},
		{"aot_implicit_super", []byte("[[a.b]]\nx = 1\n[a]\ny = 2\n"), true, false},
		{"aot_empty_elements", []byte("[[a]]\n[[a]]\n"), true, false},
		{"inline_table_dotted", []byte("a = { b.c = 1, b.d = 2 }\n"), true, false},
		{"inline_table_empty", []byte("a = {}\nb = {   }\n"), true, false},
		{"multiline_basic_quotes", []byte("a = \"\"\"\"\"\"\nb = \"\"\"\"foo\"\"\"\"\nc = \"\"\"foo\"\"\"\"\"\nd = \"\"\"\"\"\"\"\" \n"), true, false},
		{"multiline_basic_backslash", []byte("a = \"\"\"\\\n   \t\r\n   hi\\\t \n  !\"\"\"\n"), true, false},
		{"multiline_lit_quotes", []byte("a = ''''''\nb = ''''foo''''\nc = '''foo'''''\n"), true, false},
		{"ints_all_bases", []byte("a = -9223372036854775808\nb = 9223372036854775807\nc = 0x7fff_ffff_ffff_ffff\nd = 0o777\ne = 0b1010_0101\nf = +0\ng = -0\n"), true, false},
		{"floats_special", []byte("a = 0.0\nb = -0.0\nc = +0.0\nd = 1e06\ne = 1e500\nf = -1e500\ng = inf\nh = +inf\ni = -inf\nj = nan\nk = +nan\nl = -nan\n"), true, false},
		{"datetimes_all", []byte("a = 1979-05-27T07:32:00Z\nb = 1979-05-27t07:32:00.999999z\nc = 1979-05-27 07:32:00+23:59\nd = 1979-05-27T07:32:00-23:59\ne = 1979-05-27T07:32:00\nf = 2000-02-29\ng = 07:32:00.5\n"), true, false},
		{"year_0000_toml10", []byte("a = 0000-02-29\n"), true, true}, // TOML 1.0 valid; Python datetime MINYEAR=1
		{"mixed_array", []byte("a = [1, \"x\", { k = 2 }, [3, 4],]\n"), true, false},
		{"empty_tables", []byte("[a]\n[b.c]\n"), true, false},

		// Invalid TOML 1.0 cases
		{"dup_key", []byte("a = 1\na = 2\n"), false, false},
		{"dup_empty_key", []byte("\"\" = 1\n'' = 2\n"), false, false},
		{"reopen_table", []byte("[a]\nx = 1\n[a]\ny = 2\n"), false, false},
		{"dotted_then_header", []byte("a.b = 1\n[a]\nc = 2\n"), false, false},
		{"dotted_nested_then_header", []byte("a.b.c = 1\n[a.b]\nd = 2\n"), false, false},
		{"implicit_dotted_then_header", []byte("[a.b.c]\n[a]\nb.d = 1\n[a.b]\ne = 2\n"), false, false},
		{"explicit_then_dotted", []byte("[a.b]\nc = 1\n[a]\nb.d = 2\n"), false, false},
		{"inline_extend_dotted", []byte("a = { b = 1 }\na.c = 2\n"), false, false},
		{"inline_extend_header", []byte("a = { b.c = 1 }\n[a.b.d]\ne = 2\n"), false, false},
		{"inline_redefine_inner", []byte("a = { b = { c = 1 }, b.d = 2 }\n"), false, false},
		{"static_array_then_aot", []byte("a = [{ b = 1 }]\n[[a]]\n"), false, false},
		{"aot_then_table", []byte("[[a]]\n[a]\nb = 1\n"), false, false},
		{"aot_dup_subtable", []byte("[[a]]\n[a.b]\nc = 1\n[a.b]\nd = 2\n"), false, false},
		{"overwrite_scalar_with_dotted", []byte("a.b = 1\na.b.c = 2\n"), false, false},
		{"overwrite_table_with_scalar", []byte("a.b.c = 1\na.b = 2\n"), false, false},
		{"ml_basic_6_quotes", []byte("a = \"\"\"foo\"\"\"\"\"\"\n"), false, false},
		{"ml_lit_6_quotes", []byte("a = '''foo''''''\n"), false, false},
		{"utf8_bom", []byte("\xef\xbb\xbfa = 1\n"), false, false},
		{"invalid_utf8_comment", []byte("# \xff\n"), false, false},
		{"invalid_utf8_literal", []byte("a = '\xff'\n"), false, false},
		{"ctrl_in_comment", []byte("# \x01\n"), false, false},
		{"del_in_basic", []byte("a = \"\x7f\"\n"), false, false},
		{"bare_cr_eol", []byte("a = 1\r"), false, false},
		{"bare_cr_ml_basic", []byte("a = \"\"\"hi\rthere\"\"\"\n"), false, false},
		{"bad_esc_slash", []byte("a = \"\\/\"\n"), false, false},
		{"surrogate_u", []byte("a = \"\\uD800\"\n"), false, false},
		{"surrogate_U", []byte("a = \"\\U0000DFFF\"\n"), false, false},
		{"above_unicode", []byte("a = \"\\U00110000\"\n"), false, false},
		{"leading_zero_int", []byte("a = 01\n"), false, false},
		{"leading_zero_neg", []byte("a = -00\n"), false, false},
		{"zero_underscore", []byte("a = 0_0\n"), false, false},
		{"signed_hex", []byte("a = +0x1\n"), false, false},
		{"upper_hex_prefix", []byte("a = 0X1\n"), false, false},
		{"hex_leading_underscore", []byte("a = 0x_1\n"), false, false},
		{"float_dot_underscore", []byte("a = 1._5\n"), false, false},
		{"float_underscore_dot", []byte("a = 1_.5\n"), false, false},
		{"float_underscore_e", []byte("a = 1_e5\n"), false, false},
		{"float_e_underscore", []byte("a = 1e_5\n"), false, false},
		{"float_no_frac", []byte("a = 1.\n"), false, false},
		{"float_no_int", []byte("a = .5\n"), false, false},
		{"bad_date_non_leap", []byte("a = 1900-02-29\n"), false, false},
		{"bad_date_day32", []byte("a = 2020-01-32\n"), false, false},
		{"bad_offset_24", []byte("a = 1979-05-27T07:32:00+24:00\n"), false, false},
		{"bad_leap_second", []byte("a = 1979-05-27T07:32:60Z\n"), false, false},
		{"bad_time_offset", []byte("a = 07:32:00Z\n"), false, false},
		{"array_leading_comma", []byte("a = [,]\n"), false, false},
		{"ml_basic_key", []byte("\"\"\"a\"\"\" = 1\n"), false, false},
		{"ml_lit_key", []byte("'''a''' = 1\n"), false, false},
		{"missing_eq", []byte("a 1\n"), false, false},
		{"two_kv_same_line", []byte("a = 1 b = 2\n"), false, false},
		{"newline_in_key", []byte("a.\nb = 1\n"), false, false},

		// Explicit TOML 1.0 limits / strictness vs Python 3.15 TOML 1.1
		{"int_overflow_pos", []byte("a = 9223372036854775808\n"), false, true},
		{"int_overflow_neg", []byte("a = -9223372036854775809\n"), false, true},
		{"hex_overflow_i64", []byte("a = 0x8000000000000000\n"), false, true},
		{"toml11_inline_trailing_comma", []byte("a = { b = 1, }\n"), false, true},
		{"toml11_inline_newline", []byte("a = { b = 1\n}\n"), false, true},
		{"toml11_esc_e", []byte("a = \"\\e\"\n"), false, true},
		{"toml11_esc_x", []byte("a = \"\\x41\"\n"), false, true},
		{"toml11_time_no_sec", []byte("a = 07:32\n"), false, true},
		{"too_deep_arrays", []byte("a = " + strings.Repeat("[", 130) + strings.Repeat("]", 130) + "\n"), false, true},

		// Depth counts arrays and tables together, however they are spelled.
		// Whatever is read must be written in full.
		{"deepest_arrays", []byte("a = " + tomlNest("[", "]", 128) + "\n"), true, false},
		{"deepest_inline_dotted", []byte("a = " + tomlNest("{ a.b = ", " }", 64) + "\n"), true, false},
		{"deepest_header", []byte("[" + strings.Repeat("k.", 127) + "k]\na = 7\n"), true, false},
		{"deepest_header_array", []byte("[" + strings.Repeat("k.", 99) + "k]\na = " + tomlNest("[", "]", 28) + "\n"), true, false},
		{"deepest_dotted_array", []byte(strings.Repeat("k.", 100) + "k = " + tomlNest("[", "]", 28) + "\n"), true, false},
		{"deepest_aot", []byte("[[a]]\n[[a.b]]\nc = " + tomlNest("[", "]", 124) + "\n"), true, false},
		{"too_deep_scalar_in_arrays", []byte("a = " + tomlNest("[", "]", 129) + "\n"), false, true},
		{"too_deep_inline_dotted", []byte("a = " + tomlNest("{ a.b = ", " }", 65) + "\n"), false, true},
		{"too_deep_header_array", []byte("[" + strings.Repeat("k.", 99) + "k]\na = " + tomlNest("[", "]", 29) + "\n"), false, true},
		{"too_deep_dotted_array", []byte(strings.Repeat("k.", 100) + "k = " + tomlNest("[", "]", 29) + "\n"), false, true},
		{"too_deep_dotted", []byte("[" + strings.Repeat("k.", 127) + "k]\na.b = 7\n"), false, true},
		{"too_deep_aot", []byte("[[a]]\n[[a.b]]\nc = " + tomlNest("[", "]", 125) + "\n"), false, true},
	}

	// expectValid: 1 must be valid, -1 must be invalid, 0 must match the oracle
	for _, c := range curated {
		inputs = append(inputs, c.src)
		labels = append(labels, "curated/"+c.name)
		if c.wantValid {
			expectValid = append(expectValid, 1)
		} else {
			expectValid = append(expectValid, -1)
		}
		skipOracleCheck = append(skipOracleCheck, c.oracleDiffers)
	}

	g := &tomlGen{r: rand.New(rand.NewSource(42))}
	for i := 0; i < 180; i++ {
		d := g.doc()
		inputs = append(inputs, []byte(d))
		labels = append(labels, fmt.Sprintf("gen/%d", i))
		expectValid = append(expectValid, 1)
		skipOracleCheck = append(skipOracleCheck, false)
	}
	mutBytes := []byte("[]{}.,=\"'#\\\r\x01\xff0_")
	for i := 0; i < 70; i++ {
		b := []byte(g.doc())
		if len(b) > 0 {
			at := g.r.Intn(len(b))
			switch g.r.Intn(3) {
			case 0:
				b = append(b[:at:at], b[at+1:]...)
			case 1:
				b = append(append(b[:at:at], mutBytes[g.r.Intn(len(mutBytes))]), b[at:]...)
			default:
				b[at] = mutBytes[g.r.Intn(len(mutBytes))]
			}
		}
		inputs = append(inputs, b)
		labels = append(labels, fmt.Sprintf("mut/%d", i))
		expectValid = append(expectValid, 0)
		skipOracleCheck = append(skipOracleCheck, false)
	}

	return inputs, labels, expectValid, skipOracleCheck
}

// TestTOMLCorpus checks that std/toml reads and refuses the corpus as TOML
// 1.0 asks and that what it writes reads back as the same text. Where Python
// has tomllib, it must agree on validity and on both documents' values.
func TestTOMLCorpus(t *testing.T) {
	inputs, labels, expectValid, skipOracleCheck := tomlCorpus()
	kernRes := runKernTOMLBatch(t, inputs)
	validCount, invalidCount := 0, 0
	for i, kr := range kernRes {
		if kr.OK {
			validCount++
			if !kr.Idempotent {
				t.Errorf("%s: serialization not idempotent\nsrc:\n%s\nser:\n%s", labels[i], inputs[i], kr.Serialized)
			}
		} else {
			invalidCount++
		}
		if expectValid[i] == 1 && !kr.OK {
			t.Errorf("%s: expected valid TOML 1.0, got error %q\nsrc:\n%s", labels[i], kr.ErrSummary, inputs[i])
		}
		if expectValid[i] == -1 && kr.OK {
			t.Errorf("%s: expected invalid TOML 1.0, got OK (ser=%q)\nsrc:\n%q", labels[i], kr.Serialized, inputs[i])
		}
		if strings.HasPrefix(labels[i], "curated/too_deep") && !strings.Contains(kr.ErrSummary, "maximum depth") {
			t.Errorf("%s: got %q, want the depth error", labels[i], kr.ErrSummary)
		}
	}
	if validCount < 180 || invalidCount < 50 {
		t.Errorf("unexpected counts: %d valid, %d invalid", validCount, invalidCount)
	}
	t.Run("tomllib", func(t *testing.T) {
		compareTOMLOracle(t, inputs, labels, expectValid, skipOracleCheck, kernRes)
	})
}

func compareTOMLOracle(t *testing.T, inputs [][]byte, labels []string, expectValid []int, skipOracleCheck []bool, kernRes []kernTOMLResult) {
	t.Helper()
	kernOK := make([]bool, len(inputs))
	kernSer := make([][]byte, len(inputs))
	for i, r := range kernRes {
		kernOK[i] = r.OK
		kernSer[i] = r.Serialized
	}
	pyRes := runPythonTOMLOracle(t, inputs, kernOK, kernSer)
	for i := range inputs {
		kr := kernRes[i]
		pr := pyRes[i]
		if skipOracleCheck[i] {
			continue
		}

		// For mutated inputs, if Python accepts something Kern rejected as
		// Unsupported (TOML 1.1 extension) or IntOverflow, allow that documented difference.
		if expectValid[i] == 0 && !kr.OK && pr.OK {
			if strings.Contains(kr.ErrSummary, "unsupported TOML syntax") ||
				strings.Contains(kr.ErrSummary, "integer out of 64-bit signed range") {
				continue
			}
		}

		if kr.OK != pr.OK {
			t.Errorf("%s: validity mismatch: kern=%v (%q), python=%v (%q)\nsrc:\n%q",
				labels[i], kr.OK, kr.ErrSummary, pr.OK, pr.Err, inputs[i])
			continue
		}
		if kr.OK {
			if !pr.SerOK {
				t.Errorf("%s: python failed to parse kern serialized output: %s\nsrc:\n%s\nser:\n%s",
					labels[i], pr.Err, inputs[i], kr.Serialized)
			} else if !pr.Matches {
				t.Errorf("%s: semantic mismatch after round-trip!\nsrc:\n%s\nser:\n%s",
					labels[i], inputs[i], kr.Serialized)
			}
		}
	}
}

// TestTOMLSelfhostCorpus: the self-hosted compiler, native and interpreted,
// must print the Go interpreter's answers for the whole corpus.
func TestTOMLSelfhostCorpus(t *testing.T) {
	bin := frontBinary(t)
	inputs, _, _, _ := tomlCorpus()
	src := tomlBatchSource(inputs)
	want := interpretProgram(t, "toml_diff.kern", src)
	path := filepath.Join(t.TempDir(), "toml_diff.kern")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, m := range configSelfhostModes {
		t.Run(m.name, func(t *testing.T) {
			if got := runConfigSelfhost(t, bin, m.args, path); !bytes.Equal(got, want) {
				i := firstDiff(string(want), string(got))
				t.Fatalf("output differs at %d: want %q, got %q", i, around(string(want), i), around(string(got), i))
			}
		})
	}
}
