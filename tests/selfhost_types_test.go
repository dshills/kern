package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// The driver loads imported modules relative to the project root. Supply
// only the root module's files as entries, just as a command-line user would.
func selfhostFixtureFiles(t *testing.T, path string) (string, []string) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsDir() {
		return ".", []string{path}
	}
	entries, err := filepath.Glob(filepath.Join(path, "*.kern"))
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, entry := range entries {
		if !project.TestFile(entry) {
			files = append(files, filepath.Base(entry))
		}
	}
	if len(files) == 0 {
		t.Fatalf("no entry files in %s", path)
	}
	return path, files
}

// Independently inventory concrete functions, methods and destructors.
// Interface and runtime declarations with no implementation do not count.
func standardBodyCount(t *testing.T, paths []string, release bool) int {
	t.Helper()
	count := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(path) == "core.kern" {
			data = resolve.Prelude(release)
		}
		file, ds := parser.ParseWith(&source.File{Name: path, Bytes: data}, parser.Options{AllowBodyless: true})
		if len(ds) != 0 {
			t.Fatal(ds)
		}
		ast.Walk(file, func(node any) bool {
			switch d := node.(type) {
			case *ast.FuncDecl:
				if d.Body != nil {
					count++
				}
			case *ast.Destructor:
				count++
			}
			return false
		})
	}
	return count
}

func ownershipDiagnostic(code string) bool {
	return strings.HasPrefix(code, "OWN_") || strings.HasPrefix(code, "INIT_") ||
		strings.HasPrefix(code, "ACC_") || code == "PARAM_OWN_REQUIRED" ||
		code == "ASSIGN_IMMUTABLE" || code == "PLACE_REQUIRED"
}

// Exercise the standalone Kern pass. Go supplies the oracle only in tests.
func TestSelfhostTypes(t *testing.T) {
	bin := frontBinary(t)
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, dir string, status int, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"types", "--std", std}, args...)...)
		cmd.Dir = dir
		var out, errs bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errs
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status {
			t.Fatalf("expected status %d, got %v; %.450s %.200s", status, err, errs.String(), out.String())
		}
		if status != 0 {
			if out.Len() != 0 {
				t.Fatal("partial output on failure")
			}
			return errs.String()
		}
		if errs.Len() != 0 {
			t.Fatal(errs.String())
		}
		return out.String()
	}
	check := func(t *testing.T, body, code string, facts ...string) {
		t.Helper()
		dir := t.TempDir()
		files := map[string]string{
			"main.kern":    "module app\nimport \"lib\"\n" + body + "\n",
			"lib/box.kern": "module lib\nstruct Pair[T] { Left: T; Right: T }\nstruct Secret[T] { value: T }\nfunc Id[T: Copy](x: T) -> T { return x }\nfunc First[T: Copy](x: Pair[T]) -> T { return x.Left }\ninterface Named { func name(view self) -> u64 }\nfunc Read[T: Named](x: view[T]) -> u64 { return x.name() }\ncapability Current: Named\ncapability secret: Named\nfunc Now() -> u64 needs { Current } { return Current.name() }\n",
		}
		for path, src := range files {
			p := filepath.Join(dir, path)
			if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
		}
		pr := project.Load(dir, []string{"main.kern"})
		if len(pr.Diags) > 0 {
			t.Fatal(pr.Diags)
		}
		ds := checkFiles(pr.Files)
		if code != "" {
			if len(ds) == 0 || string(ds[0].Code) != code {
				t.Fatalf("reference expected %s; got %v", code, ds)
			}
			d := ds[0]
			want := fmt.Sprintf("/%s:%d:%d %s ", d.File, d.Span.Start, d.Span.End, code)
			got := run(t, dir, 1, "main.kern")
			first, _, _ := strings.Cut(got, "\n")
			if !strings.Contains(first, want) {
				t.Fatalf("want %q; got %q", want, got)
			}
			return
		}
		if len(ds) > 0 {
			t.Fatalf("reference rejected: %v", ds)
		}
		s := run(t, dir, 0, "--show-types", "main.kern")
		for _, fact := range append(facts, "deferred=0\n") {
			if !strings.Contains(s, fact) {
				t.Fatalf("missing %q in %.1500s", fact, s)
			}
		}
	}
	t.Run("diagnostic phases", func(t *testing.T) {
		const wrap = `struct Wrap[T] { val: T }
impl Wrap[U] { func get(view self) -> U { return self.val } }
func use() -> RETURN { w := Wrap[i64] { val: 42i64 }; return w.get() }`
		const pair = `struct Pair[A, B] { a: A; b: B }
impl Pair[B, A] { func first(view self) -> B { return self.a } }
func use() -> RETURN { p := Pair[i64, bool] { a: 1i64, b: true }; return p.first() }`
		for _, tc := range []struct{ body, wrong, param string }{{wrap, "f64", "U"}, {pair, "bool", "B"}} {
			check(t, strings.Replace(tc.body, "RETURN", tc.wrong, 1), "TYPE_MISMATCH")
			typed := strings.Replace(tc.body, "RETURN", "i64", 1)
			check(t, typed, "OWN_PARTIAL_MOVE")
			check(t, strings.Replace(typed, "view self", "own self", 1), "OWN_PARTIAL_MOVE")
			check(t, strings.Replace(typed, " { return self.", " where "+tc.param+": Copy { return self.", 1), "")
		}
		check(t, "func f() { x := 1u64; drop(x); print_u64(x) }\nfunc g() -> u64 { return true }", "TYPE_MISMATCH")
		check(t, "func f() -> view[u64] { x := 1u64; return x }\nfunc g() -> u64 { return true }", "TYPE_MISMATCH")
	})
	t.Run("unconditional interface requirements", func(t *testing.T) {
		for _, clause := range []string{"needs { unknown }", "where U: Copy"} {
			check(t, "interface Reader { func run(view self) -> u64 "+clause+" }", "TYPE_MISMATCH")
			check(t, "interface Reader { func run(view self) -> u64 }\nstruct R {}\nimpl Reader for R { func run(view self) -> u64 "+clause+" { return 1u64 } }", "TYPE_MISMATCH")
		}
		check(t, "func f() needs { unknown } {}", "NAME_UNRESOLVED")
		check(t, "struct S {}\nimpl S { func f(view self) where U: Copy {} }", "NAME_UNRESOLVED")
	})
	t.Run("qualified prelude", func(t *testing.T) {
		for _, body := range []string{
			"func f() { now := time.now_ns }",
			"func f() { n := time.now_ns() }",
			"func f(x: view[time.Vec[u64]]) {}",
			"func f() { v := time.Vec[u64].new() }",
			"func f() { cb := time.Vec[u64].new }",
			"func f[T: time.Allocator]() {}",
		} {
			check(t, "import \"std/time\"\n"+body, "NAME_UNRESOLVED")
		}
		check(t, "import \"std/time\"\nfunc f() { n := now_ns(); x := time.nanos(n); v := Vec[u64].new() }", "")
	})
	t.Run("sync internal methods", func(t *testing.T) {
		for _, body := range []string{
			"func f(c: view[sync.Channel[u64]]) { c.put(1u64) }",
			"func f(c: view[sync.Channel[u64]]) -> u64 { return c.pop() }",
			"func f[T](c: view[sync.Channel[T]]) -> T { return c.pop() }",
			"func f(c: view[sync.Channel[u64]]) { c.unlock() }",
			"func f(c: view[sync.Channel[u64]]) { c.acquire() }",
			"func f(c: view[sync.Channel[u64]]) { c.gave() }",
			"func f(c: view[sync.Channel[u64]]) { c.took() }",
			"func f(c: view[sync.Channel[u64]]) { c.await_item(1u32) }",
			"func f(c: view[sync.Channel[u64]]) { c.await_item_ns(1u32, 1u64) }",
			"func f(c: view[sync.Channel[u64]]) { c.await_space(1u32) }",
			"func f(c: view[sync.Channel[u64]]) { c.room() }",
			"func f(c: view[sync.Channel[u64]]) { c.some() }",
			"func f(l: view[sync.RwLock[u64]]) { l.read_unlock() }",
			"func f(l: view[sync.RwLock[u64]]) { l.changed() }",
			"func f(l: view[sync.RwLock[u64]]) { l.sleep(1u32) }",
			"func f(l: view[sync.RwLock[u64]]) { unsafe { l.write_unlock() } }",
		} {
			check(t, "import \"std/sync\"\n"+body, "NAME_PRIVATE")
		}
		check(t, "import \"std/sync\"\nfunc f(c: view[sync.Channel[u64]]) { c.putt(1u64) }", "NAME_UNRESOLVED")
		check(t, "struct Channel { n: u64 }\nimpl Channel { func pop(view self) -> u64 { return self.n } }\nfunc f(c: view[Channel]) -> u64 { return c.pop() }", "")
	})
	t.Run("control transfers", func(t *testing.T) {
		for _, tc := range []struct{ name, body, code string }{
			{"break", "func f() { break }", "TYPE_MISMATCH"},
			{"continue after return", "func f() { return; continue }", "TYPE_MISMATCH"},
			{"closure boundary", "func run(f: closure()) { f() }\nfunc f() { while true { run(|| { break }) } }", "TYPE_MISMATCH"},
			{"method", "struct S { v: u64 }\nimpl S { func get(view self) -> u64 {} }", "TYPE_MISMATCH"},
			{"destructor", "struct S { v: u64 }\nimpl S { destructor(edit self) { continue } }", "TYPE_MISMATCH"},
			{"generic", "func f[T: Copy](v: T) -> T {}", "TYPE_MISMATCH"},
			{"closure return", "func run(f: closure() -> u64) {}\nfunc f() { run(|| { }) }", "TYPE_MISMATCH"},
			{"if", "func f(b: bool) -> i32 { if b { return 1 } }", "TYPE_MISMATCH"},
			{"empty for", "func f() -> i32 { for i in 0usize..1usize { return 1 } }", "TYPE_MISMATCH"},
			{"match fallthrough", "func f(b: Option[u8]) -> u8 { match b { Some(v) => return v; None => {} } }", "TYPE_MISMATCH"},
			{"nonexhaustive first", "func f(b: Option[u8]) -> u8 { match b { Some(v) => return v } }", "MATCH_NOT_EXHAUSTIVE"},
			{"loop break", "func f(b: bool) -> i32 { while true { if b { break }; return 2 } }", "TYPE_MISMATCH"},
			{"conditional loop", "func f(b: bool) -> i32 { while b { return 2 } }", "TYPE_MISMATCH"},
			{"shadow exit", "func f(exit: func(i32)) -> u8 { exit(0i32) }", "TYPE_MISMATCH"},
			{"live breaks disagree", "func f(b: bool) { var n: u64; while true { if b { break }; n = 1u64; break }; print_u64(n) }", "INIT_CONDITIONAL"},
			{"moved through break", "func f(v: own Vec[u8]) { while true { drop(v); break }; drop(v) }", "OWN_USE_AFTER_MOVE"},
			{"partial output in for", "struct P { a: u64; b: u64 }\nfunc f(p: out P) { for i in 0u64..3u64 { p.a = i; continue }; p = P { a: 1u64, b: 2u64 } }", "OWN_CONDITIONAL_MOVE"},
			{"moved in for", "func f(v: own Vec[u8]) { for i in 0u64..3u64 { drop(v) } }", "OWN_CONDITIONAL_MOVE"},
			{"moved on continue", "func f(v: own Vec[u8]) { while true { drop(v); continue } }", "OWN_CONDITIONAL_MOVE"},
			{"worker before later break", `func read(x: view[u8]) {}
func f() {
    x := 0u8
    with s := thread.scope() {
        again := true
        while true {
            if !again { break }
            j := s.spawn(read, x)
            again = false
        }
        x = 1
    }
}`, "ACC_CONFLICT"},
			{"worker joined before break", `func read(x: view[u8]) {}
func f() {
    x := 0u8
    again := true
    while true {
        if !again { break }
        with s := thread.scope() { j := s.spawn(read, x) }
        again = false
    }
    x = 1
}`, ""},
			{"unreachable break", "func f() -> i32 { while true { continue; break } }", ""},
			{"inner break", "func f() -> i32 { while (true) { while true { break } } }", ""},
			{"closure in loop", "func call(f: closure()) { f() }\nfunc f() -> i32 { while true { call(|| { while true { break } }) } }", ""},
			{"explicit trap", "func f() -> i32 { (trap()) }", ""},
			{"trap kind", "func f() -> i32 { trap_kind(overflow) }", ""},
			{"exit", "func f() -> i32 { exit(3i32) }", ""},
			{"out value", "func f(o: out u8) { while true { o = 1u8; break } }", ""},
			{"no normal exit", "func f(o: out u8) { while true { continue } }", ""},
			{"initialized on break", "func f() -> u8 { var x: u8; while true { x = 41u8; break }; return x }", ""},
		} {
			t.Run(tc.name, func(t *testing.T) { check(t, tc.body, tc.code) })
		}
	})
	t.Run("atomic order matrix", func(t *testing.T) {
		orders := []string{"relaxed", "acquire", "release", "acq_rel", "seq_cst"}
		// Orderings form a partial order. Acquire and release are
		// incomparable, and a failed exchange only performs a load.
		verify := func(t *testing.T, expr string, valid bool) {
			t.Helper()
			code := "ATOMIC_INVALID_ORDERING"
			if valid {
				code = ""
			}
			check(t, "func f(a: view[Atomic[u32]]) { "+expr+" }", code)
		}
		for _, order := range orders {
			t.Run(order, func(t *testing.T) {
				verify(t, "v := a.load("+order+")", order != "release" && order != "acq_rel")
				verify(t, "a.store(1u32, "+order+")", order != "acquire" && order != "acq_rel")
				verify(t, "fence("+order+")", order != "relaxed")
				for _, failure := range orders {
					ok := failure == "relaxed" ||
						failure == "acquire" && (order == "acquire" || order == "acq_rel" || order == "seq_cst") ||
						failure == "seq_cst" && order == "seq_cst"
					for _, method := range []string{"compare_exchange", "compare_exchange_weak"} {
						t.Run(method+"/"+failure, func(t *testing.T) {
							verify(t, fmt.Sprintf("r := a.%s(1u32, 2u32, %s, %s)", method, order, failure), ok)
						})
					}
				}
			})
		}
	})
	t.Run("returned bindings", func(t *testing.T) {
		check(t, `func f(x: view[Option[Box[u64]]]) -> view[u64] {
 match x { Some(b) => return b.get(); None => trap() }
}`, "")
		check(t, "func f(x: edit[]u64) -> edit[u64] {for y in x { return y }; trap()}", "")
	})
	t.Run("valid declaration and call restrictions", func(t *testing.T) {
		check(t, "func f(a: view[Atomic[u64]]) { x := a.compare_exchange(0u64, 1u64, acq_rel, acquire); a.store(1u64, (release)); fence(seq_cst) }", "")
		check(t, "struct S packed { a: RawPtr[Atomic[u32]]; b: Box[Atomic[u32]] }", "")
		check(t, "struct Pair { a: u32; b: RawPtr[u8] }\nextern \"C\" func func_c(v: Pair) -> Pair", "")
	})
	checkRejections := func(t *testing.T, ownership bool) {
		// Check every front-end rejection, including multi-file fixtures.
		// Resource budgets are measured later, against optimized IR.
		for _, path := range fixtures(t) {
			if filepath.Dir(path) != "negative" && filepath.Dir(path) != "adversarial" {
				continue
			}
			src, _ := loadFixture(t, path)
			h := parseHeader(t, src)
			if !h.rejectsHosted() || h.code == "BUDGET_EXCEEDED" || ownershipDiagnostic(h.code) != ownership {
				continue
			}
			name := path
			if ownership {
				name = filepath.Base(path)
			}
			t.Run(name, func(t *testing.T) {
				dir, files := selfhostFixtureFiles(t, path)
				pr := project.Load(dir, files)
				ds := pr.Diags
				if len(ds) == 0 {
					ds = checkFiles(pr.Files)
				}
				if len(ds) == 0 || string(ds[0].Code) != h.code {
					t.Fatalf("expected %s from reference, got %v", h.code, ds)
				}
				d := ds[0]
				want := fmt.Sprintf("/%s:%d:%d %s ", d.File, d.Span.Start, d.Span.End, d.Code)
				for _, mode := range [][]string{nil, {"--release"}} {
					got := run(t, dir, 1, append(mode, files...)...)
					first, _, _ := strings.Cut(got, "\n")
					if !strings.Contains(first, want) {
						t.Fatalf("want %q; got %q", want, got)
					}
					// Preserve paired checks even on a focused ownership run.
					if ownership && h.twin != "" {
						out := run(t, filepath.Dir(path), 0, append(mode, h.twin+".kern")...)
						if !strings.HasSuffix(out, " deferred=0\n") {
							t.Fatalf("incomplete type pass for %s: %s", h.twin, out)
						}
					}
				}
			})
		}
	}
	t.Run("rejection corpus", func(t *testing.T) { checkRejections(t, false) })
	t.Run("ownership corpus", func(t *testing.T) { checkRejections(t, true) })
	t.Run("standard library bodies", func(t *testing.T) {
		dir := t.TempDir()
		paths, err := filepath.Glob(filepath.Join(std, "*.kern"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("standard library inventory: %v", err)
		}
		var src strings.Builder
		src.WriteString("module library_probe\n")
		for _, path := range paths {
			name := strings.TrimSuffix(filepath.Base(path), ".kern")
			if name != "core" {
				fmt.Fprintf(&src, "import \"std/%s\"\n", name)
			}
		}
		write := func(name, body string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		write("all.kern", src.String())
		core, err := os.ReadFile(filepath.Join(std, "core.kern"))
		if err != nil {
			t.Fatal(err)
		}
		write("main.kern", "module app\nimport \"std/probe\"\n")
		// Check an unused method, a destructor and the implicit prelude.
		// Only these temporary files change, never the pinned sources.
		for _, mode := range [][]string{nil, {"--release"}} {
			out := run(t, dir, 0, append(mode, "all.kern")...)
			_, stats, ok := strings.Cut(out, "\nstd_files=")
			var files, bodies, calls, generic int
			_, err := fmt.Sscanf(stats, "%d std_bodies=%d std_calls=%d std_generic_calls=%d", &files, &bodies, &calls, &generic)
			want := standardBodyCount(t, paths, len(mode) > 0)
			if !ok || err != nil || files != len(paths) || bodies != want || calls == 0 || generic == 0 || !strings.HasSuffix(out, " deferred=0\n") {
				t.Fatalf("expected %d bodies across %d files: %s", want, len(paths), out)
			}
			t.Logf("std_files=%d std_bodies=%d std_calls=%d std_generic_calls=%d", files, bodies, calls, generic)
			for _, tc := range []struct{ file, body, code string }{
				{"core.kern", "\nfunc broken() -> bool { return 1u8 }\n", "TYPE_MISMATCH"},
				{"probe.kern", "struct S { x: u8 }\nimpl S { func unused(view self) -> bool { return self.x } }\n", "TYPE_MISMATCH"},
				{"probe.kern", "struct D nocopy { x: u8 }\nimpl D { destructor(edit self) { self.x = false } }\n", "TYPE_MISMATCH"},
				{"probe.kern", "func unused(x: own Vec[u8]) { drop(x); n := x.len() }\n", "OWN_USE_AFTER_MOVE"},
			} {
				sources := map[string]string{"core.kern": string(core), "probe.kern": "module probe\n"}
				sources[tc.file] += tc.body
				for name, body := range sources {
					write(name, body)
				}
				args := append([]string{"--std", dir}, mode...)
				got := run(t, dir, 1, append(args, "main.kern")...)
				first, _, _ := strings.Cut(got, "\n")
				if !strings.Contains(first, "/"+tc.file+":") || !strings.Contains(first, " "+tc.code+" ") {
					t.Fatalf("expected %s in %s, got %s", tc.code, tc.file, first)
				}
			}
		}
	})
	t.Run("compiler", func(t *testing.T) {
		for _, args := range [][]string{nil, {"--release"}} {
			s := run(t, "../selfhost", 0, args...)
			var signatures, calls, instances, deferred int
			lines := strings.Split(strings.TrimSpace(s), "\n")
			summary := lines[len(lines)-1]
			_, err := fmt.Sscanf(summary, "signatures=%d calls=%d generic_calls=%d deferred=%d", &signatures, &calls, &instances, &deferred)
			if err != nil || signatures == 0 || calls == 0 || instances == 0 || deferred != 0 {
				t.Fatalf("incomplete type pass: %q", summary)
			}
			t.Log(summary)
		}
	})
	t.Run("instantiation", func(t *testing.T) {
		check(t, "func f() { lib.Id[u8](1); value := lib.Id[u16](1) }", "",
			"func(u8) -> u8\n", "value : u16\n", "generic_calls=2 ")
		check(t, "func f() -> u8 { a := id(42u32); b := id[bool](true); c := lib.Id(3.0f32); return id(1) }\nfunc id[T: Copy](v: T) -> T { return v }", "",
			"id : func(T) -> T\n", "a : u32\n", "b : bool\n", "c : f32\n", "id : func(u8) -> u8\n", "generic_calls=4 ")
	})
	t.Run("nested types", func(t *testing.T) {
		check(t, "func f() -> i16 { pair := lib.Pair[i16] { Left: -32768, Right: 32767 }; x := lib.First(pair); return x }", "",
			"pair : Pair[i16]\n", "First : func(Pair[i16]) -> i16\n", "x : i16\n")
	})
	t.Run("function value", func(t *testing.T) {
		check(t, "func id[T: Copy](x: T) -> T { return x }\nfunc apply(fn: func(i8) -> i8) -> i8 { return fn(1) }\nfunc f() -> i8 { fn := id[i8]; return apply(fn) }", "", "fn : func(i8) -> i8\n")
	})
	t.Run("primitives", func(t *testing.T) {
		check(t, "func f(a: i64, b: f32) -> bool { var low: i64 = -9223372036854775808; var high: u64 = 18446744073709551615; x := a + 1; y := b * 1.5; return x >= low && y < 2.0 }", "", "x : i64\n", "y : f32\n")
	})
	t.Run("forward and nested call", func(t *testing.T) {
		check(t, "func f() -> u64 { return again(2) }\nfunc again[T: Copy](n: T) -> T { return lib.Id(n) }", "", "again : func(u64) -> u64\n")
	})
	t.Run("field and method", func(t *testing.T) {
		check(t, "struct Obj { x: u8 }\nimpl Obj { func x(view self) -> bool { return self.x != 0u8 } }\nfunc f(o: Obj) -> bool { return o.x() }", "", "x : func() -> bool\n")
	})
	t.Run("variant inference", func(t *testing.T) {
		check(t, "func f() { present := Some(5i32); var absent: Option[bool] = None }", "", "present : Option[i32]\n", "absent : Option[bool]\n")
	})
	t.Run("scoped parameters", func(t *testing.T) {
		check(t, "func pass[T: Copy](x: T) -> T { return id[T](x) }\nfunc id[T: Copy](y: T) -> T { return y }\nfunc f() { n := pass(1u8); b := pass(false) }", "", "n : u8\n", "b : bool\n")
	})
	t.Run("variant payload", func(t *testing.T) {
		check(t, "func f(o: Option[i32]) -> i32 { match o { Some(x) => return x; None => return 0i32 } }", "", "x : i32\n")
	})
	const named = "interface Named { func name(view self) -> u64 }\n"
	const read = "func read[T: Named](x: view[T]) -> u64 { return x.name() }\n"
	const holder = "struct Holder[T] { v: T }\n"
	const where = "func get(view self) -> u64 where T: Named { return self.v.name() }\n"
	t.Run("receiver and method inference", func(t *testing.T) {
		check(t, holder+`impl Holder[T] {
    func echo[U: Copy](view self, x: U) -> U { return x }
    func choose[U: Copy](x: own T, y: U) -> U { return y }
}
func f(h: view[Holder[u64]]) {
    a := h.echo(3u8)
    b := h.echo(true)
    c := Holder[u64].choose(1, 2i16)
    d := Holder.choose(false, 3u32)
}`, "", "a : u8\n", "b : bool\n", "c : i16\n", "choose : func(own u64, i16) -> i16\n", "d : u32\n", "generic_calls=4 ")
	})
	t.Run("interface dispatch and forward impl", func(t *testing.T) {
		check(t, `struct Item[T: Token] { v: T }
func before(x: view[Item[u8]]) -> bool { return equal(x.v) }
func equal[T: Token](x: view[T]) -> bool { y := T.make(); return x.same(y) }
impl Token for u8 {
    func make() -> u8 { return 1u8 }
    func same(view self, other: view[u8]) -> bool { return self == other }
}
interface Token {
    func make() -> Self
    func same(view self, other: view[Self]) -> bool
}`, "", "make : func() -> T\n", "same : func(view[T]) -> bool\n", "equal : func(view[u8]) -> bool\n")
	})
	t.Run("generic interface method", func(t *testing.T) {
		check(t, `interface Echo { func echo[A: Copy](view self, x: A) -> A }
impl Echo for u8 { func echo[B: Copy](view self, x: B) -> B { return x } }
func call[T: Echo](v: view[T]) -> bool { return v.echo(true) }
func f() -> bool { x := 1u8; return call(x) }`, "", "echo : func(bool) -> bool\n")
	})
	t.Run("parameterized interface", func(t *testing.T) {
		check(t, holder+`interface Value[A] { func value(view self) -> A }
impl Value[T] for Holder[T] { func value(view self) -> T { return copy(self.v) } }
func f(x: view[Holder[u32]]) -> u32 { return x.value() }`, "", "value : func() -> u32\n")
	})
	t.Run("imported constraint", func(t *testing.T) {
		check(t, `impl lib.Named for u8 { func name(view self) -> u64 { return u64(self) } }
func f[T: lib.Named](x: view[T]) -> u64 { return lib.Read(x) + x.name() }
func call() -> u64 { x := 1u8; return f(x) }`, "", "name : func() -> u64\n")
	})
	t.Run("where forwarding", func(t *testing.T) {
		check(t, named+holder+read+`impl Named for u8 { func name(view self) -> u64 { return u64(self) } }
impl Holder[T] { func get(view self) -> u64 where T: Named { return read(self.v) } }
func f[T](x: view[Holder[T]]) -> u64 where T: Named { return x.get() }
func call(x: view[Holder[u8]]) -> u64 { return f(x) }`, "", "get : func() -> u64\n")
	})
	checkCorpus := func(t *testing.T, runtime bool) {
		// Use the execution harness's inventory, including its multi-file
		// projects. Imported modules are loaded relative to each project.
		count := 0
		for _, path := range fixtures(t) {
			dir := filepath.Dir(path)
			if runtime != (dir == "run") {
				continue
			}
			name := filepath.Base(path)
			if !runtime {
				// Examples have their own manifest checks.
				if strings.HasPrefix(dir, "..") {
					continue
				}
				src, _ := loadFixture(t, path)
				if parseHeader(t, src).rejectsHosted() {
					continue
				}
				name = path
			}
			count++
			t.Run(name, func(t *testing.T) {
				dir, files := selfhostFixtureFiles(t, path)
				for _, mode := range [][]string{nil, {"--release"}} {
					args := append(mode, files...)
					out := run(t, dir, 0, args...)
					if !strings.HasSuffix(out, " deferred=0\n") {
						trace := run(t, dir, 0, append([]string{"--show-types"}, args...)...)
						for _, line := range strings.Split(trace, "\n") {
							if strings.HasSuffix(line, " deferred") {
								t.Log(line)
							}
						}
						t.Fatalf("incomplete type pass %v: %s", mode, out)
					}
				}
			})
		}
		if count == 0 {
			t.Fatal("no fixtures found")
		}
		t.Logf("%d fixtures checked in both prelude modes", count)
	}
	t.Run("runtime corpus", func(t *testing.T) { checkCorpus(t, true) })
	t.Run("acceptance corpus", func(t *testing.T) { checkCorpus(t, false) })
	const variants = "union A[T] { Missing; Found(T) }\nunion B { Missing; Found(bool) }\n"
	t.Run("variant by expected type", func(t *testing.T) {
		check(t, variants+`func read(x: A[u8]) {}
func f() -> Result[B, A[u8]] {
    var a: A[u8] = Missing
    a = Found(42)
    read(Missing)
    var b: B = Missing
    b = Found(true)
    return Err(Found(1))
}`, "", "Missing : A[u8]\n", "Found : func(u8) -> A[u8]\n", "Missing : B\n", "Found : func(bool) -> B\n")
	})
	t.Run("variant with prelude names", func(t *testing.T) {
		check(t, `union Shape { Box(u8); None; Some(bool) }
func f(p: view[Box[u8]]) -> Shape {
    var a: Option[u8] = Some(3)
    var b: Shape = Some(false)
    a = None
    b = None
    return Box(1)
}`, "", "Box : func(u8) -> Shape\n", "Some : func(u8) -> Option[u8]\n", "None : Option[u8]\n", "None : Shape\n", "p : Box[u8]\n")
	})
	t.Run("variant shadowed by local", func(t *testing.T) {
		check(t, variants+"func f(Missing: i16, Found: func(u8) -> bool) { x := Missing; y := Found(0) }", "", "x : i16\n", "y : bool\n")
	})
	t.Run("SIMD lane results", func(t *testing.T) {
		check(t, `func f(a: view[[8]u16], b: [16]f64) {
    i := simd_reduce_add([100i8, 100i8])
    x := simd_reduce_add(simd_add([1.0f32, 2.0f32, 3.0f32, 4.0f32], [1.0f32, 2.0f32, 3.0f32, 4.0f32]))
    y := simd_reduce_add(a)
    z := simd_reduce_add(b)
}`, "", "simd_reduce_add : func([2]i8) -> i8\n", "i : i8\n", "x : f32\n", "y : u16\n", "z : f64\n")
	})
	t.Run("SIMD builtin shadowing", func(t *testing.T) {
		check(t, "func simd_reduce_add(x: bool) -> bool { return x }\nfunc f() { b := simd_reduce_add(true) }", "", "b : bool\n")
		check(t, "func f(simd_reduce_add: func(u8) -> bool) { b := simd_reduce_add(1) }", "", "b : bool\n")
	})
	t.Run("qualified variants", func(t *testing.T) {
		check(t, "func f() { a := Option.Some(3u32); b := Option[bool].None; var c: Option[u64] = Option.None }", "", "a : Option[u32]\n", "b : Option[bool]\n", "c : Option[u64]\n")
	})
	t.Run("inferred owner where", func(t *testing.T) {
		check(t, named+holder+`impl Named for u8 { func name(view self) -> u64 { return u64(self) } }
impl Holder[T] { func get(x: view[T]) -> u64 where T: Named { return x.name() } }
func f(x: u8) -> u64 { return Holder.get(x) }`, "", "get : func(view[u8]) -> u64\n")
	})
	const apply = "func apply(f: closure(u8) -> u8, x: u8) -> u8 { return f(x) }\n"
	const runClosure = "func run(f: closure()) { f() }\n"
	const job = "func job(x: u8) -> u32 { return u32(x) }\n"
	t.Run("nested closure types", func(t *testing.T) {
		check(t, apply+`func f(k: u8) -> u8 {
    return apply(|x: u8| { return apply(|y| x + y + k, 1) }, 2)
}`, "", "x : u8\n", "y : u8\n", " : closure(u8) -> u8\n")
	})
	t.Run("closure after generic argument", func(t *testing.T) {
		check(t, `func apply[T: Copy](x: T, f: closure(T) -> T) -> T { return f(x) }
func f() { n := apply(3u64, |a| a + 1); b := apply(true, |a| !a) }`, "",
			"a : u64\n", "a : bool\n", "n : u64\n", "b : bool\n")
	})
	t.Run("mutable closure local", func(t *testing.T) {
		check(t, runClosure+`func f() { run(|| { v := Box[u64].new(1u64); drop(v) }) }`, "", "v : Box[u64]\n")
	})
	t.Run("closure capture state", func(t *testing.T) {
		const prefix = runClosure + `struct P { a: u8; b: u8 }
func alias(x: edit[u8]) -> edit[u8] { return x }
func store(x: edit[u8], fn: closure()) { fn() }
func send(x: u8, fn: closure()) { fn() }
func fill(x: out u8) { x = 1 }
`
		for _, tc := range []struct{ name, code, body string }{
			{"first write", "INIT_UNINITIALIZED_READ", "func f() { var x: u8; run(|| { x = 1 }) }"},
			{"unreachable use", "INIT_UNINITIALIZED_READ", "func f() { var x: u8; run(|| { return; y := x }) }"},
			{"out first write", "INIT_UNINITIALIZED_READ", "func f(x: out u8) { run(|| { x = 1 }); x = 2 }"},
			{"partial record", "INIT_UNINITIALIZED_READ", "func f(p: out P) { p.a = 1; run(|| { y := p.a }); p.b = 2 }"},
			{"moved on live path", "OWN_USE_AFTER_MOVE", "func f(c: bool) { x := 1u8; if c { drop(x) } else { return }; run(|| { x = 2 }) }"},
			{"moved before break", "OWN_USE_AFTER_MOVE", "func f() { x := 1u8; while true { drop(x); break }; run(|| { x = 2 }) }"},
			{"prior argument", "OWN_USE_AFTER_MOVE", "func f() { x := 1u8; send(move x, || { x = 1 }) }"},
			{"nested owner", "OWN_USE_AFTER_MOVE", "func f() { v := Vec[u8].new(); drop(v); run(|| { run(|| { v = Vec[u8].new() }) }) }"},
			{"captured out call", "ACC_CONFLICT", "func f() { x := 1u8; run(|| { fill(out x) }) }"},
			{"frozen parent", "ACC_CONFLICT", "func f(p: own P) { with a := alias(p.a) { run(|| { y := p.b }) } }"},
			{"destructor argument", "ACC_CONFLICT", "impl P { destructor(edit self) { store(self.a, || { self.b = 2 }) } }"},
			{"destructor freeze", "ACC_CONFLICT", "impl P { destructor(edit self) { with x := alias(self.a) { run(|| { self.b = 2 }) } } }"},
			{"destructor edit", "", "impl P { destructor(edit self) { run(|| { self.a = 2 }) } }"},
			{"initialized on live path", "", "func f(c: bool) { var x: u8; if c { x = 1 } else { return }; run(|| { x = 2 }) }"},
			{"restored owner", "", "func f() { v := Vec[u8].new(); drop(v); v = Vec[u8].new(); run(|| { v.push(1u8) }) }"},
			{"local out", "", "func f() { run(|| { var x: u8; fill(out x); run(|| { x = 2 }) }) }"},
			{"shadowed local", "", "func f() { var x: u8; run(|| { x := 1u8; run(|| { x = 2 }) }) }"},
			{"bound alias", "", "func f(p: own P) { with a := alias(p.a) { run(|| { a = 2 }) } }"},
		} {
			t.Run(tc.name, func(t *testing.T) { check(t, prefix+tc.body, tc.code) })
		}
	})
	t.Run("spawn inferred result", func(t *testing.T) {
		check(t, job+`func f() -> Result[u32, SpawnErr] {
    started := thread.spawn(job, 1)
    h := started?
    x := h.join()
    return Ok(x)
}`, "", "started : Result[Thread[u32], SpawnErr]\n", "h : Thread[u32]\n", "x : u32\n")
	})
	t.Run("scoped parent access", func(t *testing.T) {
		const workers = "func write(x: edit[u8]) { x = 1 }\nfunc read(x: view[u8]) -> u8 { return x }\n"
		for _, tc := range []struct{ name, code, body string }{
			{"parent read", "ACC_CONFLICT", "j := s.spawn(write, x)?; n := x"},
			{"parent store", "ACC_CONFLICT", "j := s.spawn(read, x)?; x = 9"},
			{"parent edit argument", "ACC_CONFLICT", "j := s.spawn(read, x)?; write(x)"},
			{"parent view argument", "ACC_CONFLICT", "j := s.spawn(write, x)?; y := read(x)"},
			{"later spawn argument", "ACC_CONFLICT", "j := s.spawn(both, x, x)?"},
			{"after get", "ACC_CONFLICT", "j := s.spawn(write, x)?; j.get(); x = 2"},
			{"after drop in branch", "ACC_CONFLICT", "if c { j := s.spawn(write, x)?; drop(j) }; x = 42"},
			{"after loop", "ACC_CONFLICT", "while c { j := s.spawn(read, x)?; break }; x = 42"},
			{"parent move", "OWN_USE_AFTER_MOVE", "j := s.spawn(read, x)?; y := move x"},
			{"parent drop", "OWN_USE_AFTER_MOVE", "j := s.spawn(read, x)?; drop(x)"},
			{"nested scope conflict", "ACC_CONFLICT", "j := s.spawn(write, x)?; with t := thread.scope() { k := t.spawn(read, x)? }"},
			{"outer loan survives inner", "ACC_CONFLICT", "with t := thread.scope() { k := s.spawn(write, x)? }; n := x"},
			{"inner loan ends", "", "with t := thread.scope() { k := t.spawn(write, x)? }; x = 2"},
			{"shared views", "", "j := s.spawn(read, x)?; n := x; y := read(x); k := s.spawn(read, x)?"},
			{"shadow", "", "j := s.spawn(write, x)?; if c { x := 1u8; x = 3 }"},
			{"disjoint parent fields", "", "j := s.spawn(write, p.a)?; p.b = 2; n := p.b"},
			{"whole struct", "ACC_CONFLICT", "j := s.spawn(write, p.a)?; n := p"},
			{"same field", "ACC_CONFLICT", "j := s.spawn(write, p.a)?; p.a = 2"},
			{"disjoint parent index", "", "j := s.spawn(write, a[0usize])?; a[1usize] = 2"},
			{"dynamic parent index", "ACC_CONFLICT", "j := s.spawn(write, a[0usize])?; a[i] = 2"},
			{"worker shared slices", "", "j := s.spawn(scan, a[0usize:2usize])?; k := s.spawn(scan, a[1usize:2usize])?; n := a[0usize]"},
			{"worker slice disjoint write", "", "j := s.spawn(scan, a[0usize:1usize])?; a[1usize] = 2"},
			{"worker slice write after drop", "ACC_CONFLICT", "j := s.spawn(scan, a[0usize:1usize])?; drop(j); a[0usize] = 2"},
			{"worker slice dynamic write", "ACC_CONFLICT", "j := s.spawn(scan, a[0usize:1usize])?; a[i] = 2"},
			{"worker slice edit accessor", "ACC_CONFLICT", "j := s.spawn(scan, all(a)[0usize:1usize])?"},
			{"worker slice inner array", "ACC_LIVE_ACROSS_SPAWN", "b := zero[[2]u8](); j := s.spawn(scan, b[0usize:1usize])?"},
			{"grouped shared slice", "", "j := s.spawn(scan, (a[0usize:1usize]))?"},
			{"shared array worker", "", "j := s.spawn(scan, a)?; scan(a[0usize:1usize])"},
			{"disjoint parent slice", "", "j := s.spawn(write, a[0usize])?; scan(a[1usize:2usize])"},
			{"overlapping parent slice", "ACC_CONFLICT", "j := s.spawn(write, a[0usize])?; scan(a[0usize:2usize])"},
			{"inner guarded storage", "ACC_LIVE_ACROSS_SPAWN", "with g := m.lock() { j := s.spawn(write, g)? }"},
			{"inner guard via helper", "ACC_LIVE_ACROSS_SPAWN", "with g := m.lock() { with v := project(g) { j := s.spawn(read, v)? } }"},
			{"inner owned storage", "ACC_LIVE_ACROSS_SPAWN", "with b := Box[u8].new(1u8) { j := s.spawn(read, b.get())? }"},
			{"inner iteration variable", "ACC_LIVE_ACROSS_SPAWN", "for v in a { j := s.spawn(read, v)? }"},
			{"inner match copy", "ACC_LIVE_ACROSS_SPAWN", "match opt { Some(v) => { j := s.spawn(read, v)? }; None => {} }"},
			{"parent replace", "ACC_CONFLICT", "j := s.spawn(read, x)?; y := replace(x, 1u8)"},
			{"parent method", "ACC_CONFLICT", "j := s.spawn(inspect, v)?; v.push(1u8)"},
			{"parent read method", "", "j := s.spawn(inspect, v)?; n := v.len()"},
			{"parent read before spawn", "", "x = read(x); j := s.spawn(write, x)?"},
			{"parent closure", "ACC_CONFLICT", "j := s.spawn(write, x)?; run(|| { n := x })"},
			{"lock in parent", "", "j := s.spawn(observe, m)?; with g := m.lock() { g = 1 }"},
			{"lock in callback", "", "j := s.spawn(observe, m)?; run(|| { with g := m.lock() { g = 1 } })"},
			{"guard freezes mutex locally", "ACC_CONFLICT", "j := s.spawn(observe, m)?; with g := m.lock() { observe(m) }"},
			{"outer projected storage", "", "with v := project(x) { j := s.spawn(read, v)? }"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				check(t, workers+`struct P { a: u8; b: u8 }
func both(x: edit[u8], n: u8) { x = n }
func scan(xs: view[]u8) {}
func all(xs: edit[]u8) -> edit[]u8 { return xs }
func inspect(xs: view[Vec[u8]]) {}
func observe(m: view[Mutex[u8]]) {}
func run(fn: closure()) { fn() }
func project(x: view[u8]) -> view[u8] { return x }
func f(c: bool, i: usize, m: view[Mutex[u8]], opt: Option[u8]) -> Result[(), SpawnErr] {
    x := 0u8
    p := P { a: 0, b: 0 }
    a := zero[[2]u8]()
    v := Vec[u8].new()
    with s := thread.scope() { `+tc.body+` }
    return Ok(())
}`, tc.code)
			})
		}
		t.Run("outer guard and parent after join", func(t *testing.T) {
			check(t, workers+"func f(m: view[Mutex[u8]]) { with g := m.lock() { with s := thread.scope() { j := s.spawn(write, g) }; g = 2 } }", "")
		})
		t.Run("worker borrows guard contents", func(t *testing.T) {
			check(t, workers+"func f(m: view[Mutex[u8]]) { with g := m.lock() { with s := thread.scope() { j := s.spawn(read, g); g = 2 } } }", "ACC_CONFLICT")
		})
		t.Run("worker borrows mutex exclusively", func(t *testing.T) {
			check(t, "func use(m: edit[Mutex[u8]]) {}\nfunc f(m: edit[Mutex[u8]]) { with s := thread.scope() { j := s.spawn(use, m); with g := m.lock() { g = 2 } } }", "ACC_CONFLICT")
		})
	})
	// The seed currently misses cross-iteration conflicts and borrows
	// through aliases after the binding ends. Test the lexical lifetime
	// directly, with an accepting counterpart for each failure.
	t.Run("scoped worker lifetime", func(t *testing.T) {
		const prefix = `module app
func write(x: edit[u8]) { x = 1 }
func read(x: view[u8]) {}
func project(x: edit[u8]) -> edit[u8] { return x }
func alias(s: edit[Scope]) -> edit[Scope] { return s }
func scan(bytes: view[]u8) {}
func twice(fn: closure()) { fn(); fn() }
func attempt(fn: closure() -> Result[(), SpawnErr]) { r := fn() }
func step() -> Result[(), SpawnErr] { return Ok(()) }
func fill(x: out u8) { x = 1 }
func f(c: bool, p: edit[Pool[u8]], i: PoolId[u8], k: PoolId[u8]) {
    x := 0u8
    with s := thread.scope() {
        `
		const suffix = "\n    }\n    x = 2\n}\n"
		// Check both implementations against the expected rule. Using
		// either as the oracle alone used to miss the alias and loop cases.
		reference := func(t *testing.T, body, want string) {
			t.Helper()
			for _, opt := range []string{"debug", "release"} {
				ds := checkFilesAt([]*source.File{{Name: "main.kern", Bytes: []byte(prefix + body + suffix)}}, "hosted", opt)
				if want == "" && len(ds) == 0 || len(ds) == 1 && string(ds[0].Code) == want {
					continue
				}
				t.Fatalf("Go checker (%s) on %s: want %q, got %s", opt, body, want, render(ds))
			}
		}
		for _, body := range []string{
			"var y: u8; j := s.spawn(fill, out y)",
			"t := thread.scope(); j := t.spawn(write, x)",
			"y := 1u8; with t := alias(s) { j := t.spawn(write, y) }",
			"t := thread.scope(); with u := alias(t) { j := u.spawn(read, x) }",
			"j := s.spawn(read, Box[u8].new(42u8).get())",
		} {
			reference(t, body, "ACC_LIVE_ACROSS_SPAWN")
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.kern"), []byte(prefix+body+suffix), 0600); err != nil {
				t.Fatal(err)
			}
			for _, mode := range [][]string{nil, {"--release"}} {
				if out := run(t, dir, 1, append(mode, "main.kern")...); !strings.Contains(out, " ACC_LIVE_ACROSS_SPAWN ") {
					t.Fatalf("unexpected result for %s: %s", body, out)
				}
			}
		}
		for _, tc := range []struct{ name, bad, good string }{
			{"split storage", "with a, b := p.get2(i, k) { j := s.spawn(write, a) }; p.free(i)", "with a, b := p.get2(i, k) { j := s.spawn(write, a); b = 2 }"},
			{"alias", "with v := project(x) { j := s.spawn(write, v) }; x = 2", "with v := project(x) { j := s.spawn(write, v) }"},
			{"scope alias", "with t := alias(s) { j := t.spawn(write, x) }; x = 2", "with t := alias(s) { j := t.spawn(read, x) }; n := x"},
			{"nested aliases", "with t := alias(s) { with u := alias(t) { j := u.spawn(read, x) } }; x = 1", "with t := thread.scope() { with u := alias(t) { j := u.spawn(write, x) } }; x = 1"},
			{"callback restart", "twice(|| { j := s.spawn(write, x) })", "twice(|| { j := s.spawn(read, x) }); n := x"},
			{"callback read", "twice(|| { x = 1; j := s.spawn(read, x) })", "twice(|| { x = 1; with t := thread.scope() { j := t.spawn(read, x) } })"},
			{"callback return", "twice(|| { if c { j := s.spawn(read, x); return } }); x = 2", "twice(|| { if c { with t := thread.scope() { j := t.spawn(write, x); return } } }); x = 2"},
			{"callback propagate", "attempt(|| { if c { j := s.spawn(read, x); step()?; trap() }; return Ok(()) }); x = 2", "attempt(|| { if c { with t := thread.scope() { j := t.spawn(read, x); step()? } }; return Ok(()) }); x = 2"},
			{"nested callbacks", "twice(|| { twice(|| { if c { j := s.spawn(read, x); return } }) }); x = 2", "twice(|| { with t := thread.scope() { twice(|| { j := t.spawn(read, x) }) } }); x = 2"},
			{"repeat edit", "while c { j := s.spawn(write, x) }", "while c { j := s.spawn(write, x); break }"},
			{"continue", "while c { j := s.spawn(write, x); continue }", "while c { with t := thread.scope() { j := t.spawn(write, x); continue } }"},
			{"next iteration writes", "while c { x = 1; j := s.spawn(read, x) }", "while c { n := x; j := s.spawn(read, x) }"},
			{"branch", "if c { j := s.spawn(write, x) }; x = 1", "if c { j := s.spawn(write, x); return }; x = 1"},
			{"exclusive arms", "if c { j := s.spawn(write, x) } else { x = 1 }; x = 2", "if c { j := s.spawn(write, x) } else { x = 1 }"},
			{"alias break", "while c { with v := project(x) { j := s.spawn(write, v); break } }; x = 1", "while c { with v := project(x) { j := s.spawn(write, v); break } }"},
			{"carried break", "while true { if c { break }; j := s.spawn(read, x) }; x = 1", "while true { if c { break }; j := s.spawn(read, x) }; n := x"},
			{"condition", "while x == 1u8 { j := s.spawn(write, x) }", "while x == 1u8 { j := s.spawn(write, x); break }"},
			{"grouped receiver", "j := (s).spawn(write, x); x = 2", "j := (s).spawn(read, x); n := x"},
			{"frozen receiver", "with t := alias(s) { j := s.spawn(read, x) }", "with t := alias(s) { j := t.spawn(read, x) }"},
			{"edit projection", "j := s.spawn(write, project(x))", "with v := project(x) { j := s.spawn(write, v) }"},
			{"static storage", "j := s.spawn(read, project(x))", `j := s.spawn(scan, (("static")))`},
			{"break", "while c { j := s.spawn(write, x); break }; x = 1", "while c { with t := thread.scope() { j := t.spawn(write, x); break } }; x = 1"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				reference(t, tc.good, "")
				reference(t, tc.bad, "ACC_CONFLICT")
				for status, body := range []string{tc.good, tc.bad} {
					if err := os.WriteFile(filepath.Join(dir, "main.kern"), []byte(prefix+body+suffix), 0600); err != nil {
						t.Fatal(err)
					}
					for _, mode := range [][]string{nil, {"--release"}} {
						out := run(t, dir, status, append(mode, "main.kern")...)
						if status == 0 && !strings.HasSuffix(out, " deferred=0\n") || status == 1 && !strings.Contains(out, " ACC_CONFLICT ") {
							t.Fatalf("unexpected result for %s: %s", body, out)
						}
					}
				}
			})
		}
	})
	t.Run("scoped lock guard reborrows", func(t *testing.T) {
		checkCase := func(t *testing.T, header, body, want string) {
			t.Helper()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.kern"), []byte(header+body+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			pr := project.Load(dir, []string{"main.kern"})
			if len(pr.Diags) != 0 {
				t.Fatal(pr.Diags)
			}
			ds := checkFiles(pr.Files)
			if (want == "" && len(ds) != 0) || (want != "" && (len(ds) == 0 || string(ds[0].Code) != want)) {
				t.Fatalf("reference expected %q, got %v", want, ds)
			}
			status := 0
			if want != "" {
				status = 1
			}
			out := run(t, dir, status, "main.kern")
			if want == "" {
				if !strings.HasSuffix(out, " deferred=0\n") {
					t.Fatalf("unexpected output: %s", out)
				}
			} else if !strings.Contains(out, " "+want+" ") {
				t.Fatalf("expected %s, got: %s", want, out)
			}
		}
		for _, tc := range []struct{ name, arg, want string }{
			{"custom lock", "share, c", ""},
			{"custom lock field", "peek, c.n", "ACC_CONFLICT"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				checkCase(t, "", fmt.Sprintf(`module t
struct Cell nocopy { n: u64; data: RawPtr[u64] }
unsafe assert Interior for Cell
unsafe assert Share for Cell
impl Cell {
    contract { invariant "the edit is exclusive until unpin" }
    func pin(view self) -> edit[u64] release unpin { unsafe { return ptr_edit(self.data) } }
    func unpin(view self) {}
}
func bump(v: edit[u64]) { v = v + 1u64 }
func share(c: view[Cell]) -> u64 { return 0u64 }
func peek(n: view[u64]) -> u64 { return n }
func run(c: view[Cell]) -> Result[u64, SpawnErr] {
    with s := thread.scope() {
        j := s.spawn(%s)?
        with g := c.pin() { bump(g) }
        return Ok(j.get())
    }
}
`, tc.arg), tc.want)
			})
		}
		for _, kind := range []struct{ name, ty, acquire string }{
			{"mutex", "Mutex[Pair]", "lock"},
			{"rwlock", "sync.RwLock[Pair]", "write"},
		} {
			t.Run(kind.name, func(t *testing.T) {
				header := fmt.Sprintf(`module app
import "std/sync"
struct Pair { n: u64; items: [2]u64 }
struct Holder nocopy { m: %s; spare: u64 }
struct Gate { v: u64 }
impl Gate {
    func enter(edit self) -> edit[u64] release leave { return self.v }
    func leave(edit self) {}
}
func bump(v: edit[u64]) { v = v + 1u64 }
func bumpPair(v: edit[Pair]) { bump(v.n) }
func readPair(v: view[Pair]) -> u64 { return v.n }
func first(v: edit[Pair]) -> edit[u64] { return v.n }
func bothPair(a: edit[Pair], b: edit[Pair]) {}
func add(m: view[%s]) -> u64 { with g := m.%s() { bumpPair(g) }; return 0u64 }
func addHeld(h: view[Holder]) -> u64 { return add(h.m) }
func editHeld(h: edit[Holder]) -> u64 { return add(h.m) }
func addFirst(v: view[Vec[%s]]) -> u64 { return add(v.get(0usize)) }
func obsGate(g: view[Gate]) -> u64 { return g.v }
func apply(f: closure()) { f() }
`, kind.ty, kind.ty, kind.acquire, kind.ty)
				wrap := func(body string) string {
					return fmt.Sprintf(`func f(h: edit[Holder], v: edit[Vec[%s]], gate: edit[Gate], cv: view[Condvar], c: bool) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        %s
    }
    return Ok(())
}`, kind.ty, strings.ReplaceAll(body, "ACQ", kind.acquire))
				}
				for _, tc := range []struct{ name, body, want string }{
					{"store", "j := s.spawn(add, h.m)?; with g := h.m.ACQ() { g.n = g.n + 1u64 }", ""},
					{"reborrow", "j := s.spawn(add, h.m)?; with g := h.m.ACQ() { bumpPair(g); bump(g.n) }", ""},
					{"closure inside guard", "j := s.spawn(add, h.m)?; with g := h.m.ACQ() { apply(|| { bump(g.n) }) }", ""},
					{"closure acquires guard", "j := s.spawn(add, h.m)?; apply(|| { with g := h.m.ACQ() { bumpPair(g) } })", ""},
					{"loop inside guard", "j := s.spawn(add, h.m)?; with g := h.m.ACQ() { for x in g.items { bump(x) }; bump(g.n) }", ""},
					{"containing struct", "j := s.spawn(addHeld, h)?; with g := h.m.ACQ() { bumpPair(g) }", ""},
					{"container element", "j := s.spawn(addFirst, v)?; with g := v.get(0usize).ACQ() { bumpPair(g) }", ""},
					{"projected element", "j := s.spawn(add, v.get(0usize))?; with g := v.get(0usize).ACQ() { bumpPair(g) }", ""},
					{"direct argument", "j := s.spawn(add, h.m)?; bumpPair(h.m.ACQ())", ""},
					{"derived binding", "j := s.spawn(add, h.m)?; with n := first(h.m.ACQ()) { bump(n) }", ""},
					{"derived argument", "j := s.spawn(add, h.m)?; bump(first(h.m.ACQ()))", ""},
					{"field target", "j := s.spawn(add, h.m)?; h.m.ACQ().n = 5u64; with g := h.m.ACQ() { g.n = 7u64 }", ""},
					{"exchange", "j := s.spawn(add, h.m)?; old := replace(h.m.ACQ().n, 5u64)", ""},
					{"loop over guard", "j := s.spawn(add, h.m)?; for x in h.m.ACQ().items[0usize:2usize] { bump(x) }", ""},
					{"cross iteration loop", "while c { with g := h.m.ACQ() { bumpPair(g) }; j := s.spawn(add, h.m)? }", ""},
					{"exclusive worker rejects guard", "j := s.spawn(editHeld, h)?; with g := h.m.ACQ() { bumpPair(g) }", "ACC_CONFLICT"},
					{"exclusive worker rejects derived", "j := s.spawn(editHeld, h)?; bump(first(h.m.ACQ()))", "ACC_CONFLICT"},
					{"exclusive worker rejects exchange", "j := s.spawn(editHeld, h)?; old := replace(h.m.ACQ().n, 5u64)", "ACC_CONFLICT"},
					{"exclusive worker rejects loop over guard", "j := s.spawn(editHeld, h)?; for x in h.m.ACQ().items[0usize:2usize] { bump(x) }", "ACC_CONFLICT"},
					{"sibling field still conflicts", "j := s.spawn(addHeld, h)?; with g := h.m.ACQ() { h.spare = 1u64 }", "ACC_CONFLICT"},
					{"edit container projection conflicts", "j := s.spawn(addFirst, v)?; with g := v.at(0usize).ACQ() { bumpPair(g) }", "ACC_CONFLICT"},
					{"local freeze on lock", "j := s.spawn(add, h.m)?; with g := h.m.ACQ() { n := add(h.m) }", "ACC_CONFLICT"},
					{"local freeze on derived", "j := s.spawn(add, h.m)?; with n := first(h.m.ACQ()) { x := add(h.m) }", "ACC_CONFLICT"},
					{"double guard argument", "j := s.spawn(add, h.m)?; bothPair(h.m.ACQ(), h.m.ACQ())", "ACC_CONFLICT"},
					{"inner worker conflicts with guard edit", "with g := h.m.ACQ() { with t := thread.scope() { k := t.spawn(readPair, g)?; bumpPair(g) } }", "ACC_CONFLICT"},
					{"guard cannot escape to outer scope", "with g := h.m.ACQ() { j := s.spawn(bumpPair, g)? }", "ACC_LIVE_ACROSS_SPAWN"},
					{"derived guard cannot escape to outer scope", "with n := first(h.m.ACQ()) { j := s.spawn(bump, n)? }", "ACC_LIVE_ACROSS_SPAWN"},
					{"condvar rejects derived guard", "with n := first(h.m.ACQ()) { cv.wait(n) }", "CONDVAR_NOT_GUARD"},
					{"non-interior edit release conflicts", "j := s.spawn(obsGate, gate)?; with x := gate.enter() { bump(x) }", "ACC_CONFLICT"},
				} {
					t.Run(tc.name, func(t *testing.T) {
						checkCase(t, header, wrap(tc.body), tc.want)
					})
				}
				t.Run("release escape", func(t *testing.T) {
					checkCase(t, header, fmt.Sprintf("func esc(m: view[%s]) -> edit[u64] { with n := first(m.%s()) { return n } }", kind.ty, kind.acquire), "ACC_RELEASE_ESCAPE")
				})
				if kind.name == "rwlock" {
					t.Run("read guard with view worker", func(t *testing.T) {
						checkCase(t, header, wrap("j := s.spawn(add, h.m)?; with r := h.m.read() { n := readPair(r) }"), "")
					})
					t.Run("read guard freezes locally", func(t *testing.T) {
						checkCase(t, header, wrap("j := s.spawn(add, h.m)?; with r := h.m.read() { n := add(h.m) }"), "ACC_CONFLICT")
					})
					t.Run("read guard conflicts with edit worker", func(t *testing.T) {
						checkCase(t, header, wrap("j := s.spawn(editHeld, h)?; with r := h.m.read() { n := readPair(r) }"), "ACC_CONFLICT")
					})
					t.Run("condvar rejects rwlock write guard", func(t *testing.T) {
						checkCase(t, header, wrap("with g := h.m.write() { cv.wait(g) }"), "CONDVAR_NOT_GUARD")
					})
				}
			})
		}
	})
	t.Run("scoped view", func(t *testing.T) {
		check(t, `func get(x: view[u8]) -> bool { return x != 0u8 }
func f(x: u8) -> Result[bool, SpawnErr] {
    with s := thread.scope() {
        started := s.spawn(get, x)
        h := started?
        y := h.get()
        return Ok(y)
    }
}`, "", "started : Result[Join[bool], SpawnErr]\n", "h : Join[bool]\n", "y : bool\n")
	})
	t.Run("ordinary spawn name", func(t *testing.T) {
		check(t, `struct Runner { x: bool }
impl Runner { func spawn(view self) -> bool { return self.x } }
func f(r: Runner) { x := r.spawn() }`, "", "spawn : func() -> bool\n")
	})
	t.Run("forward marker assertion", func(t *testing.T) {
		check(t, `struct Safe[T: Send] { x: T }
func f(v: view[Safe[Token]]) {}
struct Token { p: RawPtr[u8] }
unsafe assert Send for Token`, "", "v : Safe[Token]\n")
	})
	t.Run("scoped permissions expire", func(t *testing.T) {
		check(t, `func write(x: edit[u8]) { x = 0u8 }
func f() {
    items := zero[[2]u8]()
    with s := thread.scope() { j := s.spawn(write, items[0usize]); k := s.spawn(write, items[1usize]) }
    with s := thread.scope() { after := s.spawn(write, items[0usize]) }
}`, "", "after : Result[Join[()], SpawnErr]\n")
	})
	t.Run("scoped fields and conditional markers", func(t *testing.T) {
		for _, name := range strings.Fields("nested_generic_not_send sync_channel_not_send live_across_spawn assert_where_send assert_where_share closure_spawn closure_bind closure_drop closure_move closure_return closure_conflict vecin_send") {
			t.Run(name, func(t *testing.T) {
				out := run(t, "negative", 0, name+"_ok.kern")
				if !strings.HasSuffix(out, " deferred=0\n") {
					t.Fatalf("incomplete type pass: %s", out)
				}
			})
		}
	})
	const capTypes = `interface Meter { func read(view self) -> u64; func set(edit self, v: u64) }
struct Gauge { v: u64 }
impl Meter for Gauge {
    func read(view self) -> u64 { return self.v }
    func set(edit self, v: u64) { self.v = v }
}
capability meter: Meter
capability writable: edit Meter
func get() -> u64 needs { meter } { return meter.read() }
func set(v: u64) needs { writable } { writable.set(v) }
`
	t.Run("capability projected owner replacement", func(t *testing.T) {
		check(t, capTypes+`func f() {
    box := Box[Gauge].new(Gauge { v: 1u64 })
    provide { meter = box.get() } {
        box = Box[Gauge].new(Gauge { v: 2u64 })
        print_u64(get())
    }
}`, "ACC_CONFLICT")
	})
	t.Run("capability moved provider", func(t *testing.T) {
		for _, read := range []string{"get()", "meter.read()"} {
			check(t, strings.Replace(capTypes, "struct Gauge", "struct Gauge nocopy", 1)+`
func consume(g: own Gauge) {}
func f() {
    g := Gauge { v: 1u64 }
    provide { meter = g } { consume(g); print_u64(`+read+`) }
}`, "OWN_USE_AFTER_MOVE")
		}
	})
	t.Run("scoped shared capability", func(t *testing.T) {
		check(t, capTypes+"func inspect(g: view[Gauge]) {}\nfunc f(g: edit[Gauge]) { provide { meter = g } { with s := thread.scope() { j := s.spawn(inspect, g); n := get() } } }", "")
	})
	t.Run("transitive capabilities", func(t *testing.T) {
		check(t, capTypes+`func through[T: Copy](x: T) -> u64 needs { meter } { return get() }
func update() needs { meter, writable } { set(through[bool](true)) }
func start(x: view[Gauge], y: edit[Gauge]) {
    provide { meter = x, writable = y } { update() }
}`, "", " : func(bool) -> u64\n", "set : func(u64) -> ()\n", "read : func() -> u64\n")
	})
	t.Run("capability shadow and restore", func(t *testing.T) {
		check(t, capTypes+`impl Meter for u64 {
    func read(view self) -> u64 { return self }
    func set(edit self, v: u64) { self = v }
}
func f() {
    provide { meter = Gauge { v: 1u64 } } {
        a := meter.v
        provide { meter = 3u64 } { b := meter.read() }
        c := meter.v
    }
}`, "", "meter : Gauge\n", "meter : u64\n", "c : u64\n")
	})
	t.Run("capability provided by field", func(t *testing.T) {
		check(t, capTypes+`struct Holder { g: Gauge }
func f(h: edit[Holder]) { provide { writable = h.g } { set(4) } }`, "")
	})
	t.Run("capability provider type parameter", func(t *testing.T) {
		check(t, capTypes+`func f[T: Meter](h: edit[T]) { provide { writable = h } { set(4) } }`, "")
	})
	t.Run("two modules same capability name", func(t *testing.T) {
		check(t, `capability Current: lib.Named
impl lib.Named for u8 { func name(view self) -> u64 { return u64(self) } }
func f() -> u64 needs { Current } { return Current.name() }
func g() -> u64 { provide { Current = 1u8, lib.Current = 2u8 } { return lib.Now() + f() } }`, "", "Now : func() -> u64\n", " needs lib.Current -> ", " needs Current -> ")
	})
	t.Run("capability runtime fixtures", func(t *testing.T) {
		for _, mode := range [][]string{nil, {"--release"}} {
			for _, path := range []string{"run/capability_basic.kern", "run/capability_stdlib.kern", "negative/cap_missing_ok.kern"} {
				out := run(t, ".", 0, append(mode, path)...)
				if !strings.HasSuffix(out, " deferred=0\n") {
					t.Fatalf("incomplete type pass for %s: %s", path, out)
				}
			}
		}
	})
	t.Run("capability trace restores previous binding", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "main.kern")
		src := "module demo\n" + capTypes + `func f(x: Gauge, y: Gauge) {
    provide { meter = x } {
        before := get()
        provide { meter = y } { inner := get() }
        after := get()
    }
}`
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		out := run(t, dir, 0, "--show-types", "main.kern")
		for _, pair := range [][2]string{{"before", "x"}, {"inner", "y"}, {"after", "x"}} {
			start := strings.Index(src, pair[0]+" := get()") + len(pair[0]+" := ")
			binding := strings.Index(src, "meter = "+pair[1])
			want := fmt.Sprintf("main.kern:%d:%d needs meter -> ", start, start+len("get()"))
			end := fmt.Sprintf("main.kern:%d:%d : Gauge", binding, binding+len("meter"))
			_, suffix, found := strings.Cut(out, want)
			line, _, _ := strings.Cut(suffix, "\n")
			if !found || !strings.HasSuffix(line, end) {
				t.Fatalf("missing trace from %s to %s in %.1000s", want, end, out)
			}
		}
	})
	t.Run("capability calls in separate files", func(t *testing.T) {
		dir := t.TempDir()
		for _, file := range []struct{ name, body string }{
			{"types", capTypes + "func apply(f: closure() -> u64) -> u64 { return f() }\n"},
			{"left", "func left() -> u64 needs { meter } { return apply(|| get()) }\n"},
			{"right", "func right() -> u64 needs { meter } { return apply(|| get()) }\n"},
			{"main", "func main() { a := Gauge { v: 4u64 }; b := Gauge { v: 2u64 }; provide { meter = a } { print_u64(left()) }; provide { meter = b } { print_u64(right()) } }\n"},
		} {
			if err := os.WriteFile(filepath.Join(dir, file.name+".kern"), []byte("module app\n"+file.body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		paths := []string{"types.kern", "left.kern", "right.kern", "main.kern"}
		out := run(t, dir, 0, append([]string{"--show-types"}, paths...)...)
		if strings.Count(out, " needs meter -> ") != 4 {
			t.Fatalf("capability trace repeated across files: %.1500s", out)
		}
		if native.Available() {
			root, err := filepath.Abs("..")
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, append([]string{"run", "--root", root}, paths...)...)
			cmd.Dir = dir
			if data, err := cmd.CombinedOutput(); err != nil || string(data) != "42" {
				t.Fatalf("capability binding across files: %v %.500s", err, data)
			}
		}
	})
	t.Run("capability disjoint provider fields", func(t *testing.T) {
		check(t, capTypes+`struct Holder { left: Gauge; right: Gauge }
func combine() needs { meter, writable } { set(get()) }
func f(h: edit[Holder]) { provide { meter = h.left, writable = h.right } { combine() } }`, "", " needs edit writable -> ")
	})
	t.Run("closure captures a required capability", func(t *testing.T) {
		check(t, capTypes+`func run(f: closure() -> u64) -> u64 { return f() }
func f() -> u64 needs { meter } { return run(|| get()) }`, "", " needs meter -> ")
	})
	const rawContract = "contract { requires \"p and q point to disjoint live values\" }\n"
	const rawPair = rawContract + "func f(p: RawPtr[u8], q: RawPtr[bool]) { unsafe { "
	const pair = "func f(p: edit[Pool[u8]], i: PoolId[u8], j: PoolId[u8]) { "
	t.Run("with mixed permissions", func(t *testing.T) {
		check(t, rawPair+`with a, b := ptr_view_edit(p, q) { b = a != 0u8 }
    with unused, flag := ptr_view_edit(p, q) { flag = true }
    with first, second := ptr_view2(p, q) {}
} }`, "", "a : view[u8]\n", "b : edit[bool]\n", "a : u8\n", "b : bool\n", "flag : edit[bool]\n")
	})
	t.Run("with disjoint capability providers", func(t *testing.T) {
		check(t, capTypes+`func f(p: edit[Pool[Gauge]], i: PoolId[Gauge], j: PoolId[Gauge]) {
    with a, b := p.get2(i, j) {
        provide { meter = a, writable = b } { set(get()) }
    }
}`, "", "a : edit[Gauge]\n", "b : edit[Gauge]\n")
	})
	t.Run("with generic forwarding", func(t *testing.T) {
		check(t, `contract { requires "distinct live handles" }
func two[T](p: edit[Pool[T]], i: PoolId[T], j: PoolId[T]) -> (edit[T], edit[T]) {
    unsafe { return p.get2(i, j) }
}
`+pair+`with a, b := two(p, i, j) { a = b } }`, "", "a : edit[u8]\n", "b : edit[u8]\n")
	})
	t.Run("with single owned and copy read", func(t *testing.T) {
		check(t, `func f(v: view[Vec[u8]]) {
    x := v.get(0usize)
    with tmp := Vec[u8].new() { tmp.push(x) }
}`, "", "x : u8\n", "tmp : Vec[u8]\n")
	})
	t.Run("with three results and sequences", func(t *testing.T) {
		check(t, "func f(g: func() -> (view[]u8, edit[bool], edit[]u32)) { with bytes, ok, words := g() { ok = bytes[0usize] != 0u8; words[0usize] = 3u32 } }", "", "bytes : view[]u8\n", "ok : edit[bool]\n", "words : edit[]u32\n")
	})
	t.Run("with return from original parameter", func(t *testing.T) {
		check(t, "func f(p: edit[Pool[u8]], i: PoolId[u8], j: PoolId[u8]) -> edit[u8] { with a, b := p.get2(i, j) { return b } }", "")
	})
	t.Run("with independent fields and release", func(t *testing.T) {
		check(t, "struct Both { left: Pool[u8]; right: Pool[u8] }\nfunc f(p: edit[Both], i: PoolId[u8], j: PoolId[u8]) { with a, b := p.left.get2(i, j) { n := p.right.len(); with r := p.right.get(i) { a = r }; a = b }; m := p.left.len() }", "")
	})
	t.Run("with disjoint scoped edits", func(t *testing.T) {
		check(t, "func write(x: edit[u8]) {}\n"+pair+"with s := thread.scope() { with a, b := p.get2(i, j) { m := s.spawn(write, a); n := s.spawn(write, b) } } }", "")
	})
	t.Run("with fixture bindings", func(t *testing.T) {
		for _, mode := range [][]string{nil, {"--release"}} {
			for _, path := range []string{"run/pool_handles.kern", "run/poolin_get2.kern", "negative/multi_access_safe_ok.kern", "negative/raw_access_conflict_ok.kern", "negative/unbound_projection_ok.kern"} {
				out := run(t, ".", 0, append(mode, "--show-types", path)...)
				if !strings.HasSuffix(out, " deferred=0\n") {
					t.Fatalf("incomplete type pass for %s", path)
				}
				if path != "run/poolin_get2.kern" {
					continue
				}
				src, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				for _, loc := range []struct {
					name   string
					offset int
				}{{"x", 0}, {"y", 3}} {
					start := bytes.Index(src, []byte("x, y := p.get2")) + loc.offset
					fact := fmt.Sprintf("/%s:%d:%d %s : edit[C]\n", path, start, start+1, loc.name)
					if !strings.Contains(out, fact) {
						t.Errorf("missing %q", fact)
					}
				}
			}
		}
	})
	const sink = "func sink(v: own Vec[u8]) {}\n"
	const fill = "func fill(o: out u8) -> Result[(), u8] { o = 7; return Ok(()) }\n"
	t.Run("ownership len borrows move only elements", func(t *testing.T) {
		check(t, "func f(xs: view[]Vec[u8]) -> usize { a := len(xs); return a + len(xs) }", "", "len : func(view[]Vec[u8]) -> usize\n")
	})
	t.Run("ownership reserved edit allows transient reads", func(t *testing.T) {
		check(t, "func f(v: edit[Vec[u8]]) { v.push(v.get(0usize)) }", "")
	})
	t.Run("ownership disjoint fields", func(t *testing.T) {
		check(t, "struct P { x: u8; y: u8 }\nfunc both(x: edit[u8], y: edit[u8]) {}\nfunc f(p: edit[P]) { both(p.x, p.y) }", "")
	})
	t.Run("ownership continue closes inner with", func(t *testing.T) {
		check(t, "func f(v: edit[Vec[u8]]) { while v.len() != 0usize { with x := v.at(0usize) { if x == 0u8 { continue } }; break } }", "")
	})
	t.Run("ownership trap exit", func(t *testing.T) {
		check(t, sink+"func f(v: own Vec[u8], c: bool) { if c { sink(v); trap_kind(bounds) }; sink(v) }", "")
	})
	t.Run("ownership restore and dead branches", func(t *testing.T) {
		check(t, sink+`func f(v: own Vec[u8], c: bool) -> usize {
    if c { sink(v); return 0usize }
    if !c { drop(v); v = Vec[u8].new() }
    while c { sink(v); v = Vec[u8].new(); if c { continue }; break }
    return v.len()
}`, "")
	})
	t.Run("ownership copy and shadow", func(t *testing.T) {
		check(t, sink+`func f(v: own Vec[u8]) -> usize {
    x := copy(v)
    if true { x := Vec[u8].new(); sink(x) }
    sink(x)
    return v.len()
}`, "")
	})
	t.Run("ownership branch initialization", func(t *testing.T) {
		check(t, "func f(c: bool) -> u8 { var x: u8; if c { x = 1 } else { x = 2 }; return x }", "")
	})
	t.Run("ownership out intersection", func(t *testing.T) {
		check(t, `struct P { a: u8; b: u8; c: u8 }
func f(p: out P, flag: bool) {
    if flag { p.a = 1; p.b = 2 } else { p.a = 3; p.c = 4 }
    p.b = p.a
    p.c = p.b
}`, "")
	})
	t.Run("ownership error returns", func(t *testing.T) {
		const init = "func init_value(p: out u8) -> Result[(), u8] { return "
		for _, expr := range []string{"((Err(1u8)))", "(Result.Err(1u8))", "(Result[(), u8].Err(1u8))"} {
			check(t, init+expr+" }", "")
		}
		// Grouping only the constructor leaves it without its payload.
		for _, expr := range []string{"(Err)(1u8)", "(Result.Err)(1u8)", "(Result[(), u8].Err)(1u8)"} {
			check(t, init+expr+" }", "CALL_ARITY")
		}
		// A name alone does not identify a Result constructor.
		check(t, "func Err() -> Result[(), u8] { return Ok(()) }\n"+init+"Err() }", "INIT_OUT_NOT_SET")
		check(t, "struct A {}\nimpl A { func Err(view self) -> Result[(), u8] { return Ok(()) } }\n"+init+"A {}.Err() }", "INIT_OUT_NOT_SET")
	})
	t.Run("ownership fallible out success", func(t *testing.T) {
		check(t, fill+`func f() -> Result[u8, u8] {
    var a: u8
    fill(out a)?
    var b: u8
    match fill(out b) { Err(e) => return Err(e); _ => {} }
    return Ok(a + b)
}`, "")
	})
	t.Run("ownership match move", func(t *testing.T) {
		check(t, sink+"func f(v: own Option[Vec[u8]]) { match move v { Some(x) => sink(x); None => {} } }", "")
	})
	t.Run("ownership copy generic", func(t *testing.T) {
		check(t, "func f[T: Copy](x: T) -> T { a := x; b := x; return x }", "")
	})
	const id = "func id[T: Copy](x: T) -> T { return x }\n"
	for _, tc := range []struct{ name, code, src string }{
		{"missing release method", "NAME_UNRESOLVED", "struct Gate { n: u64 }\nimpl Gate { func get(view self) -> view[u64] release missing { return self.n } }"},
		{"ownership release through projection", "ACC_RELEASE_ESCAPE", "func inner(v: view[u64]) -> view[u64] { return v }\nfunc f(m: view[Mutex[u64]]) -> view[u64] { with g := m.lock() { return inner(g) } }"},
		{"ownership moved call argument", "OWN_USE_AFTER_MOVE", "func both(a: view[Vec[u8]], b: own Vec[u8]) {}\nfunc f(v: own Vec[u8]) { both(v, v) }"},
		{"ownership same out twice", "ACC_CONFLICT", "func make(a: out u8, b: out u8) { a = 1; b = 2 }\nfunc f() { var x: u8; make(out x, out x) }"},
		{"ownership union access payload", "ACC_ESCAPE_STORE", "union Item { Read(view[u8]); NoneHere }"},
		{"ownership nested edit freezes match", "ACC_CONFLICT", "func f(o: edit[Option[Option[u8]]]) { match o { Some(a) => { match a { Some(b) => { b = 1 }; None => {} }; o = None }; None => {} } }"},
		{"ownership explicit move", "OWN_USE_AFTER_MOVE", "func f(x: own Vec[u8]) { y := move x; drop(x) }"},
		{"ownership drop", "OWN_USE_AFTER_MOVE", "func f(x: own Vec[u8]) { drop(x); n := x.len() }"},
		{"ownership moved field read", "OWN_USE_AFTER_MOVE", "struct S { v: Vec[u8] }\nfunc f(x: own S) { y := x; n := x.v.len() }"},
		{"ownership moved field store", "OWN_USE_AFTER_MOVE", "struct S { v: Vec[u8] }\nfunc f(x: own S) { y := x; x.v = Vec[u8].new() }"},
		{"ownership method consumes", "OWN_USE_AFTER_MOVE", "func f(v: own Box[u8]) { x := v.into(); z := v.get() }"},
		{"ownership generic consumes", "OWN_USE_AFTER_MOVE", "func f[T](x: own T) -> T { a := x; return x }"},
		{"ownership constructor consumes", "OWN_USE_AFTER_MOVE", "func f(x: own Vec[u8]) { a := Some(x); b := Some(x) }"},
		{"ownership struct consumes", "OWN_USE_AFTER_MOVE", "struct S { v: Vec[u8] }\nfunc f(x: own Vec[u8]) { a := S { v: x }; drop(x) }"},
		{"ownership match consumes", "OWN_USE_AFTER_MOVE", "func f(v: own Option[Vec[u8]]) { match move v { Some(x) => {}; None => {} }; drop(v) }"},
		{"ownership match payload borrowed", "OWN_PARTIAL_MOVE", sink + "func f(v: view[Option[Vec[u8]]]) { match v { Some(x) => sink(x); None => {} } }"},
		{"ownership with borrowed", "OWN_PARTIAL_MOVE", sink + "func f(v: edit[Vec[Vec[u8]]]) { with x := v.at(0usize) { sink(x) } }"},
		{"ownership array element", "OWN_PARTIAL_MOVE", sink + "func f(x: own [2]Vec[u8]) { sink(x[1usize]) }"},
		{"ownership view move", "OWN_PARTIAL_MOVE", sink + "func f(v: view[Vec[u8]]) { sink(v) }"},
		{"ownership loop continue", "OWN_CONDITIONAL_MOVE", sink + "func f(v: own Vec[u8], c: bool) { while c { sink(v); continue } }"},
		{"ownership loop break", "OWN_CONDITIONAL_MOVE", sink + "func f(v: own Vec[u8], c: bool) { while c { sink(v); break } }"},
		{"ownership loop nested", "OWN_CONDITIONAL_MOVE", sink + "func f(v: own Vec[u8], c: bool) { while c { while c { break }; sink(v); continue } }"},
		{"ownership or", "OWN_CONDITIONAL_MOVE", "func g(v: own Vec[u8]) -> bool { return true }\nfunc f(c: bool,v: own Vec[u8]) { b := c || g(v) }"},
		{"ownership match paths", "OWN_CONDITIONAL_MOVE", sink + "func f(v: own Vec[u8], c: Option[u8]) { match c { Some(x) => sink(v); None => {} } }"},
		{"ownership closure local", "OWN_USE_AFTER_MOVE", sink + "func run(f: closure()) { f() }\nfunc g() { run(|| { v := Vec[u8].new(); sink(v); sink(v) }) }"},
		{"ownership conditional init", "INIT_CONDITIONAL", "func f(c: bool) { var x: u8; if c { x = 1 } }"},
		{"ownership uninitialized field", "INIT_UNINITIALIZED_READ", "struct S { x: u8; y: u8 }\nfunc f(s: out S) { s.x = 2; v := s.y; s.y = 1 }"},
		{"ownership out explicit return", "INIT_OUT_NOT_SET", "func f(o: out u8, c: bool) { if c { return }; o = 1 }"},
		{"ownership out missing on ok", "INIT_OUT_NOT_SET", "func f(o: out u8) -> Result[(), u8] { return Ok(()) }"},
		{"ownership out unhandled nested", "INIT_OUT_RESULT_UNHANDLED", fill + "func f() { var x: u8; r := Some(fill(out x)) }"},
		{"ownership out error branch", "INIT_UNINITIALIZED_READ", fill + "func f() -> u8 { var x: u8; match fill(out x) { Err(e) => return x; Ok(u) => return x } }"},
		{"ownership out wildcard", "INIT_OUT_RESULT_UNHANDLED", fill + "func f() { var x: u8; match fill(out x) { _ => {} } }"},
		{"ownership out initialized", "ACC_CONFLICT", fill + "func f() -> Result[(), u8] { x := 1u8; fill(out x)?; return Ok(()) }"},
		{"variant ambiguous call", "NAME_UNRESOLVED", variants + "func f() { x := Found(true) }"},
		{"variant unrelated context", "NAME_UNRESOLVED", variants + "union C { Other }\nfunc f() -> C { return Missing }"},
		{"variant prelude ambiguity", "NAME_UNRESOLVED", "union X { Some(u8) }\nfunc f() { x := Some(1u8) }"},
		{"variant wrong payload", "TYPE_MISMATCH", variants + "func f() -> A[u8] { return Found(true) }"},
		{"variant missing payload", "CALL_ARITY", variants + "func f() -> B { return Found }"},
		{"variant unexpected payload", "CALL_ARITY", variants + "func f() -> B { return Missing(true) }"},
		{"variant colliding struct arity", "CALL_ARITY", "union Shape { Box(u8) }\nfunc f() -> Shape { return Box(1, 2) }"},
		{"SIMD reduce missing", "CALL_ARITY", "func f() { x := simd_reduce_add() }"},
		{"SIMD reduce extra", "CALL_ARITY", "func f(v: [2]i8) { x := simd_reduce_add(v,v) }"},
		{"SIMD reduce scalar", "TYPE_MISMATCH", "func f() { x := simd_reduce_add(1u8) }"},
		{"SIMD reduce width", "TYPE_MISMATCH", "func f(v: [3]u8) { x := simd_reduce_add(v) }"},
		{"SIMD reduce bool", "TYPE_MISMATCH", "func f() { x := simd_reduce_add([true, false]) }"},
		{"SIMD reduce slice", "TYPE_MISMATCH", "func f(v: view[]u8) { x := simd_reduce_add(v) }"},
		{"SIMD reduce wrong result", "TYPE_MISMATCH", "func f() -> u8 { return simd_reduce_add([1, 2]) }"},
		{"SIMD add width", "TYPE_MISMATCH", "func f(v: [1]u32) { x := simd_add(v,v) }"},
		{"SIMD floating bitwise", "TYPE_MISMATCH", "func f(v: [2]f32) { x := simd_xor(v,v) }"},
		{"SIMD shuffle width", "TYPE_MISMATCH", "func f(v: [2]f32, i: [4]u32) { x := simd_shuffle(v,v,i) }"},
		{"SIMD shuffle index", "TYPE_MISMATCH", "func f(v: [2]f32, i: [2]i32) { x := simd_shuffle(v,v,i) }"},
		{"with same slot twice", "ACC_CONFLICT", "func use(x: view[u8], y: edit[u8]) {}\n" + pair + "with a, b := p.get2(i, j) { use(a, a) } }"},
		{"with view slice", "ASSIGN_IMMUTABLE", "func f(g: func() -> (view[]u8, edit[]u8)) { with src, dst := g() { with part := src[0usize:1usize] { part[0usize] = 0u8 } } }"},
		{"with frozen pool", "ACC_CONFLICT", pair + "with a, b := p.get2(i, j) { n := p.len() } }"},
		{"with nested pool conflict", "ACC_CONFLICT", pair + "with a, b := p.get2(i, j) { with x, y := p.get2(i, j) { x = y } } }"},
		{"with local pool escape", "ACC_ESCAPE_RETURN", "func f(i: PoolId[u8], j: PoolId[u8]) -> edit[u8] { p := Pool[u8].new(); with a, b := p.get2(i, j) { return a } }"},
		{"with ambiguous pool escape", "ACC_AMBIGUOUS_SOURCE", "func f(p: edit[Pool[u8]], q: view[u8], i: PoolId[u8], j: PoolId[u8]) -> edit[u8] { with a, b := p.get2(i, j) { return a } }"},
		{"with local pool lifetime", "ACC_LIVE_ACROSS_SPAWN", "func write(x: edit[u8]) {}\nfunc f(i: PoolId[u8], j: PoolId[u8]) { with s := thread.scope() { p := Pool[u8].new(); with a, b := p.get2(i, j) { h := s.spawn(write, a) } } }"},
		{"with repeated scoped edit", "ACC_CONFLICT", "func write(x: edit[u8]) {}\n" + pair + "with s := thread.scope() { with a, b := p.get2(i, j) { m := s.spawn(write, a); n := s.spawn(write, a) } } }"},
		{"with duplicate name", "NAME_DUPLICATE", pair + "with a, a := p.get2(i, j) {} }"},
		{"with name outside body", "NAME_UNRESOLVED", pair + "with a, b := p.get2(i, j) {}; x := b }"},
		{"with missing contract", "UNSAFE_MISSING_CONTRACT", "func two(p: edit[Pool[u8]], i: PoolId[u8], j: PoolId[u8]) -> (edit[u8], edit[u8]) { unsafe { return p.get2(i, j) } }"},
		{"with too few", "TYPE_MISMATCH", pair + "with a := p.get2(i, j) {} }"},
		{"with too many", "TYPE_MISMATCH", pair + "with a, b, c := p.get2(i, j) {} }"},
		{"with single projection", "TYPE_MISMATCH", pair + "with a, b := p.get(i) {} }"},
		{"with owned arity", "TYPE_MISMATCH", "func f() { with a, b := Vec[u8].new() {} }"},
		{"with copy subject", "TYPE_MISMATCH", "func f() { with a := 1u8 {} }"},
		{"with named subject", "TYPE_MISMATCH", "func f(v: edit[Vec[u8]]) { with a := v {} }"},
		{"with unbound tuple", "ACC_UNBOUND_PROJECTION", pair + "x := p.get2(i, j) }"},
		{"with unbound sequence", "ACC_UNBOUND_PROJECTION", "func f(v: view[Vec[u8]]) { x := v.as_view() }"},
		{"with second type", "TYPE_MISMATCH", rawPair + "with a, b := ptr_view_edit(p, q) { b = a } } }"},
		{"with first view", "ASSIGN_IMMUTABLE", rawPair + "with a, b := ptr_view_edit(p, q) { a = 2u8 } } }"},
		{"with second view", "ASSIGN_IMMUTABLE", rawPair + "with unused, b := ptr_view2(p, q) { b = false } } }"},
		{"with view argument", "ACC_PERMISSION_ESCALATION", "func bump(v: edit[u8]) {}\n" + rawPair + "with a, unused := ptr_view_edit(p, q) { bump(a) } } }"},
		{"with view receiver", "ACC_PERMISSION_ESCALATION", capTypes + rawContract + "func f(p: RawPtr[Gauge], q: RawPtr[bool]) { unsafe { with a, unused := ptr_view_edit(p, q) { a.set(1) } } }"},
		{"with view field", "ASSIGN_IMMUTABLE", capTypes + rawContract + "func f(p: RawPtr[Gauge], q: RawPtr[bool]) { unsafe { with a, unused := ptr_view_edit(p, q) { a.v = 1 } } }"},
		{"with view provider", "ACC_PERMISSION_ESCALATION", capTypes + rawContract + "func f(p: RawPtr[Gauge], q: RawPtr[bool]) { unsafe { with a, unused := ptr_view_edit(p, q) { provide { writable = a } {} } } }"},
		{"with take view", "ACC_PERMISSION_ESCALATION", rawPair + "with a, unused := ptr_view_edit(p, q) { v := take(a) } } }"},
		{"with replace view", "ACC_PERMISSION_ESCALATION", rawPair + "with a, unused := ptr_view_edit(p, q) { v := replace(a, 0u8) } } }"},
		{"with view return", "ACC_PERMISSION_ESCALATION", "func f(v: view[Vec[u8]]) -> edit[u8] { with a := v.get(0usize) { return a } }"},
		{"with same slot captured", "ACC_CONFLICT", "func use(f: closure(), n: edit[u8]) { f() }\n" + pair + "with a, b := p.get2(i, j) { use(|| { a = 1u8 }, a) } }"},
		{"with wrong slot count from function", "TYPE_MISMATCH", "func f(g: func() -> (view[u8], edit[bool], view[u32])) { with a, b := g() {} }"},
		{"with non-access slot", "TYPE_MISMATCH", "func f(g: func() -> (view[u8], bool)) { with a, b := g() {} }"},
		{"structural lookalike", "CONSTRAINT_UNSATISFIED", named + read + "struct S { v: u8 }\nimpl S { func name(view self) -> u64 { return 0u64 } }\nfunc f(x: S) { read(x) }"},
		{"interface identity", "CONSTRAINT_UNSATISFIED", named + "impl Named for u8 { func name(view self) -> u64 { return 0u64 } }\nfunc f() { x := 1u8; lib.Read(x) }"},
		{"explicit interface", "CONSTRAINT_UNSATISFIED", named + read + "func f() { x := 1u8; read[u8](x) }"},
		{"function value interface", "CONSTRAINT_UNSATISFIED", named + read + "func f() { x := read[u8] }"},
		{"nominal interface", "CONSTRAINT_UNSATISFIED", named + "struct C[T: Named] { v: T }\nfunc f(x: C[u8]) {}"},
		{"unbounded forwarding", "CONSTRAINT_UNSATISFIED", named + read + "func f[T](x: view[T]) { read(x) }"},
		{"where scope leak", "CONSTRAINT_REQUIRED", named + holder + "impl Holder[T] { " + where + "func other(view self) -> u64 { return self.v.name() } }"},
		{"where receiver", "CONSTRAINT_UNSATISFIED", named + holder + "impl Holder[T] { " + where + "}\nfunc f(x: view[Holder[u8]]) { x.get() }"},
		{"where own", "CONSTRAINT_UNSATISFIED", named + "func g[T](x: view[T]) where T: Named {}\nfunc f() { x := true; g(x) }"},
		{"method bound", "CONSTRAINT_UNSATISFIED", named + holder + "impl Holder[T] { func g[U: Named](view self, x: view[U]) {} }\nfunc f(h: Holder[bool]) { x := 1u8; h.g(x) }"},
		{"static needs receiver", "TYPE_MISMATCH", named + "func f[T: Named]() -> u64 { return T.name() }"},
		{"missing static constraint", "CONSTRAINT_REQUIRED", "func f[T]() -> u64 { return T.name() }"},
		{"wrong receiver", "IMPL_SIGNATURE_MISMATCH", named + "impl Named for u8 { func name(edit self) -> u64 { return 0u64 } }"},
		{"extra method", "IMPL_SIGNATURE_MISMATCH", named + "impl Named for u8 { func other(view self) -> u64 { return 0u64 } }"},
		{"method constraint changed", "IMPL_SIGNATURE_MISMATCH", "interface I { func use[A: Copy](view self, x: A) }\nimpl I for u8 { func use[B](view self, x: B) {} }"},
		{"wrong Self", "IMPL_SIGNATURE_MISMATCH", "interface I { func get() -> Self }\nimpl I for u8 { func get() -> u16 { return 1u16 } }"},
		{"interface arity", "TYPE_ARITY", "interface I[T] { func get() -> T }\nimpl I for u8 { func get() -> u8 { return 1u8 } }"},
		{"interface argument", "IMPL_SIGNATURE_MISMATCH", "interface I[T] { func get() -> T }\nimpl I[u16] for u8 { func get() -> u8 { return 1u8 } }"},
		{"specialized target", "TYPE_MISMATCH", holder + "impl Holder[u8] { func hi() {} }"},
		{"conditional target", "TYPE_MISMATCH", named + holder + "impl[T: Named] Holder[T] { func hi() {} }"},
		{"static on value", "TYPE_MISMATCH", holder + "impl Holder[T] { func make() {} }\nfunc f(h: Holder[u8]) { h.make() }"},
		{"instance on type", "TYPE_MISMATCH", holder + "impl Holder[T] { func get(view self) {} }\nfunc f() { Holder[u8].get() }"},
		{"static method argument missing", "TYPE_INFER_FAILED", holder + "impl Holder[T] { func g[A]() {} }\nfunc f() { x := Holder[u8].g }"},
		{"static owner argument missing", "TYPE_INFER_FAILED", holder + "impl Holder[T] { func g() {} }\nfunc f() { x := Holder.g }"},
		{"unsatisfied inferred owner where", "CONSTRAINT_UNSATISFIED", named + holder + "impl Holder[T] { func get(x: view[T]) -> u64 where T: Named { return x.name() } }\nfunc f(x: u8) -> u64 { return Holder.get(x) }"},
		{"wrong generic method argument", "TYPE_MISMATCH", holder + "impl Holder[T] { func same[U: Copy](view self, a: U, b: U) {} }\nfunc f(x: Holder[u8]) { x.same(1u8, false) }"},
		{"method variable mismatch", "IMPL_SIGNATURE_MISMATCH", "interface I { func get[A: Copy, B: Copy](x: A, y: B) -> A }\nimpl I for u8 { func get[X: Copy, Y: Copy](x: X, y: Y) -> Y { return y } }"},
		{"not an interface", "NAME_UNRESOLVED", "struct S { x: u8 }\nfunc f[T: S](x: view[T]) {}"},
		{"unbounded Copy forwarding", "CONSTRAINT_UNSATISFIED", "func f[T](x: own T) { lib.Id(x) }"},
		{"closure annotation", "TYPE_MISMATCH", apply + "func f() { apply(|x: u32| 2u8, 1) }"},
		{"closure convention", "TYPE_MISMATCH", apply + "func f() { apply(|x: own u8| x, 1) }"},
		{"closure arity", "CALL_ARITY", apply + "func f() { apply(|| 1, 1) }"},
		{"closure expression", "TYPE_MISMATCH", apply + "func f() { apply(|x| false, 1) }"},
		{"closure return", "TYPE_MISMATCH", apply + "func f() { apply(|x| { return false }, 1) }"},
		{"closure no context", "TYPE_MISMATCH", "func f() { x := |a| a }"},
		{"closure access result", "TYPE_MISMATCH", "func g(f: closure() -> view[u8]) {}\nfunc f(x: u8) { g(|| x) }"},
		{"closure move-only arg", "PARAM_OWN_REQUIRED", "func g(f: closure(Vec[u8])) {}\nfunc f() { g(|x| { }) }"},
		{"closure type argument", "ACC_ESCAPE_STORE", "struct S { v: Option[closure()] }"},
		{"closure typed local", "ACC_UNBOUND_PROJECTION", "func f(g: closure()) { var x: closure() = g }"},
		{"closure readonly capture", "ACC_PERMISSION_ESCALATION", runClosure + "func f(v: view[Vec[u8]]) { run(|| v.push(1u8)) }"},
		{"closure sibling conflict", "ACC_CONFLICT", "func both(a: closure(), b: closure()) {}\nfunc f() { v := 1u8; both(|| { v = 2u8 }, || { v = 3u8 }) }"},
		{"spawn empty", "CALL_ARITY", "func f() { thread.spawn() }"},
		{"spawn nonfunction", "TYPE_MISMATCH", "func f() { thread.spawn(1u8) }"},
		{"spawn wrong arg", "TYPE_MISMATCH", job + "func f() { thread.spawn(job, true) }"},
		{"spawn missing arg", "CALL_ARITY", job + "func f() { thread.spawn(job) }"},
		{"spawn result mismatch", "TYPE_MISMATCH", job + "func f() -> Result[Thread[u8], SpawnErr] { return thread.spawn(job, 1) }"},
		{"thread view", "ACC_LIVE_ACROSS_SPAWN", "func read(x: view[u8]) {}\nfunc f(x: u8) { thread.spawn(read, x) }"},
		{"thread edit", "ACC_LIVE_ACROSS_SPAWN", "func bump(x: edit[u8]) {}\nfunc f() { x := 1u8; thread.spawn(bump, x) }"},
		{"thread result", "SEND_NOT_SEND", "func bad() -> RawPtr[u8] { return zero() }\nfunc f() { thread.spawn(bad) }"},
		{"thread union field", "SEND_NOT_SEND", "union Data[T] { Val(T); Nil }\nfunc bad(d: own Data[RawPtr[u8]]) {}\nfunc f(d: own Data[RawPtr[u8]]) { thread.spawn(bad, d) }"},
		{"thread generic missing bound", "SEND_NOT_SEND", "func task[T](x: own T) {}\nfunc f[T](x: own T) { thread.spawn(task[T], x) }"},
		{"generic send bound", "CONSTRAINT_UNSATISFIED", "func task[T: Send](x: own T) {}\nfunc f(x: RawPtr[u8]) { task(x) }"},
		{"forward send bound", "CONSTRAINT_UNSATISFIED", "struct Safe[T: Send] { x: T }\nfunc f(x: view[Safe[Bad]]) {}\nstruct Bad { p: RawPtr[u8] }"},
		{"scoped edit view", "ACC_PERMISSION_ESCALATION", "func write(x: edit[u8]) {}\nfunc f(p: view[u8]) { with s := thread.scope() { s.spawn(write, p) } }"},
		{"scoped view literal", "PLACE_REQUIRED", "func read(x: view[u8]) {}\nfunc f() { with s := thread.scope() { s.spawn(read, 3u8) } }"},
		{"closure in array parameter", "TYPE_MISMATCH", "func f(x: [2]closure()) {}"},
		{"closure implicit move", "OWN_PARTIAL_MOVE", runClosure + "func f() { b := Box[u8].new(1u8); run(|| { x := b; drop(x) }) }"},
		{"scope same index", "ACC_CONFLICT", "func write(x: edit[u8]) {}\nfunc f() { a := zero[[2]u8](); with s := thread.scope() { j := s.spawn(write, a[0usize]); k := s.spawn(write, a[0usize]) } }"},
		{"capability missing transitive", "CAP_MISSING", capTypes + "func f() needs { writable } { n := get() }"},
		{"capability missing method", "CAP_MISSING", capTypes + "impl Gauge { func run(view self) needs { meter } {} }\nfunc f(g: Gauge) { g.run() }"},
		{"capability missing generic", "CAP_MISSING", capTypes + "func f[T: Copy](x: T) needs { meter } {}\nfunc g() { f[bool](true) }"},
		{"capability missing qualified", "CAP_MISSING", "func f() { v := lib.Current.name() }"},
		{"capability module identity", "CAP_MISSING", "capability Current: lib.Named\nfunc f() needs { Current } { v := lib.Now() }"},
		{"capability missing after provide", "CAP_MISSING", capTypes + "func f(x: Gauge) { provide { meter = x } { get() }; get() }"},
		{"capability initializer scope", "CAP_MISSING", capTypes + "func make() -> Gauge needs { meter } { return Gauge { v: get() } }\nfunc f(x: Gauge) { provide { meter = x, writable = make() } {} }"},
		{"capability wrong provider", "CONSTRAINT_UNSATISFIED", capTypes + "func f() { provide { meter = true } {} }"},
		{"capability unbounded provider", "CONSTRAINT_UNSATISFIED", capTypes + "func f[T](x: view[T]) { provide { meter = x } {} }"},
		{"capability wrong interface", "NAME_UNRESOLVED", capTypes + "capability bad: Gauge"},
		{"capability unknown", "NAME_UNRESOLVED", "func f() needs { missing } {}"},
		{"capability private", "NAME_PRIVATE", "func f() needs { lib.secret } {}"},
		{"capability unbound name", "NAME_UNRESOLVED", capTypes + "func f() { x := meter.read() }"},
		{"capability duplicate needs", "NAME_DUPLICATE", capTypes + "func f() needs { meter, meter } {}"},
		{"capability parameter collision", "NAME_DUPLICATE", capTypes + "func f(meter: u8) needs { meter } {}"},
		{"capability duplicate provider", "NAME_DUPLICATE", capTypes + "func f(x: Gauge) { provide { meter = x, meter = x } {} }"},
		{"capability edit from view", "ACC_PERMISSION_ESCALATION", capTypes + "func f(x: view[Gauge]) { provide { writable = x } {} }"},
		{"capability edit from field", "ACC_PERMISSION_ESCALATION", capTypes + "struct Holder { g: Gauge }\nfunc f(x: view[Holder]) { provide { writable = x.g } {} }"},
		{"capability edit from need", "ACC_PERMISSION_ESCALATION", capTypes + "func f() needs { meter } { provide { writable = meter } {} }"},
		{"capability read only receiver", "ACC_PERMISSION_ESCALATION", capTypes + "func f() needs { meter } { meter.set(1) }"},
		{"capability function value", "TYPE_MISMATCH", capTypes + "func f() { v := get }"},
		{"capability explicit value", "TYPE_MISMATCH", capTypes + "func f() { v := get[Gauge] }"},
		{"capability generic value", "TYPE_MISMATCH", capTypes + "func g[T: Copy](v: T) needs { meter } {}\nfunc f() { v := g[u8] }"},
		{"capability interface method", "TYPE_MISMATCH", capTypes + "interface Other { func run(view self) needs { meter } }"},
		{"capability simultaneous borrow", "ACC_CONFLICT", capTypes + "func take_view(x: view[Gauge]) needs { writable } { set(x.v) }\nfunc f(g: edit[Gauge]) { provide { writable = g } { take_view(g) } }"},
		{"capability aliasing providers", "ACC_CONFLICT", capTypes + "func use_both() needs { meter, writable } { set(get()) }\nfunc f(g: edit[Gauge]) { provide { meter = g, writable = g } { use_both() } }"},
		{"capability aliasing receiver", "ACC_CONFLICT", capTypes + "impl Gauge { func update(view self) needs { writable } { set(self.v) } }\nfunc f(g: edit[Gauge]) { provide { writable = g } { g.update() } }"},
		{"capability closure borrows", "ACC_CONFLICT", capTypes + "func use_both(f: closure(), v: view[Gauge]) { f() }\nfunc f(g: edit[Gauge]) { provide { writable = g } { use_both(|| set(2), g) } }"},
		{"capability read only assignment", "ASSIGN_IMMUTABLE", capTypes + "func f() needs { meter } { meter = meter }"},
		{"capability read only edit argument", "ACC_PERMISSION_ESCALATION", capTypes + "func mutate[T: Meter](x: edit[T]) {}\nfunc f() needs { meter } { mutate(meter) }"},
		{"capability local shadows need", "NAME_SHADOWS_PARAM", capTypes + "func f() needs { meter } { meter := 1u8 }"},
		{"capability unknown method", "CONSTRAINT_REQUIRED", capTypes + "func f() needs { meter } { meter.unknown() }"},
		{"capability implementation method", "TYPE_MISMATCH", capTypes + "interface I { func go(view self) }\nimpl I for Gauge { func go(view self) needs { meter } {} }"},
		{"capability namesake needs", "NAME_DUPLICATE", "capability Current: lib.Named\nfunc f() needs { Current, lib.Current } {}"},
		{"closure out", "TYPE_MISMATCH", "func f(x: closure(out u64)) {}"},
		{"closure context", "TYPE_MISMATCH", "func target(x: func(u64) -> u64) {}\nfunc f(){ target(|x| x) }"},
		{"requires Copy", "CONSTRAINT_UNSATISFIED", "func f(v: edit[Vec[Vec[u8]]], xs: view[]Vec[u8]) { v.extend(xs) }"},
		{"type bound", "CONSTRAINT_UNSATISFIED", "struct Val[T: Copy] { x: T }\nfunc f(v: view[Val[Vec[u8]]]) {}"},
		{"variant bound", "CONSTRAINT_UNSATISFIED", "union Val[T: Copy] { Full(T); Empty }\nfunc f(v: own Vec[u8]) { x := Full(v) }"},
		{"none without context", "TYPE_INFER_FAILED", "func f() { x := None }"},
		{"bit count", "TYPE_MISMATCH", "func f() { x := count_ones(true) }"},
		{"sqrt", "TYPE_MISMATCH", "func f() { x := sqrt(3u8) }"},
		{"static intrinsic", "TYPE_MISMATCH", "func f() { new := Mutex[u8].new }"},
		{"generic intrinsic", "TYPE_MISMATCH", "func f() { add := wrapping_add[u8] }"},
		{"bare generic intrinsic", "TYPE_INFER_FAILED", "func f() { add := wrapping_add }"},
		{"pointer intrinsic", "TYPE_MISMATCH", "func f() { fn := ptr_load[u8] }"},
		{"generic accessor value", "TYPE_MISMATCH", `func finish[T: Copy](x: edit[T]) {}
func open[T: Copy](x: edit[T]) -> edit[T] release finish { return x }
func main() { f := open[u64] }`},
		{"static accessor value", "TYPE_MISMATCH", `struct Access {}
func finish(x: edit[u64]) {}
impl Access { func open(x: edit[u64]) -> edit[u64] release finish { return x } }
func main() { f := Access.open }`},
		{"callback view assignment", "ASSIGN_IMMUTABLE", "func f(fn: func(view[u64]) -> view[u64], x: edit[u64]) { fn(x) = 2u64 }"},
		{"ambiguous callback borrow", "ACC_AMBIGUOUS_SOURCE", "func f(fn: func(view[u64], view[u64]) -> view[u64], x: view[u64], y: view[u64]) -> view[u64] { return fn(x, y) }"},
		{"closure then argument read", "ACC_CONFLICT", `func call(f: closure(), v: u64) { f() }
func f() { a := 1u64; call(|| { a = 3u64 }, a) }`},
		{"closure then argument move", "OWN_USE_AFTER_MOVE", `func call(f: closure(), v: own Vec[u8]) { f() }
func f() { a := Vec[u8].new(); call(|| { n := a.len() }, move a) }`},
		{"closure then nested argument edit", "ACC_CONFLICT", `func call(f: closure(), v: u64) { f() }
func edit_x(x: edit[u64]) -> u64 { x = 2u64; return x }
func f() { a := 1u64; call(|| { print_u64(a) }, edit_x(a)) }`},
		{"closure edits match alias", "ACC_CONFLICT", `func alias(v: view[Option[i64]], f: closure()) { f() }
func bad() {
    opt := Some(1i64)
    alias(opt, || {
        match opt {
            Some(x) => { x = 99i64 }
            None => {}
        }
    })
}`},
		{"intrinsic value", "TYPE_MISMATCH", "func f() { x := print_u64 }"},
		{"arity", "CALL_ARITY", id + "func f() { id[u8]() }"},
		{"qualified generic value", "TYPE_INFER_FAILED", "func f() { fn := lib.Id }"},
		{"qualified explicit arity", "TYPE_ARITY", "func f() { lib.Id[u8, u16](1) }"},
		{"qualified explicit constraint", "CONSTRAINT_UNSATISFIED", "struct Token nocopy { x: i32 }\nfunc f(x: own Token) { lib.Id[Token](x) }"},
		{"too many", "CALL_ARITY", "func g(x: u8) {}\nfunc f() { g(1, 2) }"},
		{"explicit arity", "TYPE_ARITY", id + "func f() { id[u8, i32](1) }"},
		{"nongeneric", "TYPE_ARITY", "func g() {}\nfunc f() { g[i32]() }"},
		{"nominal arity", "TYPE_ARITY", "func f(x: lib.Pair) {}"},
		{"parameter arity", "TYPE_ARITY", "func f[T](x: T[i32]) {}"},
		{"type inference", "TYPE_INFER_FAILED", "func make[T: Copy]() -> T { return zero[T]() }\nfunc f() { x := make() }"},
		{"bare generic", "TYPE_INFER_FAILED", id + "func f() { x := id }"},
		{"conflicting T", "TYPE_MISMATCH", "func same[T: Copy](x: T, y: T) -> T { return x }\nfunc f() { x := same(1u8, true) }"},
		{"expected result", "TYPE_MISMATCH", id + "func f() -> u8 { return id(1u32) }"},
		{"explicit argument", "TYPE_MISMATCH", id + "func f() { id[bool](1i64) }"},
		{"wrong argument", "TYPE_MISMATCH", "func g(x: u32) {}\nfunc f() { g(false) }"},
		{"wrong return", "TYPE_MISMATCH", "func f() -> bool { return 1u64 }"},
		{"empty return", "TYPE_MISMATCH", "func f() -> u8 { return }"},
		{"void return", "TYPE_MISMATCH", "func f() { return 3u8 }"},
		{"local initializer", "TYPE_MISMATCH", "func f() { var x: u8 = true }"},
		{"assignment", "TYPE_MISMATCH", "func f() { x := true; x = 1i64 }"},
		{"condition", "TYPE_MISMATCH", "func f() { if 1i64 {} }"},
		{"literal range", "TYPE_MISMATCH", "func f() -> u8 { return 256 }"},
		{"negative range", "TYPE_MISMATCH", "func f() -> i8 { return -129 }"},
		{"unsigned range", "TYPE_MISMATCH", "func f() { x := -1u16 }"},
		{"conversion", "TYPE_MISMATCH", "func f() { x := i64(true) }"},
		{"mixed numbers", "TYPE_MISMATCH", "func f(x: i32) { y := x + 1u8 }"},
		{"bool arithmetic", "TYPE_MISMATCH", "func f() { x := true + false }"},
		{"comparison", "TYPE_MISMATCH", "func f(x: u64) -> bool { return x < false }"},
		{"borrow escapes local", "ACC_ESCAPE_RETURN", "func f() -> view[u64] {\n var o: Option[Box[u64]] = Some(Box.new(1u64))\n match o { Some(x) => return x.get(); None => trap() }\n}"},
		{"borrow escapes owned", "ACC_ESCAPE_RETURN", "func f(x: own Option[Box[u64]]) -> view[u64] {\n match move x { Some(b) => return b.get(); None => trap() }\n}"},
		{"borrow escapes copy", "ACC_ESCAPE_RETURN", "func f(x: view[Option[u64]]) -> view[u64] {\n match x { Some(b) => return b; None => trap() }\n}"},
		{"borrow escapes tmp", "ACC_ESCAPE_RETURN", "func f() -> view[]u8 {return Vec[u8].new().as_view()}"},
		{"borrow escapes literal", "ACC_ESCAPE_RETURN", "func f() -> view[]u8 {return \"hello\"}"},
		{"float range", "TYPE_MISMATCH", "func f() { for x in 1.0f64..3.0f64 {} }"},
		{"scalar index", "TYPE_MISMATCH", "func f(n: u64) -> u64 { return n[0usize] }"},
		{"scalar slice", "TYPE_MISMATCH", "func f(n: u64) { with x := n[:] { } }"},
		{"extra index", "TYPE_MISMATCH", "func f(xs: view[]u8) -> u8 { return xs[0usize, 0usize] }"},
		{"return loop index", "ACC_ESCAPE_RETURN", "func f(xs: edit[]u8) -> edit[usize] { for i,x in xs { return i }; trap() }"},
		{"atomic bool arithmetic", "TYPE_MISMATCH", "func f(a: view[Atomic[bool]]) { old := a.fetch_add(true, relaxed) }"},
		{"atomic float load", "TYPE_MISMATCH", "func f(a: view[Atomic[f64]]) { old := a.load(acquire) }"},
		{"atomic inferred constructor", "TYPE_MISMATCH", "func f() { a := Atomic.new(1.0f64) }"},
		{"atomic aggregate constructor", "TYPE_MISMATCH", "func f() { a := Atomic[Vec[i64]].new(Vec[i64].new()) }"},
		{"ordering dynamic", "ATOMIC_INVALID_ORDERING", "func f(a: view[Atomic[u64]], ord: Ordering) { a.store(0u64, ord) }"},
		{"ordering store", "ATOMIC_INVALID_ORDERING", "func f(a: view[Atomic[u64]]) { a.store(0u64, acquire) }"},
		{"ordering weak failure", "ATOMIC_INVALID_ORDERING", "func f(a: view[Atomic[u64]]) { x := a.compare_exchange_weak(0u64, 1u64, release, acquire) }"},
		{"ordering fence", "ATOMIC_INVALID_ORDERING", "func f() { fence(relaxed) }"},
		{"guard projection", "CONDVAR_NOT_GUARD", "struct S { x: u64 }\nfunc f(cv: view[Condvar], m: view[Mutex[S]]) { with g := m.lock() { cv.wait(g.x) } }"},
		{"global range", "TLS_INVALID_DECL", "thread_local big: u8 = 256"},
		{"global expression", "TLS_INVALID_DECL", "thread_local x: u64 = 1u64 + 1u64"},
		{"extern nested", "FFI_UNSUPPORTED_TYPE", "struct S { x: [3]u8 }\nextern \"C\" func func_c(v: S) -> i32"},
		{"extern return", "FFI_UNSUPPORTED_TYPE", "extern \"C\" func func_c() -> Vec[u8]"},
		{"budget duplicate", "BUDGET_INVALID", "budget { allocations 2; allocations 0 }\nfunc f() {}"},
		{"budget limit", "BUDGET_INVALID", "budget { copies 2_147_483_648 }\nfunc f() {}"},
		{"budget unknown", "BUDGET_INVALID", "budget { things 1 }\nfunc f() {}"},
		{"take literal", "PLACE_REQUIRED", "func f() { x := take(3u64) }"},
		{"replace literal", "PLACE_REQUIRED", "func f() { x := replace(1u64,2u64) }"},
		{"take view result", "ACC_PERMISSION_ESCALATION", "func f(v: edit[Vec[u64]]) -> u64 { return take(v.get(0usize)) }"},
		{"replace view result", "ACC_PERMISSION_ESCALATION", "func f(v: view[Vec[u64]]) -> u64 { return replace(v.get(0usize),99u64) }"},
		{"replace view field", "ACC_PERMISSION_ESCALATION", "struct Pair { x: u64 }\nfunc f(v: edit[Vec[Pair]]) -> u64 { return replace(v.get(0usize).x,42u64) }"},
		{"drop view parameter", "NAME_UNRESOLVED", "func f(x: view[u64]) { drop(x) }"},
		{"drop with binding", "NAME_UNRESOLVED", "func f(v: edit[Vec[u64]]) { with x := v.at(0usize) { drop(x) } }"},
		{"move with binding", "NAME_UNRESOLVED", "func f(v: edit[Vec[u64]]) { with x := v.at(0usize) { y := move x } }"},
		{"vector header edit", "NAME_PRIVATE", "func f(v: edit[Vec[u64]]) { v.size = 100usize }"},
		{"vector header view", "NAME_PRIVATE", "func f(v: view[Vec[u64]]) -> usize { return v.cap }"},
		{"imported generic private field", "NAME_PRIVATE", "func f(x: lib.Secret[u64]) -> u64 { return x.value }"},
		{"imported generic private initializer", "NAME_PRIVATE", "func f() { x := lib.Secret[u64] { value: 0u64 } }"},
		{"missing field", "INIT_UNINITIALIZED_READ", "struct S { a: u64; b: u64 }\nfunc f() { x := S { a: 0u64 } }"},
		{"repeated field", "NAME_DUPLICATE", "struct S { a: u64 }\nfunc f() { x := S { a: 0u64, a: 1u64 } }"},
		{"unknown field", "NAME_UNRESOLVED", "struct S { a: u64 }\nfunc f() { x := S { a: 0u64, b: 0u64 } }"},
		{"payload as field", "NAME_UNRESOLVED", "union A { Pair(x: u64, y: u64); None }\nfunc f(a: A) -> u64 { return a.x }"},
		{"wrong match subject", "TYPE_MISMATCH", "func f(x: u64) { match x { _ => {} } }"},
		{"unknown arm", "NAME_UNRESOLVED", "func f(x: Option[u8]) { match x { Missing => {}; _ => {} } }"},
		{"missing payload", "CALL_ARITY", "func f(x: Option[u8]) { match x { Some => {}; None => {} } }"},
		{"repeated arm coverage", "MATCH_NOT_EXHAUSTIVE", "func f(x: Option[u8]) { match x { None => {}; None => {} } }"},
		{"question on scalar", "TYPE_QUESTION_MISMATCH", "func f(x: u64) -> Result[u64,u8] { return Ok(x?) }"},
		{"question without result", "TYPE_QUESTION_MISMATCH", "func f(x: Result[u64,u8]) -> u64 { return x? }"},
		{"question inside closure", "TYPE_QUESTION_MISMATCH", "func run(k: closure() -> u64) -> u64 { return k() }\nfunc f(x: Result[u64,u8]) -> Result[u64,u8] { return Ok(run(|| x?)) }"},
		{"field mismatch", "TYPE_MISMATCH", "func f() { x := lib.Pair[u8] { Left: 1, Right: false } }"},
		{"module identity", "TYPE_MISMATCH", "struct Pair[T] { Left: T; Right: T }\nfunc f(x: Pair[u8]) -> lib.Pair[u8] { return x }"},
		{"uncopyable", "CONSTRAINT_UNSATISFIED", id + "struct Token nocopy { x: i32 }\nfunc f(x: own Token) { id[Token](x) }"},
		{"inferred uncopyable", "CONSTRAINT_UNSATISFIED", "struct Token nocopy { x: i32 }\nfunc f(x: own Token) { lib.Id(x) }"},
	} {
		t.Run(tc.name, func(t *testing.T) { check(t, tc.src, tc.code) })
	}
}
