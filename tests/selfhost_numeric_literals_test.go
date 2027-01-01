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

func TestSelfhostLocalFloatArray(t *testing.T) {
	src := `module demo
const table: [2]f64 = [5.5, 9.0]
func last() -> f64 { print_u64(7u64); return 3.5 }
func run() {
    a := [` + strings.Repeat("2.5, ", 63) + `-0.0]
    print_i64(i64(a[0usize]))
    print_bool(1.0 / a[63usize] < 0.0)
    a[0usize] = table[0usize]
    print_i64(i64(a[0usize]))
    a = [` + strings.Repeat("1.5, ", 63) + `last()]
    print_i64(i64(a[63usize]))
    var b: [64]f32 = [` + strings.Repeat("1.0f32, ", 63) + `9223372586610589697]
    print_u64(u64(b[63usize])); println()
}
func main() { run(); run() }
`
	want := strings.Repeat("2true5739223373136366403584\n", 2)
	checkOutputTrace(t, src, []byte(want))
	dir, write, _ := selfhostJSONProject(t)
	write("main.kern", src)
	if got := string(sourceCommand(t, dir, nil, 0, "run", "--engine=interp", "main.kern")); got != want {
		t.Fatalf("interpreter got %q, want %q", got, want)
	}
	llvm := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "main.kern"))
	for _, size := range []string{"512", "256"} {
		if !strings.Contains(llvm, ", i64 "+size+", i1 false)") {
			t.Fatalf("missing %s-byte literal copy", size)
		}
	}
}
