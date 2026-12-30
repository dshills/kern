package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
)

func TestSelfhostResolve(t *testing.T) {
	bin := frontBinary(t)
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, dir string, status int, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"resolve", "--std", std}, args...)...)
		cmd.Dir = dir
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status {
			t.Fatalf("resolve %v: expected %d, got %v; %.480s %.300s", args, status, err, stderr.String(), stdout.String())
		}
		if status == 0 {
			if stderr.Len() > 0 || !strings.Contains(stdout.String(), "declarations=") || !strings.Contains(stdout.String(), " bindings=") {
				t.Fatalf("unexpected success output: %.400s %.300s", stdout.String(), stderr.String())
			}
			return stdout.String()
		}
		if stdout.Len() != 0 {
			t.Fatal("partial output on failure")
		}
		return stderr.String()
	}
	write := func(t *testing.T, files map[string]string) string {
		t.Helper()
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		for file, src := range files {
			path := filepath.Join(dir, file)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	t.Run("compiler", func(t *testing.T) {
		for _, args := range [][]string{nil, {"--release"}} {
			s := run(t, "../selfhost", 0, args...)
			for _, name := range []string{"main.kern", "syntax/file.kern", "resolve/walk.kern", "core.kern", "json.kern", "io.kern", "str.kern", "resolve/name_table.kern"} {
				if strings.Count(s, "/"+name+"\n") != 1 {
					t.Fatalf("expected exactly one %s: %s", name, s)
				}
			}
			t.Log(s[strings.LastIndex(s, "declarations="):])
		}
	})
	t.Run("bindings", func(t *testing.T) {
		files := map[string]string{
			"kern.mod":                 "{\"entry\":[\"src/main.kern\",\"src/other.kern\"]}",
			"src/main.kern":            "module app\nimport \"pkg/\\x6cib\"\nimport \"dep\"\nfunc main() { caller() }\n",
			"src/other.kern":           "module app\nfunc caller() { x := lib.Read(); if true { x := x + dep.N; print_u64(x) }; print_u64(x) }\n",
			"pkg/lib/a.kern":           "module lib\nimport \"dep\"\nfunc Read() -> u64 { return helper() }\n",
			"pkg/lib/b.kern":           "module lib\nfunc helper() -> u64 { return dep.N }\n",
			"pkg/lib/unused_test.kern": "intentionally invalid",
			"dep/nums.kern":            "module dep\nconst N: u64 = 1u64\n",
			"src/unused.kern":          "intentionally invalid",
		}
		dir := write(t, files)
		pr := project.Load(dir, nil)
		if len(pr.Diags) != 0 {
			t.Fatal(pr.Diags)
		}
		if ds := resolve.Resolve(pr.Files).Diags; len(ds) != 0 {
			t.Fatal(ds)
		}
		output := run(t, filepath.Join(dir, "src"), 0, "--bindings")
		if again := run(t, dir, 0, "--bindings", "./src/main.kern", "src/../src/other.kern"); again != output {
			t.Fatal("manifest and explicit entry bindings differ")
		}
		for _, file := range pr.Files {
			if strings.Count(output, "/"+file.Name+"\n") != 1 {
				t.Fatalf("expected one instance of %s", file.Name)
			}
		}
		check := func(src, expr, name, target string, offset, decl int) {
			t.Helper()
			line := fmt.Sprintf("%s:%d:%d %s -> %s:%d:%d\n", filepath.Join(dir, src), offset, offset+len(expr), name, filepath.Join(dir, target), decl, decl+len(name))
			if offset < 0 || decl < 0 || !strings.Contains(output, line) {
				t.Errorf("missing binding %q", line)
			}
		}
		const other = "src/other.kern"
		check(other, "lib.Read", "Read", "pkg/lib/a.kern", strings.Index(files[other], "lib.Read"), strings.Index(files["pkg/lib/a.kern"], "Read"))
		check("pkg/lib/a.kern", "helper", "helper", "pkg/lib/b.kern", strings.Index(files["pkg/lib/a.kern"], "helper"), strings.Index(files["pkg/lib/b.kern"], "helper"))
		check("pkg/lib/b.kern", "dep.N", "N", "dep/nums.kern", strings.Index(files["pkg/lib/b.kern"], "dep.N"), strings.Index(files["dep/nums.kern"], "N:"))
		src := files[other]
		outer, inner := strings.Index(src, "x :="), strings.LastIndex(src, "x :=")
		check(other, "x", "x", other, strings.Index(src, "x +"), outer)
		check(other, "x", "x", other, strings.Index(src, "x)"), inner)
		check(other, "x", "x", other, strings.LastIndex(src, "x)"), outer)
	})
	t.Run("project errors", func(t *testing.T) {
		for _, manifest := range []string{"{", "{}", "{\"entry\":[]}", "{\"entry\":\"../outside.kern\"}", "{\"entry\":[42]}"} {
			dir := write(t, map[string]string{"kern.mod": manifest})
			if msg := run(t, dir, 1); !strings.Contains(msg, "PROJECT_INVALID") {
				t.Fatal(msg)
			}
		}
		dir := write(t, map[string]string{"a.kern": "module one\n", "b.kern": "module two\n"})
		if msg := run(t, dir, 1, "a.kern", "b.kern"); !strings.Contains(msg, "b.kern:0:6 MODULE_MISMATCH") {
			t.Fatal(msg)
		}
		if msg := run(t, dir, 1, "absent.kern"); !strings.Contains(msg, "API_FILE_NOT_FOUND") {
			t.Fatal(msg)
		}
		if msg := run(t, dir, 2, "--bad"); !strings.Contains(msg, "usage:") {
			t.Fatal(msg)
		}
	})
	t.Run("scope corpus", func(t *testing.T) {
		for _, name := range []string{"capability_stdlib", "for_cursor", "match_binding_edit", "for_binding_edit"} {
			run(t, "run", 0, name+".kern")
		}
	})
	t.Run("shadow import", func(t *testing.T) {
		src := "module app\nimport \"lib\"\nstruct Data { item: u64 }\nfunc f(lib: Data) -> u64 { return lib.item }\n"
		dir := write(t, map[string]string{"main.kern": src, "lib/a.kern": "module lib\n"})
		pr := project.Load(dir, []string{"main.kern"})
		if len(pr.Diags) > 0 {
			t.Fatal(pr.Diags)
		}
		if ds := resolve.Resolve(pr.Files).Diags; len(ds) > 0 {
			t.Fatal(ds)
		}
		text := run(t, dir, 0, "--bindings", "main.kern")
		use, decl := strings.Index(src, "lib.item"), strings.Index(src, "lib: Data")
		want := fmt.Sprintf("main.kern:%d:%d lib -> %s:%d:%d\n", use, use+3, filepath.Join(dir, "main.kern"), decl, decl+3)
		if !strings.Contains(text, want) {
			t.Fatalf("missing local binding %q", want)
		}
	})
	for _, tc := range []struct{ name, body, lib, extra, code string }{
		{"unknown where", "struct Pair[T] { a: T }\nimpl Pair[T] { func first(view self) -> T where U: Copy { return copy(self.a) } }", "", "", "NAME_UNRESOLVED"},
		{"unknown qualifier", "func f(x: absent.Value) {}", "", "", "NAME_UNRESOLVED"},
		{"qualified missing type", "import \"lib\"\nfunc f(x: lib.Absent) {}", "module lib", "", "NAME_UNRESOLVED"},
		{"private constant", "import \"lib\"\nfunc f() -> u64 { return lib.hidden }", "module lib\nconst hidden: u64 = 1u64", "", "NAME_PRIVATE"},
		{"private unicode", "import \"lib\"\nfunc f(){ lib.Δ() }", "module lib\nfunc Δ() {}", "", "NAME_PRIVATE"},
		{"test only", "import \"extra\"", "", "module extra", "MODULE_NOT_FOUND"},
		{"bare intrinsic", "func f() { x := len }", "", "", "NAME_UNRESOLVED"},
		{"marker as type", "func f(x: Copy) {}", "", "", "NAME_UNRESOLVED"},
		{"loop escape", "func f(){ for i in 0usize..3usize {} ; y := i }", "", "", "NAME_UNRESOLVED"},
		{"match escape", "func f(x: Option[u64]) { match x { Some(v) => {} ; None => {} }; y := v }", "", "", "NAME_UNRESOLVED"},
		{"missing", "import \"missing\"", "", "", "MODULE_NOT_FOUND"},
		{"traversal", "import \"pkg/../bad\"", "", "", "MODULE_NOT_FOUND"},
		{"unknown std", "import \"std/nosuch\"", "", "", "NAME_UNRESOLVED"},
		{"wrong module", "import \"lib\"", "module other", "", "MODULE_MISMATCH"},
		{"cycle", "import \"lib\"", "module lib\nimport \"extra\"", "module extra\nimport \"lib\"", "NAME_UNRESOLVED"},
		{"duplicate", "import \"lib\"", "module lib\nfunc F() {}", "module lib\nfunc F() {}", "NAME_DUPLICATE"},
		{"duplicate local", "func f(){ x := 1u64; x := 2u64 }", "", "", "NAME_DUPLICATE"},
		{"shadows param", "func f(x: u64){ x := 2u64 }", "", "", "NAME_SHADOWS_PARAM"},
		{"private", "import \"lib\"\nfunc f(){ lib.secret() }", "module lib\nfunc secret() {}", "", "NAME_PRIVATE"},
		{"private type", "import \"lib\"\nfunc f(v: lib.data) {}", "module lib\nstruct data { n: u64 }", "", "NAME_PRIVATE"},
		{"wrong member", "import \"lib\"\nfunc f(){ lib.Absent() }", "module lib", "", "NAME_UNRESOLVED"},
		{"missing identifier", "func f() { x := missing }", "", "", "NAME_UNRESOLVED"},
		{"missing type", "func f(x: Missing) {}", "", "", "NAME_UNRESOLVED"},
		{"block escape", "func f(){ if true { x := 1u64 }; y := x }", "", "", "NAME_UNRESOLVED"},
		{"unbound initializer", "func f(){ x := x }", "", "", "NAME_UNRESOLVED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"main.kern": "module app\n" + tc.body + "\n"}
			if tc.lib != "" {
				files["lib/a.kern"] = tc.lib + "\n"
			}
			if tc.extra != "" {
				path := "lib/b.kern"
				if tc.name == "test only" {
					path = "extra/b_test.kern"
				}
				if tc.name == "cycle" {
					path = "extra/b.kern"
				}
				files[path] = tc.extra + "\n"
			}
			dir := write(t, files)
			pr := project.Load(dir, []string{"main.kern"})
			ds := pr.Diags
			if len(ds) == 0 {
				ds = resolve.Resolve(pr.Files).Diags
			}
			if len(ds) == 0 || string(ds[0].Code) != tc.code {
				t.Fatalf("unexpected reference diagnostics: %v", ds)
			}
			d := ds[0]
			want := fmt.Sprintf("%s:%d:%d %s ", filepath.Join(dir, d.File), d.Span.Start, d.Span.End, d.Code)
			got := run(t, dir, 1, "main.kern")
			if !strings.HasPrefix(got, want) {
				t.Fatalf("want prefix %q, got %q", want, got)
			}
		})
	}
}
