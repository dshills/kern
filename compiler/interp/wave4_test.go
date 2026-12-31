package interp_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func runInterpSrc(t *testing.T, src string) (int, string, string) {
	t.Helper()
	prog := resolve.Resolve([]*source.File{{Name: "wave4.kern", Bytes: []byte(src)}})
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %v", prog.Diags)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %v", ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %v", ds)
	}
	var out, errb bytes.Buffer
	it := interp.New(mod, "wave4.kern", &out, &errb)
	code := it.Run()
	return code, out.String(), errb.String()
}

// Explicit release() on RwLock and Channel must be idempotent so scope-exit
// destructors do not double-free or double-drop.
func TestSyncReleaseIdempotent(t *testing.T) {
	code, out, errb := runInterpSrc(t, `module t
import "std/sync"
func main() -> i32 {
    rw := sync.RwLock[Vec[u64]].new(Vec[u64].new())
    rw.release()
    ch := sync.Channel[Vec[u64]].new(4usize)
    v := Vec[u64].new()
    v.push(1u64)
    match ch.try_send(v) {
        Ok(u) => {}
        Err(back) => { drop(back) }
    }
    ch.release()
    // Repeated release is a safe no-op; try_recv on released channel is None.
    ch.release()
    match ch.try_recv() {
        Some(x) => { drop(x); return 2i32 }
        None => {}
    }
    print_str("ok\n")
    return 0i32
}
`)
	if code != 0 || out != "ok\n" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errb)
	}
}

func TestRestoreDefaultTrapHandler(t *testing.T) {
	code, out, errb := runInterpSrc(t, `module t
func report(info: view[TrapInfo]) { print_str("unexpected") }
func main() {
    initial := trap.set_handler(report)
    replaced := trap.set_handler(initial)
    trap()
}
`)
	if code != 134 || out != "" || strings.Count(errb, "\n") != 1 ||
		!strings.Contains(errb, `"trap":{"kind":"explicit","file":"wave4.kern"`) {
		t.Fatalf("restored handler: code=%d out=%q err=%q", code, out, errb)
	}
}

// Custom trap handler in interpreter must receive a non-null NUL-terminated
// TrapInfo.file matching the source file name.
func TestTrapHandlerFileNonNull(t *testing.T) {
	code, out, errb := runInterpSrc(t, `module t
contract { requires "info.file is a NUL-terminated C string" }
func on_trap(info: view[TrapInfo]) {
    unsafe {
        b0 := ptr_load(info.file)
        print_u64(u64(b0))
        println()
    }
}
func main() -> i32 {
    prev := trap.set_handler(on_trap)
    drop(prev)
    trap()
    return 0i32
}
`)
	// 'w' == 119 from "wave4.kern"
	if code != 134 || strings.TrimSpace(out) != "119" {
		t.Fatalf("expected trap exit 134 and first byte 119 ('w'), got code=%d out=%q err=%q", code, out, errb)
	}
}

// File.read_all after seeking near EOF must read only the remaining bytes
// without sizing its Vec capacity to the full file length.
func TestReadAllRespectsSeekOffset(t *testing.T) {
	p := filepath.Join(t.TempDir(), "data.bin")
	content := strings.Repeat("A", 10000) + "TAIL1234"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	src := `module t
import "std/io"
func run() -> Result[i32, io.IoErr] {
    f := io.open_read("` + filepath.ToSlash(p) + `")?
    pos := f.seek(io.SeekFrom.End(-8i64))?
    buf := f.read_all()?
    print_u64(u64(buf.len()))
    print_str(" ")
    print_u64(u64(buf.capacity()))
    print_str(" ")
    print_str(buf.as_view())
    println()
    if pos == 0u64 {}
    return Ok(0i32)
}
func main() -> i32 {
    match run() {
        Ok(c) => { return c }
        Err(e) => { return 1i32 }
    }
}
`
	src = strings.ReplaceAll(src, "_ := f.seek", "pos := f.seek")
	code, out, errb := runInterpSrc(t, src)
	if code != 0 || strings.TrimSpace(out) != "8 8 TAIL1234" {
		t.Fatalf("expected '8 8 TAIL1234', got code=%d out=%q err=%q", code, out, errb)
	}
}

// Shared deepClone under concurrent copy(wrap) must be race-free under -race.
func TestSharedDeepCloneRaceFree(t *testing.T) {
	code, out, errb := runInterpSrc(t, `module t
struct Wrap nocopy { s: Shared[u64] }
func worker(w: view[Wrap]) -> u64 {
    var acc: u64 = 0u64
    for i in 0u64..200u64 {
        c := copy(w)
        acc = acc + c.s.get()
    }
    return acc
}
func main() -> i32 {
    w := Wrap { s: Shared[u64].new(1u64) }
    var sum: u64 = 0u64
    with sc := thread.scope() {
        match sc.spawn(worker, w) {
            Ok(j1) => {
                match sc.spawn(worker, w) {
                    Ok(j2) => { sum = j1.get() + j2.get() }
                    Err(e) => { return 2i32 }
                }
            }
            Err(e) => { return 1i32 }
        }
    }
    print_u64(sum)
    println()
    return 0i32
}
`)
	if code != 0 || strings.TrimSpace(out) != "400" {
		t.Fatalf("expected 400, got code=%d out=%q err=%q", code, out, errb)
	}
}
