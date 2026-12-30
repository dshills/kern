package project

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A second poll with no intervening edit must settle, including while the
// project is incomplete. Compare each snapshot to normal discovery.
func pollProject(t *testing.T, w *Watcher, cwd string, named []string, changed bool) Result {
	t.Helper()
	want := LoadTests(cwd, named)
	for _, change := range []bool{changed, false} {
		got, ok := w.Poll(cwd, named)
		if ok != change || !reflect.DeepEqual(got, want) {
			t.Fatalf("Poll() = %v %v changed=%v, want %v %v changed=%v", got.Names(), got.Diags, ok, want.Names(), want.Diags, change)
		}
	}
	return want
}

func TestWatcherEdits(t *testing.T) {
	dir := tree(t, t.TempDir(), map[string]string{
		"kern.mod": `{"entry":"main.kern"}`, "main.kern": app, "lib/a.kern": lib,
	})
	var w Watcher
	before, _ := w.Poll(dir, nil)
	first := pollProject(t, &w, dir, nil, false)
	path := filepath.Join(dir, "lib", "a.kern")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		tree(t, dir, map[string]string{name: text})
		if err := os.Chtimes(filepath.Join(dir, name), info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	write("lib/a.kern", strings.Replace(lib, "1u64", "2u64", 1))
	pollProject(t, &w, dir, nil, true)
	after, _ := w.Poll(dir, nil)
	if !reflect.DeepEqual(before, first) || before.Files[0] != after.Files[0] || before.Files[1] == after.Files[1] {
		t.Fatal("retained snapshot mutated or unchanged source not reused")
	}
	write("lib/a.tmp", lib)
	pollProject(t, &w, dir, nil, false)
	if err := os.Rename(filepath.Join(dir, "lib", "a.tmp"), path); err != nil {
		t.Fatal(err)
	}
	pollProject(t, &w, dir, nil, true)
	write("lib/a.kern", lib)
	pollProject(t, &w, dir, nil, false)
}

func TestWatcherDiscovery(t *testing.T) {
	dir := t.TempDir()
	var w Watcher
	pollProject(t, &w, dir, nil, true)
	write := func(name, text string, changed bool) {
		t.Helper()
		tree(t, dir, map[string]string{name: text})
		pollProject(t, &w, dir, nil, changed)
	}
	remove := func(name string, changed bool) {
		t.Helper()
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		pollProject(t, &w, dir, nil, changed)
	}
	write("kern.mod", "{", true)
	write("kern.mod", `{"entry":"main.kern"}`, true)
	write("main.kern", app, true)
	write("lib/a.kern", "module wrong\n", true)
	write("lib/a.kern", lib, true)
	write("lib/b.kern", "module lib\n", true)
	write("lib/b.kern", "module lib\nimport \"dep\"\n", true)
	write("dep/c.kern", "module dep\n", true)
	remove("dep/c.kern", true)
	remove("lib/b.kern", true)
	write("dep/c.kern", "module dep\n", false)
	write("main.kern", "!\n", true)
	write("main.kern", app, true)
	write("kern.mod", `{"entry":"main.kern", "opt":"release"}`, true)
	write("kern.mod", `{"entry":"main.kern","opt":"release"}`, true)
	write("kernel-output", "binary", false)
	write("main_test.kern", "module other\n", false)
	write("main_test.kern", "module app\n", true)
	write("main_test.kern", "!\n", true)
	remove("main_test.kern", true)
	write("lib/lib_test.kern", "module lib\n", true)
	remove("lib/lib_test.kern", true)
	remove("main.kern", true)
	write("main.kern", app, true)
	remove("kern.mod", true)
}

func TestWatcherNearestManifest(t *testing.T) {
	dir := tree(t, t.TempDir(), map[string]string{
		"kern.mod": "", "sub/main.kern": app, "lib/a.kern": lib,
		"sub/lib/a.kern": "module lib\n",
	})
	var w Watcher
	named := []string{"sub/main.kern"}
	pollProject(t, &w, dir, named, true)
	tree(t, dir, map[string]string{"sub/kern.mod": ""})
	pollProject(t, &w, dir, named, true)
	tree(t, dir, map[string]string{"lib/a.kern": "module unused\n"})
	pollProject(t, &w, dir, named, false)
}

func TestWatcherBuild(t *testing.T) {
	dir := tree(t, t.TempDir(), map[string]string{
		"kern.mod": `{"entry":"main.kern"}`, "main.kern": app, "lib/a.kern": lib,
	})
	var w Watcher
	poll := func(changed bool) {
		t.Helper()
		got, ok := w.PollBuild(dir, nil)
		if ok != changed || !reflect.DeepEqual(got, Load(dir, nil)) {
			t.Fatalf("PollBuild() = %v changed=%v, want changed=%v", got.Names(), ok, changed)
		}
	}
	poll(true)
	tree(t, dir, map[string]string{"main_test.kern": "module app\n", "lib/a_test.kern": "module lib\n"})
	poll(false)
	tree(t, dir, map[string]string{"lib/a.kern": "module lib\n"})
	poll(true)
	tree(t, dir, map[string]string{"kern.mod": `{"entry":"main.kern","opt":"debug"}`})
	poll(true)
	poll(false)
}

func BenchmarkWatcherIdle(b *testing.B) {
	dir := b.TempDir()
	data := []byte("module main\n" + strings.Repeat("func add(x: i32) -> i32 { return x + 1i32 }\n", 20000))
	if err := os.WriteFile(filepath.Join(dir, "main.kern"), data, 0600); err != nil {
		b.Fatal(err)
	}
	var w Watcher
	named := []string{"main.kern"}
	if result, _ := w.Poll(dir, named); len(result.Diags) > 0 {
		b.Fatal(result.Diags)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, changed := w.Poll(dir, named); changed {
			b.Fatal("unexpected change")
		}
	}
}
