package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/frontend"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
)

func TestSelfhostCaps(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "dep"), 0700); err != nil {
		t.Fatal(err)
	}
	const src = "module app\nimport \"dep\"\nfunc main() { print_u64(dep.Read()) }\n"
	const dep = "module dep\nimport \"std/time\"\nfunc Read() -> u64 { return time.wall_nanos() }\n"
	write("app.kern", src)
	write("dep/dep.kern", dep)
	write("app_test.kern", "module app\nfunc test_smoke() { println() }\n")
	const deny = `{"entry":"app.kern","caps":{"app":["io"],"dependencies":[]}}`
	const allow = `{"entry":"app.kern","caps":{"app":["io","clock"],"dependencies":[],"dep":["clock"]}}`
	write("kern.mod", deny)
	check := func(ds []diag.Diagnostic) {
		t.Helper()
		if len(ds) != 2 {
			t.Fatalf("want transitive and direct denials, got %+v", ds)
		}
		for i, site := range []struct{ file, body, call string }{{"app.kern", src, "dep.Read()"}, {"dep/dep.kern", dep, "time.wall_nanos()"}} {
			d := ds[i]
			start := strings.Index(site.body, site.call)
			if d.Code != "CAP_DENIED" || d.File != site.file || d.Span.Start != start || d.Span.End != start+len(site.call) || !strings.Contains(d.Message, `"clock"`) {
				t.Fatalf("wrong denial %+v", d)
			}
		}
	}
	var files diag.CheckResult
	check(run(2, &files, "check"))
	write("prog", "existing output")
	for _, args := range [][]string{{"build", "-o", "prog", "--opt=release"}, {"build", "--tests", "-o", "prog"}, {"run"}, {"test", "--opt=release"}} {
		check(run(2, nil, args...))
	}
	if b, err := os.ReadFile(filepath.Join(dir, "prog")); err != nil || string(b) != "existing output" {
		t.Fatalf("output changed: %s %v", b, err)
	}
	write("kern.mod", allow)
	run(0, &files, "check")
	dev := nativeDev(t, dir, "--stdio")
	if r := dev("test"); !r.OK {
		t.Fatal(r.Diagnostics)
	}
	write("kern.mod", deny)
	for _, action := range []string{"check", "test", "run"} {
		check(dev(action).Diagnostics)
	}
	write("kern.mod", allow)
	if r := dev("test"); !r.OK {
		t.Fatal(r.Diagnostics)
	}
}

func TestSelfhostCapsCategories(t *testing.T) {
	for _, tc := range []struct{ cap, src string }{
		{"io", "func main() { println() }"},
		{"io", "import \"std/io\"\nfunc main() { match io.read_stdin() { Ok(b) => {}; Err(e) => {} } }"},
		{"fs", "import \"std/io\"\nfunc main() { match io.read_file(\"x\") { Ok(b) => {}; Err(e) => {} } }"},
		{"env", "import \"std/process\"\nfunc main() { match process.env(\"X\") { Some(s) => {}; None => {} } }"},
		{"process", "import \"std/process\"\nfunc main() { c := process.Command.new(\"true\"); match c.output(\"\") { Ok(b) => {}; Err(e) => {} } }"},
		{"net", "import \"std/net\"\nfunc main() { match net.UnixListener.bind(\"x\") { Ok(l) => {}; Err(e) => {} } }"},
		{"clock", "import \"std/time\"\nfunc main() { x := time.wall_nanos() }"},
		{"rand", "import \"std/rand\"\nfunc main() { x := rand.u64() }"},
		{"signal", "import \"std/signal\"\nfunc main() { signal.ignore(signal.Signal.Pipe) }"},
		{"signal", `import "std/signal"
func catch_one(early: bool) {
    with sigs := signal.catch(signal.Signal.Interrupt) {
        if early { return }
        sigs.add(signal.Signal.Terminate)
    }
}
func main() { catch_one(true) }`},
		{"threads", "func worker() {}\nfunc main() { match thread.spawn(worker) { Ok(h) => { h.join() }; Err(e) => {} } }"},
		{"mem", "import \"std/mem\"\nfunc main() { x := mem.page_size() }"},
		{"unsafe", "contract { requires \"ok\" }\nfunc unused[T: Copy](x: T) { unsafe { asm(\"nop\") } }\nfunc main() {}"},
		{"unsafe", "contract { requires \"ok\" }\nfunc used[T: Copy](x: T) { unsafe { asm(\"nop\") } }\nfunc main() { used(true); used(1u64) }"},
		{"unsafe", "contract { requires \"ok\" }\nfunc main() { unsafe { asm(\"nop\") } }"},
		{"io", `struct Gate { n: u64 }
impl Gate {
    func enter(edit self) -> edit[u64] release leave { return self.n }
    func leave(edit self) { println() }
}
func main() { m := Gate { n: 0u64 }; with v := m.enter() { v = 5u64 } }`},
		{"ffi", "extern \"C\" func abs(x: i32) -> i32\nfunc main() {}"},
		{"io", "func output() { println() }\nfunc main() { callback := output }"},
		{"io", "func a() { b() }\nfunc b() { a(); println() }\nfunc main() { a() }"},
	} {
		t.Run(tc.cap, func(t *testing.T) {
			dir, write, run := selfhostJSONProject(t)
			write("app.kern", "module app\n"+tc.src+"\n")
			write("kern.mod", `{"entry":"app.kern","caps":{"*":[]}}`)
			pr := project.Load(dir, nil)
			if len(pr.Diags) > 0 {
				t.Fatal(pr.Diags)
			}
			prog := resolve.Resolve(pr.Files)
			mod, ds := frontend.Lower(prog, nil, lower.Options{})
			if len(ds) != 0 {
				t.Fatalf("lower %v", ds)
			}
			want := analysis.CheckCapabilities(prog, mod, map[string]bool{"app.kern": true}, pr.Manifest)
			if len(want) == 0 {
				t.Fatal("missing reference denial")
			}
			var result diag.CheckResult
			for _, opt := range []string{"debug", "release"} {
				got := run(2, &result, "check", "--opt="+opt)
				if len(got) != len(want) {
					t.Fatalf("got %+v, want %+v", got, want)
				}
				for i, d := range got {
					if d.Code != "CAP_DENIED" || d.Message != want[i].Message || d.Span != want[i].Span || d.File != want[i].File || !strings.Contains(d.Message, `"`+tc.cap+`"`) {
						t.Fatalf("got %+v, want %+v", got, want)
					}
				}
			}
			write("kern.mod", `{"entry":"app.kern","caps":{"*":[],"app":["`+tc.cap+`"]}}`)
			run(0, &result, "check")
		})
	}
}

func TestSelfhostCapsManifest(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("app.kern", "module app\nfunc main() { println() }\n")
	for _, caps := range []string{`null`, `[]`, `{"":[]}`, `{"app":null}`, `{"app":"io"}`, `{"app":[1]}`, `{"app":["all","unknown"]}`} {
		write("kern.mod", `{"entry":"app.kern","caps":`+caps+`}`)
		if ds := run(2, nil, "check"); ds[0].Code != "PROJECT_INVALID" {
			t.Fatalf("%s: %+v", caps, ds)
		}
	}
	var files diag.CheckResult
	for _, caps := range []string{`{}`, `{"*":[],"app":["all"]}`, `{"dependencies":[]}`, `{"app":"bad","app":["io"]}`} {
		write("kern.mod", `{"entry":"app.kern","caps":null,"caps":`+caps+`}`)
		run(0, &files, "check")
	}
}

func TestSelfhostCapsProduction(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const source = "module app\nfunc show[T: Copy](x: T) { println() }\nfunc main() {}\n"
	write("kern.mod", `{"entry":"app.kern","caps":{"*":[]}}`)
	write("app.kern", source)
	write("app_test.kern", "module app\nfunc test_print() { show[u8](2u8); println() }\n")
	var files diag.CheckResult
	run(0, &files, "check")
	var result any
	run(0, &result, "test", "--opt=debug")
	dev := nativeDev(t, dir, "--stdio", "--affected")
	for range 2 {
		if r := dev("test"); !r.OK || r.Result.Tests.Pass != 1 {
			t.Fatal(r)
		}
	}
	write("app.kern", strings.Replace(source, "main() {}", "main() { show[u8](1u8) }", 1))
	for _, action := range []string{"check", "test"} {
		r := dev(action)
		if r.OK || len(r.Diagnostics) != 2 || r.Diagnostics[0].Code != "CAP_DENIED" {
			t.Fatalf("%s %+v", action, r)
		}
	}
	write("app.kern", source)
	if r := dev("test"); !r.OK {
		t.Fatal(r)
	}
	at := strings.LastIndex(source, "}")
	req := diag.Request{SchemaVersion: diag.SchemaVersion, Command: "apply-structured-edit", Files: []string{"app.kern"}, Edit: &diag.StructuredEdit{Ops: []diag.StructuredEditOp{diag.InsertAt("app.kern", at, "println()")}}}
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	r, changed := editExchange(t, dir, data, 0)
	if changed.Applied != 1 || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "CAP_DENIED" || r.Diagnostics[0].Span.Start != at {
		t.Fatalf("missing preview diagnostic %+v", r)
	}
	run(0, &files, "check")
}

// Keep the destructor in a different module. With a local destructor its
// own println would mask a missed cleanup edge in the caller.
func TestSelfhostCapsImplicitDrops(t *testing.T) {
	const dep = `module dep
struct Tok nocopy { n: u64 }
impl Tok {
    func Peek(view self) -> u64 { return self.n }
    destructor(edit self) { println() }
}
func New() -> Tok { return Tok { n: 1u64 } }
func Keep(x: own Tok) -> Tok { return move x }
func TakeSecond(first: u64, x: own Tok) -> Tok { return move x }
func Read(x: view[Tok]) -> u64 { return x.n }
func Fill(p: out Tok) { p = New() }
`
	for _, tc := range []struct {
		name, body string
		sites      []string
	}{
		{"local", "func main() { t := dep.New() }", []string{"t := dep.New()"}},
		{"receiver", "func main() { n := dep.New().Peek() }", []string{"dep.New().Peek()"}},
		{"wildcard", `func main() { x := Some(dep.New()); match move x { None => {}; _ => {} } }`, []string{"_ => {}"}},
		{"forwarded output", `func fill(p: out dep.Tok, b: bool) { if b { p = dep.New() }; dep.Fill(out p) }
func main() {}`, []string{"out p"}},
		{"output", `union E { Bad }
func result(b: bool) -> Result[(), E] { if b { return Err(Bad) }; return Ok(()) }
func fill(p: out dep.Tok, b: bool) -> Result[(), E] { p = dep.New(); return result(b) }
func main() {}`, []string{"return result(b)"}},
		{"multiple outputs", `union E { Bad }
func result(b: bool) -> Result[(), E] { if b { return Err(Bad) }; return Ok(()) }
func fill(x: out u64, p: out dep.Tok, q: out dep.Tok, b: bool) -> Result[(), E] {
    x = 1u64; p = dep.New(); q = dep.New(); return result(b)
}
func main() {}`, []string{"return result(b)"}},
		{"output success", `union E { Bad }
func fill(p: out dep.Tok) -> Result[(), E] { p = dep.New(); return Ok(()) }
func main() {}`, nil},
		{"spawn", `func launch() -> Result[Thread[dep.Tok], SpawnErr] { return thread.spawn(dep.Keep, dep.New()) }
func forward() -> Result[Thread[dep.Tok], SpawnErr] { return launch() }
func main() {}`, []string{"thread.spawn(dep.Keep, dep.New())", "launch()"}},
		{"later argument", `func launch() -> Result[Thread[dep.Tok], SpawnErr] { return thread.spawn(dep.TakeSecond, 2u64, dep.New()) }
func main() {}`, []string{"thread.spawn(dep.TakeSecond, 2u64, dep.New())"}},
		{"borrowed argument", `func read(t: view[dep.Tok]) { with s := thread.scope() { r := s.spawn(dep.Read, t) } }
func main() {}`, nil},
		{"box", `func wrap() -> Result[Box[dep.Tok], AllocErr] { return Box[dep.Tok].try_new(dep.New()) }
func main() {}`, []string{"Box[dep.Tok].try_new(dep.New())"}},
		{"transfer", `func wrap() -> Box[dep.Tok] { return Box[dep.Tok].new(dep.New()) }
func main() {}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, run := selfhostJSONProject(t)
			if err := os.Mkdir(filepath.Join(dir, "dep"), 0700); err != nil {
				t.Fatal(err)
			}
			write("dep/d.kern", dep)
			src := "module app\nimport \"dep\"\n" + tc.body + "\n"
			write("app.kern", src)
			write("kern.mod", `{"entry":"app.kern","caps":{"app":["threads"],"dep":["io"]}}`)
			var files diag.CheckResult
			for _, opt := range []string{"debug", "release"} {
				if len(tc.sites) == 0 {
					run(0, &files, "check", "--opt="+opt)
					continue
				}
				ds := run(2, &files, "check", "--opt="+opt)
				if len(ds) != len(tc.sites) {
					t.Fatalf("want denials at %q, got %+v", tc.sites, ds)
				}
				for i, site := range tc.sites {
					d := ds[i]
					start := strings.LastIndex(src, site)
					if d.Code != "CAP_DENIED" || d.File != "app.kern" || !strings.Contains(d.Message, `"io"`) ||
						d.Span.Start != start || d.Span.End != start+len(site) {
						t.Fatalf("want io denial at %q, got %+v", site, d)
					}
				}
			}
			write("kern.mod", `{"entry":"app.kern","caps":{"app":["threads","io"],"dep":["io"]}}`)
			run(0, &files, "check")
		})
	}
}

func TestSelfhostCapsCleanup(t *testing.T) {
	for _, tc := range []struct{ name, dep, body string }{
		{"drop", `struct Meter nocopy { n: u64 }
impl Meter { destructor(edit self) { println() } }
func New() -> Meter { return Meter { n: 0u64 } }`, "m := dep.New()"},
		{"release", `struct Meter { n: u64 }
impl Meter {
    func Enter(edit self) -> edit[u64] release leave { return self.n }
    func leave(edit self) { println() }
}
func New() -> Meter { return Meter { n: 0u64 } }`, "m := dep.New(); with v := m.Enter() { v = 5u64 }"},
		{"callback", `func Write() { println() }`, "f := dep.Write"},
		{"unsafe wrapper", `contract { requires "ok" }
func Wrap() { unsafe {} }`, "dep.Wrap()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, run := selfhostJSONProject(t)
			if err := os.Mkdir(filepath.Join(dir, "dep"), 0700); err != nil {
				t.Fatal(err)
			}
			write("dep/d.kern", "module dep\n"+tc.dep+"\n")
			write("app.kern", "module app\nimport \"dep\"\nfunc main() { "+tc.body+" }\n")
			write("kern.mod", `{"entry":"app.kern","caps":{"app":[],"dep":["all"]}}`)
			var files diag.CheckResult
			if tc.name != "unsafe wrapper" {
				ds := run(2, &files, "check", "--opt=release")
				if len(ds) != 1 || ds[0].Code != "CAP_DENIED" || ds[0].File != "app.kern" || !strings.Contains(ds[0].Message, `"io"`) {
					t.Fatalf("unexpected cleanup %+v", ds)
				}
				write("kern.mod", `{"entry":"app.kern","caps":{"app":["io"],"dep":["io"]}}`)
			}
			run(0, &files, "check")
		})
	}
}
