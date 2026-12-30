package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// The Atomic API is shared between the reference and native compilers.
// Check the source location independently, including through an imported
// generic field. Rejection must precede any LLVM or executable output.
func TestSelfhostAtomicOwnership(t *testing.T) {
	const lib = "module lib\nstruct Boxed[T] { Cell: T }\n"
	const header = "module app\nimport \"lib\"\n"
	for _, tc := range []struct {
		name, source string
		code         diag.Code
	}{
		{"by value", "func f(|x: Atomic[u64]|) {}", "PARAM_OWN_REQUIRED"},
		{"nested", "func f(|x: lib.Boxed[Atomic[u32]]|) {}", "PARAM_OWN_REQUIRED"},
		{"moved", "func f() { a := Atomic[u64].new(1u64); b := a; print_u64(|a|.load(Ordering.relaxed)) }", "OWN_USE_AFTER_MOVE"},
		{"borrow", "func f(x: view[Atomic[u64]]) -> Atomic[u64] { return |x| }", "OWN_PARTIAL_MOVE"},
		{"bound", "func accept[T: Copy](x: view[T]) {}\nfunc f() { a := Atomic[u32].new(1u32); |accept(a)| }", "CONSTRAINT_UNSATISFIED"},
		{"field read", "func f(x: view[Atomic[u32]]) -> u32 { return |x.inner| }", "NAME_PRIVATE"},
		{"field write", "func f() { x := Atomic[u32].new(0u32); |x.inner| = 1u32 }", "NAME_PRIVATE"},
		{"literal", "func f() -> Atomic[u64] { return Atomic[u64] { |inner: 1u64| } }", "NAME_PRIVATE"},
		{"C result", `|extern "C" func f() -> Atomic[u64]|`, "FFI_UNSUPPORTED_TYPE"},
		{"C nested parameter", `extern "C" func f(|x: lib.Boxed[Atomic[u32]]|)`, "FFI_UNSUPPORTED_TYPE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := header + tc.source + "\nfunc main() {}\n"
			span := diag.Span{Start: strings.IndexByte(src, '|'), End: strings.LastIndexByte(src, '|') - 1}
			checkPlaceRejection(t, lib, strings.ReplaceAll(src, "|", ""), tc.code, span)
		})
	}
}

func TestSelfhostAtomicMoveAndBorrow(t *testing.T) {
	const src = `module app
struct Counter { hits: Atomic[u64] }
func transfer(c: own Counter) -> Counter { return c }
func read(c: view[Counter]) -> u64 { return c.hits.load(Ordering.acquire) }
func main() {
    c := Counter { hits: Atomic[u64].new(27u64) }
    print_u64(read(c))
    d := transfer(c)
    d.hits.store(42u64, Ordering.release)
    print_u64(read(d))
}
`
	checkOutputTrace(t, src, []byte("2742"))
}
