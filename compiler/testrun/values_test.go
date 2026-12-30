package testrun

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/source"
)

// Compare every selected result to an independent, full debug compilation.
// Multiple readers share slots. Folded dependencies need tracking even when
// the initializer itself emits no instructions.
func TestSessionValues(t *testing.T) {
	files := []*source.File{
		{Name: "app.kern", Bytes: []byte(`module app
import "lib"
thread_local count: u64 = 4u64
const sign: view[]u8 = "hi"
const duplicate: [2]u64 = [lib.Table[0usize], lib.Step]
func scale[T: Copy](x: T) -> u64 { return lib.Step + u64(size_of[T]()) }
func tick() -> u64 { count = count + 1u64; return count }
func apply(f: closure(u64) -> u64) -> u64 { return f(1u64) }
func unused() -> u64 { return 6u64 }
`)},
		{Name: "lib/data.kern", Bytes: []byte(`module lib
const Step: u64 = 2u64
const Table: [2]u64 = [Step, 8u64]
const Twice: u64 = Step + Step
const Spare: u64 = 7u64
`)},
		{Name: "app_test.kern", Bytes: []byte(`module app
import "lib"
func test_a() { print_u64(scale(0u8)); print_u64(lib.Twice) }
func test_b() { print_u64(duplicate[0usize]); print_u64(lib.Table[0usize]) }
func test_c() { print_u64(tick()); print_u64(count) }
func test_d() { print_u64(apply(|x| x + count)) }
func test_e() { print_str(sign) }
func test_f() { print_u64(0u64) }
`)},
	}
	var session Session
	var checks incremental.Session
	o := Options{Timeout: 3 * time.Second}
	edit := func(i int, from, to string) {
		t.Helper()
		old := string(files[i].Bytes)
		if strings.Count(old, from) != 1 {
			t.Fatal(from)
		}
		files[i].Bytes = []byte(strings.Replace(old, from, to, 1))
	}
	run := func(values, bodies, selected string) {
		t.Helper()
		p, ds, err := session.Prepare(&checks, files, incremental.Config{}, nil, o)
		if err != nil || len(ds) > 0 {
			t.Fatal(ds, err)
		}
		p.Selection = &Selection{}
		got, ds, err := p.RunAffected()
		if err != nil || len(ds) > 0 || !got.OK() {
			t.Fatal(ds, err, got)
		}
		if !slices.Equal(p.Stats.Initializers, strings.Fields(values)) || !slices.Equal(p.Stats.Functions, strings.Fields(bodies)) || (values != "" || bodies != "") && p.IR.Hits == 0 {
			t.Fatalf("want %s %s, got %+v %+v", values, bodies, p.Stats, p.IR)
		}
		fresh := o
		fresh.Configs = []Config{{Engine: "interp", Opt: "debug"}}
		want, ds, err := Execute(files, fresh)
		if err != nil || len(ds) > 0 || !want.OK() {
			t.Fatal(ds, err, want)
		}
		if len(got.Tests) != len(selected) || len(want.Tests) != len(selected)+p.Omitted {
			t.Fatalf("want %s, got %+v", selected, p.Selection)
		}
		for i, c := range selected {
			a, b := got.Tests[i], want.Tests[c-'a']
			if a.Name != b.Name || a.Runs[0].Stdout != b.Runs[0].Stdout || a.Loc != b.Loc {
				t.Fatalf("got %+v want %+v", a, b)
			}
			if len(selected) < 6 && bodies == "" && len(strings.Fields(values)) == 1 {
				path := p.Selection.Reasons[a.Name].Path
				if len(path) < 2 || path[len(path)-1] != values {
					t.Fatalf("missing value path: %+v", p.Selection)
				}
			}
		}
		for i, g := range session.level.mod.Globals {
			if g.ID < 0 || g.ID >= 3 || i > 0 && g.ID <= session.level.mod.Globals[i-1].ID {
				t.Fatal("bad slot", i, g)
			}
		}
	}
	run("", "", "abcdef")
	edit(1, "= 2u64", "= 5u64")
	run("lib.Step", "", "ab")
	edit(0, "= 4u64", "= 9u64")
	run("app.count", "", "cd")
	edit(0, "count + 1u64", "count + 3u64")
	run("", "app.tick", "c")
	edit(1, "Step + Step", "Step * Step")
	run("lib.Twice", "", "a")
	edit(0, `"hi"`, `"hello"`)
	run("app.sign", "", "e")
	edit(0, "lib.Step + u64", "lib.Step * u64")
	edit(1, "= 5u64", "= 3u64")
	edit(0, "= 9u64", "= 1u64")
	run("app.count lib.Step", "app.scale", "abcd")
	edit(1, "= 7u64", "= 6u64")
	run("lib.Spare", "", "abcdef")
	edit(2, "print_u64(0u64)", "print_u64(lib.Spare + scale(0u32))")
	run("", "app.test_f", "f")
	edit(1, "= 3u64", "= 2u64")
	run("lib.Step", "", "abf")
	edit(1, "[Step, 8u64]", "[1u64, 8u64]")
	run("lib.Table", "", "b")
	edit(0, "lib.Table[0usize], lib.Step", "lib.Table[0usize], 1u64")
	run("app.duplicate", "", "b")
	edit(1, "= 2u64", "= 6u64")
	run("lib.Step", "", "af")
	edit(1, "[1u64, 8u64]", "[Step + 1u64, 8u64]")
	run("lib.Table", "", "b")
	edit(1, "[Step + 1u64, 8u64]", "[Step, 8u64]")
	run("lib.Table", "", "b")
	run("", "", "abcdef")
}
