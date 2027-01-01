package tests

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/lexer"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/testrun"
)

func TestSelfhostSiblingDiscovery(t *testing.T) {
	t.Run("unrelated_test_sibling_ignored", func(t *testing.T) {
		dir, write, run := selfhostJSONProject(t)
		const (
			entrySrc = "module m\nfunc value() -> u64 { return 42u64 }\nfunc main() {}\n"
			matchSrc = "module m\nfunc test_ok() { expect(value() == 42u64) }\n"
			// Lexically valid with a valid module header, but a syntactically broken body.
			otherBroken = "module other\nfunc broken() { return + }\n"
			matchBroken = "module m\nfunc broken() { return + }\n"
		)

		if _, lexErrs := lexer.Lex([]byte(otherBroken)); len(lexErrs) != 0 {
			t.Fatalf("fixture must be lexically valid, got %+v", lexErrs)
		}
		if _, parseErrs := parser.Parse(&source.File{Name: "b_test.kern", Bytes: []byte(otherBroken)}); len(parseErrs) == 0 {
			t.Fatal("fixture body must be syntactically invalid")
		}

		write("a.kern", entrySrc)
		write("a_test.kern", matchSrc)
		write("b_test.kern", otherBroken)

		// Reference Go loader ignores sibling test files that declare another module.
		pr := project.LoadTests(dir, []string{"a.kern"})
		wantFiles := []string{"a.kern", "a_test.kern"}
		if len(pr.Diags) != 0 || !reflect.DeepEqual(pr.Names(), wantFiles) {
			t.Fatalf("Go LoadTests: files=%v diags=%+v, want files=%v no diags", pr.Names(), pr.Diags, wantFiles)
		}

		var tr testrun.Result
		run(0, &tr, "test", "a.kern")
		if !tr.OK() || tr.Summary.Pass != 1 || len(tr.Tests) != 1 || tr.Tests[0].Name != "m.test_ok" {
			t.Fatalf("selfhost test: unexpected result %+v", tr)
		}

		const cacheFlag = "--cache=check-cache"
		var fresh, cached diag.CheckResult
		run(0, &fresh, "check", "a.kern")
		if !reflect.DeepEqual(fresh.Files, wantFiles) {
			t.Fatalf("selfhost check: files=%v, want %v", fresh.Files, wantFiles)
		}
		// Warm the check cache and verify a repeat cached check matches fresh output.
		for range 2 {
			cached = diag.CheckResult{}
			run(0, &cached, "check", cacheFlag, "a.kern")
			if !reflect.DeepEqual(cached, fresh) {
				t.Fatalf("cached check=%+v, fresh=%+v", cached, fresh)
			}
		}
		graphs, err := filepath.Glob(filepath.Join(dir, "check-cache", "kern-check-v1", "*.graph"))
		if err != nil || len(graphs) != 1 {
			t.Fatalf("expected 1 cached graph entry, got %v, %v", graphs, err)
		}

		dev := nativeDev(t, dir, "--stdio", "a.kern")
		for range 2 {
			if r := dev("check"); !r.OK {
				t.Fatal(r.Diagnostics)
			}
		}
		// Changing b_test.kern from module other to matching module m must invalidate
		// the cached check and report the syntax error in b_test.kern.
		write("b_test.kern", matchBroken)
		var cachedBroken, freshBroken diag.CheckResult
		gotCached := run(2, &cachedBroken, "check", cacheFlag, "a.kern")
		gotFresh := run(2, &freshBroken, "check", "a.kern")
		if !reflect.DeepEqual(gotCached, gotFresh) || !reflect.DeepEqual(cachedBroken, freshBroken) {
			t.Fatalf("cached=%+v %+v, fresh=%+v %+v", cachedBroken, gotCached, freshBroken, gotFresh)
		}
		if r := dev("check"); r.OK || !reflect.DeepEqual(r.Diagnostics, gotFresh) {
			t.Fatalf("warm dev check: %+v, fresh %+v", r.Diagnostics, gotFresh)
		}
		hasSyntax := false
		for _, d := range gotCached {
			if d.Code == "SYNTAX" && d.File == "b_test.kern" {
				hasSyntax = true
				break
			}
		}
		if !hasSyntax {
			t.Fatalf("expected SYNTAX diagnostic on b_test.kern, got %+v", gotCached)
		}
	})

	t.Run("imported_production_dir_wrong_module", func(t *testing.T) {
		dir, write, run := selfhostJSONProject(t)
		if err := os.Mkdir(filepath.Join(dir, "dep"), 0700); err != nil {
			t.Fatal(err)
		}
		write("a.kern", "module m\nimport \"dep\"\nfunc main() { print_u64(dep.Value()) }\n")
		write("dep/dep.kern", "module dep\nfunc Value() -> u64 { return 1u64 }\n")
		wrong := "dep/wrong.kern"
		write(wrong, "module other\nfunc Extra() -> u64 { return 2u64 }\n")

		assertMismatch := func(label string, ds []diag.Diagnostic) {
			t.Helper()
			for _, d := range ds {
				if d.Code == "MODULE_MISMATCH" && d.File == wrong {
					return
				}
			}
			t.Fatalf("%s: expected MODULE_MISMATCH on %s, got %+v", label, wrong, ds)
		}

		assertMismatch("Go Load", project.Load(dir, []string{"a.kern"}).Diags)
		assertMismatch("Go LoadTests", project.LoadTests(dir, []string{"a.kern"}).Diags)

		var checked diag.CheckResult
		assertMismatch("selfhost check", run(2, &checked, "check", "a.kern"))
		checked = diag.CheckResult{}
		assertMismatch("selfhost cached check", run(2, &checked, "check", "--cache=check-cache", "a.kern"))
		assertMismatch("selfhost test", run(2, nil, "test", "a.kern"))

		// The entry exception does not extend to an imported test sibling.
		if err := os.Rename(filepath.Join(dir, wrong), filepath.Join(dir, "dep/wrong_test.kern")); err != nil {
			t.Fatal(err)
		}
		wrong = "dep/wrong_test.kern"
		assertMismatch("Go LoadTests", project.LoadTests(dir, []string{"a.kern"}).Diags)
		assertMismatch("selfhost check", run(2, &diag.CheckResult{}, "check", "a.kern"))
		assertMismatch("selfhost test", run(2, nil, "test", "a.kern"))
	})
}
