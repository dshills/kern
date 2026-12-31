package tests

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type btRecord struct {
	Backtrace struct {
		Frames []struct {
			Func string `json:"function"`
			File string `json:"file"`
			Line int    `json:"line"`
		} `json:"frames"`
	} `json:"backtrace"`
}

func parseShiftBacktrace(t *testing.T, stderr string) btRecord {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(stderr), "\n") {
		if strings.Contains(line, `"backtrace"`) {
			var r btRecord
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				t.Fatalf("parse backtrace %q: %v", line, err)
			}
			return r
		}
	}
	t.Fatalf("no backtrace record in %q", stderr)
	return btRecord{}
}

// TestSelfhostSpanShiftPreservesTrapsAndBacktraces verifies that shifting line
// and byte offsets earlier in a file reuses cached non-zero LLVM units while
// reporting exact updated trap lines, byte spans and backtrace frames across
// bounds, overflow, explicit, and library-site traps.
func TestSelfhostSpanShiftPreservesTrapsAndBacktraces(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)

	buildSrc := func(extraLines string, tail string) string {
		var b strings.Builder
		b.WriteString("module app\nimport \"std/io\"\nimport \"std/time\"\n")
		b.WriteString("func early(x: u64) -> u64 {\n")
		b.WriteString(extraLines)
		b.WriteString("    return x + 1u64\n}\n")
		// Pad with >= 36 functions so object_units splits into multiple units,
		// placing trigger/outer in non-zero units below early().
		for i := 0; i < 36; i++ {
			fmt.Fprintf(&b, "func pad%d(x: u64) -> u64 { return x }\n", i)
		}
		b.WriteString(`func trigger_bounds(mode: u64) -> u64 {
    arr := [10u64, 20u64]
    idx := usize(mode)
    return arr[idx]
}
func trigger_overflow(a: u64, b: u64) -> u64 {
    return a - b
}
func trigger_explicit() {
    trap()
}
func trigger_lib_site(n: u64) -> u64 {
    a := time.nanos(1u64)
    b := time.seconds(n)
    return a.as_nanos() + b.as_nanos()
}
func trigger_vec_and_box(n: u64) -> u64 {
    v := Vec[u64].new()
    v.push(n)
    b := Box[u64].new(v.get(0usize))
    with x := b.get() { return copy(x) }
}
func outer(mode: u64) -> u64 {
    if mode == 1u64 { return trigger_bounds(5u64) }
    if mode == 2u64 { return trigger_overflow(1u64, 2u64) }
    if mode == 3u64 { trigger_explicit(); return 0u64 }
    if mode == 4u64 { return trigger_lib_site(18446744073709551615u64) }
    return trigger_vec_and_box(early(mode))
}
func main() {
    args := io.args()
    mode := 0u64
    if args.len() > 1usize {
        with arg := args.get(1usize) {
            if arg.len() > 0usize { mode = u64(arg.as_view()[0usize] - 48u8) }
        }
    }
    print_u64(outer(mode))
}
`)
		b.WriteString(tail)
		return b.String()
	}

	lineOf := func(src, needle string) int {
		idx := strings.Index(src, needle)
		if idx < 0 {
			t.Fatalf("missing %q", needle)
		}
		return strings.Count(src[:idx], "\n") + 1
	}

	t.Setenv("KERN_BACKTRACE", "1")
	t.Setenv("KERN_LLVM_WORKER", "")
	t.Setenv("KERN_DEV_LINKER", "")

	src0 := buildSrc("", "")
	write("app.kern", src0)

	compiler := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(compiler, "dev", "--stdio", "--trim-paths")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_BACKTRACE=1", "KERN_LLVM_WORKER=", "KERN_DEV_LINKER=")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = cmd.Wait()
	})
	reader := bufio.NewReader(out)
	type shiftReply struct {
		OK          bool
		Diagnostics []any
		Result      *struct {
			Reused  bool `json:"binary_reused"`
			Objects *struct{ Units, Hits int }
			Run     *struct{ Outcome, Stdout, Stderr string }
		}
	}
	session := func(req string) shiftReply {
		t.Helper()
		if _, err := fmt.Fprintln(in, req); err != nil {
			t.Fatal(err)
		}
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var r shiftReply
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		return r
	}

	// Warm run: non-trapping path exercises Vec.push + Box.new + early().
	r0 := session(`run {"args":["0"]}`)
	if !r0.OK || r0.Result == nil || r0.Result.Run == nil || r0.Result.Run.Stdout != "1" {
		t.Fatalf("warm run failed: %+v %+v", r0.Result, r0.Diagnostics)
	}
	if r0.Result.Objects == nil || r0.Result.Objects.Units < 2 {
		t.Fatalf("expected split units, got %+v", r0.Result.Objects)
	}

	checkTraps := func(src string) {
		t.Helper()
		cases := []struct {
			arg       string
			wantKind  string
			wantExpr  string
			wantInner string
		}{
			{"1", "bounds", "arr[idx]", "app.trigger_bounds"},
			{"2", "overflow", "a - b", "app.trigger_overflow"},
			{"3", "explicit", "trap()", "app.trigger_explicit"},
			{"4", "overflow", "time.seconds(n)", "app.trigger_lib_site"},
		}
		for _, tc := range cases {
			r := session(fmt.Sprintf(`run {"args":[%q]}`, tc.arg))
			if r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Outcome != "trap" {
				t.Fatalf("mode %s: expected trap, got %+v", tc.arg, r.Result)
			}
			trap := parseTrap(t, r.Result.Run.Stderr).Trap
			wantLine := lineOf(src, tc.wantExpr)
			wantStart := strings.Index(src, tc.wantExpr)
			if trap.Kind != tc.wantKind || trap.File != "app.kern" || trap.Line != wantLine || trap.Span.Start != wantStart {
				t.Fatalf("mode %s: got trap %+v, want kind=%s file=app.kern line=%d start=%d",
					tc.arg, trap, tc.wantKind, wantLine, wantStart)
			}
			bt := parseShiftBacktrace(t, r.Result.Run.Stderr)
			if len(bt.Backtrace.Frames) < 3 {
				t.Fatalf("mode %s: short backtrace %+v", tc.arg, bt.Backtrace.Frames)
			}
			if bt.Backtrace.Frames[0].Func != tc.wantInner ||
				bt.Backtrace.Frames[1].Func != "app.outer" ||
				bt.Backtrace.Frames[2].Func != "app.main" {
				t.Fatalf("mode %s: unexpected backtrace frames %+v", tc.arg, bt.Backtrace.Frames)
			}
			if bt.Backtrace.Frames[0].Line != lineOf(src, "func "+strings.TrimPrefix(tc.wantInner, "app.")) ||
				bt.Backtrace.Frames[1].Line != lineOf(src, "func outer(") {
				t.Fatalf("mode %s: stale backtrace line numbers %+v", tc.arg, bt.Backtrace.Frames)
			}
		}
	}

	checkTraps(src0)

	// Shift every function below early() by 3 lines.
	src1 := buildSrc("    if x == 999u64 { return 0u64 }\n    if x == 998u64 { return 1u64 }\n    if x == 997u64 { return 2u64 }\n", "")
	write("app.kern", src1)
	r1 := session(`run {"args":["0"]}`)
	if !r1.OK || r1.Result == nil || r1.Result.Run == nil || r1.Result.Run.Stdout != "1" {
		t.Fatalf("shifted run failed: %+v", r1.Result)
	}
	if r1.Result.Objects == nil || r1.Result.Objects.Hits < 1 {
		t.Fatalf("expected cached non-zero unit hit after span shift, got %+v", r1.Result.Objects)
	}
	checkTraps(src1)

	// Trailing comment after the last function must preserve binary reuse.
	src2 := buildSrc("    if x == 999u64 { return 0u64 }\n    if x == 998u64 { return 1u64 }\n    if x == 997u64 { return 2u64 }\n", "// trailing comment\n\n")
	write("app.kern", src2)
	r2 := session(`run {"args":["0"]}`)
	if !r2.OK || r2.Result == nil || !r2.Result.Reused || r2.Result.Run == nil || r2.Result.Run.Stdout != "1" {
		t.Fatalf("expected binary reuse on trailing comment, got %+v", r2.Result)
	}
}

// TestSelfhostKrgAffectedShiftReuse verifies that a newline-shifting edit in
// tools/krg/literal.kern reuses all unaffected units on both break and repair
// and preserves unchanged rerun reuse.
func TestSelfhostKrgAffectedShiftReuse(t *testing.T) {
	compiler := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(root, "tools", "krg"))); err != nil {
		t.Fatal(err)
	}
	litPath := filepath.Join(dir, "literal.kern")
	origBytes, err := os.ReadFile(litPath)
	if err != nil {
		t.Fatal(err)
	}
	orig := string(origBytes)
	const anchor = "    if b >= 65u8 && b <= 90u8 { return b | 32u8 }\n    return b"
	if strings.Count(orig, anchor) != 1 {
		t.Fatal("missing ascii_lower anchor in tools/krg/literal.kern")
	}

	cmd := exec.Command(compiler, "dev", "--stdio", "--affected")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_LLVM_WORKER=", "KERN_DEV_LINKER=")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = cmd.Wait()
	})
	reader := bufio.NewReader(out)
	req := func() struct {
		OK     bool
		Result struct {
			Reused  bool `json:"binary_reused"`
			Tests   struct{ Pass, Fail int }
			Objects *struct{ Units, Hits int }
		}
	} {
		t.Helper()
		if _, err := fmt.Fprintln(in, "test"); err != nil {
			t.Fatal(err)
		}
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var r struct {
			OK     bool
			Result struct {
				Reused  bool `json:"binary_reused"`
				Tests   struct{ Pass, Fail int }
				Objects *struct{ Units, Hits int }
			}
		}
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		return r
	}

	r0 := req()
	if !r0.OK || r0.Result.Tests.Pass != 12 || r0.Result.Objects == nil || r0.Result.Objects.Units != 8 {
		t.Fatalf("initial krg test: %+v", r0)
	}

	// Newline-shifting break edit: only unit 0 (or at most 2 units) should recompile.
	failBody := "    if u64(b) == 100001u64 { return 0u8 }\n" + strings.Replace(anchor, "return b | 32u8", "return b", 1)
	if err := os.WriteFile(litPath, []byte(strings.Replace(orig, anchor, failBody, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	r1 := req()
	if r1.OK || r1.Result.Tests.Pass != 1 || r1.Result.Tests.Fail != 3 || r1.Result.Objects == nil || r1.Result.Objects.Hits < 6 {
		t.Fatalf("break edit expected >=6/8 hits and 1 pass/3 fail, got %+v", r1)
	}

	// Newline-shifting repair edit (different length): still reuses unaffected units.
	repBody := "    if u64(b) == 100002u64 { return 0u8 }\n" + anchor
	if err := os.WriteFile(litPath, []byte(strings.Replace(orig, anchor, repBody, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	r2 := req()
	if !r2.OK || r2.Result.Tests.Pass != 4 || r2.Result.Tests.Fail != 0 || r2.Result.Objects == nil || r2.Result.Objects.Hits < 6 {
		t.Fatalf("repair edit expected >=6/8 hits and 4 pass/0 fail, got %+v", r2)
	}

	// Unchanged rerun must reuse binary and run all 12 tests.
	r3 := req()
	if !r3.OK || !r3.Result.Reused || r3.Result.Tests.Pass != 12 || r3.Result.Tests.Fail != 0 {
		t.Fatalf("unchanged rerun expected binary reuse and 12 pass, got %+v", r3)
	}
}
