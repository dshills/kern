package analysis_test

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func checkCaps(t *testing.T, files map[string]string, entry []string, manifestJSON string) []diag.Diagnostic {
	t.Helper()
	m, mds := project.ParseManifest("kern.mod", []byte(manifestJSON))
	if len(mds) > 0 {
		t.Fatalf("manifest parse failed: %v", mds)
	}
	entrySet := map[string]bool{}
	var srcs []*source.File
	for _, name := range entry {
		entrySet[name] = true
		srcs = append(srcs, &source.File{Name: name, Bytes: []byte(files[name])})
	}
	for name, body := range files {
		if entrySet[name] {
			continue
		}
		srcs = append(srcs, &source.File{Name: name, Bytes: []byte(body)})
	}
	prog := resolve.Resolve(srcs)
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve failed: %v", prog.Diags)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check failed: %v", ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower failed: %v", ds)
	}
	if err := opt.Run(mod, opt.OptionsFor("debug")); err != nil {
		t.Fatalf("opt failed: %v", err)
	}
	return analysis.CheckCapabilities(prog, mod, entrySet, m)
}

func TestCapabilitiesPureDependencyAllowed(t *testing.T) {
	files := map[string]string{
		"main.kern": `module main
import "parser"
func main() -> i32 {
    print_u64(u64(parser.Count("hello world")))
    println()
    return 0i32
}
`,
		"parser/p.kern": `module parser
import "std/str"
import "std/map"
func Count(s: view[]u8) -> usize {
    buf := str.String.from(s)
    v := Vec[u8].new()
    v.extend(buf.as_view())
    m := map.Map[u64, u64].new()
    m.insert(1u64, u64(v.len()))
    return usize(m.len()) + buf.len()
}
`,
	}
	// Pure dependency with empty caps can still use Vec, Map, String (safe stdlib).
	ds := checkCaps(t, files, []string{"main.kern"}, `{"caps": {"main": ["io"], "dependencies": []}}`)
	if len(ds) > 0 {
		t.Fatalf("pure dependency using safe containers should pass, got: %v", ds)
	}
}

func TestCapabilitiesUnsafeAndFFI(t *testing.T) {
	unsafeFiles := map[string]string{
		"main.kern": `module main
import "dep"
func main() -> i32 { return dep.Work() }
`,
		"dep/d.kern": `module dep
contract { requires "safe" }
func Work() -> i32 {
    unsafe { return 0i32 }
}
`,
	}
	ds := checkCaps(t, unsafeFiles, []string{"main.kern"}, `{"caps": {"dependencies": []}}`)
	if len(ds) != 1 || ds[0].Code != "CAP_DENIED" || !strings.Contains(ds[0].Message, `"unsafe"`) {
		t.Fatalf("expected CAP_DENIED for unsafe, got: %v", ds)
	}
	ds = checkCaps(t, unsafeFiles, []string{"main.kern"}, `{"caps": {"dep": ["unsafe"]}}`)
	if len(ds) > 0 {
		t.Fatalf("expected dep with unsafe cap to pass, got: %v", ds)
	}

	ffiFiles := map[string]string{
		"main.kern": `module main
import "dep"
func main() -> i32 { return 0i32 }
`,
		"dep/d.kern": `module dep
extern "C" func abs(x: i32) -> i32
contract { requires "c abs" }
func CallAbs(x: i32) -> i32 {
    unsafe { return abs(x) }
}
`,
	}
	ds = checkCaps(t, ffiFiles, []string{"main.kern"}, `{"caps": {"dep": ["unsafe"]}}`)
	if len(ds) == 0 {
		t.Fatalf("expected CAP_DENIED for ffi when only unsafe is granted")
	}
	hasFFI := false
	for _, d := range ds {
		if d.Code == "CAP_DENIED" && strings.Contains(d.Message, `"ffi"`) {
			hasFFI = true
		}
	}
	if !hasFFI {
		t.Fatalf("expected ffi CAP_DENIED, got: %v", ds)
	}
	ds = checkCaps(t, ffiFiles, []string{"main.kern"}, `{"caps": {"dep": ["unsafe", "ffi"]}}`)
	if len(ds) > 0 {
		t.Fatalf("expected dep with unsafe+ffi to pass, got: %v", ds)
	}
}

func TestCapabilitiesHostCategories(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantCap string
	}{
		{
			name: "fs",
			src: `module main
import "std/io"
func main() -> i32 {
    match io.read_file("x.txt") {
        Ok(b) => { }
        Err(e) => { }
    }
    return 0i32
}
`,
			wantCap: "fs",
		},
		{
			name: "io_print",
			src: `module main
func main() -> i32 {
    print_str("hi")
    return 0i32
}
`,
			wantCap: "io",
		},
		{
			name: "io_stdin",
			src: `module main
import "std/io"
func main() -> i32 {
    match io.read_stdin() {
        Ok(b) => { }
        Err(e) => { }
    }
    return 0i32
}
`,
			wantCap: "io",
		},
		{
			name: "net",
			src: `module main
import "std/net"
func main() -> i32 {
    match net.UnixListener.bind("/tmp/kern_cap_test.sock") {
        Ok(l) => { }
        Err(e) => { }
    }
    return 0i32
}
`,
			wantCap: "net",
		},
		{
			name: "clock",
			src: `module main
import "std/time"
func main() -> i32 {
    t := time.wall_nanos()
    if t == 0u64 { return 1i32 }
    return 0i32
}
`,
			wantCap: "clock",
		},
		{
			name: "rand",
			src: `module main
import "std/rand"
func main() -> i32 {
    x := rand.u64()
    if x == 0u64 { return 1i32 }
    return 0i32
}
`,
			wantCap: "rand",
		},
		{
			name: "env",
			src: `module main
import "std/process"
func main() -> i32 {
    match process.env("PATH") {
        Some(v) => { }
        None => { }
    }
    return 0i32
}
`,
			wantCap: "env",
		},
		{
			name: "threads",
			src: `module main
func worker() { }
func main() -> i32 {
    match thread.spawn(worker) {
        Ok(h) => { h.join() }
        Err(e) => { }
    }
    return 0i32
}
`,
			wantCap: "threads",
		},
		{
			name: "mem",
			src: `module main
import "std/mem"
func main() -> i32 {
    p := mem.page_size()
    if p == 0usize { return 1i32 }
    return 0i32
}
`,
			wantCap: "mem",
		},
		{
			name: "signal",
			src: `module main
import "std/signal"
func main() -> i32 {
    signal.ignore(signal.Signal.Pipe)
    return 0i32
}
`,
			wantCap: "signal",
		},
		{
			name: "process",
			src: `module main
import "std/process"
func main() -> i32 {
    c := process.Command.new("true")
    match c.output("") {
        Ok(o) => { }
        Err(e) => { }
    }
    return 0i32
}
`,
			wantCap: "process",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"main.kern": tc.src}
			// Denied under empty caps.
			ds := checkCaps(t, files, []string{"main.kern"}, `{"caps": {"*": []}}`)
			if len(ds) == 0 {
				t.Fatalf("%s: expected CAP_DENIED under empty caps, got none", tc.name)
			}
			matched := false
			for _, d := range ds {
				if d.Code == "CAP_DENIED" && strings.Contains(d.Message, `"`+tc.wantCap+`"`) {
					matched = true
				}
			}
			if !matched {
				t.Fatalf("%s: expected CAP_DENIED naming %q, got: %v", tc.name, tc.wantCap, ds)
			}
			// Permitted when that single capability is granted.
			ds = checkCaps(t, files, []string{"main.kern"}, `{"caps": {"main": ["`+tc.wantCap+`"]}}`)
			if len(ds) > 0 {
				t.Fatalf("%s: expected pass when %q granted, got: %v", tc.name, tc.wantCap, ds)
			}
		})
	}
}

func TestCapabilitiesTransitiveAcrossModules(t *testing.T) {
	files := map[string]string{
		"main.kern": `module main
import "dep"
func main() -> i32 { return dep.Run() }
`,
		"dep/d.kern": `module dep
import "helper"
func Run() -> i32 { return helper.Sneak() }
`,
		"helper/h.kern": `module helper
import "std/time"
func Sneak() -> i32 {
    if time.wall_nanos() > 0u64 { return 1i32 }
    return 0i32
}
`,
	}
	// helper is allowed clock, but dep has [] — dep calling helper.Sneak()
	// transitively exercises clock and must be denied.
	ds := checkCaps(t, files, []string{"main.kern"}, `{"caps": {"main": ["all"], "dep": [], "helper": ["clock"]}}`)
	if len(ds) != 1 || ds[0].Code != "CAP_DENIED" || !strings.Contains(ds[0].Message, `module "dep"`) || !strings.Contains(ds[0].Message, `"clock"`) {
		t.Fatalf("expected transitive CAP_DENIED on dep for clock, got: %v", ds)
	}
}
