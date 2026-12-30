package testrun

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/source"
)

// Compare the selected tests with an independent full compilation after
// each edit, including trap positions, stdout and property counterexamples.
func TestSessionBatch(t *testing.T) {
	files := []*source.File{
		{Name: "app.kern", Bytes: []byte(`module app
import "lib"
func both(x: u64) -> u64 { return lib.Value(x) + offset() }
func offset() -> u64 { return 1u64 }
func other() -> u64 { return 8u64 }
func unused() -> u64 { return 5u64 }
`)},
		{Name: "lib/value.kern", Bytes: []byte(`module lib
func Value(x: u64) -> u64 { return x + 2u64 }
`)},
		{Name: "app_test.kern", Bytes: []byte(`module app
import "lib"
func test_a() { expect(both(1u64) == 4u64) }
func test_b() { print_u64(lib.Value(4u64)) }
func test_c() { print_u64(other()) }
func test_d() { expect(true) }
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
	canonical := func(test TestResult) string {
		t.Helper()
		for i := range test.Runs {
			test.Runs[i].Millis = 0
		}
		b, err := json.Marshal(test)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	run := func(names, selected string, rebuilt int) {
		t.Helper()
		p, ds, err := session.Prepare(&checks, files, incremental.Config{}, nil, o)
		if err != nil || len(ds) > 0 {
			t.Fatalf("prepare: %+v %v", ds, err)
		}
		r, ds, err := p.RunAffected()
		if err != nil || len(ds) > 0 {
			t.Fatalf("run: %+v %v", ds, err)
		}
		if !slices.Equal(p.Stats.Functions, strings.Fields(names)) || rebuilt > 0 && (p.IR.Hits == 0 || p.IR.Functions-p.IR.Hits != rebuilt) {
			t.Fatalf("want %s and %d rebuilt, got %+v %+v", names, rebuilt, p.Stats, p.IR)
		}
		fresh := o
		fresh.Configs = []Config{{Engine: "interp", Opt: "debug"}}
		ref, ds, err := Execute(files, fresh)
		if err != nil || len(ds) > 0 {
			t.Fatalf("fresh: %+v %v", ds, err)
		}
		if len(r.Tests) != len(selected) || p.Omitted != len(ref.Tests)-len(selected) {
			t.Fatalf("expected %s, got %+v", selected, r.Tests)
		}
		for i, c := range selected {
			want := ref.Tests[c-'a']
			if canonical(r.Tests[i]) != canonical(want) {
				t.Fatalf("got %s want %s", canonical(r.Tests[i]), canonical(want))
			}
		}
	}
	run("", "abcd", 0)
	edit(0, "+ offset()", "- offset()")
	edit(0, "return 1u64", "return 2u64")
	edit(1, "+ 2u64", "+ 6u64")
	run("app.both app.offset lib.Value", "ab", 3) // a fails, b shares a dependency
	edit(0, "8u64", "9u64")
	edit(2, "expect(true)", "expect(1 == 1)")
	run("app.other app.test_d", "acd", 2) // a still fails
	edit(0, "- offset()", "+ offset()")
	edit(1, "+ 6u64", "+ 1u64")
	run("app.both lib.Value", "ab", 2)
	// Grow one body, shifting several other functions and a failing test.
	edit(2, "expect(both", "print_u64(0u64); expect(both")
	edit(2, "print_u64(other())", "expect(other() == 8u64)")
	run("app.test_a app.test_c", "ac", 4)
	run("", "abcd", 0)
	edit(0, "9u64", "8u64")
	edit(0, "5u64", "7u64")
	run("app.other app.unused", "abcd", 1) // no IR for unused, run all for unknown caller
	// A broken edit must never publish the valid half of a batch.
	edit(0, "return 2u64", "return 3u64")
	edit(1, "+ 1u64", "+ missing")
	if _, ds, err := session.Prepare(&checks, files, incremental.Config{}, nil, o); err != nil || len(ds) == 0 {
		t.Fatalf("want error: %v %v", ds, err)
	}
	edit(1, "+ missing", "+ 0u64")
	run("app.offset lib.Value", "ab", 2)
}
