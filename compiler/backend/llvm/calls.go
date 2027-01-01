package llvm

import (
	"fmt"
	"math"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/layout"
	"github.com/dshills/kern/compiler/resolve"
)

// typedArgs renders "ty val, ty val" for call arguments.
func (fe *fnEmit) typedArgs(args []*ir.Value) string { return fe.typedArgsFor(args, false) }

// typedArgsFor renders the arguments of a call by kern's convention, or by
// C's when c is set.
func (fe *fnEmit) typedArgsFor(args []*ir.Value, c bool) string {
	var parts []string
	reused := false
	for _, a := range args {
		if !c && !fe.isAccess(a) && fe.e.isLarge(a.Type) {
			// A whole zero value has no backing storage to keep live. Refill
			// one scratch slot across calls, never twice in the same call.
			if !reused && fe.vals[a] == "zeroinitializer" && fe.addrs[a] == "" {
				if fe.zeroArg == nil {
					fe.zeroArg = make(map[string]string)
				}
				ty := fe.e.mty(a.Type)
				addr := fe.zeroArg[ty]
				if addr == "" {
					addr = fe.alloca(ty)
					fe.zeroArg[ty] = addr
				}
				fe.storeValue(a, addr)
				parts = append(parts, "ptr "+addr)
				reused = true
				continue
			}
			// in memory: the value's own storage, which nothing writes
			// while the callee copies from it
			parts = append(parts, "ptr "+fe.spill(a))
			continue
		}
		parts = append(parts, fe.argParts(a)...)
	}
	return strings.Join(parts, ", ")
}

// argParts renders one argument: a sequence access becomes two scalars
// (pointer, length), matching paramDecls.
func (fe *fnEmit) argParts(a *ir.Value) []string {
	if fe.isAccess(a) {
		if seq, _ := accessInfo(a.Type); seq {
			p, n := fe.seqParts(a)
			return []string{"ptr " + p, fe.e.word() + " " + n}
		}
	}
	return []string{fe.argType(a) + " " + fe.v(a)}
}

// callResult emits the call with the right result handling.
func (fe *fnEmit) directCall(dsts []*ir.Value, retTypes []resolve.Type, callee string, args string) {
	fe.callWith(dsts, retTypes, callee, args, false)
}

// callWith emits a call by kern's convention, or by C's when c is set.
func (fe *fnEmit) callWith(dsts []*ir.Value, retTypes []resolve.Type, callee string, args string, c bool) {
	if !c && fe.e.retInMemory(retTypes) {
		// the result is written into storage of this function's, which is
		// then the value's own
		a := fe.alloca(fe.e.mty(retTypes[0]))
		if args != "" {
			args = ", " + args
		}
		fe.emit("call void %s(ptr %s%s)", callee, a, args)
		if len(dsts) == 1 {
			fe.addrs[dsts[0]] = a
		}
		return
	}
	switch {
	case len(retTypes) == 0 || (len(retTypes) == 1 && isUnit(retTypes[0])):
		fe.emit("call void %s(%s)", callee, args)
		if len(dsts) == 1 {
			fe.vals[dsts[0]] = "zeroinitializer"
		}
	case len(retTypes) == 1:
		fe.emit("%s = call %s %s(%s)", fe.v(dsts[0]), fe.e.lty(retTypes[0]), callee, args)
	default:
		tt := fe.e.lty(&resolve.Tuple{Elems: retTypes})
		r := fe.next("t")
		fe.emit("%s = call %s %s(%s)", r, tt, callee, args)
		for k, d := range dsts {
			fe.emit("%s = extractvalue %s %s, %d", fe.v(d), tt, r, k)
		}
	}
}

func (fe *fnEmit) call(c *ir.Call) {
	if c.Intrinsic != "" {
		fe.intrinsic(c)
		return
	}
	if c.Fn != nil {
		ft, ok := c.Fn.Type.(*resolve.Func)
		if !ok {
			fe.fail("indirect call through %s", c.Fn.Type)
			return
		}
		rets := ft.Ret
		var dsts []*ir.Value
		dsts = append(dsts, c.Dsts...)
		if ft.Closure {
			// a closure value is its function and its environment; the
			// function takes the environment first
			fn := fe.next("t")
			env := fe.next("t")
			fe.emit("%s = extractvalue { ptr, ptr } %s, 0", fn, fe.v(c.Fn))
			fe.emit("%s = extractvalue { ptr, ptr } %s, 1", env, fe.v(c.Fn))
			args := "ptr " + env
			if rest := fe.typedArgs(c.Args); rest != "" {
				args += ", " + rest
			}
			fe.directCall(dsts, rets, fn, args)
			return
		}
		fe.directCall(dsts, rets, fe.v(c.Fn), fe.typedArgs(c.Args))
		return
	}
	callee := fe.e.mod.Func(c.Callee)
	if callee == nil {
		fe.fail("unknown callee %s", c.Callee)
		return
	}
	fe.e.declareCrossFunc(callee)
	sym := fe.e.symOf(callee)
	args := fe.typedArgsFor(c.Args, cABI(callee))
	if callee.Library {
		args = fe.withSpan(args, c.Pos)
	}
	fe.callWith(c.Dsts, callee.Rets, sym, args, cABI(callee))
}

// release calls an accessor's release function with its receiver.
func (fe *fnEmit) release(i *ir.AccessEnd) {
	if strings.Contains(i.Release, ".") && fe.e.mod.Func(i.Release) == nil {
		// runtime intrinsic release (e.g. Mutex.unlock)
		fe.intrinsic(&ir.Call{Intrinsic: i.Release, Args: []*ir.Value{i.Recv}})
		return
	}
	args := fe.typedArgs([]*ir.Value{i.Recv})
	rel := fe.e.mod.Func(i.Release)
	fe.e.declareCrossFunc(rel)
	if rel != nil && rel.Library {
		args = fe.withSpan(args, ast.Pos{})
	}
	fe.directCall(nil, nil, fnSym(i.Release), args)
}

// ---- runtime intrinsics ----

// isAccess reports whether v holds an address (or {ptr, len}) rather than
// a value: access values from access_begin, and values of access type.
func (fe *fnEmit) isAccess(v *ir.Value) bool {
	if fe.accs[v] {
		return true
	}
	_, ok := v.Type.(*resolve.Access)
	return ok
}

// argType is the register type of a call argument.
func (fe *fnEmit) argType(v *ir.Value) string {
	if fe.isAccess(v) {
		return fe.e.accessLty(v.Type)
	}
	return fe.e.lty(v.Type)
}

// vecType is the LLVM vector type of a SIMD array type.
func (fe *fnEmit) vecType(t resolve.Type) (string, *resolve.Array) {
	arr := t.(*resolve.Array)
	return fmt.Sprintf("<%d x %s>", arr.Len, fe.e.lty(arr.Elem)), arr
}

// toVec loads an array value as a vector register.
func (fe *fnEmit) toVec(v *ir.Value) string {
	vt, arr := fe.vecType(v.Type)
	r := fe.next("t")
	// the storage is an array: only its element alignment is guaranteed
	fe.emit("%s = load %s, ptr %s, align %d", r, vt, fe.spill(v), fe.e.layout().Of(arr.Elem).Align)
	return r
}

// fromVec stores a vector register as the array value dst.
func (fe *fnEmit) fromVec(dst *ir.Value, vec string) {
	vt, arr := fe.vecType(dst.Type)
	a := fe.alloca(fe.e.mty(dst.Type))
	fe.emit("store %s %s, ptr %s, align %d", vt, vec, a, fe.e.layout().Of(arr.Elem).Align)
	if fe.e.isLarge(dst.Type) {
		fe.addrs[dst] = a
		return
	}
	fe.emit("%s = load %s, ptr %s", fe.v(dst), fe.e.lty(dst.Type), a)
}

var simdOps = map[string][2]string{"simd_add": {"add", "fadd"}, "simd_sub": {"sub", "fsub"}, "simd_mul": {"mul", "fmul"}, "simd_and": {"and", ""}, "simd_or": {"or", ""}, "simd_xor": {"xor", ""}}

func (fe *fnEmit) simdBinary(c *ir.Call, a []*ir.Value) {
	vt, arr := fe.vecType(a[0].Type)
	op := simdOps[c.Intrinsic][0]
	if resolve.IsFloat(arr.Elem) {
		op = simdOps[c.Intrinsic][1]
	}
	l, r := fe.toVec(a[0]), fe.toVec(a[1])
	res := fe.next("t")
	fe.emit("%s = %s %s %s, %s", res, op, vt, l, r)
	fe.fromVec(c.Dsts[0], res)
}

// simdShuffle selects lanes from the concatenation of a and b by runtime
// indices (bounds-checked), lane by lane.
func (fe *fnEmit) simdShuffle(c *ir.Call, a []*ir.Value) {
	vt, arr := fe.vecType(a[0].Type)
	et := fe.e.lty(arr.Elem)
	l, r := fe.toVec(a[0]), fe.toVec(a[1])
	idx := fe.spill(a[2])
	cur := "undef"
	for i := 0; i < arr.Len; i++ {
		ip := fe.next("t")
		fe.emit("%s = getelementptr [%d x i32], ptr %s, i32 0, i32 %d", ip, arr.Len, idx, i)
		k := fe.next("t")
		fe.emit("%s = load i32, ptr %s", k, ip)
		big := fe.next("t")
		fe.emit("%s = icmp uge i32 %s, %d", big, k, 2*arr.Len)
		fe.check(big, "bounds", c.Pos)
		fromB := fe.next("t")
		fe.emit("%s = icmp uge i32 %s, %d", fromB, k, arr.Len)
		kb := fe.next("t")
		fe.emit("%s = sub i32 %s, %d", kb, k, arr.Len)
		ka := fe.next("t")
		fe.emit("%s = select i1 %s, i32 0, i32 %s", ka, fromB, k)
		kbb := fe.next("t")
		fe.emit("%s = select i1 %s, i32 %s, i32 0", kbb, fromB, kb)
		ea := fe.next("t")
		fe.emit("%s = extractelement %s %s, i32 %s", ea, vt, l, ka)
		eb := fe.next("t")
		fe.emit("%s = extractelement %s %s, i32 %s", eb, vt, r, kbb)
		sel := fe.next("t")
		fe.emit("%s = select i1 %s, %s %s, %s %s", sel, fromB, et, eb, et, ea)
		nxt := fe.next("t")
		fe.emit("%s = insertelement %s %s, %s %s, i32 %d", nxt, vt, cur, et, sel, i)
		cur = nxt
	}
	fe.fromVec(c.Dsts[0], cur)
}

func (fe *fnEmit) simdReduce(c *ir.Call, a []*ir.Value) {
	vt, arr := fe.vecType(a[0].Type)
	et := fe.e.lty(arr.Elem)
	v := fe.toVec(a[0])
	suffix := fmt.Sprintf("v%d%s", arr.Len, strings.ReplaceAll(strings.ReplaceAll(et, "double", "f64"), "float", "f32"))
	if resolve.IsFloat(arr.Elem) {
		name := "llvm.vector.reduce.fadd." + suffix
		fe.e.declare(name, et+" ("+et+", "+vt+")")
		fe.emit("%s = call %s @%s(%s %s, %s %s)", fe.v(c.Dsts[0]), et, name, et, fconst(arr.Elem, math.Copysign(0, -1)), vt, v)
		return
	}
	name := "llvm.vector.reduce.add." + suffix
	fe.e.declare(name, et+" ("+vt+")")
	fe.emit("%s = call %s @%s(%s %s)", fe.v(c.Dsts[0]), et, name, vt, v)
}

// asmEscape renders bytes as an LLVM string body.
func asmEscape(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		if c >= 0x20 && c < 0x7f && c != '"' && c != '\\' {
			sb.WriteByte(c)
		} else {
			fmt.Fprintf(&sb, "\\%02X", c)
		}
	}
	return sb.String()
}

// llvmOrderings maps the variants of Ordering (relaxed, acquire, release,
// acq_rel, seq_cst, in declaration order) to the LLVM ordering keywords.
var llvmOrderings = [...]string{"monotonic", "acquire", "release", "acq_rel", "seq_cst"}

// ordering renders a memory-ordering argument as its LLVM keyword. The
// checker requires every ordering to be a compile-time constant (spec §5.5),
// so the argument is a payload-free union literal whose tag the emitter
// recorded; the checker has also rejected the combinations LLVM forbids
// (a release or acq_rel failure ordering, a failure stronger than success).
func (fe *fnEmit) ordering(v *ir.Value) string {
	tag, ok := fe.tags[v]
	if !ok || tag < 0 || tag >= len(llvmOrderings) {
		fe.fail("memory ordering is not a constant")
	}
	return llvmOrderings[tag]
}

// cell is the address of an Atomic's cell: the access itself (the struct's
// only field is at offset 0), or a spill of an owned value.
func (fe *fnEmit) cell(v *ir.Value) string {
	if fe.isAccess(v) {
		if fe.packed[v] {
			// the resolver rejects an Atomic inside a packed struct
			// (TYPE_PACKED_ATOMIC); an access that reaches here anyway must
			// not promise the alignment the instruction requires
			fe.fail("atomic operation on a cell inside a packed struct")
		}
		return fe.v(v)
	}
	return fe.spill(v)
}

// memVal renders a value in its in-memory type (bool as i8), as an atomic
// instruction on the cell takes it.
func (fe *fnEmit) memVal(v *ir.Value) string {
	if resolve.IsBool(v.Type) {
		r := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", r, fe.v(v))
		return r
	}
	return fe.v(v)
}

// fromMem gives dst the register form of an atomic instruction's result
// (bool back to i1).
func (fe *fnEmit) fromMem(dst *ir.Value, t resolve.Type, r string) {
	if dst == nil {
		return
	}
	if resolve.IsBool(t) {
		fe.emit("%s = trunc i8 %s to i1", fe.v(dst), r)
		return
	}
	fe.vals[dst] = r
}

// isAccessType reports whether t is an access type (a spawned argument of
// access type is an access value).
func isAccessType(t resolve.Type) bool {
	_, ok := t.(*resolve.Access)
	return ok
}

// handle loads the opaque runtime handle behind an access to a library object.
func (fe *fnEmit) handle(v *ir.Value) string {
	if !fe.isAccess(v) {
		return fe.v(v) // an owned handle value
	}
	r := fe.next("t")
	fe.emit("%s = load ptr, ptr %s", r, fe.v(v))
	return r
}

// span renders a source span as the two i64 arguments runtime traps take.
// Inside a library function the span is the one its caller passed (the
// user-level call that entered the library), whatever p is.
func (fe *fnEmit) span(p ast.Pos) string {
	start, end := fe.spanParts(p)
	return "i64 " + start + ", i64 " + end
}

// spanParts renders the two span operands separately (phi entries).
func (fe *fnEmit) spanParts(p ast.Pos) (string, string) {
	if fe.f.Library {
		return "%span.s", "%span.e"
	}
	return fmt.Sprintf("%d", p.Start), fmt.Sprintf("%d", p.End)
}

// spanFile renders a span and the file it is in, as a trap record names
// them: the arguments of kern_trap and of a library callee.
func (fe *fnEmit) spanFile(p ast.Pos) string {
	return fe.span(p) + ", ptr " + fe.file()
}

// file renders the file-name operand of a trap record for the block being
// written: inside a library function the one its caller passed (with the
// span), otherwise the block's effective file (the callee's, for a block
// the inliner copied from another file; else this function's own); null,
// for a function without one, names the program's file in the record.
func (fe *fnEmit) file() string {
	if fe.f.Library {
		return "%span.f"
	}
	return fe.fileOperand(fe.blockFile())
}

// blockFile is the effective file of the block being written: its own
// when the inliner copied it from a callee in another file, else the
// function's.
func (fe *fnEmit) blockFile() string {
	if fe.cur != nil {
		return fe.cur.FileIn(fe.f)
	}
	return fe.f.File
}

// funcFile renders the function's own file as the operand, whatever block
// is being written: the stack check and the trap landing block, which
// belong to no block.
func (fe *fnEmit) funcFile() string {
	if fe.f.Library {
		return "%span.f"
	}
	return fe.fileOperand(fe.f.File)
}

func (fe *fnEmit) fileOperand(name string) string {
	if name == "" {
		return "null"
	}
	return fe.e.fileSym(name)
}

// fileSym is the constant holding a file's name, emitted once.
func (e *emitter) fileSym(name string) string {
	if s, ok := e.files[name]; ok {
		return s
	}
	s := fmt.Sprintf("@kern.file.%d", len(e.files))
	e.files[name] = s
	esc := strings.NewReplacer("\\", "\\5C", "\"", "\\22").Replace(name)
	fmt.Fprintf(&e.decls, "%s = private constant [%d x i8] c\"%s\\00\"\n", s, len(name)+1, esc)
	return s
}

// loc renders the location operand of a runtime entry point that can raise
// a trap (specs/runtime-trap-file/SPEC.md): a pointer to a { i64, i64,
// ptr } record of the user-level call's span and file. In user code the
// record is a private constant, one per distinct location; inside a
// library function, whose location is the one its caller passed, a stack
// slot filled from %span.s, %span.e and %span.f at the call.
func (fe *fnEmit) loc(p ast.Pos) string {
	if fe.f.Library {
		a := fe.alloca("{ i64, i64, ptr }")
		for k, v := range []string{"i64 %span.s", "i64 %span.e", "ptr %span.f"} {
			f := fe.next("t")
			fe.emit("%s = getelementptr inbounds { i64, i64, ptr }, ptr %s, i32 0, i32 %d", f, a, k)
			fe.emit("store %s, ptr %s", v, f)
		}
		return a
	}
	return fe.e.locSym(p.Start, p.End, fe.file())
}

// locSym is the constant location record of a span and file operand,
// emitted once.
func (e *emitter) locSym(start, end int, file string) string {
	key := fmt.Sprintf("%d:%d:%s", start, end, file)
	if s, ok := e.locs[key]; ok {
		return s
	}
	s := fmt.Sprintf("@kern.loc.%d", len(e.locs))
	e.locs[key] = s
	fmt.Fprintf(&e.decls, "%s = private constant { i64, i64, ptr } { i64 %d, i64 %d, ptr %s }\n", s, start, end, file)
	return s
}

// withSpan appends the span and file arguments a library callee takes.
func (fe *fnEmit) withSpan(args string, p ast.Pos) string {
	if args == "" {
		return fe.spanFile(p)
	}
	return args + ", " + fe.spanFile(p)
}

// spill stores a value to a temporary and returns its address.
func (fe *fnEmit) spill(v *ir.Value) string {
	if a, ok := fe.addrs[v]; ok {
		return a // already a private copy in memory
	}
	a := fe.alloca(fe.e.mty(v.Type))
	fe.storeValue(v, a)
	return a
}

func (fe *fnEmit) elemType(c *ir.Call, i int) resolve.Type {
	if i < len(c.TypeArgs) && c.TypeArgs[i] != nil {
		return c.TypeArgs[i]
	}
	return &resolve.Unit{}
}

// seqParts splits a sequence access value into its pointer and length.
func (fe *fnEmit) seqParts(v *ir.Value) (string, string) {
	p := fe.next("t")
	fe.emit("%s = extractvalue %s %s, 0", p, fe.e.seqTy(), fe.v(v))
	l := fe.next("t")
	fe.emit("%s = extractvalue %s %s, 1", l, fe.e.seqTy(), fe.v(v))
	return p, l
}

func (fe *fnEmit) unionOut(dst *ir.Value) (string, int) {
	n := dst.Type.(*resolve.Named)
	li := fe.e.layout().Of(n)
	a := fe.alloca(fe.e.namedType(n))
	return a, li.Payload
}

func (fe *fnEmit) loadResult(dst *ir.Value, ptr string) {
	if fe.e.isLarge(dst.Type) {
		fe.addrs[dst] = ptr
		return
	}
	fe.loadVal(dst, ptr)
}

func (fe *fnEmit) rt(name, sig string, args string) string {
	return fe.rtCall(name, sig, args, "")
}

func (fe *fnEmit) rtCold(name, sig string, args string) string {
	return fe.rtCall(name, sig, args, " cold")
}

func (fe *fnEmit) rtCall(name, sig string, args string, suffix string) string {
	fe.e.declare(name, sig)
	ret := sig[:strings.Index(sig, " (")]
	if isRuntimeEntry(name) {
		args = abiArgs(args, fe.e.opts.Triple)
		if ext := smallIntExt(fe.e.opts.Triple); ext != "" && smallInt(ret) {
			ret = ext + " " + ret
		}
	}
	if ret == "void" {
		fe.emit("call void @%s(%s)%s", name, args, suffix)
		return ""
	}
	r := fe.next("t")
	fe.emit("%s = call %s @%s(%s)%s", r, ret, name, args, suffix)
	return r
}

// inlineSync reports whether hosted release-only sync fast paths
// (Shared.get, Mutex.lock/unlock/try_acquire/held) should be emitted inline.
// Debug, freestanding and recording builds keep the runtime calls.
func (fe *fnEmit) inlineSync() bool {
	return fe.e.opts.Release && !fe.e.opts.Wasm && !fe.e.opts.Freestanding && !fe.e.opts.Record
}

// pthreadSelf returns the calling thread's pthread_self() value as i64.
// Declared nounwind memory(none) so LLVM can hoist it out of loops once per
// thread (kern threads are OS pthreads and never migrate across calls).
func (fe *fnEmit) pthreadSelf() string {
	if !fe.e.runtime["pthread_self"] {
		fe.e.runtime["pthread_self"] = true
		fe.e.decls.WriteString("declare i64 @pthread_self() nounwind memory(none)\n")
	}
	r := fe.next("t")
	fe.emit("%s = call i64 @pthread_self()", r)
	return r
}

// inlineMutexLock emits the uncontended CAS fast path of kern_mutex_lock
// (state 0 -> 1, owner = pthread_self(), data at +24) and falls back to the
// runtime's kern_mutex_lock on contention or recursive acquisition.
func (fe *fnEmit) inlineMutexLock(mx string, pos ast.Pos) string {
	self := fe.pthreadSelf()
	cas := fe.next("mxc")
	ok := fe.next("mxok")
	fast := fe.next("mxfast")[1:]
	slow := fe.next("mxslow")[1:]
	done := fe.next("mxdone")[1:]
	fe.emit("%s = cmpxchg ptr %s, i32 0, i32 1 acquire monotonic, align 4", cas, mx)
	fe.emit("%s = extractvalue { i32, i1 } %s, 1", ok, cas)
	fe.emit("br i1 %s, label %%%s, label %%%s", ok, fast, slow)
	fmt.Fprintf(&fe.body, "%s:\n", slow)
	fe.curLabel = slow
	slowPtr := fe.rtCold("kern_mutex_lock", "ptr (ptr, ptr)", "ptr "+mx+", ptr "+fe.loc(pos))
	fe.emit("br label %%%s", done)
	fmt.Fprintf(&fe.body, "%s:\n", fast)
	fe.curLabel = fast
	own := fe.next("mxo")
	fe.emit("%s = getelementptr inbounds i8, ptr %s, i64 8", own, mx)
	fe.emit("store atomic i64 %s, ptr %s monotonic, align 8", self, own)
	fastPtr := fe.next("mxfp")
	fe.emit("%s = getelementptr inbounds i8, ptr %s, i64 24", fastPtr, mx)
	fe.emit("br label %%%s", done)
	fmt.Fprintf(&fe.body, "%s:\n", done)
	fe.curLabel = done
	res := fe.next("mxp")
	fe.emit("%s = phi ptr [ %s, %%%s ], [ %s, %%%s ]", res, fastPtr, fast, slowPtr, slow)
	return res
}

// inlineMutexUnlock emits the uncontended fast path of kern_mutex_unlock
// (owner = 0, atomicrmw xchg state -> 0 release) and calls kern_unpark_one
// only when waiters were parked (prior state == 2).
func (fe *fnEmit) inlineMutexUnlock(mx string) {
	own := fe.next("uxo")
	old := fe.next("uxold")
	wake := fe.next("uxwake")
	slow := fe.next("uxslow")[1:]
	done := fe.next("uxdone")[1:]
	fe.emit("%s = getelementptr inbounds i8, ptr %s, i64 8", own, mx)
	fe.emit("store atomic i64 0, ptr %s monotonic, align 8", own)
	fe.emit("%s = atomicrmw xchg ptr %s, i32 0 release, align 4", old, mx)
	fe.emit("%s = icmp eq i32 %s, 2", wake, old)
	fe.emit("br i1 %s, label %%%s, label %%%s", wake, slow, done)
	fmt.Fprintf(&fe.body, "%s:\n", slow)
	fe.curLabel = slow
	fe.rtCold("kern_unpark_one", "void (ptr)", "ptr "+mx)
	fe.emit("br label %%%s", done)
	fmt.Fprintf(&fe.body, "%s:\n", done)
	fe.curLabel = done
}

// inlineMutexTryAcquire emits the inline fast path of kern_mutex_try_lock
// (state 0 -> 1, owner = pthread_self() on success).
func (fe *fnEmit) inlineMutexTryAcquire(mx string) string {
	cas := fe.next("tlc")
	ok := fe.next("tlok")
	acq := fe.next("tlacq")[1:]
	done := fe.next("tldone")[1:]
	fe.emit("%s = cmpxchg ptr %s, i32 0, i32 1 acquire monotonic, align 4", cas, mx)
	fe.emit("%s = extractvalue { i32, i1 } %s, 1", ok, cas)
	fe.emit("br i1 %s, label %%%s, label %%%s", ok, acq, done)
	fmt.Fprintf(&fe.body, "%s:\n", acq)
	fe.curLabel = acq
	self := fe.pthreadSelf()
	own := fe.next("tlo")
	fe.emit("%s = getelementptr inbounds i8, ptr %s, i64 8", own, mx)
	fe.emit("store atomic i64 %s, ptr %s monotonic, align 8", self, own)
	fe.emit("br label %%%s", done)
	fmt.Fprintf(&fe.body, "%s:\n", done)
	fe.curLabel = done
	return ok
}

func (fe *fnEmit) intrinsic(c *ir.Call) {
	e := fe.e
	a := c.Args
	dst := func() *ir.Value {
		if len(c.Dsts) > 0 {
			return c.Dsts[0]
		}
		return nil
	}
	setDst := func(r string) {
		if d := dst(); d != nil {
			fe.vals[d] = r
		}
	}
	sz := func(t resolve.Type) string { return fmt.Sprintf("%d", e.layout().Of(t).Size) }
	al := func(t resolve.Type) string { return fmt.Sprintf("%d", e.layout().Of(t).Align) }
	switch c.Intrinsic {
	case "print_u64", "print_i64":
		fe.rt(c.Intrinsic, "void (i64)", "i64 "+fe.v(a[0]))
	case "print_bool":
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[0]))
		fe.rt("print_bool", "void (i8)", "i8 "+z)
	case "print_str", "eprint_str":
		p, l := fe.seqParts(a[0])
		fe.rt(c.Intrinsic, "void (ptr, i64)", "ptr "+p+", i64 "+l)
	case "println":
		fe.rt("println", "void ()", "")
	// std/io (hosted): descriptor-level calls into the runtime
	case "io_open":
		p, l := fe.seqParts(a[0])
		setDst(fe.rt("kern_io_open", "i32 (ptr, i64, i32)", "ptr "+p+", i64 "+l+", i32 "+fe.v(a[1])))
	// files beyond read and write, metadata and paths (specs/runtime RG2, RG3)
	case "io_seek":
		setDst(fe.rt("kern_io_seek", "i64 (i32, i64, i32)", "i32 "+fe.v(a[0])+", i64 "+fe.v(a[1])+", i32 "+fe.v(a[2])))
	case "io_flock":
		setDst(fe.rt("kern_io_flock", "i32 (i32, i32)", "i32 "+fe.v(a[0])+", i32 "+fe.v(a[1])))
	case "io_lock_range":
		setDst(fe.rt("kern_io_lock_range", "i32 (i32, i32, i64, i64)", "i32 "+fe.v(a[0])+", i32 "+fe.v(a[1])+", i64 "+fe.v(a[2])+", i64 "+fe.v(a[3])))
	case "io_sync":
		setDst(fe.rt("kern_io_sync", "i32 (i32)", "i32 "+fe.v(a[0])))
	case "io_set_len":
		setDst(fe.rt("kern_io_set_len", "i32 (i32, i64)", "i32 "+fe.v(a[0])+", i64 "+fe.v(a[1])))
	case "io_stat":
		p, l := fe.seqParts(a[0])
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[1]))
		op, ol := fe.seqParts(a[2])
		setDst(fe.rt("kern_io_stat", "i32 (ptr, i64, i8, ptr, i64)", "ptr "+p+", i64 "+l+", i8 "+z+", ptr "+op+", i64 "+ol))
	case "io_fstat":
		op, ol := fe.seqParts(a[1])
		setDst(fe.rt("kern_io_fstat", "i32 (i32, ptr, i64)", "i32 "+fe.v(a[0])+", ptr "+op+", i64 "+ol))
	case "io_rename", "io_link", "io_symlink":
		p, l := fe.seqParts(a[0])
		q, m := fe.seqParts(a[1])
		setDst(fe.rt("kern_"+c.Intrinsic, "i32 (ptr, i64, ptr, i64)", "ptr "+p+", i64 "+l+", ptr "+q+", i64 "+m))
	case "io_chmod":
		p, l := fe.seqParts(a[0])
		setDst(fe.rt("kern_io_chmod", "i32 (ptr, i64, i32)", "ptr "+p+", i64 "+l+", i32 "+fe.v(a[1])))
	case "io_readlink", "io_realpath":
		p, l := fe.seqParts(a[0])
		bp, bl := fe.seqParts(a[1])
		setDst(fe.rt("kern_"+c.Intrinsic, "i64 (ptr, i64, ptr, i64)", "ptr "+p+", i64 "+l+", ptr "+bp+", i64 "+bl))
	case "io_getcwd":
		bp, bl := fe.seqParts(a[0])
		setDst(fe.rt("kern_io_getcwd", "i64 (ptr, i64)", "ptr "+bp+", i64 "+bl))
	case "io_err_kind", "io_err_code":
		setDst(fe.rt("kern_"+c.Intrinsic, "i32 (i32)", "i32 "+fe.v(a[0])))
	case "io_read", "io_write":
		p, l := fe.seqParts(a[1])
		setDst(fe.rt("kern_"+c.Intrinsic, "i64 (i32, ptr, i64)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l))
	case "io_read_timeout":
		p, l := fe.seqParts(a[1])
		setDst(fe.rt("kern_io_read_timeout", "i64 (i32, ptr, i64, i64)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l+", i64 "+fe.v(a[2])))
	case "io_close":
		setDst(fe.rt("kern_io_close", "i32 (i32)", "i32 "+fe.v(a[0])))
	case "io_remove", "io_mkdir", "io_rmdir", "io_kind":
		p, l := fe.seqParts(a[0])
		setDst(fe.rt("kern_"+c.Intrinsic, "i32 (ptr, i64)", "ptr "+p+", i64 "+l))
	case "io_list":
		p, l := fe.seqParts(a[0])
		bp, bl := fe.seqParts(a[1])
		setDst(fe.rt("kern_io_list", "i64 (ptr, i64, ptr, i64)", "ptr "+p+", i64 "+l+", ptr "+bp+", i64 "+bl))
	case "io_temp":
		p, l := fe.seqParts(a[0])
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[1]))
		bp, bl := fe.seqParts(a[2])
		setDst(fe.rt("kern_io_temp", "i64 (ptr, i64, i8, ptr, i64)", "ptr "+p+", i64 "+l+", i8 "+z+", ptr "+bp+", i64 "+bl))
	case "io_flush_stdout":
		setDst(fe.rt("kern_io_flush_stdout", "i32 ()", ""))
	case "io_is_terminal":
		setDst(fe.rt("kern_io_is_terminal", "i32 (i32)", "i32 "+fe.v(a[0])))
	case "io_argc":
		setDst(fe.rt("kern_io_argc", "i64 ()", ""))
	case "io_arg":
		p, l := fe.seqParts(a[1])
		setDst(fe.rt("kern_io_arg", "i64 (i64, ptr, i64)", "i64 "+fe.v(a[0])+", ptr "+p+", i64 "+l))
	// std/process (hosted): the start-time environment
	case "proc_target":
		setDst(fe.rt("kern_proc_target", "i32 ()", ""))
	case "proc_env_count":
		setDst(fe.rt("kern_proc_env_count", "i64 ()", ""))
	case "proc_env_at":
		p, l := fe.seqParts(a[1])
		setDst(fe.rt("kern_proc_env_at", "i64 (i64, ptr, i64)", "i64 "+fe.v(a[0])+", ptr "+p+", i64 "+l))
	case "proc_spawn":
		pp, pl := fe.seqParts(a[0])
		ap, al := fe.seqParts(a[1])
		ep, el := fe.seqParts(a[3])
		dp, dl := fe.seqParts(a[5])
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[6]))
		sp, sl := fe.seqParts(a[7])
		mp, ml := fe.seqParts(a[8])
		fp, fl := fe.seqParts(a[9])
		setDst(fe.rt("kern_proc_spawn", "i64 (ptr, i64, ptr, i64, i64, ptr, i64, i64, ptr, i64, i8, ptr, i64, ptr, i64, ptr, i64)",
			"ptr "+pp+", i64 "+pl+", ptr "+ap+", i64 "+al+", i64 "+fe.v(a[2])+", ptr "+ep+", i64 "+el+", i64 "+fe.v(a[4])+
				", ptr "+dp+", i64 "+dl+", i8 "+z+", ptr "+sp+", i64 "+sl+", ptr "+mp+", i64 "+ml+", ptr "+fp+", i64 "+fl))
	case "proc_pid":
		setDst(fe.rt("kern_proc_pid", "i32 (i64)", "i64 "+fe.v(a[0])))
	case "proc_wait":
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[1]))
		sp, sl := fe.seqParts(a[2])
		setDst(fe.rt("kern_proc_wait", "i32 (i64, i8, ptr, i64)", "i64 "+fe.v(a[0])+", i8 "+z+", ptr "+sp+", i64 "+sl))
	case "proc_signal":
		setDst(fe.rt("kern_proc_signal", "i32 (i64, i32)", "i64 "+fe.v(a[0])+", i32 "+fe.v(a[1])))
	case "proc_release", "proc_flush_inherited":
		fe.rt("kern_"+c.Intrinsic, "void (i64)", "i64 "+fe.v(a[0]))
	case "proc_close":
		setDst(fe.rt("kern_proc_close", "i32 (i32)", "i32 "+fe.v(a[0])))
	case "proc_read", "proc_write":
		p, l := fe.seqParts(a[1])
		setDst(fe.rt("kern_"+c.Intrinsic, "i64 (i32, ptr, i64)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l))
	case "proc_errno":
		setDst(fe.rt("kern_proc_errno", "i32 (i8)", "i8 "+fe.v(a[0])))
	case "proc_fault_take":
		setDst(fe.rt("kern_proc_fault_take", "i32 (i8)", "i8 "+fe.v(a[0])))
	case "proc_fault_arm":
		fe.rt("kern_proc_fault_arm", "void (i8, i32)", "i8 "+fe.v(a[0])+", i32 "+fe.v(a[1]))
	case "now_ns":
		setDst(fe.rt("kern_now_ns", "i64 ()", ""))
	// std/str floating-point text (hosted; specs/float-text)
	case "str_f64_digits":
		bp, bl := fe.seqParts(a[1])
		setDst(fe.rt("kern_str_f64_digits", "i64 (double, ptr, i64)", "double "+fe.v(a[0])+", ptr "+bp+", i64 "+bl))
	case "str_parse_f64":
		sp, sl := fe.seqParts(a[0])
		setDst(fe.rt("kern_str_parse_f64", "double (ptr, i64, ptr)", "ptr "+sp+", i64 "+sl+", ptr "+fe.loc(c.Pos)))
	// std/time (hosted; specs/std-time)
	case "time_sleep_ns":
		fe.rt("kern_time_sleep_ns", "void (i64, ptr)", "i64 "+fe.v(a[0])+", ptr "+fe.loc(c.Pos))
	// std/signal and std/rand (hosted)
	case "signal_open":
		setDst(fe.rt("kern_signal_open", "i32 ()", ""))
	case "signal_catch", "signal_raise":
		setDst(fe.rt("kern_"+c.Intrinsic, "i32 (i32)", "i32 "+fe.v(a[0])))
	case "signal_close":
		fe.rt("kern_signal_close", "void ()", "")
	case "signal_set":
		setDst(fe.rt("kern_signal_set", "i32 (i32, i32)", "i32 "+fe.v(a[0])+", i32 "+fe.v(a[1])))
	case "signal_wait":
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[2]))
		setDst(fe.rt("kern_signal_wait", "i64 (i32, i64, i8)", "i32 "+fe.v(a[0])+", i64 "+fe.v(a[1])+", i8 "+z))
	case "signal_fd":
		setDst(fe.rt("kern_signal_fd", "i32 ()", ""))
	case "rand_fill":
		p, l := fe.seqParts(a[0])
		setDst(fe.rt("kern_rand_fill", "i32 (ptr, i64)", "ptr "+p+", i64 "+l))
	// std/net (hosted): sockets
	case "net_tcp_listen":
		p, l := fe.seqParts(a[0])
		setDst(fe.rt("kern_net_tcp_listen", "i32 (ptr, i64, i32)", "ptr "+p+", i64 "+l+", i32 "+fe.v(a[1])))
	case "net_udp_bind":
		p, l := fe.seqParts(a[0])
		setDst(fe.rt("kern_net_udp_bind", "i32 (ptr, i64)", "ptr "+p+", i64 "+l))
	case "net_accept":
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[2]))
		setDst(fe.rt("kern_net_accept", "i64 (i32, i64, i8)", "i32 "+fe.v(a[0])+", i64 "+fe.v(a[1])+", i8 "+z))
	case "net_connect":
		p, l := fe.seqParts(a[0])
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[2]))
		setDst(fe.rt("kern_net_connect", "i64 (ptr, i64, i64, i8)", "ptr "+p+", i64 "+l+", i64 "+fe.v(a[1])+", i8 "+z))
	case "net_unix_listen":
		p, l := fe.seqParts(a[0])
		setDst(fe.rt("kern_net_unix_listen", "i32 (ptr, i64, i32)", "ptr "+p+", i64 "+l+", i32 "+fe.v(a[1])))
	case "net_unix_connect":
		p, l := fe.seqParts(a[0])
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[2]))
		setDst(fe.rt("kern_net_unix_connect", "i64 (ptr, i64, i64, i8)", "ptr "+p+", i64 "+l+", i64 "+fe.v(a[1])+", i8 "+z))
	case "net_unix_pair":
		p, l := fe.seqParts(a[0])
		setDst(fe.rt("kern_net_unix_pair", "i32 (ptr, i64)", "ptr "+p+", i64 "+l))
	case "net_recv":
		p, l := fe.seqParts(a[1])
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[3]))
		setDst(fe.rt("kern_net_recv", "i64 (i32, ptr, i64, i64, i8)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l+", i64 "+fe.v(a[2])+", i8 "+z))
	case "net_send":
		p, l := fe.seqParts(a[1])
		setDst(fe.rt("kern_net_send", "i64 (i32, ptr, i64)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l))
	case "net_send_timeout":
		p, l := fe.seqParts(a[1])
		setDst(fe.rt("kern_net_send_timeout", "i64 (i32, ptr, i64, i64)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l+", i64 "+fe.v(a[2])))
	case "net_shutdown":
		setDst(fe.rt("kern_net_shutdown", "i32 (i32, i32)", "i32 "+fe.v(a[0])+", i32 "+fe.v(a[1])))
	case "net_set_nodelay":
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[1]))
		setDst(fe.rt("kern_net_set_nodelay", "i32 (i32, i8)", "i32 "+fe.v(a[0])+", i8 "+z))
	case "net_set_opt":
		setDst(fe.rt("kern_net_set_opt", "i32 (i32, i32, i64)", "i32 "+fe.v(a[0])+", i32 "+fe.v(a[1])+", i64 "+fe.v(a[2])))
	case "net_get_opt":
		setDst(fe.rt("kern_net_get_opt", "i64 (i32, i32)", "i32 "+fe.v(a[0])+", i32 "+fe.v(a[1])))
	case "net_if_index":
		p, l := fe.seqParts(a[0])
		setDst(fe.rt("kern_net_if_index", "i32 (ptr, i64)", "ptr "+p+", i64 "+l))
	case "net_if_name":
		p, l := fe.seqParts(a[1])
		setDst(fe.rt("kern_net_if_name", "i64 (i32, ptr, i64)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l))
	case "net_poller_new":
		setDst(fe.rt("kern_net_poller_new", "i32 ()", ""))
	case "net_poller_set":
		setDst(fe.rt("kern_net_poller_set", "i32 (i32, i32, i64, i32)", "i32 "+fe.v(a[0])+", i32 "+fe.v(a[1])+", i64 "+fe.v(a[2])+", i32 "+fe.v(a[3])))
	case "net_poller_wait":
		p, l := fe.seqParts(a[1])
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[3]))
		setDst(fe.rt("kern_net_poller_wait", "i64 (i32, ptr, i64, i64, i8)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l+", i64 "+fe.v(a[2])+", i8 "+z))
	case "net_send_fd":
		p, l := fe.seqParts(a[1])
		setDst(fe.rt("kern_net_send_fd", "i64 (i32, ptr, i64, i32)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l+", i32 "+fe.v(a[2])))
	case "net_recv_fd":
		p, l := fe.seqParts(a[1])
		q, m := fe.seqParts(a[2])
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[4]))
		setDst(fe.rt("kern_net_recv_fd", "i64 (i32, ptr, i64, ptr, i64, i64, i8)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l+", ptr "+q+", i64 "+m+", i64 "+fe.v(a[3])+", i8 "+z))
	case "net_fd_kind":
		setDst(fe.rt("kern_net_fd_kind", "i32 (i32)", "i32 "+fe.v(a[0])))
	case "net_fd_adopt":
		setDst(fe.rt("kern_net_fd_adopt", "i32 (i32, i32)", "i32 "+fe.v(a[0])+", i32 "+fe.v(a[1])))
	case "net_peer_cred":
		p, l := fe.seqParts(a[1])
		setDst(fe.rt("kern_net_peer_cred", "i32 (i32, ptr, i64)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l))
	case "net_unix_dgram":
		p, l := fe.seqParts(a[0])
		setDst(fe.rt("kern_net_unix_dgram", "i32 (ptr, i64)", "ptr "+p+", i64 "+l))
	case "net_unix_send_to":
		p, l := fe.seqParts(a[1])
		q, m := fe.seqParts(a[2])
		setDst(fe.rt("kern_net_unix_send_to", "i64 (i32, ptr, i64, ptr, i64)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l+", ptr "+q+", i64 "+m))
	case "net_unix_recv_from":
		p, l := fe.seqParts(a[1])
		q, m := fe.seqParts(a[2])
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[4]))
		setDst(fe.rt("kern_net_unix_recv_from", "i64 (i32, ptr, i64, ptr, i64, i64, i8)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l+", ptr "+q+", i64 "+m+", i64 "+fe.v(a[3])+", i8 "+z))
	case "net_addr":
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[1]))
		p, l := fe.seqParts(a[2])
		setDst(fe.rt("kern_net_addr", "i32 (i32, i8, ptr, i64)", "i32 "+fe.v(a[0])+", i8 "+z+", ptr "+p+", i64 "+l))
	case "net_send_to":
		p, l := fe.seqParts(a[1])
		q, m := fe.seqParts(a[2])
		setDst(fe.rt("kern_net_send_to", "i64 (i32, ptr, i64, ptr, i64)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l+", ptr "+q+", i64 "+m))
	case "net_recv_from":
		p, l := fe.seqParts(a[1])
		q, m := fe.seqParts(a[2])
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[4]))
		setDst(fe.rt("kern_net_recv_from", "i64 (i32, ptr, i64, ptr, i64, i64, i8)", "i32 "+fe.v(a[0])+", ptr "+p+", i64 "+l+", ptr "+q+", i64 "+m+", i64 "+fe.v(a[3])+", i8 "+z))
	case "net_close":
		setDst(fe.rt("kern_net_close", "i32 (i32)", "i32 "+fe.v(a[0])))
	case "net_resolve":
		p, l := fe.seqParts(a[0])
		q, m := fe.seqParts(a[2])
		setDst(fe.rt("kern_net_resolve", "i64 (ptr, i64, i16, ptr, i64)", "ptr "+p+", i64 "+l+", i16 "+fe.v(a[1])+", ptr "+q+", i64 "+m))
	case "mem_page_size":
		setDst(fe.rt("kern_mem_page_size", "i64 ()", ""))
	case "mem_map":
		setDst(fe.rt("kern_mem_map", "ptr (i64)", "i64 "+fe.v(a[0])))
	case "mem_unmap":
		fe.rt("kern_mem_unmap", "void (ptr, i64)", "ptr "+fe.v(a[0])+", i64 "+fe.v(a[1]))
	case "mem_map_file":
		z := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", z, fe.v(a[2]))
		setDst(fe.rt("kern_mem_map_file", "i64 (i32, i64, i8)", "i32 "+fe.v(a[0])+", i64 "+fe.v(a[1])+", i8 "+z))
	case "mem_sync":
		setDst(fe.rt("kern_mem_sync", "i32 (ptr, i64)", "ptr "+fe.v(a[0])+", i64 "+fe.v(a[1])))
	case "time_wall_ns":
		setDst(fe.rt("kern_time_wall_ns", "i64 (ptr)", "ptr "+fe.loc(c.Pos)))
	case "yield_now":
		fe.rt("kern_yield", "void ()", "")
	case "exit":
		fe.rt("kern_exit", "void (i32)", "i32 "+fe.v(a[0]))
		fe.emit("unreachable")
		dead := fe.next("dead")[1:]
		fe.emit("%s:", dead)
		fe.curLabel = dead
	case "asm":
		tpl, ok := fe.strs[a[0]]
		if !ok {
			fe.fail("asm template must be a string literal")
			return
		}
		fe.emit("call void asm sideeffect \"%s\", \"~{memory}\"()", asmEscape(tpl))
	// SIMD: arrays reinterpreted as LLVM vectors through memory
	case "simd_add", "simd_sub", "simd_mul", "simd_and", "simd_or", "simd_xor":
		fe.simdBinary(c, a)
	case "simd_shuffle":
		fe.simdShuffle(c, a)
	case "simd_reduce_add":
		fe.simdReduce(c, a)
	// swap_at: two bounds checks, then the elements' bytes change places
	case "swap_at":
		p, l := fe.seqParts(a[0])
		size := sz(fe.elemType(c, 0))
		var at [2]string
		for k := 0; k < 2; k++ {
			over := fe.next("t")
			fe.emit("%s = icmp uge %s %s, %s", over, e.word(), fe.v(a[1+k]), l)
			fe.check(over, "bounds", c.Pos)
			off := fe.next("t")
			fe.emit("%s = mul %s %s, %s", off, e.word(), fe.v(a[1+k]), size)
			at[k] = fe.next("t")
			fe.emit("%s = getelementptr i8, ptr %s, %s %s", at[k], p, e.word(), off)
		}
		// The size is a constant here, so the exchange is three copies of
		// it through entry-block storage, which LLVM makes loads and stores
		// (it was a call of the runtime's kern_swap, which copies a length
		// it is passed through a buffer: 123 instructions a swap of a u64,
		// and opaque to the loop around it). The two elements are the same
		// element or do not overlap, which is what memcpy needs.
		if size != "0" {
			tmp := fe.alloca(fe.e.mty(fe.elemType(c, 0)))
			for _, mv := range [3][2]string{{tmp, at[0]}, {at[0], at[1]}, {at[1], tmp}} {
				fe.emit("call void @%s(ptr %s, ptr %s, %s %s, i1 false)", e.transfer("memcpy"), mv[0], mv[1], e.word(), size)
			}
		}
	// raw pointers (spec §6)
	case "ptr_null":
		fe.vals[dst()] = "null"
	case "ptr_from_addr":
		fe.emit("%s = inttoptr %s %s to ptr", fe.v(dst()), e.word(), fe.v(a[0]))
	case "ptr_addr":
		fe.emit("%s = ptrtoint ptr %s to %s", fe.v(dst()), fe.v(a[0]), e.word())
	case "ptr_cast":
		fe.vals[dst()] = fe.v(a[0])
	case "ptr_offset":
		et := fe.elemType(c, 0)
		m := fe.next("t")
		fe.emit("%s = mul %s %s, %s", m, e.word(), fe.v(a[1]), sz(et))
		fe.emit("%s = getelementptr i8, ptr %s, %s %s", fe.v(dst()), fe.v(a[0]), e.word(), m)
	case "ptr_load", "ptr_take":
		d := dst()
		if e.isLarge(d.Type) {
			fe.loadLarge(d, fe.v(a[0]))
			return
		}
		fe.loadVal(d, fe.v(a[0]))
	case "ptr_store":
		fe.storeValue(a[1], fe.v(a[0]))
	case "ptr_load_volatile":
		d := dst()
		if e.isLarge(d.Type) {
			fe.loadLarge(d, fe.v(a[0])) // an aggregate device read is a byte copy
			return
		}
		if e.isZeroSize(d.Type) {
			fe.vals[d] = "zeroinitializer"
			return
		}
		if resolve.IsBool(d.Type) {
			r := fe.next("t")
			fe.emit("%s = load volatile i8, ptr %s", r, fe.v(a[0]))
			fe.emit("%s = trunc i8 %s to i1", fe.v(d), r)
			return
		}
		fe.emit("%s = load volatile %s, ptr %s", fe.v(d), e.lty(d.Type), fe.v(a[0]))
	case "ptr_store_volatile":
		t := a[1].Type
		if e.isLarge(t) {
			fe.storeValue(a[1], fe.v(a[0]))
			return
		}
		if e.isZeroSize(t) {
			return
		}
		if resolve.IsBool(t) {
			r := fe.next("t")
			fe.emit("%s = zext i1 %s to i8", r, fe.v(a[1]))
			fe.emit("store volatile i8 %s, ptr %s", r, fe.v(a[0]))
			return
		}
		fe.emit("store volatile %s %s, ptr %s", e.lty(t), fe.v(a[1]), fe.v(a[0]))
	case "ptr_copy":
		et := fe.elemType(c, 0)
		m := fe.next("t")
		fe.emit("%s = mul %s %s, %s", m, e.word(), fe.v(a[2]), sz(et))
		fe.emit("call void @%s(ptr %s, ptr %s, %s %s, i1 false)", e.transfer("memmove"), fe.v(a[0]), fe.v(a[1]), e.word(), m)
	case "ptr_store_seq":
		// the view's elements, len(src) * size_of[T] bytes, into the raw
		// destination; the ranges are disjoint by the caller's obligation
		et := fe.elemType(c, 0)
		p, n := fe.seqParts(a[1])
		m := fe.next("t")
		fe.emit("%s = mul %s %s, %s", m, e.word(), n, sz(et))
		fe.emit("call void @%s(ptr %s, ptr %s, %s %s, i1 false)", e.transfer("memcpy"), fe.v(a[0]), p, e.word(), m)
	case "ptr_view", "ptr_edit":
		// an access on raw memory is the pointer itself
		fe.vals[dst()] = fe.v(a[0])
	case "ptr_init":
		// the initializer takes its out storage as a pointer: the raw one
		ft, ok := a[1].Type.(*resolve.Func)
		if !ok || ft.Closure {
			fe.fail("ptr_init through %s", a[1].Type)
			return
		}
		fe.directCall(c.Dsts, ft.Ret, fe.v(a[1]), "ptr "+fe.v(a[0]))
	case "ptr_init_ctx":
		// as ptr_init, with the context rendered as a call's view argument
		ft, ok := a[1].Type.(*resolve.Func)
		if !ok || ft.Closure {
			fe.fail("ptr_init_ctx through %s", a[1].Type)
			return
		}
		fe.directCall(c.Dsts, ft.Ret, fe.v(a[1]), "ptr "+fe.v(a[0])+", "+fe.typedArgs(a[2:3]))
	case "saturating_add", "saturating_sub":
		t := fe.elemType(c, 0)
		lt := e.mty(t)
		_, sg := e.intBits(t)
		pre, name := "u", "add"
		if sg {
			pre = "s"
		}
		if c.Intrinsic == "saturating_sub" {
			name = "sub"
		}
		intr := fmt.Sprintf("llvm.%s%s.sat.%s", pre, name, lt)
		e.declare(intr, fmt.Sprintf("%s (%s, %s)", lt, lt, lt))
		fe.emit("%s = call %s @%s(%s %s, %s %s)", fe.v(dst()), lt, intr, lt, fe.v(a[0]), lt, fe.v(a[1]))
	case "saturating_mul":
		t := fe.elemType(c, 0)
		lt := e.mty(t)
		bits, sg := e.intBits(t)
		res, ov := fe.withOverflow("mul", t, a[0], a[1])
		if !sg {
			fe.emit("%s = select i1 %s, %s -1, %s %s", fe.v(dst()), ov, lt, lt, res)
			break
		}
		// the limit in the direction of the overflow: the product's sign
		sl, sr, neg, lim := fe.next("t"), fe.next("t"), fe.next("t"), fe.next("t")
		fe.emit("%s = icmp slt %s %s, 0", sl, lt, fe.v(a[0]))
		fe.emit("%s = icmp slt %s %s, 0", sr, lt, fe.v(a[1]))
		fe.emit("%s = xor i1 %s, %s", neg, sl, sr)
		fe.emit("%s = select i1 %s, %s %d, %s %d", lim, neg, lt, minOf(bits), lt, maxOf(bits))
		fe.emit("%s = select i1 %s, %s %s, %s %s", fe.v(dst()), ov, lt, lim, lt, res)
	case "checked_add", "checked_sub", "checked_mul":
		t := fe.elemType(c, 0)
		res, ov := fe.withOverflow(strings.TrimPrefix(c.Intrinsic, "checked_"), t, a[0], a[1])
		fe.option(dst(), e.mty(t), ov, res)
	case "checked_div", "checked_rem":
		t := fe.elemType(c, 0)
		lt := e.mty(t)
		bits, sg := e.intBits(t)
		ov := fe.next("t")
		fe.emit("%s = icmp eq %s %s, 0", ov, lt, fe.v(a[1]))
		if sg {
			m1, m2, m, o2 := fe.next("t"), fe.next("t"), fe.next("t"), fe.next("t")
			fe.emit("%s = icmp eq %s %s, %d", m1, lt, fe.v(a[0]), minOf(bits))
			fe.emit("%s = icmp eq %s %s, -1", m2, lt, fe.v(a[1]))
			fe.emit("%s = and i1 %s, %s", m, m1, m2)
			fe.emit("%s = or i1 %s, %s", o2, ov, m)
			ov = o2
		}
		// the division runs on safe operands when it would trap, so the
		// untaken result is never undefined
		sl, sr, res := fe.next("t"), fe.next("t"), fe.next("t")
		fe.emit("%s = select i1 %s, %s 0, %s %s", sl, ov, lt, lt, fe.v(a[0]))
		fe.emit("%s = select i1 %s, %s 1, %s %s", sr, ov, lt, lt, fe.v(a[1]))
		op := map[bool]map[string]string{true: {"checked_div": "sdiv", "checked_rem": "srem"}, false: {"checked_div": "udiv", "checked_rem": "urem"}}[sg][c.Intrinsic]
		fe.emit("%s = %s %s %s, %s", res, op, lt, sl, sr)
		fe.option(dst(), lt, ov, res)
	case "checked_shl", "checked_shr":
		t := fe.elemType(c, 0)
		lt := e.mty(t)
		bits, sg := e.intBits(t)
		big := fe.next("t")
		fe.emit("%s = icmp uge i32 %s, %d", big, fe.v(a[1]), bits)
		cnt := fe.shiftCount(a[1], lt, bits, "wrapping") // masked: never poison
		res, ov := fe.next("t"), big
		if c.Intrinsic == "checked_shl" {
			back, lost, o2 := fe.next("t"), fe.next("t"), fe.next("t")
			fe.emit("%s = shl %s %s, %s", res, lt, fe.v(a[0]), cnt)
			// the representation's bits come back logically, as the trapping
			// form checks them (a set bit shifted out is an overflow)
			fe.emit("%s = lshr %s %s, %s", back, lt, res, cnt)
			fe.emit("%s = icmp ne %s %s, %s", lost, lt, back, fe.v(a[0]))
			fe.emit("%s = or i1 %s, %s", o2, big, lost)
			ov = o2
		} else if sg {
			fe.emit("%s = ashr %s %s, %s", res, lt, fe.v(a[0]), cnt)
		} else {
			fe.emit("%s = lshr %s %s, %s", res, lt, fe.v(a[0]), cnt)
		}
		fe.option(dst(), lt, ov, res)
	case "load_be", "load_le":
		// one load of the integer's width at byte offset a[1] of the view,
		// unaligned, byte-swapped for big-endian (the targets are little-endian)
		t := fe.elemType(c, 0)
		ty := e.mty(t)
		p := fe.next("t")
		fe.emit("%s = extractvalue %s %s, 0", p, e.seqTy(), fe.v(a[0]))
		q := fe.next("t")
		fe.emit("%s = getelementptr i8, ptr %s, %s %s", q, p, e.word(), fe.v(a[1]))
		if c.Intrinsic == "load_le" || e.layout().Of(t).Size == 1 {
			fe.emit("%s = load %s, ptr %s, align 1", fe.v(dst()), ty, q)
		} else {
			r := fe.next("t")
			fe.emit("%s = load %s, ptr %s, align 1", r, ty, q)
			e.declare("llvm.bswap."+ty, ty+" ("+ty+")")
			fe.emit("%s = call %s @llvm.bswap.%s(%s %s)", fe.v(dst()), ty, ty, ty, r)
		}
	case "store_be", "store_le":
		// one store of the integer's width at byte offset a[1] of the edit,
		// unaligned, byte-swapped for big-endian
		t := fe.elemType(c, 0)
		ty := e.mty(t)
		p := fe.next("t")
		fe.emit("%s = extractvalue %s %s, 0", p, e.seqTy(), fe.v(a[0]))
		q := fe.next("t")
		fe.emit("%s = getelementptr i8, ptr %s, %s %s", q, p, e.word(), fe.v(a[1]))
		val := fe.memVal(a[2])
		if c.Intrinsic == "store_be" && e.layout().Of(t).Size > 1 {
			r := fe.next("t")
			e.declare("llvm.bswap."+ty, ty+" ("+ty+")")
			fe.emit("%s = call %s @llvm.bswap.%s(%s %s)", r, ty, ty, ty, val)
			val = r
		}
		fe.emit("store %s %s, ptr %s, align 1", ty, val, q)
	case "ptr_view_seq", "ptr_edit_seq":
		s1 := fe.next("t")
		fe.emit("%s = insertvalue %s undef, ptr %s, 0", s1, e.seqTy(), fe.v(a[0]))
		fe.emit("%s = insertvalue %s %s, %s %s, 1", fe.v(dst()), e.seqTy(), s1, e.word(), fe.v(a[1]))
	case "ptr_edit2", "ptr_view2", "ptr_view_edit":
		fe.vals[c.Dsts[0]] = fe.v(a[0])
		fe.vals[c.Dsts[1]] = fe.v(a[1])
	case "size_of":
		fe.vals[dst()] = sz(fe.elemType(c, 0))
	case "align_of":
		fe.vals[dst()] = al(fe.elemType(c, 0))
	case "needs_drop":
		// a constant: the loop a container guards with it folds away
		if needsDrop(fe.elemType(c, 0)) {
			fe.vals[dst()] = "true"
		} else {
			fe.vals[dst()] = "false"
		}
	case "container_identity":
		setDst(fe.rt("kern_next_identity", "i32 ()", ""))
	case "fence":
		fe.emit("fence %s", fe.ordering(a[0]))
	case "clone":
		et := fe.elemType(c, 0)
		if n, ok := et.(*resolve.Named); ok && layout.Opaque(n) {
			h := fe.handle(a[0])
			switch n.Decl.Name {
			case "Shared":
				setDst(fe.rt("kern_shared_clone", "ptr (ptr, ptr)", "ptr "+h+", ptr "+fe.loc(c.Pos)))
			default:
				fe.fail("clone of %s is not supported natively", n)
			}
			return
		}
		fe.loadVal(dst(), fe.v(a[0]))
	// Shared / Mutex / Atomic
	case "Shared.new":
		setDst(fe.rt("kern_shared_new", "ptr (i64, ptr, ptr)", "i64 "+sz(a[0].Type)+", ptr "+fe.spill(a[0])+", ptr "+fe.loc(c.Pos)))
	// the try_new forms (specs/fallible-runtime-objects): the runtime
	// writes the Result, and on failure destroys the spilled value with its
	// drop glue
	case "Shared.try_new", "Mutex.try_new":
		d := dst()
		out, off := fe.unionOut(d)
		sym := "kern_shared_try_new"
		if c.Intrinsic == "Mutex.try_new" {
			sym = "kern_mutex_try_new"
		}
		fe.rt(sym, "void (i64, ptr, ptr, ptr, i64, ptr)", "i64 "+sz(a[0].Type)+", ptr "+fe.spill(a[0])+", ptr "+fe.e.glueFor(a[0].Type)+", ptr "+out+", i64 "+fmt.Sprintf("%d", off)+", ptr "+fe.loc(c.Pos))
		fe.loadResult(d, out)
	case "Condvar.try_new":
		d := dst()
		out, off := fe.unionOut(d)
		fe.rt("kern_condvar_try_new", "void (ptr, i64, ptr)", "ptr "+out+", i64 "+fmt.Sprintf("%d", off)+", ptr "+fe.loc(c.Pos))
		fe.loadResult(d, out)
	case "Shared.get":
		if fe.inlineSync() {
			r := fe.next("t")
			fe.emit("%s = getelementptr inbounds i8, ptr %s, i64 16", r, fe.handle(a[0]))
			setDst(r)
		} else {
			setDst(fe.rt("kern_shared_get", "ptr (ptr)", "ptr "+fe.handle(a[0])))
		}
	case "Shared.clone":
		setDst(fe.rt("kern_shared_clone", "ptr (ptr, ptr)", "ptr "+fe.handle(a[0])+", ptr "+fe.loc(c.Pos)))
	case "Mutex.new":
		setDst(fe.rt("kern_mutex_new", "ptr (i64, ptr, ptr)", "i64 "+sz(a[0].Type)+", ptr "+fe.spill(a[0])+", ptr "+fe.loc(c.Pos)))
	case "Mutex.lock":
		if fe.inlineSync() {
			setDst(fe.inlineMutexLock(fe.handle(a[0]), c.Pos))
		} else {
			setDst(fe.rt("kern_mutex_lock", "ptr (ptr, ptr)", "ptr "+fe.handle(a[0])+", ptr "+fe.loc(c.Pos)))
		}
	case "Mutex.unlock":
		if fe.inlineSync() {
			fe.inlineMutexUnlock(fe.handle(a[0]))
		} else {
			fe.rt("kern_mutex_unlock", "void (ptr)", "ptr "+fe.handle(a[0]))
		}
	case "Mutex.try_acquire":
		if fe.inlineSync() {
			setDst(fe.inlineMutexTryAcquire(fe.handle(a[0])))
		} else {
			r := fe.rt("kern_mutex_try_lock", "i32 (ptr)", "ptr "+fe.handle(a[0]))
			ok := fe.next("t")
			fe.emit("%s = icmp ne i32 %s, 0", ok, r)
			setDst(ok)
		}
	case "Mutex.held":
		if fe.inlineSync() {
			r := fe.next("t")
			fe.emit("%s = getelementptr inbounds i8, ptr %s, i64 24", r, fe.handle(a[0]))
			setDst(r)
		} else {
			setDst(fe.rt("kern_mutex_data", "ptr (ptr)", "ptr "+fe.handle(a[0])))
		}
	// parking (specs/runtime RD1): the atomic's cell is the word waited on
	case "park":
		fe.rt("kern_park", "void (ptr, i32)", "ptr "+fe.cell(a[0])+", i32 "+fe.v(a[1]))
	case "park_ns":
		r := fe.rt("kern_park_ns", "i32 (ptr, i32, i64)", "ptr "+fe.cell(a[0])+", i32 "+fe.v(a[1])+", i64 "+fe.v(a[2]))
		ok := fe.next("t")
		fe.emit("%s = icmp ne i32 %s, 0", ok, r)
		setDst(ok)
	case "unpark_one", "unpark_all":
		fe.rt("kern_"+c.Intrinsic, "void (ptr)", "ptr "+fe.cell(a[0]))
	// Condvar: wait is given the guard (the Mutex's data pointer, which the
	// checker requires to be the edit bound by a Mutex lock); the runtime
	// recovers the Mutex from it
	case "Condvar.new":
		setDst(fe.rt("kern_condvar_new", "ptr (ptr)", "ptr "+fe.loc(c.Pos)))
	case "Condvar.wait":
		fe.rt("kern_condvar_wait", "void (ptr, ptr, ptr)", "ptr "+fe.handle(a[0])+", ptr "+fe.v(a[1])+", ptr "+fe.loc(c.Pos))
	case "Condvar.wait_ns":
		r := fe.rt("kern_condvar_wait_ns", "i32 (ptr, ptr, i64, ptr)", "ptr "+fe.handle(a[0])+", ptr "+fe.v(a[1])+", i64 "+fe.v(a[2])+", ptr "+fe.loc(c.Pos))
		ok := fe.next("t")
		fe.emit("%s = icmp ne i32 %s, 0", ok, r)
		setDst(ok)
	case "Condvar.notify_one":
		fe.rt("kern_condvar_notify_one", "void (ptr)", "ptr "+fe.handle(a[0]))
	case "Condvar.notify_all":
		fe.rt("kern_condvar_notify_all", "void (ptr)", "ptr "+fe.handle(a[0]))
	// Atomic[T] is a struct of its cell (layout.Opaque excludes it): every
	// operation is an LLVM atomic instruction on the cell, in T's in-memory
	// type, with the ordering the checker required to be a constant
	case "Atomic.new":
		d := dst()
		et := fe.elemType(c, 0)
		fe.emit("%s = insertvalue %s zeroinitializer, %s %s, 0", fe.v(d), e.namedType(d.Type.(*resolve.Named)), e.mty(et), fe.memVal(a[0]))
	case "Atomic.load":
		et := fe.elemType(c, 0)
		r := fe.next("t")
		fe.emit("%s = load atomic %s, ptr %s %s, align %d", r, e.mty(et), fe.cell(a[0]), fe.ordering(a[1]), e.layout().Of(et).Size)
		fe.fromMem(dst(), et, r)
	case "Atomic.store":
		et := fe.elemType(c, 0)
		fe.emit("store atomic %s %s, ptr %s %s, align %d", e.mty(et), fe.memVal(a[1]), fe.cell(a[0]), fe.ordering(a[2]), e.layout().Of(et).Size)
	case "Atomic.swap", "Atomic.fetch_add", "Atomic.fetch_sub", "Atomic.fetch_and", "Atomic.fetch_or", "Atomic.fetch_xor":
		et := fe.elemType(c, 0)
		op := map[string]string{"Atomic.swap": "xchg", "Atomic.fetch_add": "add", "Atomic.fetch_sub": "sub", "Atomic.fetch_and": "and", "Atomic.fetch_or": "or", "Atomic.fetch_xor": "xor"}[c.Intrinsic]
		r := fe.next("t")
		fe.emit("%s = atomicrmw %s ptr %s, %s %s %s, align %d", r, op, fe.cell(a[0]), e.mty(et), fe.memVal(a[1]), fe.ordering(a[2]), e.layout().Of(et).Size)
		fe.fromMem(dst(), et, r)
	case "Atomic.compare_exchange", "Atomic.compare_exchange_weak":
		// Result[T, T]: Ok(old) on success, Err(current) on failure; both
		// variants carry the cell's prior value at the union's payload offset
		et := fe.elemType(c, 0)
		mt := e.mty(et)
		weak := ""
		if c.Intrinsic == "Atomic.compare_exchange_weak" {
			weak = "weak "
		}
		p := fe.next("t")
		fe.emit("%s = cmpxchg %sptr %s, %s %s, %s %s %s %s, align %d", p, weak, fe.cell(a[0]), mt, fe.memVal(a[1]), mt, fe.memVal(a[2]), fe.ordering(a[3]), fe.ordering(a[4]), e.layout().Of(et).Size)
		old := fe.next("t")
		ok := fe.next("t")
		fe.emit("%s = extractvalue { %s, i1 } %s, 0", old, mt, p)
		fe.emit("%s = extractvalue { %s, i1 } %s, 1", ok, mt, p)
		d := dst()
		out, off := fe.unionOut(d)
		tag := fe.next("t")
		fe.emit("store %s zeroinitializer, ptr %s", e.namedType(d.Type.(*resolve.Named)), out)
		fe.emit("%s = select i1 %s, i8 0, i8 1", tag, ok)
		fe.emit("store i8 %s, ptr %s", tag, out)
		pp := fe.next("t")
		fe.emit("%s = getelementptr i8, ptr %s, %s %d", pp, out, e.word(), off)
		fe.emit("store %s %s, ptr %s", mt, old, pp)
		fe.loadResult(d, out)
	// threads
	case "thread.scope":
		setDst(fe.rt("kern_scope_new", "ptr (ptr)", "ptr "+fe.loc(c.Pos)))
	case "thread.spawn", "scope.spawn":
		fe.spawn(c)
	case "thread.set_stack_bytes":
		r := fe.rt("kern_thread_set_stack_bytes", "i32 (i64)", "i64 "+fe.v(a[0]))
		ok := fe.next("t")
		fe.emit("%s = icmp ne i32 %s, 0", ok, r)
		setDst(ok)
	case "thread.stack_bytes":
		setDst(fe.rt("kern_thread_stack_bytes", "i64 ()", ""))
	case "thread.available_parallelism":
		setDst(fe.rt("kern_thread_available_parallelism", "i64 ()", ""))
	case "thread.current_id":
		setDst(fe.rt("kern_thread_current_id", "i64 ()", ""))
	case "Thread.join":
		d := dst()
		out := fe.alloca(e.mty(d.Type))
		fe.rt("kern_thread_join", "void (ptr, ptr, i64)", "ptr "+fe.v(a[0])+", ptr "+out+", i64 "+sz(d.Type))
		fe.loadResult(d, out)
	case "Join.get":
		d := dst()
		out := fe.alloca(e.mty(d.Type))
		fe.rt("kern_join_get", "void (ptr, ptr, i64)", "ptr "+fe.v(a[0])+", ptr "+out+", i64 "+sz(d.Type))
		fe.loadResult(d, out)
	case "trap.set_handler":
		setDst(fe.rt("kern_set_handler", "ptr (ptr)", "ptr "+fe.v(a[0])))
	// allocator
	case "SystemAllocator.new":
		setDst(fe.rt("kern_sysalloc_new", "ptr ()", ""))
	case "SystemAllocator.alloc":
		d := dst()
		out, off := fe.unionOut(d)
		fe.rt("kern_sysalloc_alloc", "void (ptr, i64, i64, ptr, i64, ptr)", "ptr "+fe.handle(a[0])+", i64 "+fe.v(a[1])+", i64 "+fe.v(a[2])+", ptr "+out+", i64 "+fmt.Sprintf("%d", off)+", ptr "+fe.loc(c.Pos))
		fe.loadResult(d, out)
	case "SystemAllocator.alloc_zeroed":
		d := dst()
		out, off := fe.unionOut(d)
		fe.rt("kern_sysalloc_alloc_zeroed", "void (ptr, i64, i64, ptr, i64, ptr)", "ptr "+fe.handle(a[0])+", i64 "+fe.v(a[1])+", i64 "+fe.v(a[2])+", ptr "+out+", i64 "+fmt.Sprintf("%d", off)+", ptr "+fe.loc(c.Pos))
		fe.loadResult(d, out)
	case "SystemAllocator.realloc":
		d := dst()
		out, off := fe.unionOut(d)
		fe.rt("kern_sysalloc_realloc", "void (ptr, ptr, i64, i64, i64, ptr, i64, ptr)", "ptr "+fe.handle(a[0])+", ptr "+fe.v(a[1])+", i64 "+fe.v(a[2])+", i64 "+fe.v(a[3])+", i64 "+fe.v(a[4])+", ptr "+out+", i64 "+fmt.Sprintf("%d", off)+", ptr "+fe.loc(c.Pos))
		fe.loadResult(d, out)
	case "SystemAllocator.free":
		fe.rt("kern_sysalloc_free", "void (ptr, ptr, i64, i64, ptr)", "ptr "+fe.handle(a[0])+", ptr "+fe.v(a[1])+", i64 "+fe.v(a[2])+", i64 "+fe.v(a[3])+", ptr "+fe.loc(c.Pos))
	// test hooks
	case "testing.require_hooks":
		fe.rt("kern_test_require_hooks", "void ()", "")
	case "testing.seed_shared_count":
		fe.rt("kern_test_shared_seed_count", "void (ptr, i64)", "ptr "+fe.handle(a[0])+", i64 "+fe.v(a[1]))
	case "testing.fail_next_alloc":
		fe.rt("kern_test_fail_next_alloc", "void ()", "")
	case "testing.fail_next_spawn":
		fe.rt("kern_test_fail_next_spawn", "void ()", "")
	case "testing.fail_random":
		fe.rt("kern_test_fail_random", "void (i32)", "i32 "+fe.v(a[0]))
	default:
		fe.fail("intrinsic %s is not supported natively", c.Intrinsic)
	}
}

// spawn packs the spawned function's arguments into a struct, emits a thunk
// that unpacks and calls it, and hands both to the runtime.
func (fe *fnEmit) spawn(c *ir.Call) {
	e := fe.e
	fnVal := c.Args[0]
	ft, ok := fnVal.Type.(*resolve.Func)
	if !ok {
		fe.fail("spawn of non-function")
		return
	}
	args := c.Args[1:]
	scope := ""
	if c.Intrinsic == "scope.spawn" {
		scope = fe.handle(args[0])
		args = args[1:]
	}
	// args struct: { fnptr, result, a0, a1, ... }
	var fields []string
	var retT string
	var retType resolve.Type = &resolve.Unit{}
	switch {
	case len(ft.Ret) > 1:
		retType = &resolve.Tuple{Elems: ft.Ret}
	case len(ft.Ret) == 1 && !isUnit(ft.Ret[0]):
		retType = ft.Ret[0]
	}
	if isUnit(retType) {
		retT = "{}"
	} else {
		retT = e.mty(retType)
	}
	fields = append(fields, "ptr", retT)
	for _, a := range args {
		fields = append(fields, e.mty(a.Type))
	}
	sty := "{ " + strings.Join(fields, ", ") + " }"
	pack := fe.alloca(sty)
	fe.emit("store ptr %s, ptr %s", fe.v(fnVal), pack)
	for k, a := range args {
		p := fe.next("t")
		fe.emit("%s = getelementptr %s, ptr %s, i32 0, i32 %d", p, sty, pack, k+2)
		fe.storeValue(a, p)
	}
	// the thunk
	e.thunks++
	thunk := fmt.Sprintf("@kern.thunk%d", e.thunks)
	var tb strings.Builder
	fmt.Fprintf(&tb, "define internal void %s(ptr %%pk)%s {\nentry:\n  %%fn = load ptr, ptr %%pk\n", thunk, e.attrRef())
	var callArgs []string
	for k, a := range args {
		fmt.Fprintf(&tb, "  %%ap%d = getelementptr %s, ptr %%pk, i32 0, i32 %d\n", k, sty, k+2)
		seq, _ := accessInfo(a.Type)
		switch {
		case resolve.IsBool(a.Type):
			fmt.Fprintf(&tb, "  %%ab%d = load i8, ptr %%ap%d\n  %%a%d = trunc i8 %%ab%d to i1\n", k, k, k, k)
			callArgs = append(callArgs, "i1 %a"+fmt.Sprint(k))
		case seq && isAccessType(a.Type):
			fmt.Fprintf(&tb, "  %%a%d = load { ptr, i64 }, ptr %%ap%d\n  %%a%dp = extractvalue { ptr, i64 } %%a%d, 0\n  %%a%dn = extractvalue { ptr, i64 } %%a%d, 1\n", k, k, k, k, k, k)
			callArgs = append(callArgs, fmt.Sprintf("ptr %%a%dp, i64 %%a%dn", k, k))
		case !isAccessType(a.Type) && e.isLarge(a.Type):
			// in memory: the thread's own copy in the block
			callArgs = append(callArgs, fmt.Sprintf("ptr %%ap%d", k))
		case !isAccessType(a.Type) && e.isZeroSize(a.Type):
			callArgs = append(callArgs, e.lty(a.Type)+" zeroinitializer")
		default:
			fmt.Fprintf(&tb, "  %%a%d = load %s, ptr %%ap%d\n", k, e.lty(a.Type), k)
			callArgs = append(callArgs, e.lty(a.Type)+" %a"+fmt.Sprint(k))
		}
	}
	if retT == "{}" {
		fmt.Fprintf(&tb, "  call void %%fn(%s)\n", strings.Join(callArgs, ", "))
	} else if e.retInMemory(ft.Ret) {
		// written straight into the block's result slot
		fmt.Fprintf(&tb, "  %%rp = getelementptr %s, ptr %%pk, i32 0, i32 1\n  call void %%fn(%s)\n", sty, strings.Join(append([]string{"ptr %rp"}, callArgs...), ", "))
	} else {
		fmt.Fprintf(&tb, "  %%r = call %s %%fn(%s)\n  %%rp = getelementptr %s, ptr %%pk, i32 0, i32 1\n", e.lty(retType), strings.Join(callArgs, ", "), sty)
		if resolve.IsBool(retType) {
			fmt.Fprintf(&tb, "  %%rz = zext i1 %%r to i8\n  store i8 %%rz, ptr %%rp\n")
		} else if !e.isZeroSize(retType) {
			fmt.Fprintf(&tb, "  store %s %%r, ptr %%rp\n", e.lty(retType))
		}
	}
	tb.WriteString("  ret void\n}\n")
	e.glueBody.WriteString(tb.String())
	d := c.Dsts[0]
	out, off := fe.unionOut(d)
	// the block's real layout: fn pointer, result, then the arguments
	var blockTypes []resolve.Type
	blockTypes = append(blockTypes, &resolve.RawPtr{Elem: &resolve.Unit{}})
	blockTypes = append(blockTypes, retType)
	for _, a := range args {
		blockTypes = append(blockTypes, a.Type)
	}
	bl := e.layout().Of(&resolve.Tuple{Elems: blockTypes})
	size := fmt.Sprintf("%d", bl.Size)
	roff := fmt.Sprintf("%d", bl.Fields[1])
	if c.Intrinsic == "scope.spawn" {
		fe.rt("kern_scope_spawn", "void (ptr, ptr, ptr, i64, i64, ptr, i64, ptr)", "ptr "+scope+", ptr "+thunk+", ptr "+pack+", i64 "+size+", i64 "+roff+", ptr "+out+", i64 "+fmt.Sprintf("%d", off)+", ptr "+fe.loc(c.Pos))
	} else {
		fe.rt("kern_thread_spawn", "void (ptr, ptr, i64, i64, ptr, i64, ptr)", "ptr "+thunk+", ptr "+pack+", i64 "+size+", i64 "+roff+", ptr "+out+", i64 "+fmt.Sprintf("%d", off)+", ptr "+fe.loc(c.Pos))
	}
	fe.loadResult(d, out)
}

// withOverflow applies LLVM's overflow-reporting add, sub or mul to l and r
// in t's width and signedness, returning the result and overflow flag names.
func (fe *fnEmit) withOverflow(name string, t resolve.Type, l, r *ir.Value) (res, ov string) {
	lt := fe.e.mty(t)
	_, sg := fe.e.intBits(t)
	pre := "u"
	if sg {
		pre = "s"
	}
	intr := fmt.Sprintf("llvm.%s%s.with.overflow.%s", pre, name, lt)
	fe.e.declare(intr, fmt.Sprintf("{ %s, i1 } (%s, %s)", lt, lt, lt))
	p := fe.next("t")
	fe.emit("%s = call { %s, i1 } @%s(%s %s, %s %s)", p, lt, intr, lt, fe.v(l), lt, fe.v(r))
	res, ov = fe.next("t"), fe.next("t")
	fe.emit("%s = extractvalue { %s, i1 } %s, 0", res, lt, p)
	fe.emit("%s = extractvalue { %s, i1 } %s, 1", ov, lt, p)
	return res, ov
}

// option stores an Option[T] result: None (tag 1) when ov, else Some (tag 0)
// of res at the payload offset, and loads it into d.
func (fe *fnEmit) option(d *ir.Value, lt, ov, res string) {
	out, off := fe.unionOut(d)
	fe.emit("store %s zeroinitializer, ptr %s", fe.e.namedType(d.Type.(*resolve.Named)), out)
	tag := fe.next("t")
	fe.emit("%s = select i1 %s, i8 1, i8 0", tag, ov)
	fe.emit("store i8 %s, ptr %s", tag, out)
	pp := fe.next("t")
	fe.emit("%s = getelementptr i8, ptr %s, %s %d", pp, out, fe.e.word(), off)
	fe.emit("store %s %s, ptr %s", lt, res, pp)
	fe.loadResult(d, out)
}

// minOf and maxOf are the limits of a signed integer of bits width.
func minOf(bits int) int64 { return -(int64(1) << uint(bits-1)) }
func maxOf(bits int) int64 { return int64(1)<<uint(bits-1) - 1 }
