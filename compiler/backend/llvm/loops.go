package llvm

import "fmt"

// Read eight u16s per 128-bit load. Keep the scalar loop intact until
// vectorization, otherwise early unrolling can leave individual byte swaps
// and lane inserts. Give the vector loop its own metadata so LLVM can
// still unroll it for short, known trip counts. Each back edge needs a
// distinct, self-referencing ID. DWARF builds skip this specialization.
func (e *emitter) reductionHint() int {
	id := e.loopIDs
	e.loopIDs++
	const hints = `!{!"llvm.loop.unroll.disable"}, !{!"llvm.loop.vectorize.width", i32 8}, !{!"llvm.loop.vectorize.followup_vectorized", !{!"llvm.loop.isvectorized", i32 1}}`
	fmt.Fprintf(&e.tail, "!%d = distinct !{!%d, %s}\n", id, id, hints)
	return id
}
