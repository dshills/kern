package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/diag"
)

func TestSelfhostCheckCacheInventory(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	if ds := run(2, nil, "check", "--cache="); len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
		t.Fatalf("empty cache: %+v", ds)
	}
	if err := os.Mkdir(filepath.Join(dir, "dep"), 0700); err != nil {
		t.Fatal(err)
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", "module app\nimport \"dep\"\nfunc main() { print_u64(dep.Read()) }\n")
	const dep = "module dep\nfunc Read() -> u64 { return 42u64 }\n"
	write("dep/lib.kern", dep)
	const flag = "--cache=private checks"
	cache := filepath.Join(dir, "private checks", "kern-check-v1")
	check := func(status int) {
		t.Helper()
		var full, cached diag.CheckResult
		want := run(status, &full, "check")
		got := run(status, &cached, "check", flag)
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(cached, full) {
			t.Fatalf("cached %+v %v, fresh %+v %v", cached, got, full, want)
		}
	}
	check(0)
	entries, err := filepath.Glob(filepath.Join(cache, "*.graph"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("graph cache: %v, %v", entries, err)
	}
	entry := entries[0]
	read := func() []byte {
		t.Helper()
		data, err := os.ReadFile(entry)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	original := read()
	epoch := time.Unix(100, 0)
	if err := os.Chtimes(entry, epoch, epoch); err != nil {
		t.Fatal(err)
	}
	check(0)
	if st, err := os.Stat(entry); err != nil || !st.ModTime().Equal(epoch) {
		t.Fatalf("a hit rewrote the cache: %v, %v", st, err)
	}
	// Damage the stored inventory, keeping its length. Recovery should
	// recompute the graph without trusting any damaged paths.
	bad := bytes.Clone(original)
	bad[len(bad)-1] ^= 1
	if err := os.WriteFile(entry, bad, 0600); err != nil {
		t.Fatal(err)
	}
	check(0)
	if !bytes.Equal(read(), original) {
		t.Fatal("did not repair damaged inventory")
	}
	path := filepath.Join(dir, "dep", "lib.kern")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	write("dep/lib.kern", "module dep\nfunc Read() -> u64 { return false }\n")
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	check(2)
	if !bytes.Equal(read(), original) {
		t.Fatal("failed check replaced the last good inventory")
	}
	write("dep/lib.kern", dep)
	check(0)
	for _, extra := range []string{"new_test.kern", "dep/new_test.kern", "dep/extra.kern"} {
		module := "app"
		if filepath.Dir(extra) == "dep" {
			module = "dep"
		}
		write(extra, "module "+module+"\nfunc broken() { missing() }\n")
		check(2)
		write(extra, "module "+module+"\nfunc added() {}\n")
		check(0)
		check(0)
		if err := os.Remove(filepath.Join(dir, extra)); err != nil {
			t.Fatal(err)
		}
		check(0)
	}
	// A directory that cannot hold entries is a miss. A symlink in
	// place of the private cache must not populate its destination.
	write("blocked", "keep")
	run(0, new(any), "check", "--cache=blocked")
	dst := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "other"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dst, filepath.Join(dir, "other", "kern-check-v1")); err != nil {
		t.Fatal(err)
	}
	run(0, new(any), "check", "--cache=other")
	if files, err := os.ReadDir(dst); err != nil || len(files) != 0 {
		t.Fatalf("unexpected cache files: %v, %v", files, err)
	}
}

func TestSelfhostCheckCacheConfiguration(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	t.Setenv("PATH", t.TempDir())
	check := func(code diag.Code, flags ...string) {
		t.Helper()
		args := append([]string{"check"}, flags...)
		status := 0
		if code != "" {
			status = 2
		}
		var full diag.CheckResult
		want := run(status, &full, args...)
		if code != "" && (len(want) == 0 || want[0].Code != code) {
			t.Fatalf("want %v, got %v", code, want)
		}
		for range 2 {
			var cached diag.CheckResult
			got := run(status, &cached, append(args, "--cache=cache")...)
			if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(cached, full) {
				t.Fatalf("cached %+v %v, fresh %+v %v", cached, got, full, want)
			}
		}
	}
	const manifest = `{"entry":"app.kern"}`
	write("kern.mod", manifest)
	write("app.kern", "module app\nfunc main() { println() }\n")
	check("")
	write("kern.mod", `{"entry":"app.kern","caps":{"app":[]}}`)
	check("CAP_DENIED")
	write("kern.mod", manifest)
	write("app.kern", "module app\nimport \"std/time\"\nfunc main() { print_u64(time.wall_nanos()) }\n")
	check("")
	check("ENV_HOSTED_ONLY", "--env=freestanding")
	write("app.kern", "module app\nfunc main() {}\n")
	check("", "--env=freestanding")
	write("app.kern", "module app\nextern \"C\" func f() -> usize { return 4294967296usize }\n")
	check("", "--target=wasm64")
	check("TYPE_MISMATCH", "--target=wasm32")
	write("app.kern", "module app\nextern \"C\" func f() -> usize { return 1usize }\n")
	check("", "--target=wasm32")
	write("app.kern", "module app\nbudget { allocations 0 }\nfunc main() {}\n")
	check("")
	write("app.kern", "module app\nbudget { allocations 0 }\nfunc main() { x := Box.new(1u64) }\n")
	check("BUDGET_EXCEEDED")
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	core, err := os.ReadFile("../std/core.kern")
	if err != nil {
		t.Fatal(err)
	}
	write("lib/core.kern", string(core))
	write("app.kern", "module app\nfunc main() {}\n")
	check("", "--std", "lib")
	write("lib/core.kern", string(core)+"\nfunc broken(\n")
	check("SYNTAX", "--std", "lib")
}
