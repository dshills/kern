package freestanding

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// The C reader counts external definitions only, in the runtime's style.
func TestCDefinitions(t *testing.T) {
	src := `#include <stdint.h>
typedef struct { int x; } kern_t;
static void *volatile kern_hidden = 0;
void *kern_limit = 0;
uint32_t kern_counter;
uint8_t kern_table[16];
extern int kern_elsewhere;
void kern_proto(int32_t code);
static void kern_helper(char c) {
}
void kern_one(void) {}
uint32_t kern_two(int x)
{
    return 0;
}
    void kern_indented(void) {}
// void kern_comment(void) {}
#define KERN_MACRO(x) kern_macro(x)
`
	got := strings.Join(keys(cDefinitions(src)), " ")
	if want := "kern_counter kern_limit kern_one kern_table kern_two"; got != want {
		t.Errorf("cDefinitions = %q, want %q", got, want)
	}
}

// The assembly reader counts a name both made global and defined.
func TestAsmGlobals(t *testing.T) {
	src := `    .section .text
    .globl _start
_start:
    .global defined_too
defined_too:
    .globl declared_only
local_label:
`
	if got, want := strings.Join(keys(asmGlobals(src)), " "), "_start defined_too"; got != want {
		t.Errorf("asmGlobals = %q, want %q", got, want)
	}
}

// Every runtime symbol ADR-011's table names is provided
// (specs/freestanding-availability R3).
func TestProvidedCoversADR011(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "decisions", "ADR-011-freestanding-runtime-facilities.md"))
	if err != nil {
		t.Fatal(err)
	}
	p := Provided()
	sym := regexp.MustCompile("`(kern_[a-z0-9_]+|_start)`")
	n := 0
	for _, l := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(l, "| `") {
			continue
		}
		cell := l[:strings.Index(l[1:], "|")+1] // the table's first column
		for _, m := range sym.FindAllStringSubmatch(cell, -1) {
			n++
			if !p[m[1]] {
				t.Errorf("ADR-011 names %s, which Provided does not have", m[1])
			}
		}
	}
	if n < 10 {
		t.Fatalf("read only %d symbols from ADR-011's table", n)
	}
}

// Provided equals the defined external symbols of the compiled runtime
// and startup objects for both freestanding targets, where clang and
// llvm-nm exist (specs/freestanding-availability R3).
func TestProvidedMatchesObjects(t *testing.T) {
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang not on PATH")
	}
	nm, err := exec.LookPath("llvm-nm")
	if err != nil {
		t.Skip("llvm-nm not on PATH")
	}
	dir := t.TempDir()
	files := map[string]string{"rt.c": RuntimeC, "kern_rt_fs.h": Header, "kern_board.h": BoardHeader, "f64text.c": F64TextC, "start_aarch64.S": StartAArch64, "start_x86_64.S": StartX8664}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]bool{}
	for _, tc := range []struct{ triple, start string }{{"aarch64-unknown-none-elf", "start_aarch64.S"}, {"x86_64-unknown-none-elf", "start_x86_64.S"}} {
		for _, src := range []string{"rt.c", "f64text.c", tc.start} {
			obj := filepath.Join(dir, tc.triple+"-"+src+".o")
			args := []string{"-target", tc.triple, "-ffreestanding", "-nostdlib", "-fno-builtin", "-O1", "-c", "-o", obj, filepath.Join(dir, src)}
			if out, err := exec.Command(clang, args...).CombinedOutput(); err != nil {
				t.Fatalf("clang %s %s: %v\n%s", tc.triple, src, err, out)
			}
			out, err := exec.Command(nm, "--defined-only", "--extern-only", "--format=just-symbols", obj).Output()
			if err != nil {
				t.Fatalf("llvm-nm %s: %v", obj, err)
			}
			for _, s := range strings.Fields(string(out)) {
				got[s] = true
			}
		}
	}
	if g, w := strings.Join(keys(got), " "), strings.Join(keys(Provided()), " "); g != w {
		t.Errorf("objects define\n  %s\nProvided has\n  %s", g, w)
	}
}

// TestFreestandingMemOps exhaustively checks rt.c's aligned word-loop
// memcpy, memmove (forward and backward overlaps) and memset across all
// 8-byte alignments and sizes 0..136.
func TestFreestandingMemOps(t *testing.T) {
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang not on PATH")
	}
	dir := t.TempDir()
	files := map[string]string{"rt.c": RuntimeC, "kern_rt_fs.h": Header, "kern_board.h": BoardHeader}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	driver := `
#include <assert.h>
#include <stdint.h>
#include <stddef.h>
#include <stdlib.h>

void kern_board_init(void) {}
void kern_board_putc(char c) { (void)c; }
_Noreturn void kern_board_poweroff(int code) { _Exit(code); }
uint64_t kern_board_now_ns(void) { return 0; }

#define memcpy fs_memcpy
#define memmove fs_memmove
#define memset fs_memset
#include "rt.c"
#undef memcpy
#undef memmove
#undef memset

int main(void) {
    uint8_t src[256], dst[256], ref[256];
    for (int i = 0; i < 256; i++) src[i] = (uint8_t)(i * 37 + 13);

    // memset across all start alignments and sizes 0..136
    for (size_t off = 0; off < 8; off++) {
        for (size_t n = 0; n <= 136; n++) {
            for (int i = 0; i < 256; i++) dst[i] = 0xAA;
            void *ret = fs_memset(dst + 8 + off, 0x5C, n);
            assert(ret == dst + 8 + off);
            for (size_t i = 0; i < 8 + off; i++) assert(dst[i] == 0xAA);
            for (size_t i = 0; i < n; i++) assert(dst[8 + off + i] == 0x5C);
            for (size_t i = 8 + off + n; i < 256; i++) assert(dst[i] == 0xAA);
        }
    }

    // memcpy across all (dst_align, src_align) pairs and sizes 0..136
    for (size_t doff = 0; doff < 8; doff++) {
        for (size_t soff = 0; soff < 8; soff++) {
            for (size_t n = 0; n <= 136; n++) {
                for (int i = 0; i < 256; i++) dst[i] = 0xEE;
                void *ret = fs_memcpy(dst + 8 + doff, src + 8 + soff, n);
                assert(ret == dst + 8 + doff);
                for (size_t i = 0; i < 8 + doff; i++) assert(dst[i] == 0xEE);
                for (size_t i = 0; i < n; i++) assert(dst[8 + doff + i] == src[8 + soff + i]);
                for (size_t i = 8 + doff + n; i < 256; i++) assert(dst[i] == 0xEE);
            }
        }
    }

    // memmove overlapping forward (dst < src), backward (dst > src), and identical
    for (size_t doff = 0; doff < 16; doff++) {
        for (size_t soff = 0; soff < 16; soff++) {
            for (size_t n = 0; n <= 96; n++) {
                for (int i = 0; i < 256; i++) { dst[i] = (uint8_t)(i ^ 0x5A); ref[i] = dst[i]; }
                void *ret = fs_memmove(dst + 8 + doff, dst + 8 + soff, n);
                assert(ret == dst + 8 + doff);
                for (size_t i = 0; i < n; i++) assert(dst[8 + doff + i] == ref[8 + soff + i]);
                for (size_t i = 0; i < 8 + doff; i++) assert(dst[i] == ref[i]);
                for (size_t i = 8 + doff + n; i < 256; i++) assert(dst[i] == ref[i]);
            }
        }
    }
    return 0;
}
`
	srcPath := filepath.Join(dir, "driver.c")
	if err := os.WriteFile(srcPath, []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "driver")
	args := []string{"-I", dir, "-fno-builtin", "-O2", "-Wall", "-Wextra", "-Werror", "-o", exe, srcPath}
	if out, err := exec.Command(clang, args...).CombinedOutput(); err != nil {
		t.Fatalf("clang failed: %v\n%s", err, out)
	}
	if out, err := exec.Command(exe).CombinedOutput(); err != nil {
		t.Fatalf("driver failed: %v\n%s", err, out)
	}
}
