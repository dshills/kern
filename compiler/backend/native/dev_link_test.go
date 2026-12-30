package native

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/source"
)

func TestDevLinkPlan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX linker paths")
	}
	const input = "/tmp/build dir/inputs.o"
	const out = "/tmp/app dir/output"
	const header = "Ubuntu clang version 18\nTarget: x86_64-pc-linux-gnu\nThread model: posix\nInstalledDir: /usr/bin\n"
	const job = ` "/usr/bin/ld.gold" "-pie" "-o" "/tmp/app dir/output" "crt1.o" "/tmp/build dir/inputs.o" "-lpthread" "-lm" "crtn.o"`
	const gold = "/usr/bin/ld.gold"
	p := parseLink(header+job+"\n", gold, input, out)
	if p == nil || p.linker != gold || !slices.Equal(p.before, []string{"-pie", "-o", out, "crt1.o"}) ||
		!slices.Equal(p.after, []string{"-lpthread", "-lm", "crtn.o"}) {
		t.Fatalf("unexpected plan: %+v", p)
	}
	system := strings.Replace(job, gold, "/usr/bin/ld", 1)
	if parseLink("Apple clang version 17\nConfiguration file: /x.cfg\n"+system, "", input, out) == nil {
		t.Fatal("expected a system linker job")
	}
	for _, invalid := range []string{
		"", " ", ` "`, job + "\n" + job, job + "\nclang: error: broken", system,
		strings.Replace(job, input, "other.o", 1), job + ` "` + input + `"`,
		strings.Replace(job, out, "other", 1), job + ` "-o" "extra"`,
		strings.Replace(job, `"-pie"`, "-pie", 1), job + ` "@response"`, job + ` "a\"b"`,
	} {
		if parseLink(invalid, gold, input, out) != nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	if parseLink(job, "", input, out) != nil {
		t.Fatal("accepted unexpected linker")
	}
}

// Make a valid dry run fail at the actual linker, then make the dry run
// itself unusable. Both builds must retry with the ordinary driver.
func TestDevLinkRetry(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux alternate linker")
	}
	dir, log := clangJobLog(t)
	linker := filepath.Join(dir, "ld.lld")
	fail := `#!/bin/sh
case "$3:$4" in
    */cgu_0.o:*/runtime/*.o) echo direct >>"$JOB_LOG" ;;
esac
exit 1
`
	if err := os.WriteFile(linker, []byte(fail), 0o700); err != nil {
		t.Fatal(err)
	}
	shim := `#!/bin/sh
if [ "$1" = "-###" ]; then
    for arg do
        case "$arg" in
            */inputs.o)
                echo probe >>"$JOB_LOG"
                if [ "$BAD_PLAN" = yes ]; then echo unsupported >&2; exit 0; fi
                printf ' "%s" "-o" "%s" "%s"\n' "$TEST_LINKER" "$TEST_OUTPUT" "$arg" >&2
                exit 0 ;;
        esac
    done
else
    for arg do
        case "$arg" in
            --ld-path=*) echo retry >>"$JOB_LOG"; exit 1 ;;
        esac
    done
fi
exec "$REAL_CLANG" "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "clang"), []byte(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "my program")
	t.Setenv("TEST_OUTPUT", exe)
	t.Setenv("TEST_LINKER", linker)
	stats := &ObjectStats{}
	opts := Options{Opt: "debug", ObjectCache: filepath.Join(dir, "objects"), DevUnits: &llvm.DevUnits{}, ObjectStats: stats}
	src := []*source.File{{Name: "app.kern", Bytes: []byte("module app\nfunc main() -> i32 { print_u64(9u64); return 0i32 }\n")}}
	for _, bad := range []string{"no", "yes"} {
		t.Setenv("BAD_PLAN", bad)
		ds, err := Build(src, exe, opts)
		if err != nil || len(ds) != 0 || stats.PlannedLink {
			t.Fatal(ds, err, stats)
		}
		if got, err := exec.Command(exe).Output(); err != nil || string(got) != "9" {
			t.Fatal(string(got), err)
		}
	}
	// Only the first plan should be executed, with app then runtime.
	if got, err := os.ReadFile(log); err != nil || string(got) != "probe\ndirect\nretry\nprobe\nretry\n" {
		t.Fatal(string(got), err)
	}
}
