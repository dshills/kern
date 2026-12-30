package layout

import (
	"math"
	"slices"
	"testing"

	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func TestConcurrentTargetLayouts(t *testing.T) {
	p := resolve.Resolve([]*source.File{{Name: "t.kern", Bytes: []byte(`module m
struct Slot { p: RawPtr[u8]; tag: u32 }
struct Pair[T] { b: u8; key: T }
struct Packet packed { b: u8; offset: usize }
union Value[T] { Empty; Full(T, u8) }
`)}})
	if len(p.Diags) > 0 {
		t.Fatal(p.Diags)
	}
	ty := func(name string, args ...resolve.Type) *resolve.Named {
		return &resolve.Named{Decl: p.Main.Types[name], Args: args}
	}
	// Deliberately share declaration and instantiation identities among targets.
	slot := ty("Slot")
	packet := ty("Packet")
	pair := ty("Pair", slot)
	value := ty("Value", pair)
	for _, triple := range []string{"", "wasm32", "wasm64", "wasm32-unknown-unknown"} {
		t.Run("target="+triple, func(t *testing.T) {
			t.Parallel()
			n := 8
			if triple == "wasm32" || triple == "wasm32-unknown-unknown" {
				n = 4
			}
			c := ForTarget(triple)
			if c.PtrSize() != n {
				t.Fatal(c.PtrSize())
			}
			for _, tc := range []struct {
				typ         resolve.Type
				size, align int
			}{
				{&resolve.Prim{Name: "isize"}, n, n},
				{&resolve.Prim{Name: "usize"}, n, n},
				{&resolve.Prim{Name: "i64"}, 8, 8},
				{&resolve.Prim{Name: "f64"}, 8, 8},
				{&resolve.Access{}, n, n},
				{&resolve.Access{Seq: true}, 2 * n, n},
				{&resolve.Slice{}, 2 * n, n},
				{&resolve.Func{}, n, n},
				{&resolve.Func{Closure: true}, 2 * n, n},
				{&resolve.Named{Decl: p.Core.Types["Shared"], Args: []resolve.Type{slot}}, n, n},
				{slot, 2 * n, n}, {packet, 1 + n, 1}, {pair, 3 * n, n}, {value, 5 * n, n},
				{&resolve.Array{Len: 3, Elem: pair}, 9 * n, n},
				{&resolve.Tuple{Elems: []resolve.Type{pair, slot}}, 5 * n, n},
			} {
				if got := c.Of(tc.typ); got.Size != tc.size || got.Align != tc.align {
					t.Errorf("%T: got %+v, want size %d, align %d", tc.typ, got, tc.size, tc.align)
				}
			}
			for range 10 {
				if got := c.Of(slot).Fields; !slices.Equal(got, []int{0, n}) {
					t.Fatal(got)
				}
				if got := c.VariantLayout(value, value.Decl.Variants[1]); !slices.Equal(got, []int{n, 4 * n}) {
					t.Fatal(got)
				}
			}
		})
	}
}

func TestTargetLayoutSaturation(t *testing.T) {
	narrow := ForTarget("wasm32")
	byteType := &resolve.Prim{Name: "u8"}
	wordType := &resolve.Prim{Name: "u32"}
	exact := &resolve.Array{Len: math.MaxUint32, Elem: byteType}
	if got := narrow.Of(exact).Size; got != math.MaxUint32 {
		t.Fatal(got)
	}
	// The last 3 bytes fit. Final alignment requires a fourth, which doesn't.
	padded := &resolve.Tuple{Elems: []resolve.Type{wordType, &resolve.Array{Len: math.MaxUint32 - 4, Elem: byteType}}}
	for _, typ := range []resolve.Type{padded, &resolve.Tuple{Elems: []resolve.Type{exact, wordType}}, &resolve.Array{Elem: wordType, Len: math.MaxInt}} {
		if got := narrow.Of(typ).Size; got != 1<<32 {
			t.Fatalf("wasm32: %+v", got)
		}
	}
	if got := ForTarget("wasm64").Of(&resolve.Array{Len: math.MaxInt, Elem: wordType}).Size; got != MaxSize {
		t.Fatalf("wasm64: %v", got)
	}
}
