package tests

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/testrun"
)

// Each interpreted trial repeats discovery without parsing declarations. A
// guest edits its own disposable project during the first run. The second
// run must notice any edit that changes the ordered inventory, and only
// those edits.
func TestSelfhostTrialInventory(t *testing.T) {
	t.Parallel()
	std, err := filepath.Glob("../std/*.kern")
	if err != nil || len(std) == 0 {
		t.Fatalf("standard library: %v", err)
	}
	put := func(name, text string) string {
		return fmt.Sprintf("match io.write_file(%q, %q) { Ok(u) => {}; Err(e) => trap() }", name, text)
	}
	remove := func(name string) string {
		return fmt.Sprintf("match io.remove_file(%q) { Ok(u) => {}; Err(e) => trap() }", name)
	}
	const (
		manifest = `{"entry":["main.kern","extra.kern"]}`
		mainFile = "module app\nimport \"lib\"\nfunc base() -> u64 { return lib.One() }\n"
		extra    = "module app\nfunc more() -> u64 { return 1u64 }\n"
		lib      = "module lib\nfunc One() -> u64 { return 1u64 }\n"
	)
	for _, c := range []struct {
		name, edit string
		changed    bool
	}{
		{"nothing", "", false},
		{"same bytes", put("lib/a.kern", lib), false},
		{"unlisted file beside an entry", put("stray.kern", "module app\nfunc base() {}\n"), false},
		{"other extension", put("lib/notes.txt", "import \"x\""), false},
		{"equivalent manifest", put("kern.mod", " "+manifest+"\n"), false},
		{"declaration", put("lib/a.kern", strings.Replace(lib, "return 1u64", "return 2u64", 1)), true},
		{"syntax after the imports", put("lib/a.kern", lib+"func {\n"), true},
		{"trailing comment", put("main.kern", mainFile+"//\n"), true},
		{"import", put("extra.kern", strings.Replace(extra, "\n", "\nimport \"std/str\"\n", 1)), true},
		{"late empty statement", put("extra.kern", strings.Replace(extra, "\n", "\n;import \"std/str\"\n", 1)), true},
		{"module name", put("lib/a.kern", strings.Replace(lib, "module lib", "module other", 1)), true},
		{"new file in an imported module", put("lib/b.kern", "module lib\n"), true},
		{"new test file", put("a_test.kern", "module app\nfunc test_a() {}\n"), true},
		{"new test file in an import", put("lib/a_test.kern", "module lib\nfunc test_a() {}\n"), true},
		{"removed import", remove("lib/a.kern"), true},
		{"removed entry", remove("extra.kern"), true},
		{"manifest order", put("kern.mod", `{"entry":["extra.kern","main.kern"]}`), true},
		{"shorter manifest", put("kern.mod", `{"entry":"main.kern"}`), true},
		{"longer manifest", put("kern.mod", `{"entry":["main.kern","extra.kern","late.kern"]}`) + "\n    " + put("late.kern", "module app\n"), true},
		{"broken manifest", put("kern.mod", "{"), true},
		{"library source", put("std/io.kern", "module io\n"), true},
		{"library comment", "edit_file(\"std/str.kern\")", true},
		{"prelude comment", "edit_file(\"std/core.kern\")", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir, write, run := selfhostJSONProject(t)
			for _, sub := range []string{"lib", "std"} {
				if err := os.Mkdir(filepath.Join(dir, sub), 0700); err != nil {
					t.Fatal(err)
				}
			}
			for _, path := range std {
				text, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				write("std/"+filepath.Base(path), string(text))
			}
			write("kern.mod", manifest)
			write("main.kern", mainFile)
			write("extra.kern", extra)
			write("lib/a.kern", lib)
			// The unusual layouts load the whole project instead.
			write("main_test.kern", "module app\n;import \"std/io\"\nimport \"std/str\"\n"+`
func edit_file(path: view[]u8) {
    match io.read_file(path) {
        Ok(data) => {
            data.extend("// edited\n")
            match io.write_file(path, data.as_view()) { Ok(u) => {}; Err(e) => trap() }
        }
        Err(e) => trap()
    }
}
func test_edit() {
    expect(base() + more() == 2u64 && str.equal("a", "a"))
    `+c.edit+"\n}\n")
			args := []string{"test", "--std", filepath.Join(dir, "std"), "--opt=debug", "--det-runs=2"}
			for _, layout := range []string{"fallback", "headers"} {
				if layout == "headers" {
					// Restore the project, with every import on its own line.
					text, err := os.ReadFile(filepath.Join(dir, "main_test.kern"))
					if err != nil {
						t.Fatal(err)
					}
					write("main_test.kern", strings.Replace(string(text), "\n;import", "\nimport", 1))
					write("kern.mod", manifest)
					write("main.kern", mainFile)
					write("extra.kern", extra)
					write("lib/a.kern", lib)
					for _, added := range []string{"lib/b.kern", "lib/a_test.kern", "a_test.kern", "late.kern"} {
						_ = os.Remove(filepath.Join(dir, added))
					}
					for _, name := range []string{"io.kern", "str.kern", "core.kern"} {
						text, err := os.ReadFile("../std/" + name)
						if err != nil {
							t.Fatal(err)
						}
						write("std/"+name, string(text))
					}
				}
				if c.changed {
					if d := run(3, nil, args...); len(d) != 1 || d[0].Code != "INTERNAL" {
						t.Fatalf("%s: %+v", layout, d)
					}
					continue
				}
				var got testrun.Result
				run(0, &got, args...)
				if len(got.Tests) != 1 || got.Tests[0].DetSched == nil || got.Tests[0].DetSched.Passed != 2 {
					t.Fatalf("%s: %+v", layout, got)
				}
			}
		})
	}
}

// An application can also change between its compilation and its launch.
// The driver starts its child through argv[0], so a script can edit there.
func TestSelfhostTrialApplication(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, script string
		ok           bool
	}{
		{"unchanged", ":", true},
		{"source", "echo '//' >> app.kern", false},
		{"library", "echo '//' >> std/io.kern", false},
		{"prelude", "echo '//' >> std/core.kern", false},
		{"manifest", `echo '{"entry":["app.kern","more.kern"]}' > kern.mod`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir, write, _ := selfhostJSONProject(t)
			if err := os.CopyFS(filepath.Join(dir, "std"), os.DirFS("../std")); err != nil {
				t.Fatal(err)
			}
			write("kern.mod", `{"entry":"app.kern"}`)
			write("app.kern", "module app\nimport \"std/io\"\nfunc main() { print_u64(u64(io.args().len())) }\n")
			write("more.kern", "module app\n")
			bin := frontBinary(t)
			shim := filepath.Join(dir, "shim")
			script := fmt.Sprintf("#!/bin/sh\n%s\nexec '%s' \"$@\"\n", c.script, bin)
			if err := os.WriteFile(shim, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			for _, level := range []string{"debug", "release"} {
				write("kern.mod", `{"entry":"app.kern"}`)
				cmd := exec.Command(bin)
				cmd.Args = []string{shim, "dev", "--stdio", "--engine=interp", "--opt=" + level, "--std", filepath.Join(dir, "std")}
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "KERN_ROOT="+selfhostRoot(t), "TMPDIR="+dir)
				cmd.Stdin = strings.NewReader("run {\"engine\":\"interp\"}\n")
				out, err := cmd.CombinedOutput()
				if got := strings.Contains(string(out), `"run":{"engine":"interp"`) && strings.Contains(string(out), `"stdout":"1"`); got != c.ok {
					t.Fatalf("%s: ran %v, want %v: %v\n%s", level, got, c.ok, err, out)
				}
				if !c.ok && !strings.Contains(string(out), "interpreter could not load the application snapshot") {
					t.Fatalf("%s: %s", level, out)
				}
			}
		})
	}
}

func selfhostRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}
