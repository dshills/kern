package testrun

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/source"
)

func TestSessionSpecializations(t *testing.T) {
	files := []*source.File{
		{Name: "a.kern", Bytes: []byte(`module t
struct Meter { v: u64 }
struct Other { v: u64 }
struct Pair[T: Copy] { v: T }
interface Read { func read(view self) -> u64 }
impl Read for Meter {
    func read(view self) -> u64 { return self.v + 1u64 }
}
impl Other {
    func read(view self) -> u64 { return self.v + 8u64 }
}
impl[T: Copy] Pair[T] {
    func make(x: T) -> Pair[T] { return Pair[T] { v: x } }
    func score[U: Copy](view self, y: U) -> u64 { return width(self.v) + width(y) + 3u64 }
}
func width[T: Copy](x: T) -> u64 { return u64(size_of[T]()) + 2u64 }
func show[R: Read](v: view[R]) -> u64 { return v.read() }
func spare[T: Copy](x: T) -> u64 { return 7u64 }
`)},
		{Name: "a_test.kern", Bytes: []byte(`module t
func test_a() { m := Meter { v: 4u64 }; print_u64(show(m)) }
func test_b() { m := Other { v: 1u64 }; print_u64(m.read()) }
func test_c() { p := Pair[u8].make(0u8); print_u64(p.score(0u32)) }
func test_d() { p := Pair[u32].make(0u32); print_u64(p.score(0u8)) }
func test_e() { f := width[u8]; print_u64(f(1u8)) }
func test_f() { print_u64(6u64) }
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
	run := func(names, selected string, rebuilt int) int {
		t.Helper()
		p, ds, err := session.Prepare(&checks, files, incremental.Config{}, nil, o)
		if err != nil || len(ds) > 0 {
			t.Fatalf("prepare: %v %v", ds, err)
		}
		r, ds, err := p.RunAffected()
		if err != nil || len(ds) > 0 || !r.OK() {
			t.Fatalf("result: %+v %v %v", r, ds, err)
		}
		if !slices.Equal(p.Stats.Functions, strings.Fields(names)) || names != "" && (p.IR.Hits == 0 || rebuilt >= 0 && p.IR.Functions-p.IR.Hits != rebuilt) {
			t.Fatalf("%s: %+v %+v", names, p.Stats, p.IR)
		}
		fresh := o
		fresh.Configs = []Config{{Engine: "interp", Opt: "debug"}}
		ref, ds, err := Execute(files, fresh)
		if err != nil || len(ds) > 0 || !ref.OK() {
			t.Fatalf("fresh: %+v %v %v", ref, ds, err)
		}
		if len(selected) != len(r.Tests) || p.Omitted != len(ref.Tests)-len(selected) {
			t.Fatalf("want %s got %+v", selected, r.Tests)
		}
		for i, c := range selected {
			got, want := r.Tests[i], ref.Tests[c-'a']
			if got.Name != want.Name || got.Runs[0].Stdout != want.Runs[0].Stdout || got.Loc != want.Loc {
				t.Fatalf("got %+v want %+v", got, want)
			}
		}
		return p.IR.Functions
	}
	base := run("", "abcdef", 0)
	edit(0, "+ 1u64", "+ 5u64")
	run("t.Meter.read", "a", 1)
	edit(0, "+ 2u64", "+ 4u64")
	run("t.width", "cde", 2)
	edit(0, "+ 3u64", "+ 9u64")
	edit(0, "+ 8u64", "+ 6u64")
	run("t.Other.read t.Pair.score", "bcd", 3)
	// Adding a type later must specialize both modified definitions.
	edit(1, "print_u64(6u64)", "p := Pair[u16].make(0u16); print_u64(p.score(0u64))")
	run("t.test_f", "f", 7) // test, make, score, two widths and two size_of intrinsics
	edit(0, "+ 4u64", "+ 1u64")
	run("t.width", "cdef", 4)
	edit(1, "p := Pair[u16].make(0u16); print_u64(p.score(0u64))", "print_u64(6u64)")
	if n := run("t.test_f", "f", 1); n != base {
		t.Fatalf("retained %d stale instances", n-base)
	}
	// Edit a template with no instances, then refer to it for the first time.
	edit(0, "return 7u64", "return 9u64")
	run("t.spare", "abcdef", 0)
	edit(1, "print_u64(6u64)", "print_u64(spare(0u16))")
	run("t.test_f", "f", 2)
	edit(0, "self.v + 5u64", "self.v + 15u64")
	run("t.Meter.read", "a", -1)
	run("", "abcdef", 0)
}

func TestSessionImportedGenericMethods(t *testing.T) {
	// Both libraries export the same receiver and method names. The
	// source identity must stay stable when the IR qualifies both types.
	lib := func(module, value string) *source.File {
		return &source.File{Name: module + "/cell.kern", Bytes: []byte("module " + module + `
struct Cell[T: Copy] { V: T }
impl[T: Copy] Cell[T] {
    func Score(view self) -> u64 { return u64(size_of[T]()) + ` + value + `u64 }
}
`)}
	}
	files := []*source.File{
		{Name: "app_test.kern", Bytes: []byte(`module app
import "left"
import "right"
func test_left() { c := left.Cell[u32] { V: 0u32 }; print_u64(c.Score()) }
func test_right() { c := right.Cell[u32] { V: 0u32 }; print_u64(c.Score()) }
`)},
		lib("left", "1"), lib("right", "2"),
	}
	var session Session
	var checks incremental.Session
	run := func(name, test, want string) {
		t.Helper()
		p, ds, err := session.Prepare(&checks, files, incremental.Config{}, nil, Options{Timeout: 3 * time.Second})
		if err != nil || len(ds) > 0 {
			t.Fatalf("prepare: %v %v", ds, err)
		}
		r, ds, err := p.RunAffected()
		if err != nil || len(ds) > 0 || !r.OK() {
			t.Fatalf("run: %v %v %v", r, ds, err)
		}
		if name == "" {
			if len(r.Tests) != 2 {
				t.Fatal(r.Tests)
			}
			return
		}
		if p.Function != name || p.IR.Functions-p.IR.Hits != 1 || len(r.Tests) != 1 ||
			r.Tests[0].Name != test || r.Tests[0].Runs[0].Stdout != want {
			t.Fatalf("%s: %+v %+v %+v", name, p.Stats, p.IR, r.Tests)
		}
	}
	run("", "", "")
	files[1] = lib("left", "3")
	run("left.Cell.Score", "app.test_left", "7")
	files[2] = lib("right", "4")
	run("right.Cell.Score", "app.test_right", "8")
}
