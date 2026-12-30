// Package rattle keeps the two benchmark drivers on the same build settings.
package rattle

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// BuildArgs uses Rattle's dev build unless release is requested. Both
// compile the same Rust-dialect source without proof checking.
func BuildArgs(name, src, output string, libs []string, release bool) []string {
	args := []string{"build", "--unproved"}
	if release {
		args = append(args, "-O3")
	}
	args = append(args, "--crate-name", name, "--output", output)
	args = append(args, libs...)
	return append(args, name+"="+src+",core,std")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Find resolves the Rattle compiler binary and standard library
// `.rti` flags. Upstream anthropics/rattle targets x86_64 Linux only.
func Find() (bin string, libArgs []string, skipReason string) {
	if (runtime.GOOS != "linux" || runtime.GOARCH != "amd64") && os.Getenv("RATTLE_BIN") == "" {
		return "", nil, fmt.Sprintf("upstream anthropics/rattle targets linux/amd64 only (host is %s/%s; set RATTLE_BIN + RATTLE_ROOT to override)", runtime.GOOS, runtime.GOARCH)
	}
	if p := os.Getenv("RATTLE_BIN"); p != "" && exists(p) {
		bin = p
	}
	if bin == "" {
		if p, err := exec.LookPath("rattle"); err == nil {
			bin = p
		}
	}
	if bin == "" {
		return "", nil, "rattle compiler not found in PATH or RATTLE_BIN"
	}
	rattleRoot := root(bin)
	crates := []string{"core", "os", "access", "heap", "global", "alloc", "std"}
	libArgs = append(libArgs, "--library-crates", strings.Join(crates, ","))
	for _, c := range crates {
		rti := filepath.Join(rattleRoot, "bazel-bin", "library", c, c+".rti")
		if !exists(rti) {
			return "", nil, fmt.Sprintf("missing %s (set RATTLE_ROOT to built anthropics/rattle checkout)", rti)
		}
		libArgs = append(libArgs, c+"="+rti)
	}
	return bin, libArgs, ""
}

func root(bin string) string {
	if path := os.Getenv("RATTLE_ROOT"); path != "" {
		return path
	}
	return filepath.Dir(filepath.Dir(bin))
}

// Version identifies the source checkout for compilers without --version.
func Version(bin string) string {
	if out, err := exec.Command(bin, "--version").Output(); err == nil && len(out) > 0 {
		line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		return line
	}
	if out, err := exec.Command("git", "-C", root(bin), "rev-parse", "--short=12", "HEAD").Output(); err == nil {
		return "checkout " + strings.TrimSpace(string(out))
	}
	return "version unavailable"
}
