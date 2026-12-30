package llvm

import "fmt"

// wasmStackCheck observes the adjusted linear stack pointer, including any
// return slots or spill areas selected by LLVM. The valid range is inclusive
// [16, StackBytes + 16]. Subtracting the null guard WITHOUT nuw turns both
// underflow below 16 and a frame subtraction wrapping through zero into an
// unsigned out-of-range comparison. This guard must precede parameter stores.
func (e *emitter) wasmStackCheck(location, next string) string {
	return fmt.Sprintf(`  %%wasm.sp = call ptr @llvm.stacksave.p0()
  %%wasm.addr = ptrtoint ptr %%wasm.sp to %s
  %%wasm.offset = sub %s %%wasm.addr, 16
  %%wasm.exhausted = icmp ugt %s %%wasm.offset, %d
  br i1 %%wasm.exhausted, label %%wasm.trap, label %%%s
wasm.trap:
  call void @kern_trap(i32 %d, %s)
  unreachable
%s:
`, e.word(), e.word(), e.word(), e.opts.StackBytes, next, trapKind("stack"), location, next)
}

// Generated glue has no declaration span. Keep the original entry label as
// the predecessor of any loop phis in the body after inserting the check.
func (e *emitter) glueEntry() string {
	if !e.opts.Wasm {
		return "entry:\n"
	}
	return "wasm.check:\n" + e.wasmStackCheck("i64 0, i64 0, ptr null", "entry")
}
