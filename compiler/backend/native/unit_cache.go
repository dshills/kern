package native

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func (o Options) cacheObjects() bool {
	return o.ObjectCache != "" && o.EmitLLVM == "" && !o.Freestanding &&
		!o.Debug && !o.Sanitize && !o.TSan && len(o.ExtraSources) == 0
}

// Each entry holds one object, never a linked executable. The emitted
// unit includes its target, ABI, constants, trap spans and location IDs.
// Changes outside the unit only matter when they change those bytes.
type unitCache struct {
	dir string
	job string
}

// Use one dry run per build to include the effective cc1 options (SDK,
// target CPU, deployment target, driver configuration, etc.) without
// incorporating random temporary filenames. LLVM IR has no C headers.
func newUnitCache(base, clang string, flags []string) unitCache {
	args := append([]string{"-###", "-x", "ir"}, flags...)
	job, err := exec.Command(clang, append(args, "-", "-o", "unit.o")...).CombinedOutput()
	if err != nil {
		return unitCache{}
	}
	files := driverFiles(string(job))
	if len(files) == 0 {
		return unitCache{}
	}
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%q\x00%s", flags, job)
	for _, path := range append(files, clang) {
		fi, err := os.Stat(path)
		if err != nil {
			return unitCache{}
		}
		_, _ = fmt.Fprintf(h, "\x00%s\x00%d\x00%d", path, fi.Size(), fi.ModTime().UnixNano())
	}
	dir := filepath.Join(base, "llvm-v1")
	if os.MkdirAll(dir, 0o700) != nil {
		return unitCache{}
	}
	return unitCache{dir: dir, job: string(h.Sum(nil))}
}

type unitEntry string

// Bind the object to this key so swapping two intact entries is a miss.
func (e unitEntry) checksum(code []byte) []byte {
	h := sha256.New()
	h.Write([]byte(filepath.Base(string(e))))
	h.Write(code)
	return h.Sum(nil)
}

func (c unitCache) entry(text string) unitEntry {
	if c.dir == "" {
		return ""
	}
	h := sha256.New()
	h.Write([]byte(c.job))
	h.Write([]byte(text))
	return unitEntry(filepath.Join(c.dir, fmt.Sprintf("%x.obj", h.Sum(nil))))
}

// A truncated or damaged entry is a miss. Link from the build's private
// copy so a concurrent cache cleanup cannot remove a link input.
func (e unitEntry) restore(obj string) bool {
	if e == "" {
		return false
	}
	data, err := os.ReadFile(string(e))
	if err != nil || len(data) <= sha256.Size {
		return false
	}
	code := data[sha256.Size:]
	return bytes.Equal(data[:sha256.Size], e.checksum(code)) && os.WriteFile(obj, code, 0o600) == nil
}

// Publish the checksum and object together. Cache errors never turn a
// successful compile into a failure.
func (e unitEntry) save(obj string) {
	if e == "" {
		return
	}
	code, err := os.ReadFile(obj)
	if err != nil || len(code) == 0 {
		return
	}
	f, err := os.CreateTemp(filepath.Dir(string(e)), ".unit-")
	if err != nil {
		return
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(e.checksum(code))
	if err == nil {
		_, err = f.Write(code)
	}
	if f.Close() == nil && err == nil {
		_ = os.Rename(f.Name(), string(e))
	}
}
