package interp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dshills/kern/compiler/source"
)

// TestImportedExternTraps: the interpreter has no bridge to C
// (docs/reports/phase-2.md), so a call that reaches an imported
// extern "C" function is a trap of kind explicit at that call, as inline
// assembly is (Rule 6.7): called by name, through a function value, or as
// the function of a spawned thread, in both configurations and on both
// execution paths. What ran before the call has run; nothing after it does.
// The value of an imported function is made inside unsafe (Rule 7.2).
func TestImportedExternTraps(t *testing.T) {
	const decl = "module q\nextern \"C\" func getpid() -> i32\nextern \"C\" func malloc(n: usize) -> RawPtr[u8]\n"
	cases := []struct {
		name string
		body string
		line int // the line of the call that traps, 1-based
		out  string
	}{
		{"direct", `contract { ensures "the process id" }
func main() -> i32 {
    print_str("before"); println()
    unsafe { return getpid() - getpid() }
}
`, 7, "before\n"},
		{"argument", `contract { ensures "nothing" }
func main() -> i32 {
    unsafe { p := malloc(8usize) }
    return 0i32
}
`, 6, ""},
		{"value", `func call(f: func() -> i32) -> i32 {
    return f()
}
contract { ensures "the process id" }
func main() -> i32 { unsafe { return call(getpid) } }
`, 5, ""},
		{"thread", `contract { ensures "the process id" }
func main() -> i32 {
    unsafe {
        match thread.spawn(getpid) {
            Ok(t) => { return t.join() }
            Err(e) => { return 1i32 }
        }
    }
}
`, 7, ""},
		{"scope", `contract { ensures "the process id" }
func run() -> Result[i32, SpawnErr] {
    with s := thread.scope() {
        unsafe {
            j := s.spawn(getpid)?
            return Ok(j.get())
        }
    }
}
func main() -> i32 {
    match run() {
        Ok(n) => { return n }
        Err(e) => { return 1i32 }
    }
}
`, 8, ""},
	}
	dir := t.TempDir()
	for _, c := range cases {
		path := filepath.Join(dir, c.name+".kern")
		if err := os.WriteFile(path, []byte(decl+c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		f, err := source.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, level := range []string{"debug", "release"} {
			mod, why := lowerFor([]*source.File{f}, level)
			if mod == nil {
				t.Fatalf("%s %s: %s", c.name, level, why)
			}
			for _, generic := range []bool{false, true} {
				var out, errb bytes.Buffer
				it := New(mod, path, &out, &errb)
				it.genericExec = generic
				status := it.Run()
				var rec struct {
					Trap struct {
						Kind string `json:"kind"`
						Line int    `json:"line"`
					} `json:"trap"`
				}
				err := json.Unmarshal(bytes.TrimSpace(errb.Bytes()), &rec)
				if status != 134 || err != nil || rec.Trap.Kind != "explicit" || rec.Trap.Line != c.line || out.String() != c.out {
					t.Errorf("%s %s generic=%v: status %d, output %q, record %q; want status 134, output %q and one explicit trap on line %d",
						c.name, level, generic, status, out.String(), errb.String(), c.out, c.line)
				}
			}
		}
	}
}

// TestExportedExternRuns: an extern "C" function with a body is kern code
// under a C symbol, and the interpreter runs it as any other function.
func TestExportedExternRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "export.kern")
	text := "module q\nextern \"C\" func twice(x: i32) -> i32 { return x * 2i32 }\nfunc main() -> i32 { return twice(21i32) }\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := source.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, level := range []string{"debug", "release"} {
		mod, why := lowerFor([]*source.File{f}, level)
		if mod == nil {
			t.Fatalf("%s: %s", level, why)
		}
		var out, errb bytes.Buffer
		if status := New(mod, path, &out, &errb).Run(); status != 42 || errb.Len() != 0 {
			t.Errorf("%s: status %d, stderr %q; want 42 and no record", level, status, errb.String())
		}
	}
}
