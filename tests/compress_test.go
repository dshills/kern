package tests

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math/rand"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// compressDriverSource is a small native CLI exercising std/compress over
// stdin/stdout so Go tests can run hundreds of interoperability, limit, and
// adversarial cases against Go's compress/flate, compress/gzip, and system gzip.
//
// Invocation:
//
//	driver deflate
//	driver inflate <limit>
//	driver gzip
//	driver gunzip <limit>
//
// Exit 0 writes the output bytes to stdout.
// Exit 1 writes the compress.Error variant name to stderr.
const compressDriverSource = `module driver
import "std/compress"
import "std/io"
import "std/str"

func write_err(e: compress.Error) -> i32 {
    match e {
        Truncated => eprint_str("Truncated")
        Corrupt => eprint_str("Corrupt")
        LimitExceeded => eprint_str("LimitExceeded")
        InvalidHeader => eprint_str("InvalidHeader")
        ChecksumMismatch => eprint_str("ChecksumMismatch")
        SizeMismatch => eprint_str("SizeMismatch")
        TrailingData => eprint_str("TrailingData")
    }
    return 1i32
}

func main() -> i32 {
    args := io.args()
    if args.len() < 2usize { return 2i32 }
    var input: Vec[u8] = Vec[u8].new()
    match io.read_stdin() {
        Ok(b) => { input = b }
        Err(e) => { return 3i32 }
    }
    var mode: u8 = 0u8
    with cmd := args.get(1usize).as_view() {
        if str.equal(cmd, "deflate") {
            mode = 1u8
        } else if str.equal(cmd, "gzip") {
            mode = 2u8
        } else if str.equal(cmd, "inflate") {
            mode = 3u8
        } else if str.equal(cmd, "gunzip") {
            mode = 4u8
        }
    }
    if mode == 1u8 {
        match compress.deflate(input.as_view()) {
            Ok(res) => {
                match io.write_stdout(res.as_view()) {
                    Ok(u) => return 0i32
                    Err(e) => return 4i32
                }
            }
            Err(e) => return write_err(e)
        }
    }
    if mode == 2u8 {
        match compress.gzip(input.as_view()) {
            Ok(res) => {
                match io.write_stdout(res.as_view()) {
                    Ok(u) => return 0i32
                    Err(e) => return 4i32
                }
            }
            Err(e) => return write_err(e)
        }
    }
    if mode == 0u8 || args.len() < 3usize { return 2i32 }
    var limit: usize = 0usize
    with lim_s := args.get(2usize).as_view() {
        match str.parse_u64(lim_s) {
            Some(v) => { limit = usize(v) }
            None => { return 2i32 }
        }
    }
    if mode == 3u8 {
        match compress.inflate(input.as_view(), limit) {
            Ok(res) => {
                match io.write_stdout(res.as_view()) {
                    Ok(u) => return 0i32
                    Err(e) => return 4i32
                }
            }
            Err(e) => return write_err(e)
        }
    }
    match compress.gunzip(input.as_view(), limit) {
        Ok(res) => {
            match io.write_stdout(res.as_view()) {
                Ok(u) => return 0i32
                Err(e) => return 4i32
            }
        }
        Err(e) => return write_err(e)
    }
}
`

type compressDriver struct {
	bin string
}

func buildCompressDriver(t *testing.T) *compressDriver {
	t.Helper()
	if !native.Available() {
		t.Skip("native toolchain unavailable")
	}
	bin := filepath.Join(t.TempDir(), "compress-driver")
	files := []*source.File{{Name: "driver.kern", Bytes: []byte(compressDriverSource)}}
	ds, err := native.Build(files, bin, native.Options{})
	if err != nil {
		t.Fatalf("native build: %v", err)
	}
	if len(ds) > 0 {
		t.Fatalf("diagnostics:\n%s", render(ds))
	}
	return &compressDriver{bin: bin}
}

func (d *compressDriver) run(t *testing.T, input []byte, args ...string) (stdout []byte, errName string, ok bool) {
	t.Helper()
	cmd := exec.Command(d.bin, args...)
	cmd.Stdin = bytes.NewReader(input)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	if err == nil {
		return out.Bytes(), "", true
	}
	exitErr, isExit := err.(*exec.ExitError)
	if !isExit {
		t.Fatalf("driver %v failed: %v", args, err)
	}
	if exitErr.ExitCode() == 1 {
		return nil, errb.String(), false
	}
	t.Fatalf("driver %v unexpected exit %d (possible trap!): stderr=%q", args, exitErr.ExitCode(), errb.String())
	return nil, "", false
}

func goFlateCompress(t *testing.T, data []byte, level int) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, level)
	if err != nil {
		t.Fatalf("flate.NewWriter(%d): %v", level, err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatalf("flate write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("flate close: %v", err)
	}
	return buf.Bytes()
}

func goFlateDecompress(t *testing.T, data []byte) ([]byte, error) {
	t.Helper()
	r := flate.NewReader(bytes.NewReader(data))
	out, err := io.ReadAll(r)
	return out, errors.Join(err, r.Close())
}

func goGzipCompress(t *testing.T, data []byte, level int, hdr *gzip.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := gzip.NewWriterLevel(&buf, level)
	if err != nil {
		t.Fatalf("gzip.NewWriterLevel(%d): %v", level, err)
	}
	if hdr != nil {
		w.Header = *hdr
	}
	if _, err := w.Write(data); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func goGzipDecompress(t *testing.T, data []byte) ([]byte, error) {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	out, err := io.ReadAll(r)
	return out, errors.Join(err, r.Close())
}

func compressCorpus() []struct {
	name string
	data []byte
} {
	rng := rand.New(rand.NewSource(12345))
	randBytes := func(n int) []byte {
		b := make([]byte, n)
		rng.Read(b)
		return b
	}
	// Skewed Fibonacci-like frequencies to stress the 15-bit Huffman length limiter.
	var fib bytes.Buffer
	a, b := 1, 1
	for sym := byte(0); sym < 24; sym++ {
		for k := 0; k < a; k++ {
			fib.WriteByte(sym)
		}
		a, b = b, a+b
		if fib.Len() > 60000 {
			break
		}
	}
	// Exact 32 KiB sliding-window boundary match: distinct 32768-byte prefix then copy from offset 0.
	win32k := randBytes(32768)
	win32k = append(win32k, win32k[:512]...)
	// Mixed incompressible + compressible + incompressible across block boundaries.
	mixed := append(randBytes(35000), bytes.Repeat([]byte("kern-deflate-interop-block!"), 2000)...)
	mixed = append(mixed, randBytes(35000)...)
	// All 256 byte values repeated.
	all256 := make([]byte, 256*32)
	for i := range all256 {
		all256[i] = byte(i)
	}
	return []struct {
		name string
		data []byte
	}{
		{"empty", []byte{}},
		{"1b", []byte("a")},
		{"2b", []byte("ab")},
		{"3b", []byte("abc")},
		{"4b", []byte("aaaa")},
		{"15b", []byte("0123456789abcde")},
		{"16b", []byte("0123456789abcdef")},
		{"258_zeros", bytes.Repeat([]byte{0}, 258)},
		{"259_zeros", bytes.Repeat([]byte{0}, 259)},
		{"1024_rand", randBytes(1024)},
		{"1025_rand", randBytes(1025)},
		{"repeat_d2", bytes.Repeat([]byte("ab"), 3000)},
		{"repeat_d5", bytes.Repeat([]byte("12345"), 2000)},
		{"repeat_d8", bytes.Repeat([]byte("abcdefgh"), 2000)},
		{"repeat_d9", bytes.Repeat([]byte("123456789"), 2000)},
		{"all256", all256},
		{"fibonacci_huffman", fib.Bytes()},
		{"window_32k_boundary", win32k},
		{"exact_32768_rand", randBytes(32768)},
		{"exact_32769_rand", randBytes(32769)},
		{"mixed_multi_block", mixed},
	}
}

func TestCompressFlateInterop(t *testing.T) {
	drv := buildCompressDriver(t)
	levels := []struct {
		name  string
		level int
	}{
		{"stored", flate.NoCompression},
		{"best_speed", flate.BestSpeed},
		{"default", flate.DefaultCompression},
		{"best_compression", flate.BestCompression},
		{"huffman_only", flate.HuffmanOnly},
	}
	for _, tc := range compressCorpus() {
		// Kern deflate -> Go flate + Kern inflate (exact limit & limit-1).
		kernDef, errName, ok := drv.run(t, tc.data, "deflate")
		if !ok {
			t.Fatalf("%s: kern deflate failed: %s", tc.name, errName)
		}
		goOut, err := goFlateDecompress(t, kernDef)
		if err != nil {
			t.Fatalf("%s: Go flate.NewReader rejected kern deflate (%d bytes): %v", tc.name, len(kernDef), err)
		}
		if !bytes.Equal(goOut, tc.data) {
			t.Fatalf("%s: Go flate decoded %d bytes, want %d", tc.name, len(goOut), len(tc.data))
		}
		kernOut, errName, ok := drv.run(t, kernDef, "inflate", strconv.Itoa(len(tc.data)))
		if !ok || !bytes.Equal(kernOut, tc.data) {
			t.Fatalf("%s: kern roundtrip failed: ok=%v err=%s len=%d", tc.name, ok, errName, len(kernOut))
		}
		if len(tc.data) > 0 {
			_, errName, ok = drv.run(t, kernDef, "inflate", strconv.Itoa(len(tc.data)-1))
			if ok || errName != "LimitExceeded" {
				t.Fatalf("%s: inflate with limit=len-1 got ok=%v err=%s, want LimitExceeded", tc.name, ok, errName)
			}
		}
		// Trailing byte on raw DEFLATE must return TrailingData.
		withTrail := append(append([]byte(nil), kernDef...), 0x00)
		_, errName, ok = drv.run(t, withTrail, "inflate", strconv.Itoa(len(tc.data)+16))
		if ok || errName != "TrailingData" {
			t.Fatalf("%s: trailing byte got ok=%v err=%s, want TrailingData", tc.name, ok, errName)
		}

		// Go flate (all levels: stored, fixed, dynamic, huffman-only) -> Kern inflate.
		for _, lv := range levels {
			goDef := goFlateCompress(t, tc.data, lv.level)
			out, errName, ok := drv.run(t, goDef, "inflate", strconv.Itoa(len(tc.data)))
			if !ok {
				t.Fatalf("%s/%s: kern inflate failed on Go flate stream: %s", tc.name, lv.name, errName)
			}
			if !bytes.Equal(out, tc.data) {
				t.Fatalf("%s/%s: kern inflate mismatch: got %d bytes, want %d", tc.name, lv.name, len(out), len(tc.data))
			}
			if len(tc.data) > 0 {
				_, errName, ok = drv.run(t, goDef, "inflate", strconv.Itoa(len(tc.data)-1))
				if ok || errName != "LimitExceeded" {
					t.Fatalf("%s/%s: limit=len-1 got ok=%v err=%s, want LimitExceeded", tc.name, lv.name, ok, errName)
				}
			}
		}
	}
}

func TestCompressGzipInterop(t *testing.T) {
	drv := buildCompressDriver(t)
	fullHdr := &gzip.Header{
		Name:    "sample.bin",
		Comment: "generated by Go compress/gzip",
		Extra:   []byte{0x01, 0x02, 0x03, 0x04, 0xfe, 0xff},
		ModTime: time.Unix(1700000000, 0),
		OS:      3,
	}
	for _, tc := range compressCorpus() {
		// Kern gzip -> Go gzip.NewReader + Kern gunzip.
		kernGz, errName, ok := drv.run(t, tc.data, "gzip")
		if !ok {
			t.Fatalf("%s: kern gzip failed: %s", tc.name, errName)
		}
		goOut, err := goGzipDecompress(t, kernGz)
		if err != nil {
			t.Fatalf("%s: Go gzip.NewReader rejected kern gzip: %v", tc.name, err)
		}
		if !bytes.Equal(goOut, tc.data) {
			t.Fatalf("%s: Go gzip mismatch: got %d bytes, want %d", tc.name, len(goOut), len(tc.data))
		}
		kernOut, errName, ok := drv.run(t, kernGz, "gunzip", strconv.Itoa(len(tc.data)))
		if !ok || !bytes.Equal(kernOut, tc.data) {
			t.Fatalf("%s: kern gunzip roundtrip failed: ok=%v err=%s", tc.name, ok, errName)
		}

		// Go gzip with full optional header fields -> Kern gunzip.
		for _, lv := range []int{gzip.NoCompression, gzip.DefaultCompression, gzip.BestCompression} {
			goGz := goGzipCompress(t, tc.data, lv, fullHdr)
			out, errName, ok := drv.run(t, goGz, "gunzip", strconv.Itoa(len(tc.data)))
			if !ok || !bytes.Equal(out, tc.data) {
				t.Fatalf("%s (level %d): kern gunzip failed on Go gzip: ok=%v err=%s", tc.name, lv, ok, errName)
			}
		}
	}

	// Concatenated multi-member gzip with mixed levels (stored, dynamic, empty, fixed).
	parts := [][]byte{
		[]byte("alpha-member-"),
		{},
		bytes.Repeat([]byte("beta!"), 400),
		[]byte("gamma-end"),
	}
	var multi bytes.Buffer
	var want []byte
	levels := []int{gzip.NoCompression, gzip.DefaultCompression, gzip.BestCompression, gzip.BestSpeed}
	for i, p := range parts {
		multi.Write(goGzipCompress(t, p, levels[i], fullHdr))
		want = append(want, p...)
	}
	got, errName, ok := drv.run(t, multi.Bytes(), "gunzip", strconv.Itoa(len(want)))
	if !ok || !bytes.Equal(got, want) {
		t.Fatalf("multi-member gunzip failed: ok=%v err=%s got=%d want=%d", ok, errName, len(got), len(want))
	}
	_, errName, ok = drv.run(t, multi.Bytes(), "gunzip", strconv.Itoa(len(want)-1))
	if ok || errName != "LimitExceeded" {
		t.Fatalf("multi-member limit=len-1: ok=%v err=%s, want LimitExceeded", ok, errName)
	}

	// System gzip CLI interoperability when available on the host.
	if gzipBin, err := exec.LookPath("gzip"); err == nil {
		payload := append(bytes.Repeat([]byte("Kern std/compress interoperability check.\n"), 300), []byte{0, 1, 2, 255, 254, 128}...)
		// Kern gzip -> system `gzip -dc`
		kernGz, errName, ok := drv.run(t, payload, "gzip")
		if !ok {
			t.Fatalf("kern gzip for CLI interop failed: %s", errName)
		}
		cmd := exec.Command(gzipBin, "-dc")
		cmd.Stdin = bytes.NewReader(kernGz)
		cliOut, err := cmd.Output()
		if err != nil {
			t.Fatalf("system gzip -dc rejected kern gzip output: %v", err)
		}
		if !bytes.Equal(cliOut, payload) {
			t.Fatalf("system gzip -dc output mismatch: got %d, want %d", len(cliOut), len(payload))
		}
		// System `gzip -1c` and `gzip -9c` -> Kern gunzip
		for _, flag := range []string{"-1c", "-6c", "-9c"} {
			cmd := exec.Command(gzipBin, flag)
			cmd.Stdin = bytes.NewReader(payload)
			sysGz, err := cmd.Output()
			if err != nil {
				t.Fatalf("system gzip %s failed: %v", flag, err)
			}
			out, errName, ok := drv.run(t, sysGz, "gunzip", strconv.Itoa(len(payload)))
			if !ok || !bytes.Equal(out, payload) {
				t.Fatalf("kern gunzip failed on system gzip %s: ok=%v err=%s", flag, ok, errName)
			}
		}
	}
}

func TestCompressBombAndLimits(t *testing.T) {
	drv := buildCompressDriver(t)
	// 2 MiB of zeros compresses to ~2 KiB; limit=4096 must reject promptly without huge allocation.
	bombPlain := make([]byte, 2*1024*1024)
	bombDef := goFlateCompress(t, bombPlain, flate.BestCompression)
	bombGz := goGzipCompress(t, bombPlain, gzip.BestCompression, nil)

	_, errName, ok := drv.run(t, bombDef, "inflate", "4096")
	if ok || errName != "LimitExceeded" {
		t.Fatalf("deflate bomb inflate(limit=4096): ok=%v err=%s, want LimitExceeded", ok, errName)
	}
	_, errName, ok = drv.run(t, bombGz, "gunzip", "4096")
	if ok || errName != "LimitExceeded" {
		t.Fatalf("gzip bomb gunzip(limit=4096): ok=%v err=%s, want LimitExceeded", ok, errName)
	}

	// Huge limit on small data must not pre-allocate.
	smallDef := goFlateCompress(t, []byte("small"), flate.DefaultCompression)
	out, errName, ok := drv.run(t, smallDef, "inflate", "1099511627776") // 1 TiB
	if !ok || string(out) != "small" {
		t.Fatalf("huge limit inflate: ok=%v err=%s out=%q", ok, errName, out)
	}

	// Check exact boundary limits around 258/266 (fast-path / tail-path seam).
	for _, n := range []int{0, 1, 257, 258, 259, 265, 266, 267, 511, 512, 513, 1024} {
		plain := bytes.Repeat([]byte("A"), n)
		def := goFlateCompress(t, plain, flate.BestCompression)
		out, errName, ok := drv.run(t, def, "inflate", strconv.Itoa(n))
		if !ok || !bytes.Equal(out, plain) {
			t.Fatalf("exact limit n=%d failed: ok=%v err=%s", n, ok, errName)
		}
		if n > 0 {
			_, errName, ok = drv.run(t, def, "inflate", strconv.Itoa(n-1))
			if ok || errName != "LimitExceeded" {
				t.Fatalf("limit n-1 (%d) got ok=%v err=%s, want LimitExceeded", n-1, ok, errName)
			}
		}
	}
}

// bitBuf packs LSB-first bits for constructing hand-crafted corrupt DEFLATE test vectors.
type bitBuf struct {
	out []byte
	acc uint64
	n   uint
}

func (b *bitBuf) put(val uint32, count uint) {
	b.acc |= uint64(val) << b.n
	b.n += count
	for b.n >= 8 {
		b.out = append(b.out, byte(b.acc))
		b.acc >>= 8
		b.n -= 8
	}
}

func (b *bitBuf) finish() []byte {
	if b.n > 0 {
		b.out = append(b.out, byte(b.acc))
		b.acc = 0
		b.n = 0
	}
	return b.out
}

func TestCompressAdversarialAndCorrupt(t *testing.T) {
	drv := buildCompressDriver(t)

	// 1. Hand-crafted corrupt dynamic Huffman streams.
	// 1a. Oversubscribed code-length (meta) tree: 4 symbols of length 1 (4 * 2^-1 = 2 > 1).
	var overMeta bitBuf
	overMeta.put(1, 1) // BFINAL=1
	overMeta.put(2, 2) // BTYPE=2 (dynamic)
	overMeta.put(0, 5) // HLIT=0 (257)
	overMeta.put(0, 5) // HDIST=0 (1)
	overMeta.put(0, 4) // HCLEN=0 (4)
	for i := 0; i < 4; i++ {
		overMeta.put(1, 3)
	}
	_, errName, ok := drv.run(t, overMeta.finish(), "inflate", "1024")
	if ok || errName != "Corrupt" {
		t.Fatalf("oversubscribed meta tree: ok=%v err=%s, want Corrupt", ok, errName)
	}

	// 1b. Incomplete meta tree (only 1 code of length 1).
	var incMeta bitBuf
	incMeta.put(1, 1)
	incMeta.put(2, 2)
	incMeta.put(0, 5)
	incMeta.put(0, 5)
	incMeta.put(0, 4)
	incMeta.put(1, 3)
	incMeta.put(0, 3)
	incMeta.put(0, 3)
	incMeta.put(0, 3)
	_, errName, ok = drv.run(t, incMeta.finish(), "inflate", "1024")
	if ok || errName != "Corrupt" {
		t.Fatalf("incomplete meta tree: ok=%v err=%s, want Corrupt", ok, errName)
	}

	// 1c. Dynamic block with repeat code 16 at index 0.
	// Meta tree: cl_order[0]=16 len=1 (code 0), cl_order[1]=17 len=1 (code 1).
	var repAtZero bitBuf
	repAtZero.put(1, 1)
	repAtZero.put(2, 2)
	repAtZero.put(0, 5)
	repAtZero.put(0, 5)
	repAtZero.put(0, 4)
	repAtZero.put(1, 3) // sym 16 -> len 1 (code 0)
	repAtZero.put(1, 3) // sym 17 -> len 1 (code 1)
	repAtZero.put(0, 3)
	repAtZero.put(0, 3)
	repAtZero.put(0, 1) // emit sym 16 at index 0!
	repAtZero.put(0, 2)
	_, errName, ok = drv.run(t, repAtZero.finish(), "inflate", "1024")
	if ok || errName != "Corrupt" {
		t.Fatalf("repeat code 16 at index 0: ok=%v err=%s, want Corrupt", ok, errName)
	}

	// 1d. Dynamic block with missing EOB (symbol 256 has length 0):
	// Meta tree: sym 0 -> len 1 (code 0), sym 18 -> len 1 (code 1).
	var noEob bitBuf
	noEob.put(1, 1)
	noEob.put(2, 2)
	noEob.put(0, 5)   // nlit=257
	noEob.put(0, 5)   // ndist=1 (total=258)
	noEob.put(0, 4)   // ncode=4: cl_order[0..3] = 16, 17, 18, 0
	noEob.put(0, 3)   // 16: 0
	noEob.put(0, 3)   // 17: 0
	noEob.put(1, 3)   // 18: 1 (code 1)
	noEob.put(1, 3)   // 0: 1 (code 0)
	noEob.put(1, 1)   // sym 18
	noEob.put(127, 7) // 138 zeros
	noEob.put(1, 1)   // sym 18
	noEob.put(109, 7) // 120 zeros (total 258 zeros -> EOB length is 0!)
	_, errName, ok = drv.run(t, noEob.finish(), "inflate", "1024")
	if ok || errName != "Corrupt" {
		t.Fatalf("dynamic block missing EOB: ok=%v err=%s, want Corrupt", ok, errName)
	}

	// 1e. Dynamic block with single-symbol lit tree of length 2 (illegal incomplete tree).
	// Meta uses 17 (idx 1), 18 (idx 2), 0 (idx 3), 2 (idx 15), each length 2.
	var singleLen2b bitBuf
	singleLen2b.put(1, 1)
	singleLen2b.put(2, 2)
	singleLen2b.put(0, 5)  // nlit=257
	singleLen2b.put(0, 5)  // ndist=1
	singleLen2b.put(12, 4) // ncode=16
	for idx := 0; idx < 16; idx++ {
		if idx == 1 || idx == 2 || idx == 3 || idx == 15 {
			singleLen2b.put(2, 3)
		} else {
			singleLen2b.put(0, 3)
		}
	}
	// Canonical 2-bit codes (MSB-first -> LSB-first reversed):
	// sym 0 -> 00 (rev 00 = 0)
	// sym 2 -> 01 (rev 10 = 2)
	// sym 17 -> 10 (rev 01 = 1)
	// sym 18 -> 11 (rev 11 = 3)
	singleLen2b.put(3, 2)
	singleLen2b.put(127, 7) // 138 zeros
	singleLen2b.put(3, 2)
	singleLen2b.put(107, 7) // 118 zeros (256 total)
	singleLen2b.put(2, 2)   // lit[256] = 2 (illegal single symbol len 2!)
	singleLen2b.put(0, 2)   // dist[0] = 0
	_, errName, ok = drv.run(t, singleLen2b.finish(), "inflate", "1024")
	if ok || errName != "Corrupt" {
		t.Fatalf("single-symbol lit tree with length 2: ok=%v err=%s, want Corrupt", ok, errName)
	}

	// 1f. Valid single-symbol dynamic lit tree (only EOB=256 with length 1) -> empty output.
	// And invalid code bit `1` against that same single-symbol tree -> Corrupt.
	// Meta uses 0 (idx 3), 1 (idx 17), 17 (idx 1), 18 (idx 2), each length 2.
	// Canonical 2-bit codes: 0->00(0), 1->01(rev 10=2), 17->10(rev 01=1), 18->11(rev 11=3).
	buildSingleEOB := func(dataBit uint32) []byte {
		var b bitBuf
		b.put(1, 1)
		b.put(2, 2)
		b.put(0, 5)  // nlit=257
		b.put(0, 5)  // ndist=1
		b.put(14, 4) // ncode=18 (covers cl_order[17]=1)
		for idx := 0; idx < 18; idx++ {
			if idx == 1 || idx == 2 || idx == 3 || idx == 17 {
				b.put(2, 3)
			} else {
				b.put(0, 3)
			}
		}
		b.put(3, 2)
		b.put(127, 7) // 138 zeros
		b.put(3, 2)
		b.put(107, 7)     // 118 zeros (256 total)
		b.put(2, 2)       // lit[256] = 1 (valid single-symbol EOB!)
		b.put(0, 2)       // dist[0] = 0 (empty distance tree)
		b.put(dataBit, 1) // 0 = valid EOB, 1 = unused code
		return b.finish()
	}
	outEmpty, errName, ok := drv.run(t, buildSingleEOB(0), "inflate", "0")
	if !ok || len(outEmpty) != 0 {
		t.Fatalf("valid single-symbol dynamic EOB: ok=%v err=%s len=%d", ok, errName, len(outEmpty))
	}
	_, errName, ok = drv.run(t, buildSingleEOB(1), "inflate", "64")
	if ok || errName != "Corrupt" {
		t.Fatalf("unused code in single-symbol dynamic tree: ok=%v err=%s, want Corrupt", ok, errName)
	}

	// 1g. Dynamic block with empty distance tree that illegally emits a length symbol (257).
	// lit: EOB=256 (len 1, code 0), sym 257 (len 1, code 1); dist: dist[0]=0 (empty).
	var emptyDistUse bitBuf
	emptyDistUse.put(1, 1)
	emptyDistUse.put(2, 2)
	emptyDistUse.put(1, 5)  // nlit=258 (0..257)
	emptyDistUse.put(0, 5)  // ndist=1 (total=259)
	emptyDistUse.put(14, 4) // ncode=18
	for idx := 0; idx < 18; idx++ {
		if idx == 1 || idx == 2 || idx == 3 || idx == 17 {
			emptyDistUse.put(2, 3)
		} else {
			emptyDistUse.put(0, 3)
		}
	}
	emptyDistUse.put(3, 2)
	emptyDistUse.put(127, 7) // 138 zeros
	emptyDistUse.put(3, 2)
	emptyDistUse.put(107, 7) // 118 zeros (256 total)
	emptyDistUse.put(2, 2)   // lit[256] = 1 (code 0)
	emptyDistUse.put(2, 2)   // lit[257] = 1 (code 1)
	emptyDistUse.put(0, 2)   // dist[0] = 0 (empty distance tree!)
	emptyDistUse.put(1, 1)   // emit sym 257 -> tries to decode empty dist tree!
	emptyDistUse.put(0, 1)   // EOB
	_, errName, ok = drv.run(t, emptyDistUse.finish(), "inflate", "64")
	if ok || errName != "Corrupt" {
		t.Fatalf("empty distance tree with length symbol: ok=%v err=%s, want Corrupt", ok, errName)
	}

	// 1h. Dynamic block whose code-length RLE overflows nlit + ndist.
	var rleOverflow bitBuf
	rleOverflow.put(1, 1)
	rleOverflow.put(2, 2)
	rleOverflow.put(0, 5) // nlit=257
	rleOverflow.put(0, 5) // ndist=1 (total=258)
	rleOverflow.put(0, 4) // ncode=4: 16, 17, 18, 0
	rleOverflow.put(0, 3)
	rleOverflow.put(0, 3)
	rleOverflow.put(1, 3) // sym 18: len 1 (code 1)
	rleOverflow.put(1, 3) // sym 0: len 1 (code 0)
	rleOverflow.put(1, 1)
	rleOverflow.put(127, 7) // 138 zeros
	rleOverflow.put(1, 1)
	rleOverflow.put(127, 7) // +138 = 276 > 258!
	_, errName, ok = drv.run(t, rleOverflow.finish(), "inflate", "64")
	if ok || errName != "Corrupt" {
		t.Fatalf("dynamic RLE overflow: ok=%v err=%s, want Corrupt", ok, errName)
	}

	// 2. Prefix truncation sweep on valid gzip & deflate streams.
	sample := bytes.Repeat([]byte("truncation sweep payload 0123456789\n"), 40)
	validGz := goGzipCompress(t, sample, gzip.DefaultCompression, &gzip.Header{
		Name: "a.txt", Comment: "c", Extra: []byte{1, 2, 3},
	})
	for cut := 0; cut < len(validGz); cut++ {
		_, _, ok := drv.run(t, validGz[:cut], "gunzip", "8192")
		if ok {
			t.Fatalf("truncated gzip prefix %d/%d unexpectedly succeeded", cut, len(validGz))
		}
	}
	// Bit-flip every byte of trailer CRC32 -> ChecksumMismatch; ISIZE -> SizeMismatch.
	for off := 0; off < 4; off++ {
		bad := append([]byte(nil), validGz...)
		bad[len(bad)-8+off] ^= 0x01
		_, errName, ok := drv.run(t, bad, "gunzip", "8192")
		if ok || errName != "ChecksumMismatch" {
			t.Fatalf("CRC byte %d flip: ok=%v err=%s, want ChecksumMismatch", off, ok, errName)
		}
	}
	for off := 0; off < 4; off++ {
		bad := append([]byte(nil), validGz...)
		bad[len(bad)-4+off] ^= 0x01
		_, errName, ok := drv.run(t, bad, "gunzip", "8192")
		if ok || errName != "SizeMismatch" {
			t.Fatalf("ISIZE byte %d flip: ok=%v err=%s, want SizeMismatch", off, ok, errName)
		}
	}

	// 3. Fuzz / mutation sweep: never traps on random or mutated streams.
	rng := rand.New(rand.NewSource(999))
	validDef := goFlateCompress(t, sample, gzip.DefaultCompression)
	for i := 0; i < 120; i++ {
		var buf []byte
		switch i % 3 {
		case 0:
			buf = make([]byte, rng.Intn(96))
			rng.Read(buf)
		case 1:
			buf = append([]byte(nil), validDef...)
			for k := 0; k < 1+rng.Intn(3); k++ {
				pos := rng.Intn(len(buf))
				buf[pos] ^= byte(1 << uint(rng.Intn(8)))
			}
		default:
			buf = append([]byte(nil), validGz...)
			for k := 0; k < 1+rng.Intn(3); k++ {
				pos := rng.Intn(len(buf))
				buf[pos] ^= byte(1 << uint(rng.Intn(8)))
			}
		}
		if out, _, ok := drv.run(t, buf, "inflate", "4096"); ok && len(out) > 4096 {
			t.Fatalf("fuzz inflate exceeded limit: %d > 4096", len(out))
		}
		if out, _, ok := drv.run(t, buf, "gunzip", "4096"); ok && len(out) > 4096 {
			t.Fatalf("fuzz gunzip exceeded limit: %d > 4096", len(out))
		}
	}
}

func TestCompressInterpreterParity(t *testing.T) {
	// Verify std/compress works identically in the interpreter on Go-generated
	// stored, fixed, dynamic, and FHCRC+FEXTRA+FNAME+FCOMMENT gzip vectors.
	plain := []byte("interpreter parity check: hello hello hello kern!")
	storedDef := goFlateCompress(t, plain, flate.NoCompression)
	dynDef := goFlateCompress(t, bytes.Repeat(plain, 8), flate.BestCompression)

	// Build a gzip member with FHCRC set manually so interpreter tests FHCRC too.
	var gzBuf bytes.Buffer
	gzBuf.Write([]byte{0x1f, 0x8b, 0x08, 0x1e, 0, 0, 0, 0, 0, 3}) // FHCRC|FEXTRA|FNAME|FCOMMENT
	gzBuf.Write([]byte{0x02, 0x00, 'K', 'N'})                     // FEXTRA
	gzBuf.WriteString("interp.txt\x00")                           // FNAME
	gzBuf.WriteString("comment\x00")                              // FCOMMENT
	hcrc := uint16(crc32.ChecksumIEEE(gzBuf.Bytes()) & 0xffff)
	var hb [2]byte
	binary.LittleEndian.PutUint16(hb[:], hcrc)
	gzBuf.Write(hb[:])
	rawDef := goFlateCompress(t, plain, flate.DefaultCompression)
	gzBuf.Write(rawDef)
	var tr [8]byte
	binary.LittleEndian.PutUint32(tr[0:4], crc32.ChecksumIEEE(plain))
	binary.LittleEndian.PutUint32(tr[4:8], uint32(len(plain)))
	gzBuf.Write(tr[:])

	encodeKernBytes := func(b []byte) string {
		var sb strings.Builder
		for _, x := range b {
			fmt.Fprintf(&sb, "\\x%02x", x)
		}
		return sb.String()
	}

	src := fmt.Sprintf(`module t
import "std/compress"
import "std/str"
const stored_v: view[]u8 = "%s"
const dyn_v: view[]u8 = "%s"
const gz_v: view[]u8 = "%s"
const want: view[]u8 = "%s"
func main() -> i32 {
    a := compress.inflate(stored_v, %dusize)
    match a {
        Ok(v) => { if !str.equal(v.as_view(), want) { return 1i32 } }
        Err(e) => { return 2i32 }
    }
    b := compress.inflate(dyn_v, %dusize)
    match b {
        Ok(v) => { if v.len() != %dusize { return 3i32 } }
        Err(e) => { return 4i32 }
    }
    c := compress.gunzip(gz_v, %dusize)
    match c {
        Ok(v) => { if !str.equal(v.as_view(), want) { return 5i32 } }
        Err(e) => { return 6i32 }
    }
    d := compress.gzip(want)
    match d {
        Ok(gz) => {
            e := compress.gunzip(gz.as_view(), %dusize)
            match e {
                Ok(rt) => { if !str.equal(rt.as_view(), want) { return 7i32 } }
                Err(err) => { return 8i32 }
            }
        }
        Err(err) => { return 9i32 }
    }
    print_str("ok\n")
    return 0i32
}
`, encodeKernBytes(storedDef), encodeKernBytes(dynDef), encodeKernBytes(gzBuf.Bytes()),
		encodeKernBytes(plain), len(plain), len(plain)*8, len(plain)*8, len(plain), len(plain))

	files := []*source.File{{Name: "interp_compress.kern", Bytes: []byte(src)}}
	prog := resolve.Resolve(files)
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %s", render(prog.Diags))
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %s", render(ds))
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %s", render(ds))
	}
	if err := opt.Run(mod, opt.Options{}); err != nil {
		t.Fatalf("opt: %v", err)
	}
	var out, errb bytes.Buffer
	status := interp.New(mod, "interp_compress.kern", &out, &errb).Run()
	if status != 0 || out.String() != "ok\n" {
		t.Fatalf("interpreter status=%d out=%q err=%q (gz=%s)", status, out.String(), errb.String(), hex.EncodeToString(gzBuf.Bytes()))
	}
}
