; Exercise the exact codegen primitives used by checked Kern functions.
target triple = "wasm64-unknown-unknown"
declare ptr @llvm.stacksave.p0()
declare void @kern_trap(i32, i64, i64, ptr) noreturn cold
declare {i64, i1} @llvm.umul.with.overflow.i64(i64, i64)
declare {i64, i1} @llvm.smul.with.overflow.i64(i64, i64)

define i64 @frame(i32 %depth, i64 %index) noredzone noinline {
  %a = alloca [256 x i8], align 16
  %p = call ptr @llvm.stacksave.p0()
  %s = ptrtoint ptr %p to i64
  %relative = sub i64 %s, 16
  %outside = icmp ugt i64 %relative, 65536
  br i1 %outside, label %trap, label %ok
trap:
  call void @kern_trap(i32 10, i64 1, i64 2, ptr null)
  unreachable
ok:
  %slot = getelementptr i8, ptr %a, i64 %index
  store volatile i8 42, ptr %slot
  %more = icmp ne i32 %depth, 0
  br i1 %more, label %recur, label %end
recur:
  %d = sub i32 %depth, 1
  %r = call i64 @frame(i32 %d, i64 %index)
  %v = load volatile i8, ptr %slot
  %n = zext i8 %v to i64
  %result = add i64 %r, %n
  ret i64 %result
end:
  ret i64 %s
}
define i32 @signed_overflow(i64 %x, i64 %y) {
  %pair = call {i64,i1} @llvm.smul.with.overflow.i64(i64 %x, i64 %y)
  %b = extractvalue {i64,i1} %pair, 1
  %r = zext i1 %b to i32
  ret i32 %r
}
define i32 @unsigned_overflow(i64 %x, i64 %y) {
  %pair = call {i64,i1} @llvm.umul.with.overflow.i64(i64 %x, i64 %y)
  %b = extractvalue {i64,i1} %pair, 1
  %r = zext i1 %b to i32
  ret i32 %r
}
define double @rem64(double %x, double %y) {
  %r = frem double %x, %y
  ret double %r
}
define float @rem32(float %x, float %y) {
  %r = frem float %x, %y
  ret float %r
}
