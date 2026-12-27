package hosted

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Source is the whole runtime as one file: no include of a local file is
// left, every unit's and the header's text is in it, and the #line
// directives name the units (specs/runtime RA1). The runtime-object cache
// is keyed on this text, so an edit to any unit or to the header changes
// the key.
func TestSourceAmalgamates(t *testing.T) {
	fs := Files()
	if len(fs) < 10 {
		t.Fatalf("only %d runtime files embedded", len(fs))
	}
	for _, line := range strings.Split(Source, "\n") {
		if localInclude.MatchString(line) {
			t.Fatalf("an include of a local file is left in Source: %s", line)
		}
	}
	for name, body := range fs {
		if name == Main {
			continue
		}
		if !strings.Contains(fs[Main], `#include "`+name+`"`) {
			t.Errorf("%s is not included by %s", name, Main)
		}
		// every non-include line of the file is in Source
		for _, line := range strings.Split(body, "\n") {
			if strings.TrimSpace(line) != "" && !strings.Contains(Source, line) {
				t.Fatalf("a line of %s is missing from Source: %q", name, line)
			}
		}
		if !strings.Contains(Source, `#line 1 "`+name+`"`) {
			t.Errorf("Source has no #line directive for %s", name)
		}
	}
}

// TestRuntimeUnitInvariants compiles the amalgamated hosted runtime under
// strict warnings with a C driver that exercises internal invariants:
//   - kern_next_identity latches at 0 after wrap-around instead of reissuing tags
//   - kern_cat_json escapes ASCII control bytes (< 0x20), quotes and backslashes
//     and honors its buffer limit
//   - kern_flush_try skips flushing when kern_outlock is already held and
//     flushes once when uncontended
func TestRuntimeUnitInvariants(t *testing.T) {
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang not on PATH")
	}
	dir := t.TempDir()
	driver := `
#include <assert.h>
int main(void) {
    // 1. kern_next_identity latches at 0 after wrap-around
    atomic_store(&kern_identity, UINT32_MAX - 1u);
    assert(kern_next_identity() == UINT32_MAX - 1u);
    assert(kern_next_identity() == UINT32_MAX);
    assert(kern_next_identity() == 0u);
    assert(kern_next_identity() == 0u);
    assert(kern_next_identity() == 0u);

    // 2. kern_cat_json escapes quotes, backslashes and control bytes < 0x20
    char buf[64];
    size_t n = kern_cat_json(buf, 0, sizeof buf, "a\"b\\c\nd\te\x01\x1f\xc3\xa9");
    buf[n] = '\0';
    assert(strcmp(buf, "a\\\"b\\\\c\\u000ad\\u0009e\\u0001\\u001f\xc3\xa9") == 0);

    // limit is strictly respected, including for 6-byte escapes and n >= limit
    char small[12];
    memset(small, 'X', sizeof small);
    size_t m = kern_cat_json(small, 0, 8, "ab\ncd");
    assert(m == 2); // "ab" fits; "\u000a" needs 6 more (2+6 == 8, not < 8)
    assert(small[0] == 'a' && small[1] == 'b' && small[2] == 'X');
    assert(kern_cat_json(small, 10, 8, "z") == 10);

    // 3. kern_flush_try skips flush when kern_outlock is already held
    kern_outlen = 4;
    memcpy(kern_outbuf, "held", 4);
    atomic_store(&kern_outlock, 1u);
    kern_flush_try();
    assert(kern_outlen == 4); // untouched while held
    atomic_store(&kern_outlock, 0u);

    // and acquires + flushes when uncontended, leaving the lock held until abort
    kern_outlen = 0;
    kern_flush_try();
    assert(atomic_load(&kern_outlock) == 1u);
    atomic_store(&kern_outlock, 0u);
    return 0;
}
`
	src := filepath.Join(dir, "driver.c")
	if err := os.WriteFile(src, []byte(Source+"\n"+driver), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "driver")
	args := []string{"-Wall", "-Wextra", "-Wshadow", "-Wmissing-prototypes", "-Wstrict-prototypes", "-Wvla", "-Werror", "-o", exe, src, "-lpthread", "-lm"}
	if out, err := exec.Command(clang, args...).CombinedOutput(); err != nil {
		t.Fatalf("clang failed: %v\n%s", err, out)
	}
	if out, err := exec.Command(exe).CombinedOutput(); err != nil {
		t.Fatalf("driver failed: %v\n%s", err, out)
	}
}
