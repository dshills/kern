package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSelfhostDevLaunchImage(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS launch reuse")
	}
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	edit := func(n int) { write("app.kern", fmt.Sprintf("module app\nfunc main(){ print_u64(%du64) }\n", n)) }
	edit(10)
	dev := nativeDevWithScratch(t, dir, dir, "--stdio", "-o", "product")
	run := func(n int, reused bool) {
		t.Helper()
		r := dev("run")
		if !r.OK || r.Result == nil || r.Result.Run == nil || r.Result.Run.Stdout != fmt.Sprint(n) || r.Result.ImageReused != reused {
			t.Fatalf("want %d image_reused=%t, got %+v %v", n, reused, r.Result, r.Diagnostics)
		}
	}
	images := func() []string {
		t.Helper()
		paths, err := filepath.Glob(filepath.Join(dir, "kern-dev-*", "suite"))
		if err != nil || len(paths) > 2 {
			t.Fatalf("retained files %v (%v)", paths, err)
		}
		return paths
	}
	run(10, false)
	run(10, true)
	if r := dev("build"); !r.OK || r.Result.ImageReused {
		t.Fatalf("build: %+v", r.Result)
	}
	product, err := os.Stat(filepath.Join(dir, "product"))
	if err != nil {
		t.Fatal(err)
	}
	original := images()
	if len(original) != 1 {
		t.Fatalf("want one private image: %v", original)
	}
	file, err := os.Stat(original[0])
	if err != nil || os.SameFile(file, product) {
		t.Fatalf("build shares retained image: %v", err)
	}
	// The published program and stale private files cannot change a rerun.
	write("product", "changed")
	run(10, true)
	edit(11)
	run(11, false)
	edit(10)
	run(10, true)
	edit(12)
	run(12, false)
	if len(images()) != 2 {
		t.Fatal("expected bounded pair of images")
	}
	edit(10)
	run(10, true)
	// Same length and permissions, different bytes.
	data, err := os.ReadFile(original[0])
	if err != nil {
		t.Fatal(err)
	}
	data[0] ^= 1
	if err := os.WriteFile(original[0], data, 0700); err != nil {
		t.Fatal(err)
	}
	run(10, false)
	run(10, true)
	for _, file := range images() {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(dir, "product"), file); err != nil {
			t.Fatal(err)
		}
	}
	run(10, false)
	if b, err := os.ReadFile(filepath.Join(dir, "product")); err != nil || string(b) != "changed" {
		t.Fatalf("modified symlink target: %v", err)
	}
}

func TestSelfhostDevLaunchRetests(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS launch reuse")
	}
	dir, write, _ := selfhostJSONProject(t)
	write("a_test.kern", "module app\nimport \"std/io\"\nfunc test_ready(){ expect(io.exists(\"ready\")) }\n")
	dev := nativeDevWithScratch(t, dir, dir, "--stdio", "a_test.kern")
	if r := dev("test"); r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Fail != 1 {
		t.Fatalf("first test %+v", r)
	}
	write("ready", "")
	if r := dev("test"); !r.OK || !r.Result.ImageReused || r.Result.Tests.Pass != 1 {
		t.Fatalf("rerun %+v", r.Result)
	}
}

func TestSelfhostDevParallelRetests(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS launch reuse")
	}
	dir, write, _ := selfhostJSONProject(t)
	write("a_test.kern", "module app\nfunc test_left(){ expect(true) }\nfunc test_right(){ expect(true) }\n")
	dev := nativeDevWithScratch(t, dir, dir, "--stdio", "a_test.kern")
	for i := 0; i < 12; i++ {
		r := dev("test")
		if !r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Pass != 2 || r.Result.ImageReused != (i != 0) {
			t.Fatalf("cycle %d: %+v %v", i, r.Result, r.Diagnostics)
		}
	}
	// A changed supervisor must be discarded even when its path is stable.
	files, err := filepath.Glob(filepath.Join(dir, "kern-dev-*", "suite"))
	if err != nil || len(files) != 1 {
		t.Fatalf("retained images %v, error %v", files, err)
	}
	if err := os.Chmod(files[0], 0600); err != nil {
		t.Fatal(err)
	}
	if r := dev("test"); !r.OK || r.Result == nil || r.Result.ImageReused || r.Result.Tests == nil || r.Result.Tests.Pass != 2 {
		t.Fatalf("changed mode: %+v %v", r.Result, r.Diagnostics)
	}
}
