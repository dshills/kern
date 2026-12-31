package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// Self and the interface parameter K both appear in the method's bound.
// Inference and explicit specialization must preserve both substitutions.
func TestSelfhostInterfaceSelfBounds(t *testing.T) {
	const src = `module demo
interface Source[T, K: Copy] { func read(view self, key: K) -> T }
interface Reader[K: Copy] {
    func fetch[S: Source[Self, K]](view self, source: view[S], key: K) -> Self
    func first[S: Source[Self, K]](source: view[S], key: K) -> Self
}
impl Source[u32, u8] for u16 {
    func read(view self, key: u8) -> u32 { return 70000u32 + u32(key) }
}
impl Reader[u8] for u32 {
    func fetch[X: Source[u32, u8]](view self, source: view[X], key: u8) -> u32 {
        return source.read(key)
    }
    func first[X: Source[u32, u8]](source: view[X], key: u8) -> u32 {
        return source.read(key)
    }
}
func fetch[K: Copy, T: Reader[K], S: Source[T, K]](r: view[T], s: view[S], key: K) -> T {
    return r.fetch(s, key)
}
func first[K: Copy, T: Reader[K], S: Source[T, K]](s: view[S], key: K) -> T {
    return T.first[S](s, key)
}
func main() {
    r := 1u32
    s := 2u16
    print_u64(u64(fetch(r, s, 7u8))); println()
    print_u64(u64(first[u8, u32, u16](s, 9u8)))
}
`
	checkOutputTrace(t, src, []byte("70007\n70009"))

	for _, tc := range []struct{ name, signature, bound, site string }{
		{"receiver", "func fetch[K", "Source[u32, K]", "r.fetch(s, key)"},
		{"interface argument", "func first[K", "Source[T, u8]", "T.first[S]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A generic body must hold for all callers, even if main happens
			// to instantiate the same concrete types as this narrower bound.
			start := strings.Index(src, tc.signature)
			bad := src[:start] + strings.Replace(src[start:], "Source[T, K]", tc.bound, 1)
			at := strings.Index(bad, tc.site)
			checkFlowFindings(t, bad, []flowFinding{{"CONSTRAINT_UNSATISFIED", diag.Span{Start: at, End: at + len(tc.site)}}})
		})
	}
}
