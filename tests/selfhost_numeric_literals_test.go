package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

// The two large magnitudes are one integer past a midpoint between
// adjacent f32 values. An intermediate f64 would erase that last bit.
func TestSelfhostIntegerFloatLiterals(t *testing.T) {
	const src = `module demo
const values: [3]f32 = [42, -4611686293305294849, 18446744073709551615]
thread_local first: f32 = 9223372586610589697
thread_local second: f64 = -91f64
func show(x: f32) { print_u64(u64(x)); println() }
func main() {
    var a: f32 = 42
    var b: f64 = -17
    show(a)
    print_i64(i64(b)); println()
    show(91f32)
    show(9223372586610589697)
    show(values[0usize])
    print_i64(i64(values[1usize])); println()
    print_bool(values[2usize] == 18446744073709551616.0f32); println()
    show(first)
    print_i64(i64(second)); println()
    print_bool(1.0f32 / -0f32 < 0.0f32)
}
`
	const want = "42\n-17\n91\n9223373136366403584\n42\n-4611686568183201792\ntrue\n9223373136366403584\n-91\ntrue"
	if out, stderr, err := ranEngine(t, src, true); err != nil || out != want {
		t.Fatalf("interpreter: %v, got %q, want %q, stderr %s", err, out, want, stderr)
	}
	checkOutputTrace(t, src, []byte(want))
}

func TestSelfhostFloatSuffix(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	for _, suffix := range []string{"u8", "u16", "u32", "u64", "usize", "i8", "i16", "i32", "i64", "isize"} {
		token := "1.25" + suffix
		src := "module demo\nfunc main() { n := " + token + " }\n"
		write("main.kern", src)
		files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}}
		start := strings.Index(src, token)
		for engine, ds := range map[string][]diag.Diagnostic{
			"Go":   checkFilesAt(files, "hosted", "debug"),
			"Kern": run(2, &diag.CheckResult{}, "check", "main.kern"),
		} {
			if len(ds) != 1 || ds[0].Code != "SYNTAX" || ds[0].Span.Start != start || ds[0].Span.End != start+len(token) {
				t.Fatalf("%s: expected syntax error at %q, got %+v", engine, token, ds)
			}
		}
	}
}
