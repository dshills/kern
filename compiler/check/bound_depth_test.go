package check_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// nestedBounds drops a Watch whose argument is depth Wraps around owner. Each
// Wrap has a bound on its declaration and one on its impl.
func nestedBounds(depth int, owner string) string {
	typ := "Phantom[" + owner + "]"
	value := typ + " { tag: 0u8 }"
	for range depth {
		typ = "Wrap[" + typ + "]"
		value = typ + " { inner: " + value + " }"
	}
	return `module t
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
func set(x: edit[u8]) { x = 1u8 }
struct Owner nocopy { v: u8 }
impl Owner { destructor(edit self) { n = 1u8 } }
struct Other nocopy { v: u8 }
impl Other { destructor(edit self) { other = 2u8 } }
interface Make { func make() -> Self }
impl Make for Owner { func make() -> Owner { return Owner { v: 1u8 } } }
impl Make for Other { func make() -> Other { return Other { v: 1u8 } } }
interface Run { func run(view self) }
struct Phantom[U: Make] { tag: u8 }
impl[U: Make] Run for Phantom[U] { func run(view self) { v := U.make(); drop(v) } }
struct Wrap[R: Run] { inner: R }
impl[R: Run] Run for Wrap[R] { func run(view self) { self.inner.run() } }
struct Watch[C: Run] nocopy { c: C }
impl[C: Run] Watch[C] { destructor(edit self) { self.c.run() } }
func hold[T](x: own T) { with s := thread.scope() { j := s.spawn(set, n); drop(x) } }
func main() { hold(Watch[` + typ + "] { c: " + value + " }) }\n"
}

// The nested arguments are reached through the declared bounds and again
// through each selected method, which must not double the work per level.
func TestNestedBoundDepth(t *testing.T) {
	for _, depth := range []int{0, 1, 9, 16} {
		for _, owner := range []string{"Owner", "Other"} {
			t.Run(fmt.Sprintf("%d/%s", depth, owner), func(t *testing.T) {
				src := nestedBounds(depth, owner)
				verifyCall(t, src, owner == "Owner", strings.Index(src, "func hold"))
			})
		}
	}
	allocs := func(depth int) float64 {
		prog := resolveBounds(t, depth)
		return testing.AllocsPerRun(1, func() { check.Check(prog) })
	}
	if a, b := allocs(8), allocs(16); b > 4*a {
		t.Errorf("doubling the depth took %.0f allocations, from %.0f", b, a)
	}
}

func resolveBounds(tb testing.TB, depth int) *resolve.Program {
	tb.Helper()
	prog := resolve.Resolve([]*source.File{{Name: "t.kern", Bytes: []byte(nestedBounds(depth, "Other"))}})
	if len(prog.Diags) > 0 {
		tb.Fatalf("unexpected resolve diagnostics: %v", prog.Diags)
	}
	return prog
}

func BenchmarkNestedBounds(b *testing.B) {
	for _, depth := range []int{1, 4, 8, 12, 16} {
		b.Run(fmt.Sprint(depth), func(b *testing.B) {
			prog := resolveBounds(b, depth)
			b.ReportAllocs()
			for b.Loop() {
				check.Check(prog)
			}
		})
	}
}
