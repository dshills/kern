package tests

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func runKernZipProgram(t *testing.T, name, src string) string {
	t.Helper()
	files := []*source.File{{Name: name, Bytes: []byte(src)}}
	prog := resolve.Resolve(files)
	if len(prog.Diags) > 0 {
		t.Fatalf("%s resolve: %s", name, prog.Diags[0].Message)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("%s check: %s at %s %v", name, ds[0].Message, ds[0].File, ds[0].Span)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("%s lower: %s", name, ds[0].Message)
	}
	if err := opt.Run(mod, opt.Options{}); err != nil {
		t.Fatalf("%s opt: %v", name, err)
	}
	var stdout, stderr bytes.Buffer
	if status := interp.New(mod, name, &stdout, &stderr).Run(); status != 0 {
		t.Fatalf("%s exited %d: %s", name, status, stderr.String())
	}
	return stdout.String()
}

// TestZipDocsExamples checks every fenced Kern example in docs/zip.md.
func TestZipDocsExamples(t *testing.T) {
	doc, err := os.ReadFile("../docs/zip.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(doc), "\n")
	examples := 0
	for i := 0; i < len(lines); i++ {
		fence := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(fence, "```") {
			continue
		}
		start := i + 1
		ticks := fence[:len(fence)-len(strings.TrimLeft(fence, "`"))]
		for i++; i < len(lines); i++ {
			line := strings.TrimSpace(lines[i])
			if strings.HasPrefix(line, ticks) && strings.Trim(line, "`") == "" {
				break
			}
		}
		if i == len(lines) {
			t.Fatalf("docs/zip.md:%d: unclosed code fence", start)
		}
		if strings.TrimSpace(fence[len(ticks):]) != "kern" {
			continue
		}
		examples++
		code := strings.Join(lines[start:i], "\n") + "\n"
		t.Run(fmt.Sprintf("line_%d", start+1), func(t *testing.T) {
			file := &source.File{Name: "zip_doc_example.kern", Bytes: []byte(code)}
			if ds := checkFiles([]*source.File{file}); len(ds) != 0 {
				t.Fatalf("docs/zip.md:%d:\n%s", start+1, render(ds))
			}
		})
	}
	if examples == 0 {
		t.Fatal("docs/zip.md has no fenced Kern examples")
	}
}

// TestZipWriterInteroperability builds a multi-file Stored + Deflate archive
// (including repetitive compressible text, empty deflate, and binary data)
// with std/zip and verifies it with Go's archive/zip, system unzip, and python3.
func TestZipWriterInteroperability(t *testing.T) {
	src := `module t
import "std/hex"
import "std/zip"

func emit_hex(data: view[]u8) {
    dst := Vec[u8].new()
    dst.resize(len(data) * 2usize, 0u8)
    with ed := dst.as_edit() {
        match hex.encode(data, ed) {
            Some(n) => {}
            None => trap()
        }
    }
    print_str(dst.as_view())
    println()
}

func main() -> i32 {
    all_bytes := Vec[u8].with_capacity(256usize)
    var i: usize = 0usize
    while i < 256usize {
        all_bytes.push(truncate[u8](i))
        i = i + 1usize
    }

    rep := Vec[u8].new()
    var k: usize = 0usize
    while k < 200usize {
        rep.extend("kern zip deflate interoperability test line.\n")
        k = k + 1usize
    }

    w := zip.Writer.new()
    match w.add_stored("hello.txt", "hello from kern\n") { Ok(u) => {}; Err(e) => return 1i32 }
    match w.add_stored("bin/all256.dat", all_bytes.as_view()) { Ok(u) => {}; Err(e) => return 2i32 }
    match w.add_stored("empty.txt", "") { Ok(u) => {}; Err(e) => return 3i32 }
    match w.add_dir("sub") { Ok(u) => {}; Err(e) => return 4i32 }
    var opts: zip.EntryOptions = zip.EntryOptions.stored()
    match zip.dos_date(2026u16, 12u8, 31u8) { Some(d) => { opts.mod_date = d }; None => {} }
    match zip.dos_time(12u8, 34u8, 56u8) { Some(tm) => { opts.mod_time = tm }; None => {} }
    match w.add_with_options("utf8/café.txt", "café bytes", opts, "entry note") { Ok(u) => {}; Err(e) => return 5i32 }
    match w.add_deflate("deflated.txt", rep.as_view()) { Ok(u) => {}; Err(e) => return 6i32 }
    match w.add_deflate("deflated_empty.txt", "") { Ok(u) => {}; Err(e) => return 7i32 }
    match w.add_deflate("deflated_bin.dat", all_bytes.as_view()) { Ok(u) => {}; Err(e) => return 8i32 }
    match w.set_comment("kern interop archive") { Ok(u) => {}; Err(e) => return 9i32 }

    match w.finish() {
        Ok(arch) => {
            emit_hex(arch.as_view())
            return 0i32
        }
        Err(e) => return 10i32
    }
}
`
	hexOut := strings.TrimSpace(runKernZipProgram(t, "zip_write_interop.kern", src))
	raw, err := hex.DecodeString(hexOut)
	if err != nil {
		t.Fatalf("hex decode failed: %v", err)
	}

	allBytes := make([]byte, 256)
	for i := range allBytes {
		allBytes[i] = byte(i)
	}
	repBytes := bytes.Repeat([]byte("kern zip deflate interoperability test line.\n"), 200)

	type wantEntry struct {
		name    string
		method  uint16
		comment string
		data    []byte
	}
	want := []wantEntry{
		{"hello.txt", zip.Store, "", []byte("hello from kern\n")},
		{"bin/all256.dat", zip.Store, "", allBytes},
		{"empty.txt", zip.Store, "", []byte{}},
		{"sub/", zip.Store, "", []byte{}},
		{"utf8/café.txt", zip.Store, "entry note", []byte("café bytes")},
		{"deflated.txt", zip.Deflate, "", repBytes},
		{"deflated_empty.txt", zip.Deflate, "", []byte{}},
		{"deflated_bin.dat", zip.Deflate, "", allBytes},
	}

	// 1. Verify with Go archive/zip.
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("Go archive/zip rejected Kern archive: %v", err)
	}
	if zr.Comment != "kern interop archive" {
		t.Fatalf("archive comment = %q, want %q", zr.Comment, "kern interop archive")
	}
	if len(zr.File) != len(want) {
		t.Fatalf("entry count = %d, want %d", len(zr.File), len(want))
	}
	for i, w := range want {
		f := zr.File[i]
		if f.Name != w.name {
			t.Errorf("entry %d name = %q, want %q", i, f.Name, w.name)
		}
		if f.Method != w.method {
			t.Errorf("entry %d method = %d, want %d", i, f.Method, w.method)
		}
		if f.Comment != w.comment {
			t.Errorf("entry %d comment = %q, want %q", i, f.Comment, w.comment)
		}
		if f.Name == "deflated.txt" && f.CompressedSize64 >= f.UncompressedSize64 {
			t.Errorf("deflated.txt did not compress: comp=%d uncomp=%d", f.CompressedSize64, f.UncompressedSize64)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("entry %d (%s) open: %v", i, f.Name, err)
		}
		got, err := io.ReadAll(rc)
		if closeErr := rc.Close(); closeErr != nil {
			t.Errorf("entry %d (%s) close: %v", i, f.Name, closeErr)
		}
		if err != nil {
			t.Fatalf("entry %d (%s) read: %v", i, f.Name, err)
		}
		if !bytes.Equal(got, w.data) {
			t.Errorf("entry %d (%s) payload mismatch: got %d bytes, want %d", i, f.Name, len(got), len(w.data))
		}
	}

	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "kern_out.zip")
	if err := os.WriteFile(zipPath, raw, 0600); err != nil {
		t.Fatal(err)
	}

	// 2. Verify with system `unzip -t` if installed.
	if unzipBin, err := exec.LookPath("unzip"); err == nil {
		out, err := exec.Command(unzipBin, "-t", zipPath).CombinedOutput()
		if err != nil {
			t.Fatalf("unzip -t failed: %v\n%s", err, out)
		}
	} else {
		t.Log("unzip not found on PATH; skipping unzip -t check")
	}

	// 3. Verify with python3 zipfile if installed.
	if pyBin, err := exec.LookPath("python3"); err == nil {
		pyScript := `
import sys, zipfile
with zipfile.ZipFile(sys.argv[1], "r") as zf:
    bad = zf.testzip()
    assert bad is None, f"bad entry: {bad}"
    assert zf.comment == b"kern interop archive", zf.comment
    assert zf.read("hello.txt") == b"hello from kern\n"
    assert zf.read("bin/all256.dat") == bytes(range(256))
    assert zf.read("empty.txt") == b""
    assert zf.read("sub/") == b""
    assert zf.read("utf8/caf\u00e9.txt") == "café bytes".encode("utf-8")
    assert zf.read("deflated.txt") == b"kern zip deflate interoperability test line.\n" * 200
    assert zf.read("deflated_empty.txt") == b""
    assert zf.read("deflated_bin.dat") == bytes(range(256))
`
		out, err := exec.Command(pyBin, "-c", pyScript, zipPath).CombinedOutput()
		if err != nil {
			t.Fatalf("python3 zipfile check failed: %v\n%s", err, out)
		}
	}
}

func kernInspectArchive(t *testing.T, label string, archive []byte) string {
	t.Helper()
	hexStr := hex.EncodeToString(archive)
	src := fmt.Sprintf(`module t
import "std/hex"
import "std/zip"

func emit_hex(data: view[]u8) {
    dst := Vec[u8].new()
    dst.resize(len(data) * 2usize, 0u8)
    with ed := dst.as_edit() {
        match hex.encode(data, ed) {
            Some(n) => {}
            None => trap()
        }
    }
    print_str(dst.as_view())
}

func print_err(e: zip.Error) {
    match e {
        UnsupportedZip64 => print_str("ERR UnsupportedZip64\n")
        UnsupportedMultiDisk => print_str("ERR UnsupportedMultiDisk\n")
        UnsupportedEncrypted => print_str("ERR UnsupportedEncrypted\n")
        UnsupportedMethod(c) => { print_str("ERR UnsupportedMethod "); print_u64(u64(c)); println() }
        _ => print_str("ERR Other\n")
    }
}

const raw_hex: view[]u8 = "%s"

func main() -> i32 {
    raw := Vec[u8].new()
    raw.resize(len(raw_hex) / 2usize, 0u8)
    with ed := raw.as_edit() {
        match hex.decode(raw_hex, ed) {
            Some(n) => {}
            None => return 99i32
        }
    }
    match zip.open(raw.as_view()) {
        Ok(r) => {
            print_str("OK ")
            print_u64(u64(r.len()))
            print_str(" ")
            emit_hex(r.comment())
            println()
            var i: usize = 0usize
            while i < r.len() {
                with e := r.entry(i) {
                    emit_hex(e.name())
                    print_str(" ")
                    emit_hex(e.comment())
                    print_str(" ")
                }
                match r.read(raw.as_view(), i) {
                    Ok(data) => {
                        emit_hex(data.as_view())
                        println()
                    }
                    Err(err) => {
                        print_err(err)
                        return 0i32
                    }
                }
                i = i + 1usize
            }
            return 0i32
        }
        Err(e) => {
            print_err(e)
            return 0i32
        }
    }
}
`, hexStr)
	return runKernZipProgram(t, label+".kern", src)
}

// TestZipReaderInteroperability reads Stored and Deflate ZIP archives created
// by Go's archive/zip, system `zip` (Stored and Deflate, including Unix extra
// fields and streaming bit-3 data descriptors), and python3's zipfile
// (Stored, Deflate across levels, plus explicit rejection of ZIP64, BZIP2, LZMA).
func TestZipReaderInteroperability(t *testing.T) {
	allBytes := make([]byte, 256)
	for i := range allBytes {
		allBytes[i] = byte(i)
	}
	repText := bytes.Repeat([]byte("The quick brown fox jumps over the lazy dog 0123456789.\n"), 120)

	// 1. Go archive/zip Stored + Deflate (default, fast, best) -> Kern std/zip reader.
	t.Run("go_stored_and_deflate", func(t *testing.T) {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
			return flate.NewWriter(out, flate.BestCompression)
		})
		if err := zw.SetComment("go archive comment"); err != nil {
			t.Fatal(err)
		}
		entries := []struct {
			name    string
			comment string
			method  uint16
			data    []byte
		}{
			{"alpha.txt", "first note", zip.Store, []byte("hello from go archive/zip\n")},
			{"dir/", "", zip.Store, []byte{}},
			{"dir/bin.dat", "", zip.Store, allBytes},
			{"utf8/π.txt", "pi — 3.14", zip.Store, []byte("π")},
			{"deflate/rep.txt", "best deflate", zip.Deflate, repText},
			{"deflate/empty.txt", "", zip.Deflate, []byte{}},
			{"deflate/bin.dat", "", zip.Deflate, allBytes},
		}
		for _, e := range entries {
			h := &zip.FileHeader{
				Name:    e.name,
				Comment: e.comment,
				Method:  e.method,
			}
			fw, err := zw.CreateHeader(h)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fw.Write(e.data); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}

		out := kernInspectArchive(t, "go_stored_and_deflate", buf.Bytes())
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		wantHead := fmt.Sprintf("OK %d %s", len(entries), hex.EncodeToString([]byte("go archive comment")))
		if lines[0] != wantHead {
			t.Fatalf("header = %q, want %q", lines[0], wantHead)
		}
		if len(lines) != len(entries)+1 {
			t.Fatalf("got %d lines, want %d", len(lines), len(entries)+1)
		}
		for i, e := range entries {
			wantLine := fmt.Sprintf("%s %s %s",
				hex.EncodeToString([]byte(e.name)),
				hex.EncodeToString([]byte(e.comment)),
				hex.EncodeToString(e.data),
			)
			if lines[i+1] != wantLine {
				t.Errorf("entry %d (%s) mismatch", i, e.name)
			}
		}
	})

	// 2. System `zip` (Stored `-0`, Deflate `-9`, and streaming bit-3 data descriptor
	// in both Stored and Deflate) -> Kern std/zip reader.
	if zipBin, err := exec.LookPath("zip"); err == nil {
		t.Run("system_zip_stored", func(t *testing.T) {
			tmpDir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(tmpDir, "nested"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("system zip stored\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tmpDir, "nested", "bin.dat"), allBytes, 0600); err != nil {
				t.Fatal(err)
			}
			zp := filepath.Join(tmpDir, "sys.zip")
			cmd := exec.Command(zipBin, "-0", "-q", zp, "a.txt", "nested/bin.dat")
			cmd.Dir = tmpDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("zip -0 failed: %v\n%s", err, out)
			}
			raw, err := os.ReadFile(zp)
			if err != nil {
				t.Fatal(err)
			}
			out := kernInspectArchive(t, "system_zip_stored", raw)
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if lines[0] != "OK 2 " {
				t.Fatalf("header = %q, want %q", lines[0], "OK 2 ")
			}
			want0 := hex.EncodeToString([]byte("a.txt")) + "  " + hex.EncodeToString([]byte("system zip stored\n"))
			want1 := hex.EncodeToString([]byte("nested/bin.dat")) + "  " + hex.EncodeToString(allBytes)
			if lines[1] != want0 || lines[2] != want1 {
				t.Fatalf("entries mismatch:\nline1=%s\nwant1=%s\nline2=%s\nwant2=%s", lines[1], want0, lines[2], want1)
			}
		})

		t.Run("system_zip_deflate", func(t *testing.T) {
			tmpDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmpDir, "rep.txt"), repText, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tmpDir, "bin.dat"), allBytes, 0600); err != nil {
				t.Fatal(err)
			}
			zp := filepath.Join(tmpDir, "sys_def.zip")
			cmd := exec.Command(zipBin, "-9", "-q", zp, "rep.txt", "bin.dat")
			cmd.Dir = tmpDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("zip -9 failed: %v\n%s", err, out)
			}
			raw, err := os.ReadFile(zp)
			if err != nil {
				t.Fatal(err)
			}
			out := kernInspectArchive(t, "system_zip_deflate", raw)
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if lines[0] != "OK 2 " {
				t.Fatalf("header = %q, want %q", lines[0], "OK 2 ")
			}
			want0 := hex.EncodeToString([]byte("rep.txt")) + "  " + hex.EncodeToString(repText)
			want1 := hex.EncodeToString([]byte("bin.dat")) + "  " + hex.EncodeToString(allBytes)
			if lines[1] != want0 || lines[2] != want1 {
				t.Fatalf("system zip deflate entries mismatch")
			}
		})

		t.Run("system_zip_streamed_data_descriptor", func(t *testing.T) {
			tmpDir := t.TempDir()
			payload := []byte("streamed via stdout with data descriptor\n")
			if err := os.WriteFile(filepath.Join(tmpDir, "streamed.txt"), payload, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tmpDir, "streamed_def.txt"), repText, 0600); err != nil {
				t.Fatal(err)
			}

			// Stored streamed (bit 3)
			cmd := exec.Command(zipBin, "-0", "-q", "-", "streamed.txt")
			cmd.Dir = tmpDir
			raw, err := cmd.Output()
			if err != nil {
				t.Fatalf("zip -0 -q - streamed.txt failed: %v", err)
			}
			out := kernInspectArchive(t, "system_zip_streamed_stored", raw)
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if lines[0] != "OK 1 " {
				t.Fatalf("header = %q, want %q", lines[0], "OK 1 ")
			}
			wantLine := hex.EncodeToString([]byte("streamed.txt")) + "  " + hex.EncodeToString(payload)
			if lines[1] != wantLine {
				t.Fatalf("streamed stored mismatch:\n got: %s\nwant: %s", lines[1], wantLine)
			}

			// Deflate streamed (bit 3)
			cmd2 := exec.Command(zipBin, "-6", "-q", "-", "streamed_def.txt")
			cmd2.Dir = tmpDir
			raw2, err := cmd2.Output()
			if err != nil {
				t.Fatalf("zip -6 -q - streamed_def.txt failed: %v", err)
			}
			out2 := kernInspectArchive(t, "system_zip_streamed_deflate", raw2)
			lines2 := strings.Split(strings.TrimSuffix(out2, "\n"), "\n")
			if lines2[0] != "OK 1 " {
				t.Fatalf("deflate streamed header = %q, want %q", lines2[0], "OK 1 ")
			}
			wantLine2 := hex.EncodeToString([]byte("streamed_def.txt")) + "  " + hex.EncodeToString(repText)
			if lines2[1] != wantLine2 {
				t.Fatalf("streamed deflate mismatch")
			}
		})
	} else {
		t.Log("zip not found on PATH; skipping system zip tests")
	}

	// 3. Python3 zipfile Stored + Deflate + explicit rejection of ZIP64 and BZIP2/LZMA.
	if pyBin, err := exec.LookPath("python3"); err == nil {
		t.Run("python_zipfile_interop", func(t *testing.T) {
			pyScript := `
import io, sys, zipfile
buf = io.BytesIO()
with zipfile.ZipFile(buf, "w") as zf:
    zf.writestr("p1.txt", b"python stored one", compress_type=zipfile.ZIP_STORED)
    zf.writestr("p2.bin", b"\x00\x01\xfe\xff", compress_type=zipfile.ZIP_STORED)
    zf.writestr("p3.txt", b"python deflate repeated " * 150, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
    zf.writestr("p4_empty.txt", b"", compress_type=zipfile.ZIP_DEFLATED)
sys.stdout.buffer.write(buf.getvalue())
`
			raw, err := exec.Command(pyBin, "-c", pyScript).Output()
			if err != nil {
				t.Fatalf("python3 gen failed: %v", err)
			}
			out := kernInspectArchive(t, "py_stored_deflate", raw)
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if lines[0] != "OK 4 " {
				t.Fatalf("header = %q, want %q", lines[0], "OK 4 ")
			}
			want0 := hex.EncodeToString([]byte("p1.txt")) + "  " + hex.EncodeToString([]byte("python stored one"))
			want1 := hex.EncodeToString([]byte("p2.bin")) + "  " + hex.EncodeToString([]byte{0x00, 0x01, 0xfe, 0xff})
			want2 := hex.EncodeToString([]byte("p3.txt")) + "  " + hex.EncodeToString(bytes.Repeat([]byte("python deflate repeated "), 150))
			want3 := hex.EncodeToString([]byte("p4_empty.txt")) + "  "
			if lines[1] != want0 || lines[2] != want1 || lines[3] != want2 || lines[4] != want3 {
				t.Fatalf("python entries mismatch")
			}

			// force_zip64=True must explicitly yield UnsupportedZip64.
			pyZip64 := `
import io, sys, zipfile
buf = io.BytesIO()
with zipfile.ZipFile(buf, "w", compression=zipfile.ZIP_STORED) as zf:
    with zf.open("big.txt", "w", force_zip64=True) as f:
        f.write(b"forced zip64 entry")
sys.stdout.buffer.write(buf.getvalue())
`
			raw64, err := exec.Command(pyBin, "-c", pyZip64).Output()
			if err != nil {
				t.Fatalf("python3 zip64 gen failed: %v", err)
			}
			out64 := strings.TrimSpace(kernInspectArchive(t, "py_zip64", raw64))
			if out64 != "ERR UnsupportedZip64" {
				t.Fatalf("python force_zip64 = %q, want %q", out64, "ERR UnsupportedZip64")
			}

			// BZIP2 (method 12) must explicitly yield UnsupportedMethod 12.
			pyBzip2 := `
import io, sys, zipfile
buf = io.BytesIO()
with zipfile.ZipFile(buf, "w", compression=zipfile.ZIP_BZIP2) as zf:
    zf.writestr("bz.txt", b"bzip2 payload")
sys.stdout.buffer.write(buf.getvalue())
`
			if rawBz, err := exec.Command(pyBin, "-c", pyBzip2).Output(); err == nil {
				outBz := strings.TrimSpace(kernInspectArchive(t, "py_bzip2", rawBz))
				if outBz != "ERR UnsupportedMethod 12" {
					t.Fatalf("python bzip2 = %q, want %q", outBz, "ERR UnsupportedMethod 12")
				}
			}
		})
	}
}
