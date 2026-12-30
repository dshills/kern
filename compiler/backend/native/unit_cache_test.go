package native

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/source"
)

func TestUnitCacheIntegrity(t *testing.T) {
	dir := t.TempDir()
	c := unitCache{dir: dir, job: "clang A"}
	a, b := c.entry("IR a"), c.entry("IR b")
	if a == b || a == (unitCache{dir: dir, job: "clang B"}).entry("IR a") {
		t.Fatal("unit key must include both the job and the complete IR")
	}
	obj := filepath.Join(dir, "input.o")
	dst := filepath.Join(dir, "output.o")
	code := "fake object"
	if err := os.WriteFile(obj, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.save(obj)
		}()
	}
	wg.Wait()
	if !a.restore(dst) {
		t.Fatal("published object missing")
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != code {
		t.Fatalf("restored %q, %v", got, err)
	}
	data, err := os.ReadFile(string(a))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(string(b), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if b.restore(dst) {
		t.Fatal("accepted a different unit's valid object")
	}
	data[len(data)-1] ^= 1
	for _, bad := range [][]byte{data, data[:5]} {
		if err := os.WriteFile(string(a), bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if a.restore(dst) {
			t.Fatal("accepted a corrupt object")
		}
	}
}

func clangJobLog(t *testing.T) (string, string) {
	t.Helper()
	clang, err := exec.LookPath("clang")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs clang and a POSIX shell")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "jobs")
	t.Setenv("REAL_CLANG", clang)
	t.Setenv("JOB_LOG", log)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("KERN_NO_RUNTIME_CACHE", "")
	// Count real compiler jobs, excluding driver probes. Simulate an
	// incompatible alternate linker to exercise fallback on Linux.
	shim := `#!/bin/sh
for arg do
    case "$arg" in
        -###) break ;;
        --ld-path=*) echo retry >>"$JOB_LOG"; exit 1 ;;
        */cgu_*.ll) echo compile >>"$JOB_LOG" ;;
    esac
done
exec "$REAL_CLANG" "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "clang"), []byte(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ld.lld"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir, log
}

func TestHostedObjectReuse(t *testing.T) {
	dir, log := clangJobLog(t)
	cache := filepath.Join(dir, "private cache")
	build := func(opt string, value, jobs int) {
		t.Helper()
		src := fmt.Sprintf("module t\nfunc main() -> i32 { print_u64(%du64); return 0i32 }\n", value)
		exe := filepath.Join(dir, "program")
		ds, err := Build([]*source.File{{Name: "app.kern", Bytes: []byte(src)}}, exe, Options{Opt: opt, ObjectCache: cache})
		if err != nil || len(ds) > 0 {
			t.Fatalf("build: %v %v", err, ds)
		}
		if out, err := exec.Command(exe).Output(); err != nil || string(out) != fmt.Sprint(value) {
			t.Fatalf("program printed %q, %v, want %d", out, err, value)
		}
		lines, err := os.ReadFile(log)
		if err != nil || strings.Count(string(lines), "compile\n") != jobs {
			t.Fatalf("want %d compile jobs, log %q, %v", jobs, lines, err)
		}
		if strings.Contains(string(lines), "retry") {
			t.Fatal("changed the linker for a single unit")
		}
	}
	build("debug", 41, 1)
	build("debug", 41, 1)
	build("debug", 42, 2)
	build("release", 42, 3)
	build("release", 42, 3)
	// A file in place of the cache directory prevents caching.
	cache = log
	build("release", 42, 4)
}

func TestMultiUnitEditAndLinkerFallback(t *testing.T) {
	if runtime.NumCPU() < 2 {
		t.Skip("parallel code generation needs at least two CPUs")
	}
	dir, log := clangJobLog(t)
	const helpers = 640
	// Large enough for parallel codegen. Retain every helper with a
	// recursive edge so the release inliner cannot absorb it.
	var src strings.Builder
	src.WriteString("module t\n")
	for i := range helpers {
		fmt.Fprintf(&src, "func helper%d(x: u64) -> u64 { if x == 0u64 { return x }; return helper%d(x - 1u64) + 1u64 }\n", i, i)
	}
	src.WriteString("func main() -> i32 {\n")
	for i := range helpers {
		fmt.Fprintf(&src, "print_u64(helper%d(1u64))\n", i)
	}
	src.WriteString("return 0i32\n}\n")
	exe := filepath.Join(dir, "multi")
	opts := Options{Opt: "release", ObjectCache: filepath.Join(dir, "objects")}
	build := func(body, want string) int {
		t.Helper()
		ds, err := Build([]*source.File{{Name: "multi.kern", Bytes: []byte(body)}}, exe, opts)
		if err != nil || len(ds) > 0 {
			t.Fatalf("multi-unit build: %v %v", err, ds)
		}
		lines, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" && !strings.Contains(string(lines), "retry") {
			t.Fatal("alternate linker not tried")
		}
		if out, err := exec.Command(exe).Output(); err != nil || string(out) != want {
			t.Fatalf("executable printed %q, %v", out, err)
		}
		return strings.Count(string(lines), "compile\n")
	}
	before := build(src.String(), strings.Repeat("1", helpers))
	if before < 2 {
		t.Fatal("expected multiple units")
	}
	// Change only an argument in main, preserving source locations.
	edited := strings.Replace(src.String(), "helper0(1u64)", "helper0(2u64)", 1)
	if added := build(edited, "2"+strings.Repeat("1", helpers-1)) - before; added != 1 {
		t.Fatalf("one edited unit triggered %d compile jobs", added)
	}
}

func TestDevSingleLinkerFallback(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux debug linker")
	}
	dir, log := clangJobLog(t)
	opts := Options{Opt: "debug", ObjectCache: filepath.Join(dir, "objects"), DevUnits: &llvm.DevUnits{}}
	exe := filepath.Join(dir, "app")
	src := []*source.File{{Name: "app.kern", Bytes: []byte("module app\nfunc main() -> i32 { print_u64(7u64); return 0i32 }\n")}}
	ds, err := Build(src, exe, opts)
	if err != nil || len(ds) > 0 {
		t.Fatal(ds, err)
	}
	if out, err := exec.Command(exe).Output(); err != nil || string(out) != "7" {
		t.Fatal(err, string(out))
	}
	if lines, err := os.ReadFile(log); err != nil || !strings.Contains(string(lines), "retry") {
		t.Fatal(err, string(lines))
	}
}
