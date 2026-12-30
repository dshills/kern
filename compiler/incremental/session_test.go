package incremental

import (
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

func TestSessionEdits(t *testing.T) {
	var s Session
	cfg := Config{Opt: "debug", Env: "hosted", Target: "aarch64-apple-macosx"}
	fs := files(utilSrc, geoSrc, appSrc)
	check := func(label string, hits int, fresh bool, rechecked ...string) {
		t.Helper()
		got, st, err := s.Check(fs, cfg)
		if err != nil || !same(t, got, full(fs)) {
			t.Fatalf("%s: %v, got %v, want %v", label, err, got, full(fs))
		}
		if st.Hits != hits || !slices.Equal(st.Rechecked, rechecked) || st.Modules != hits+len(rechecked) {
			t.Fatalf("%s: %+v", label, st)
		}
		if (s.Program() != nil) != fresh {
			t.Fatalf("%s: fresh program = %v", label, !fresh)
		}
	}
	check("initial", 0, true, "app", "geo", "util")
	// The consumer may mutate a handed-off program. It must never be
	// shared with a later resolution or used to reconstruct cached results.
	delete(s.Program().Modules, "util")
	check("same", 3, false)
	fs[0].Bytes = []byte(strings.Replace(utilSrc, "x + x", "x * 2u64", 1))
	check("body", 2, true, "util")
	if s.Program().Modules["util"] == nil {
		t.Fatal("reused a previous program")
	}
	fs[0].Bytes[strings.Index(string(fs[0].Bytes), "3u64")] = '4'
	check("interface", 0, true, "app", "geo", "util")
	fs[1].Bytes = []byte("module geo\nfunc broken(")
	check("syntax error", 0, false)
	fs[1].Bytes = []byte(strings.Replace(geoSrc, "util.Twice", "util.Missing", 1))
	check("resolve error", 0, false)
	fs[1].Bytes = []byte(geoSrc)
	check("revert", 3, false)

	fs = append(fs, &source.File{Name: "app_test.kern", Bytes: []byte("module app\nfunc test_sample() {}\n")})
	check("add test", 2, true, "app")
	fs[3].Name = "other_test.kern"
	check("rename test", 2, true, "app")
	fs = fs[:3]
	check("remove test", 2, true, "app")

	fs = []*source.File{fs[0], {Name: "app.kern", Bytes: []byte("module app\nimport \"pkg/util\"\nfunc main() -> i32 { return i32(util.Twice(1u64)) }\n")}}
	check("drop imported module", 1, true, "app")
	if len(s.entries) != 2 {
		t.Fatal("removed module retained")
	}
	check("nested import", 2, false)
	fs = files(utilSrc, geoSrc, appSrc)
	check("reintroduce module", 0, true, "app", "geo", "util")
	cfg.Opt = "release"
	check("configuration", 0, true, "app", "geo", "util")
	check("same configuration", 3, false)
}

func TestSessionErrors(t *testing.T) {
	var s Session
	broken := strings.Replace(appSrc, "v.push(n)", "w := v\n    v.push(n)", 1)
	fs := files(utilSrc, geoSrc, broken)
	want := full(fs)
	if len(want) == 0 {
		t.Fatal("expected a use-after-move error")
	}
	for i, hits := range []int{0, 3, 2} {
		if i == 2 {
			fs[0].Bytes = append(fs[0].Bytes, '\n')
		}
		ds, st, err := s.Check(fs, Config{})
		if err != nil || !same(t, ds, want) || st.Hits != hits || s.Program() != nil {
			t.Fatalf("iteration %d: %v, %v, %+v", i, err, ds, st)
		}
		ds[0].Message = "changed"
		st.Ifaces["app"] = "changed"
	}
	fs[2].Bytes = []byte(appSrc)
	if ds, st, err := s.Check(fs, Config{}); err != nil || len(ds) != 0 || st.Hits != 2 || s.Program() == nil {
		t.Fatalf("repair: %v, %v, %+v", err, ds, st)
	}
}

func TestDetachDiagnostics(t *testing.T) {
	i := 1
	d := diag.Diagnostic{Related: []diag.Related{{Start: 3}}, OpIndex: &i, Fix: &diag.StructuredEdit{Ops: []diag.StructuredEditOp{
		diag.Replace("x", diag.Span{Start: 4}, "y"), diag.InsertAt("x", 5, "z"),
	}}}
	ds := []diag.Diagnostic{d}
	detachDiagnostics(ds)
	ds[0].Related[0].Start = 0
	*ds[0].OpIndex = 0
	ds[0].Fix.Ops[0].Span.Start = 0
	*ds[0].Fix.Ops[1].At = 0
	if d.Related[0].Start != 3 || i != 1 || d.Fix.Ops[0].Span.Start != 4 || *d.Fix.Ops[1].At != 5 {
		t.Fatal("caller changed cached diagnostics")
	}
}

func BenchmarkSession(b *testing.B) {
	cfg := Config{Opt: "debug", Env: "hosted"}
	for _, name := range []string{"unchanged", "body", "full"} {
		b.Run(name, func(b *testing.B) {
			var s Session
			a := files(utilSrc, geoSrc, appSrc)
			z := files(strings.Replace(utilSrc, "x + x", "x * 2u64", 1), geoSrc, appSrc)
			if ds, _, err := s.Check(a, cfg); err != nil || len(ds) > 0 {
				b.Fatal(err, ds)
			}
			b.ReportAllocs()
			for b.Loop() {
				if name == "full" {
					if ds := full(a); len(ds) > 0 {
						b.Fatal(ds)
					}
					continue
				}
				if name == "body" {
					a, z = z, a
				}
				if ds, _, err := s.Check(a, cfg); err != nil || len(ds) > 0 {
					b.Fatal(err, ds)
				}
			}
		})
	}
}
