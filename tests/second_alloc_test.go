package tests

import (
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
)

// The bare-metal heap rounds each block up to 16 bytes. With 128 bytes
// the initial reservation fits but the next allocation fails. Probing
// the whole free region after each call checks that cleanup reclaimed it.
const secondAllocProgram = `module fs
import "std/histogram"
import "std/path"

// fits reports whether one block of n bytes can be allocated now.
func fits(n: usize) -> bool {
    match Vec[u8].try_with_capacity(n) {
        Ok(v) => return true
        Err(e) => return false
    }
}
func say(label: view[]u8, ok: bool) {
    print_str(label)
    if ok { print_str(": yes") } else { print_str(": no") }
    println()
}
func built(r: own Result[histogram.Histogram, histogram.HistogramErr]) {
    match r {
        Ok(h) => print_str("ok")
        Err(e) => {
            match e {
                NoMemory => print_str("NoMemory")
                _ => print_str("another error")
            }
        }
    }
    println()
}
func normalized(p: view[]u8) {
    match path.try_normalize(p) {
        Ok(s) => print_str(s.as_view())
        Err(e) => print_str("OutOfMemory")
    }
    println()
}
func main() -> i32 {
    say("heap is 128", fits(128usize) && !fits(129usize))

    // 113 bytes reserved (a block of 128), then 32 for the 25-byte result.
    with long := "/abcdefghijklmnopqrstuvwx/12345678901234567890/12345678901234567890/12345678901234567890/123456789012/../../../.." {
        print_u64(u64(len(long))); println()
        say("normalize first fits", fits(len(long)))
        normalized(long)
    }
    say("normalize freed", fits(128usize))
    normalized("/abcdefghijklmnopqrstuvwx/..//abcdefghijklmnopqrstuvwx")

    // A 128-byte result fits only if normalization reuses its scratch
    // buffer and joining reserves the slash before appending either half.
    with full := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789ab/abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789c" {
        match path.try_normalize(full) {
            Ok(s) => say("normalize once", s.equals(full))
            Err(e) => say("normalize once", false)
        }
        match path.try_join(full[0usize:64usize], full[65usize:128usize]) {
            Ok(s) => say("join once", s.equals(full))
            Err(e) => say("join once", false)
        }
    }
    say("paths freed", fits(128usize))

    // 64 bytes of bounds, then 72 of counts.
    eight := [1i64, 2i64, 3i64, 4i64, 5i64, 6i64, 7i64, 8i64]
    say("new first fits", fits(64usize))
    built(histogram.Histogram.new(eight))
    say("new freed", fits(128usize))
    vals := [1i64]
    say("from_slice first fits", fits(64usize))
    built(histogram.Histogram.from_slice(eight, vals))
    say("from_slice freed", fits(128usize))

    // The original holds 32 + 48, leaving 48: bounds fit, counts do not.
    four := [1i64, 2i64, 3i64, 4i64]
    match histogram.Histogram.from_slice(four, vals) {
        Ok(h) => {
            say("clone first fits", fits(32usize))
            built(h.try_clone())
            say("clone freed", fits(48usize) && !fits(49usize))
            say("original intact", h.total() == 1u64 && h.counts()[0usize] == 1u64)
        }
        Err(e) => { print_str("no original"); println() }
    }
    say("original freed", fits(128usize))
    return 0i32
}
`

func TestSecondAllocationFails(t *testing.T) {
	want := []byte(`heap is 128: yes
113
normalize first fits: yes
OutOfMemory
normalize freed: yes
/abcdefghijklmnopqrstuvwx
normalize once: yes
join once: yes
paths freed: yes
new first fits: yes
NoMemory
new freed: yes
from_slice first fits: yes
NoMemory
from_slice freed: yes
clone first fits: yes
NoMemory
clone freed: yes
original intact: yes
original freed: yes
{"halt":{"code":0}}
`)
	for _, triple := range fsTriples {
		for _, opt := range []string{"debug", "release"} {
			t.Run(triple+"/"+opt, func(t *testing.T) {
				bootable(t, triple)
				img, err := buildImage(t, secondAllocProgram, native.Options{Triple: triple, HeapBytes: 128, Opt: opt})
				if err != nil {
					t.Fatalf("build: %v", err)
				}
				qemuRun(t, triple, img, want)
			})
		}
	}
}
