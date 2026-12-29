package format_test

import (
	"testing"

	"github.com/dshills/kern/compiler/format"
	"github.com/dshills/kern/compiler/source"
)

func TestFormatCapabilities(t *testing.T) {
	in := `module m
import "std/time"

interface Store {
    func put(edit self, v: u64)
}

capability   store:   edit   Store
capability clock: time.Clock

func work[T: Copy](x: T) -> u64   needs { clock, store } {
    store.put(clock.now_ns())
    return clock.now_ns()
}

func main() -> i32 {
    fc := time.FakeClock.new(1u64)
    provide { clock = fc } {
        print_u64(clock.now_ns())
    }
    return 0i32
}
`
	f := &source.File{Name: "cap.kern", Bytes: []byte(in)}
	out1, ds := format.Format(f)
	if len(ds) > 0 {
		t.Fatalf("first format failed: %v", ds)
	}
	want := `module m
import "std/time"

interface Store {
    func put(edit self, v: u64)
}

capability store: edit Store
capability clock: time.Clock

func work[T: Copy](x: T) -> u64 needs { clock, store } {
    store.put(clock.now_ns())
    return clock.now_ns()
}

func main() -> i32 {
    fc := time.FakeClock.new(1u64)
    provide { clock = fc } {
        print_u64(clock.now_ns())
    }
    return 0i32
}
`
	if string(out1) != want {
		t.Fatalf("format mismatch:\n--- want ---\n%s\n--- got ---\n%s", want, string(out1))
	}
	// Idempotency check.
	out2, ds2 := format.Format(&source.File{Name: "cap.kern", Bytes: out1})
	if len(ds2) > 0 || string(out2) != string(out1) {
		t.Fatalf("format not idempotent: ds=%v\n%s", ds2, string(out2))
	}
}
