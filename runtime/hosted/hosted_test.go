package hosted

import (
	"bufio"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

    // 4. SystemAllocator returns Err(OutOfMemory) (out[0]==1) for valid usize >= 2^63
    kern_sysalloc *sa = kern_sysalloc_new();
    char res[16];
    res[0] = 0;
    kern_sysalloc_alloc(sa, (int64_t)(1ull << 63), 8, res, 8, NULL);
    assert(res[0] == 1);
    res[0] = 0;
    kern_sysalloc_alloc_zeroed(sa, (int64_t)(1ull << 63), 8, res, 8, NULL);
    assert(res[0] == 1);
    // valid small alloc -> realloc to 2^63 returns OOM and preserves original block
    kern_sysalloc_alloc(sa, 16, 8, res, 8, NULL);
    assert(res[0] == 0);
    void *ptr = NULL;
    memcpy(&ptr, res + 8, sizeof ptr);
    res[0] = 0;
    kern_sysalloc_realloc(sa, ptr, 16, (int64_t)(1ull << 63), 8, res, 8, NULL);
    assert(res[0] == 1);
    kern_sysalloc_free(sa, ptr, 16, 8, NULL);

    // 5. Signal pipe atomics, held exclusion and stale-pending clearing
    assert(kern_signal_open() == 0);
    assert(kern_signal_fd() >= 0);
    assert(kern_signal_catch(4) == 0); // SIGUSR1
    assert(kern_signal_set(4, 1) == -EBUSY);
    kern_signal_close();
    // Simulate a late signal setting pending before reopen; reopen+catch must clear it
    atomic_fetch_or(&kern_sig_pending, 1u << 4);
    assert(kern_signal_open() == 0);
    assert(kern_signal_catch(4) == 0);
    assert((atomic_load(&kern_sig_pending) & (1u << 4)) == 0);
    kern_signal_close();

    // 6. Poller wait accepts UINT64_MAX timeout on macOS without -EINVAL,
    // and batched poller_set handles add/modify/delete/ENOENT/EBADF cleanly.
    int pfds[2];
    assert(pipe(pfds) == 0);
    assert(write(pfds[1], "x", 1) == 1);
    int32_t pol = kern_net_poller_new();
    assert(pol >= 0);
    assert(kern_net_poller_set(pol, pfds[0], 77u, 1) == 0);
    uint64_t ev[2] = {0, 0};
    assert(kern_net_poller_wait(pol, ev, 2, UINT64_MAX, 1) == 1);
    assert(ev[0] == 77u && (ev[1] & 1u) != 0);
    assert(kern_net_poller_set(pol, pfds[0], 0u, 0) == 0);
    assert(kern_net_poller_set(pol, pfds[0], 0u, 0) == -ENOENT);
    assert(kern_net_poller_set(pol, -1, 1u, 1) == -EBADF);
    int32_t pair[2] = {-1, -1};
    assert(kern_net_unix_pair(pair, 2) == 0);
    assert(kern_net_poller_set(pol, pair[0], 11u, 1) == 0);
    assert(kern_net_poller_set(pol, pair[0], 22u, 3) == 0);
    assert(kern_net_poller_set(pol, pair[0], 33u, 2) == 0);
    assert(kern_net_poller_wait(pol, ev, 2, 1000000000ull, 1) == 1);
    assert(ev[0] == 33u && (ev[1] & 2u) != 0);
    assert(kern_net_poller_set(pol, pair[0], 44u, 1) == 0);
    assert(kern_net_send(pair[1], "hi", 2) == 2);
    assert(kern_net_poller_wait(pol, ev, 2, 1000000000ull, 1) == 1);
    assert(ev[0] == 44u && (ev[1] & 1u) != 0);
    assert(kern_net_poller_set(pol, pair[0], 0u, 0) == 0);
    assert(kern_net_poller_set(pol, pair[0], 0u, 0) == -ENOENT);
    close(pair[0]);
    close(pair[1]);
    close(pol);
    close(pfds[0]);
    close(pfds[1]);

    // 7. Transfer chunk cap, trap record buffer room, and Shared clone/drop
    assert(kern_io_chunk((size_t)0x80000000ull) == 0x7ffff000u);
    assert(sizeof kern_record >= 640);
    uint64_t val = 0xdeadbeefcafebabeull;
    kern_shared *sh = kern_shared_new((int64_t)sizeof val, &val, NULL);
    kern_shared *sh2 = kern_shared_clone(sh, NULL);
    assert(sh2 == sh && *(uint64_t *)kern_shared_get(sh) == val);
    kern_shared_drop(sh, NULL);
    kern_shared_drop(sh2, NULL);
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

func linearGoDigits(v float64) string {
	bits := math.Float64bits(v)
	var s string
	for p := 1; p <= 17; p++ {
		s = strconv.FormatFloat(v, 'e', p-1, 64)
		if r, _ := strconv.ParseFloat(s, 64); math.Float64bits(r) == bits {
			break
		}
	}
	return s
}

func buildFloatDriver(t *testing.T, driver string) string {
	t.Helper()
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang not on PATH")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "driver.c")
	if err := os.WriteFile(src, []byte(Source+"\n"+driver), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "driver")
	args := []string{"-O2", "-Wall", "-Wextra", "-Wshadow", "-Wmissing-prototypes", "-Wstrict-prototypes", "-Wvla", "-Werror", "-o", exe, src, "-lpthread", "-lm"}
	if out, err := exec.Command(clang, args...).CombinedOutput(); err != nil {
		t.Fatalf("clang failed: %v\n%s", err, out)
	}

	return exe
}

// Linked C code can select a decimal comma. Kern must still read and write
// decimal points and leave the caller's numeric locale intact.
func TestHostedFloatLocale(t *testing.T) {
	exe := buildFloatDriver(t, `
#include <locale.h>
int main(void) {
    const char *names[] = {"de_DE.UTF-8", "fr_FR.UTF-8", "de_DE", "fr_FR", NULL};
    for (int i = 0; names[i]; i++) {
        if (!setlocale(LC_NUMERIC, names[i])) continue;
        if (strcmp(localeconv()->decimal_point, ",") != 0) continue;
        double parsed = kern_str_parse_f64("1.5", 3, NULL);
        if (strcmp(localeconv()->decimal_point, ",") != 0) return 1;
        char buf[40];
        int64_t n = kern_str_f64_digits(1.5, buf, sizeof buf);
        if (strcmp(localeconv()->decimal_point, ",") != 0) return 2;
        if (parsed != 1.5 || n != 7 || memcmp(buf, "1.5e+00", 7) != 0) return 3;
        return 0;
    }
    return 77;
}
`)
	cmd := exec.Command(exe)
	if err := cmd.Run(); err != nil {
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 77 {
			t.Skip("no comma-decimal locale installed")
		}
		t.Fatal(err)
	}
}

// TestHostedF64DigitsDifferential verifies that kern_str_f64_digits in the
// hosted runtime matches the exact 1..17 linear reference across special
// values, all powers of two, subnormals, truncation bounds, and 100k random
// finite doubles.
func TestHostedF64DigitsDifferential(t *testing.T) {
	driver := `
#include <inttypes.h>
int main(void) {
    char line[64];
    while (fgets(line, sizeof line, stdin) != NULL) {
        uint64_t bits = 0;
        long long lim = 40;
        if (sscanf(line, "%" SCNx64 " %lld", &bits, &lim) < 1) continue;
        double v;
        memcpy(&v, &bits, sizeof v);
        char out[40];
        int64_t n = kern_str_f64_digits(v, out, (int64_t)lim);
        fwrite(out, 1, (size_t)n, stdout);
        fputc('\n', stdout);
    }
    return 0;
}
`
	exe := buildFloatDriver(t, driver)
	vs := []float64{
		0, math.Copysign(0, -1),
		math.SmallestNonzeroFloat64, -math.SmallestNonzeroFloat64,
		math.Float64frombits(0x000fffffffffffff), -math.Float64frombits(0x000fffffffffffff),
		math.Float64frombits(0x0010000000000000), -math.Float64frombits(0x0010000000000000),
		math.MaxFloat64, -math.MaxFloat64,
		1, 0.1, 0.3, 9.5, 99.5, 0.095, 999.75, 9.999999999999999e22,
		math.Nextafter(1, 0), math.Nextafter(1, 2),
		math.Nextafter(2, 0), math.Nextafter(2, 4),
	}
	for e := -323; e <= 308; e++ {
		v, _ := strconv.ParseFloat("1e"+strconv.Itoa(e), 64)
		vs = append(vs, v, -v)
	}
	for e := -1074; e <= 1023; e++ {
		p := math.Ldexp(1, e)
		vs = append(vs, p, -p, math.Nextafter(p, 0), math.Nextafter(p, math.Inf(1)))
	}
	r := rand.New(rand.NewSource(20261227))
	for len(vs) < 100000 {
		v := math.Float64frombits(r.Uint64())
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			vs = append(vs, v)
		}
	}

	var in strings.Builder
	for _, v := range vs {
		fmt.Fprintf(&in, "%016x 40\n", math.Float64bits(v))
	}
	cmd := exec.Command(exe)
	cmd.Stdin = strings.NewReader(in.String())
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("driver failed: %v", err)
	}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	i := 0
	for sc.Scan() {
		if i >= len(vs) {
			t.Fatalf("extra output line %q", sc.Text())
		}
		got := sc.Text()
		want := linearGoDigits(vs[i])
		if got != want {
			t.Fatalf("v=%v (%#016x): hosted %q != ref %q", vs[i], math.Float64bits(vs[i]), got, want)
		}
		i++
	}
	if i != len(vs) {
		t.Fatalf("got %d lines, want %d", i, len(vs))
	}
}
