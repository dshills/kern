package llvm

import (
	"fmt"
	"strings"

	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/layout"
	"github.com/dshills/kern/compiler/resolve"
)

// repeatArray lowers an array of identical integer records as a vector
// shuffle. Expanding every copy into field stores first makes LLVM analyze
// a long chain of stores, only to rediscover the repeated lanes.
func (fe *fnEmit) repeatArray(i *ir.MakeArray, arr *resolve.Array, ty string) bool {
	if !fe.e.opts.Release || fe.e.opts.Freestanding || fe.e.opts.Wasm || fe.e.dbg != nil || fe.e.rec != nil {
		return false
	}
	if arr.Len != len(i.Elems) || arr.Len < 4 || arr.Len > 32 {
		return false
	}
	n, ok := arr.Elem.(*resolve.Named)
	if !ok || n.Decl.Kind != resolve.KindStruct || n.Decl.Packed || layout.Opaque(n) {
		return false
	}
	fields := len(n.Decl.Fields)
	lanes := fields * arr.Len
	// Bound shuffle legalization work and leave small literals in SSA.
	// In particular, the element itself must fit in a register aggregate.
	if fields < 2 || fields > 8 || lanes < 16 || lanes > 64 {
		return false
	}
	args := typeArgs(n)
	for _, f := range n.Decl.Fields {
		t := resolve.Subst(f.Type, args)
		if !resolve.IsInteger(t) || fe.e.lty(t) != "i64" {
			return false
		}
	}
	// A padding-free record of words has the same memory layout as its
	// lanes. Compare emitted operands: distinct IR loads can resolve to
	// one SSA register, but two reads of a mutable place need not agree.
	if !resolve.IsCopy(n) || fe.e.layout().Of(n).Size != fields*8 {
		return false
	}
	val := fe.v(i.Elems[0])
	for _, el := range i.Elems[1:] {
		if fe.v(el) != val {
			return false
		}
	}
	elem := fe.e.lty(n)
	pattern := "poison"
	for k := 0; k < fields; k++ {
		word, next := fe.next("t"), fe.next("t")
		fe.emit("%s = extractvalue %s %s, %d", word, elem, val, k)
		fe.emit("%s = insertelement <%d x i64> %s, i64 %s, i32 %d", next, fields, pattern, word, k)
		pattern = next
	}
	// Reuse a half-array pattern for even lengths. Two stores keep
	// the shuffle small enough to avoid extra code on Apple Silicon.
	width := lanes
	if arr.Len%2 == 0 {
		width /= 2
	}
	mask := make([]string, width)
	for j := range mask {
		mask[j] = fmt.Sprintf("i32 %d", j%fields)
	}
	v := fe.next("t")
	fe.emit("%s = shufflevector <%d x i64> %s, <%d x i64> poison, <%d x i32> <%s>", v, fields, pattern, fields, width, strings.Join(mask, ", "))
	tmp := fe.alloca(ty)
	fe.emit("store <%d x i64> %s, ptr %s, align 8", width, v, tmp)
	if width != lanes {
		second := fe.next("t")
		fe.emit("%s = getelementptr inbounds i64, ptr %s, i64 %d", second, tmp, width)
		fe.emit("store <%d x i64> %s, ptr %s, align 8", width, v, second)
	}
	fe.loadResult(i.Dst, tmp)
	return true
}
