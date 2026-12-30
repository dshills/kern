package resolve

import (
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func TestParameterizedBounds(t *testing.T) {
	const nested = `struct Holder[E] { v: E }
struct Val[E] { x: E }
interface A[T] { func get(view self) -> T }
impl A[Val[T]] for Holder[T] {
    func get(view self) -> Val[T] { return Val[T] { x: copy(self.v) } }
}
func read[U: A[Val[T]], T](x: view[U]) -> T { return x.get().x }
`
	const method = `interface A[T] {}
interface B[T] { func get[U: A[T]](view self, x: view[U]) }
`
	const owner = `interface A[T] {}
impl A[u16] for u8 {}
struct Holder[T] { v: T }
impl Holder[T] { func f[U](view self, x: view[U]) where T: A[U] {} }
`
	for _, tc := range []struct {
		name, body string
		code       diag.Code
	}{
		{"nested", nested + "func use(x: view[Holder[u32]]) -> u32 { return read[Holder[u32],u32](x) }", ""},
		{"nested mismatch", nested + "func use(x: view[Holder[u32]]) -> u8 { return read[Holder[u32],u8](x) }", "CONSTRAINT_UNSATISFIED"},
		{"generic method", method + "impl B[u8] for u32 { func get[X:A[u8]](view self, x:view[X]) {} }", ""},
		{"generic method mismatch", method + "impl B[u8] for u32 { func get[X:A[u16]](view self, x:view[X]) {} }", "IMPL_SIGNATURE_MISMATCH"},
		{"method parameter shadow", "interface A[T] { func get[T](view self, x:view[T]) -> T }", "NAME_DUPLICATE"},
		{"where method argument", owner + "func use(x:view[Holder[u8]]) { y:=1u16; x.f(y) }", ""},
		{"where method mismatch", owner + "func use(x:view[Holder[u8]]) { y:=1u32; x.f(y) }", "CONSTRAINT_UNSATISFIED"},
		{"bound on later parameter", "interface A[T:Copy] {}\nfunc read[U:A[T],T:Copy](x:view[U]){}", ""},
		{"missing bound on later parameter", "interface A[T:Copy] {}\nfunc read[U:A[T],T](x:view[U]){}", "CONSTRAINT_UNSATISFIED"},
		{"nested marker check", "interface A[T:Copy] {}\nfunc read[U:A[Vec[u8]]](x:view[U]){}", "CONSTRAINT_UNSATISFIED"},
		{"forward declaration", "struct Pair[U:A[T], T:Copy] { x: U }\ninterface A[T:Copy] {}", ""},
		{"duplicate declarations", "interface A[T:Copy] {}\ninterface A {}", "NAME_DUPLICATE"},
		{"capability provider", `interface A[T] { func get(view self) -> T }
capability sample: A[u8]
impl A[u16] for u32 { func get(view self) -> u16 { return 2u16 } }
func use(x: u32) { provide { sample = x } {} }`, "CONSTRAINT_UNSATISFIED"},
		{"multiple where bounds", `interface A[T] {}
interface B[T] {}
struct Holder[T] {v:T}
impl Holder[T] {func f(view self) where T:A[u32], T:B[u32] { use(self.v) }}
func use[X:A[u32]+B[u32]](x:view[X]){}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := resolveSrc(t, "module app\n"+tc.body+"\n")
			if tc.code == "" {
				if len(p.Diags) > 0 {
					t.Fatalf("unexpected diagnostics: %s", codes(p))
				}
			} else if len(p.Diags) != 1 || p.Diags[0].Code != tc.code {
				t.Fatalf("want %s, got %s", tc.code, codes(p))
			}
		})
	}
}
