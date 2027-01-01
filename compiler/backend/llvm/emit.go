package llvm

import (
	"fmt"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/layout"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/target"
)

// Emit renders a module as textual LLVM IR for the given target triple.
func Emit(mod *ir.Module, triple string) (string, []error) {
	return EmitWith(mod, Options{Triple: triple})
}

// Options selects the emitted program's environment (PLAN.md §0).
type Options struct {
	Triple string
	// Freestanding emits `kern_main` for the freestanding startup code
	// instead of `main`.
	Freestanding bool
	// Wasm emits a Wasm library for the selected triple. StackBytes is the
	// usable, rounded stack size, excluding the 16-byte null guard.
	Wasm bool
	// StackCheck inserts the freestanding stack-limit check in every
	// prologue (spec §6); off only through the unsafe build option.
	StackCheck bool
	// TSan marks every function for ThreadSanitizer instrumentation.
	TSan bool
	// ASan marks every function for AddressSanitizer instrumentation
	// (specs/runtime RA5).
	ASan bool
	// StackBytes is the build's stack size for spawned threads and for
	// main, 0 when the build names none (specs/runtime RC2).
	StackBytes uint64
	// Backtrace makes the default trap handler write a backtrace unless
	// KERN_BACKTRACE=0 (specs/runtime RE2).
	Backtrace bool
	// KeepFrames marks every user function noinline, so that a backtrace
	// lists the calls as written: a debug build made with --backtrace.
	KeepFrames bool
	// ElideChecks drops every bounds, overflow and conversion check: a
	// measurement-only option (PLAN.md 4.4, the intrinsic-overhead
	// separation), never a build configuration of the language.
	ElideChecks bool
	// Sources enables DWARF emission: file name to bytes, for line and
	// column numbers (PLAN.md Phase 5 debugger).
	Sources map[string][]byte
	// Release enables hosted release-only fast paths (inline Mutex lock,
	// unlock, try_acquire, held and Shared.get) while keeping debug and
	// freestanding builds on the runtime entry calls.
	Release bool
	// Record keeps a RuntimeRef for every request to declare a runtime
	// entry (specs/freestanding-availability); EmitRecorded sets it. The
	// emitted text does not depend on it.
	Record bool
}

// RuntimeRef is one request to declare a runtime entry (a `kern_` symbol
// the module does not define), made while Instr of Block in Func was
// emitted. Func, Block and Instr are nil for a module-level request (the
// entry point, the trap entry).
type RuntimeRef struct {
	Symbol string
	Func   *ir.Func
	Block  *ir.Block
	Instr  ir.Instr
}

// recording is the emitter's state for Options.Record: what is being
// emitted, and the requests so far.
type recording struct {
	f    *ir.Func
	b    *ir.Block
	in   ir.Instr
	refs []RuntimeRef
	// Freestanding checks also need the dependencies of cached drop glue.
	glue        map[string]*glueRecord
	current     *glueRecord
	destructors map[ir.Instr][]*ir.Func
}

// EmitRecorded emits a module as EmitWith does and returns, instead of the
// text, every runtime-entry request with the instruction that made it, in
// emission order. A symbol requested at several instructions is recorded
// at each.
func EmitRecorded(mod *ir.Module, opts Options) ([]RuntimeRef, []error) {
	refs, _, errs := EmitRecordedWithDrops(mod, opts)
	return refs, errs
}

// EmitRecordedWithDrops also returns the library destructors invoked by
// each freestanding instruction, including through nested drop glue.
func EmitRecordedWithDrops(mod *ir.Module, opts Options) ([]RuntimeRef, map[ir.Instr][]*ir.Func, []error) {
	opts.Record = true
	e, _, errs := emitWith(mod, opts)
	return e.rec.refs, e.rec.destructors, errs
}

// EmitWith renders a module for the given options.
func EmitWith(mod *ir.Module, opts Options) (string, []error) {
	_, text, errs := emitWith(mod, opts)
	return text, errs
}

func emitWith(mod *ir.Module, opts Options) (*emitter, string, []error) {
	e := &emitter{mod: mod, opts: opts, types: map[string]bool{}, glue: map[string]bool{}, runtime: map[string]bool{}, files: map[string]string{}, locs: map[string]string{}, fnLocIdx: map[string]int64{}}
	if opts.Record {
		e.rec = &recording{}
		if opts.Freestanding {
			e.rec.glue = make(map[string]*glueRecord)
			e.rec.destructors = make(map[ir.Instr][]*ir.Func)
		}
	}
	if opts.Wasm {
		if !target.IsWasm(opts.Triple) || opts.Sources != nil || mod.Entry != "" || len(mod.Tests) != 0 ||
			opts.ElideChecks || opts.Freestanding || opts.StackCheck || opts.ASan || opts.TSan {
			return e, "", []error{fmt.Errorf("incompatible entry or options for a Wasm library")}
		}
		if e.opts.StackBytes == 0 {
			e.opts.StackBytes = target.WasmStackDefault
		}
		e.declare("llvm.stacksave.p0", "ptr ()")
	}
	if opts.Sources != nil {
		e.dbg = newDebugInfo(opts.Sources)
	}
	// a trap never returns and its block is cold, which keeps the checks
	// out of the inliner's cost and the hot path's layout
	e.runtime["kern_trap"] = true
	e.decls.WriteString("declare void @kern_trap(i32, i64, i64, ptr) noreturn cold\n")
	if opts.StackCheck {
		e.decls.WriteString("@kern_stack_limit = external global ptr\n")
		e.declare("llvm.stacksave.p0", "ptr ()")
	}
	triple := opts.Triple
	for _, g := range mod.Globals {
		if g.ReadOnly {
			fmt.Fprintf(&e.decls, "%s = constant %s %s\n", globalSym(g), e.mty(g.Type), e.globalInit(g))
			continue
		}
		fmt.Fprintf(&e.decls, "%s = thread_local global %s %s\n", globalSym(g), e.mty(g.Type), e.globalInit(g))
	}
	for _, f := range mod.Funcs {
		if f.Extern != "" && len(f.Blocks) == 0 {
			e.externDecl(f)
			continue
		}
		// a recording emits the functions the inliner copied everywhere
		// too: their own calls are the program's, whether or not anything
		// is left to call them (specs/freestanding-availability F2)
		if f.Intrinsic || f.Inlined && !opts.Record {
			continue
		}
		e.function(f, false)
	}
	if len(mod.Tests) > 0 {
		e.testMain(mod)
	} else if mod.Entry != "" {
		e.emitHostedEntry(mod)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "; kern %s\ntarget triple = \"%s\"\n\n", mod.Name, triple)
	for _, s := range e.strs {
		out.WriteString(s)
	}
	out.WriteString(e.decls.String())
	out.WriteString("\n")
	out.WriteString(e.glueBody.String())
	out.WriteString(e.sb.String())
	out.WriteString(e.tail.String())
	if e.dbg != nil {
		out.WriteString(e.dbg.metadata())
	}
	if attrs := e.fnAttrs(); attrs != "" {
		fmt.Fprintf(&out, "attributes #0 = {%s }\n", attrs)
	}
	return e, out.String(), e.errs
}

func (e *emitter) emitHostedEntry(mod *ir.Module) {
	opts := e.opts
	entry := mod.Func(mod.Entry)
	ret := e.retType(entry)
	entrySym := "@main"
	if opts.Freestanding {
		entrySym = "@kern_main" // the startup code calls it and halts with its result
	}
	thunkMarker, thunkCall := e.entryMarker(mod.Entry), ""
	if opts.KeepFrames {
		thunkCall = " noinline" // a debug --backtrace build keeps every user frame, main's too
	}
	params, setArgs := "", e.fnLocTable()+e.lineTables()
	if entry.File != "" {
		setArgs += fmt.Sprintf("  call void @kern_set_file(ptr %s)\n", e.fileSym(entry.File))
		e.declare("kern_set_file", "void (ptr)")
	}
	if !opts.Freestanding {
		params = "i32 %argc, ptr %argv"
		setArgs += "  call void @kern_set_args(i32 %argc, ptr %argv)\n"
		e.declare("kern_set_args", "void (i32, ptr)")
	}
	if ret == "void" {
		fmt.Fprintf(&e.sb, "define internal i32 @kern.entry()%s%s {\nentry:\n  call %s %s()%s\n  ret i32 0\n}\n", e.attrRef(), thunkMarker, retOrVoid(ret), fnSym(mod.Entry), thunkCall)
	} else if len(entry.Rets) == 1 && resolve.IsInteger(entry.Rets[0]) {
		_, signed := e.intBits(entry.Rets[0])
		op := widenOp(ret, signed)
		if op == "" {
			fmt.Fprintf(&e.sb, "define internal i32 @kern.entry()%s%s {\nentry:\n  %%r = call i32 %s()%s\n  ret i32 %%r\n}\n", e.attrRef(), thunkMarker, fnSym(mod.Entry), thunkCall)
		} else {
			fmt.Fprintf(&e.sb, "define internal i32 @kern.entry()%s%s {\nentry:\n  %%r = call %s %s()%s\n  %%s = %s %s %%r to i32\n  ret i32 %%s\n}\n", e.attrRef(), thunkMarker, ret, fnSym(mod.Entry), thunkCall, op, ret)
		}
	} else {
		e.errs = append(e.errs, fmt.Errorf("%s: main must return () or an integer type, got %v", mod.Entry, entry.Rets))
	}
	fmt.Fprintf(&e.sb, "define i32 %s(%s)%s {\nentry:\n%s%s  %%s = call i32 @kern_run_main(ptr @kern.entry)\n  ret i32 %%s\n}\n", entrySym, params, e.attrRef(), setArgs, e.startCall())
}

// fnAttrs is the attribute group every function carries. Hosted builds probe
// every frame page by page so a large frame cannot skip the guard page
// (PLAN.md 2.2) and keep frame pointers;
// ThreadSanitizer builds instrument every function. A
// freestanding build without ThreadSanitizer needs neither, and LLVM rejects
// an empty attribute group, so the group is then omitted altogether.
func (e *emitter) fnAttrs() string {
	if e.opts.Wasm {
		// A leaf must not use bytes below the pointer the prologue checks.
		// A wasm32 frame near 4 GiB can wrap all the way back into the
		// legal stack range. With at most 1 GiB of usable stack, capping
		// the final machine frame below 2 GiB makes every wrap detectable.
		// The Wasm driver promotes LLVM's frame-size warning to an error.
		if e.layout().PtrSize() == 4 {
			return ` noredzone "warn-stack-size"="2147483647"`
		}
		return " noredzone"
	}
	attrs := ""
	if !e.opts.StackCheck {
		attrs += " \"probe-stack\"=\"inline-asm\"" // hosted: the guard page must not be skipped
	}
	if e.opts.ASan {
		attrs += " sanitize_address"
	}
	if e.opts.TSan {
		attrs += " sanitize_thread"
	}
	if !e.opts.Freestanding {
		// hosted code keeps the frame-pointer chain, as
		// -fno-omit-frame-pointer does for the C runtime: the fault handler
		// walks it to name a stack overflow that lands in a library frame
		// or in C called from one (specs/x86-frame-pointers); without the
		// attribute LLVM leaves kern functions frameless on x86-64 and on
		// arm64 alike
		attrs += " \"frame-pointer\"=\"all\""
	}
	return attrs
}

// attrRef is the reference to the attribute group on a function definition,
// empty when fnAttrs emits no group.
func (e *emitter) attrRef() string {
	if e.fnAttrs() == "" {
		return ""
	}
	return " #0"
}

// testMain emits the entry of a `kern test` executable
// (specs/test-command/SPEC.md R7): argv[1] is the index of the test to
// run in mod.Tests, a decimal integer the whole argument spells (strtol
// must consume it all and not overflow); the program's arguments are its
// name alone, its file (what a runtime-raised trap names) is the test's,
// and returning from the test exits 0. A missing, malformed or unknown
// index exits 2 without running anything.
func (e *emitter) testMain(mod *ir.Module) {
	e.declare("strtol", "i64 (ptr, ptr, i32)")
	e.declare("kern_test_argc", "i32 (i32, ptr)")
	e.declare("kern_set_file", "void (ptr)")
	e.declare("kern_set_args", "void (i32, ptr)")
	start := e.startCall()
	var b strings.Builder
	b.WriteString("define i32 @main(i32 %argc, ptr %argv)" + e.attrRef() + " {\nentry:\n")
	// Keep strtol's end pointer in the fixed frame. An alloca in pick
	// makes Apple Clang 21 probe an 8-byte dynamic allocation with a
	// misaligned stack pointer on ARM64, faulting before any test runs.
	b.WriteString("  %endp = alloca ptr\n")
	b.WriteString("  %test_argc = call i32 @kern_test_argc(i32 %argc, ptr %argv)\n")
	b.WriteString(e.fnLocTable())
	b.WriteString(e.lineTables())
	b.WriteString("  %few = icmp slt i32 %test_argc, 2\n  br i1 %few, label %usage, label %pick\n")
	b.WriteString("usage:\n  ret i32 2\n")
	b.WriteString("pick:\n  %a1p = getelementptr ptr, ptr %argv, i64 1\n  %a1 = load ptr, ptr %a1p\n")
	b.WriteString("  %c0 = load i8, ptr %a1\n  %digit0 = sub i8 %c0, 48\n  %isdigit = icmp ult i8 %digit0, 10\n  br i1 %isdigit, label %parse, label %usage\n")
	b.WriteString("parse:\n  %n = call i64 @strtol(ptr %a1, ptr %endp, i32 10)\n  %end = load ptr, ptr %endp\n  %c = load i8, ptr %end\n  %whole = icmp eq i8 %c, 0\n  br i1 %whole, label %dispatch, label %usage\n")
	b.WriteString("dispatch:\n")
	var cases []string
	for i := range mod.Tests {
		cases = append(cases, fmt.Sprintf("i64 %d, label %%t%d", i, i))
	}
	fmt.Fprintf(&b, "  switch i64 %%n, label %%usage [ %s ]\n", strings.Join(cases, " "))
	hasInputs := false
	for i, name := range mod.Tests {
		f := mod.Func(name)
		fmt.Fprintf(&b, "t%d:\n", i)
		// The runner supplies one hexadecimal word per scalar argument.
		// Preserve the program's ordinary argv (executable name only).
		if f != nil && len(f.Params) > 0 {
			if !hasInputs {
				hasInputs = true
				e.declare("strtoull", "i64 (ptr, ptr, i32)")
				e.tail.WriteString("@kern.prop.argv = internal global ptr null\n")
			}
			fmt.Fprintf(&b, "  %%arity%d = icmp eq i32 %%test_argc, %d\n  br i1 %%arity%d, label %%args%d, label %%usage\nargs%d:\n  store ptr %%argv, ptr @kern.prop.argv\n", i, 2+len(f.Params), i, i, i)
		}
		if f != nil && f.File != "" {
			fmt.Fprintf(&b, "  call void @kern_set_file(ptr %s)\n", e.fileSym(f.File))
		}
		// the file's setup before the test, its teardown after the test
		// returns (specs/test-runs R2); noinline: a function inlined into
		// the dispatcher would lose its own location marker
		// (specs/native-trap-loc)
		// The three run in a thunk kern_run_main calls, as a program's
		// main does (the startup contract), so that a test gets the
		// configured stack too (specs/runtime RC2).
		fmt.Fprintf(&b, "  call void @kern_set_args(i32 1, ptr %%argv)\n%s", start)
		fmt.Fprintf(&b, "  %%s%d = call i32 @kern_run_main(ptr @kern.test%d)\n  ret i32 %%s%d\n", i, i, i)
		fmt.Fprintf(&e.tail, "define internal i32 @kern.test%d()%s {\nentry:\n", i, e.attrRef())
		if i < len(mod.TestSetup) && mod.TestSetup[i] != "" {
			fmt.Fprintf(&e.tail, "  call void %s() noinline\n", fnSym(mod.TestSetup[i]))
		}
		var args []string
		if f != nil && len(f.Params) > 0 {
			e.tail.WriteString("  %argv = load ptr, ptr @kern.prop.argv\n")
			for j, param := range f.Params {
				fmt.Fprintf(&e.tail, "  %%slot%d = getelementptr ptr, ptr %%argv, i64 %d\n  %%text%d = load ptr, ptr %%slot%d\n", j, j+2, j, j)
				fmt.Fprintf(&e.tail, "  %%word%d = call i64 @strtoull(ptr %%text%d, ptr null, i32 16)\n", j, j)
				ty := e.paramType(param)
				arg := fmt.Sprintf("%%word%d", j)
				if ty != "i64" {
					fmt.Fprintf(&e.tail, "  %%arg%d = trunc i64 %s to %s\n", j, arg, ty)
					arg = fmt.Sprintf("%%arg%d", j)
				}
				args = append(args, ty+" "+arg)
			}
		}
		fmt.Fprintf(&e.tail, "  call void %s(%s) noinline\n", fnSym(name), strings.Join(args, ", "))
		if i < len(mod.TestTeardown) && mod.TestTeardown[i] != "" {
			fmt.Fprintf(&e.tail, "  call void %s() noinline\n", fnSym(mod.TestTeardown[i]))
		}
		e.tail.WriteString("  ret i32 0\n}\n")
	}
	b.WriteString("}\n")
	e.sb.WriteString(b.String())
}

func retOrVoid(t string) string {
	if t == "{}" {
		return "{}"
	}
	return t
}

func widenOp(t string, signed bool) string {
	switch t {
	case "i8", "i16":
		if signed {
			return "sext"
		}
		return "zext"
	case "i32":
		return ""
	case "i64":
		return "trunc"
	}
	return ""
}

func (e *emitter) externDecl(f *ir.Func) {
	var ps []string
	for _, p := range f.Params {
		t := e.lty(p.Type)
		if t == "i1" {
			t = "i1 zeroext" // C bool
		}
		ps = append(ps, t)
	}
	ret := "void"
	if len(f.Rets) == 1 && !isUnit(f.Rets[0]) {
		ret = e.lty(f.Rets[0])
		if ret == "i1" {
			ret = "zeroext i1"
		}
	}
	fmt.Fprintf(&e.decls, "declare %s @%s(%s)\n", ret, bareName(f.Name), strings.Join(ps, ", "))
}

// bareName strips the module prefix and specialization suffix from a
// mangled name: "m.puts" -> "puts".
func bareName(name string) string {
	if i := strings.Index(name, "["); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	return name
}

// ---- per-function state ----

type fnEmit struct {
	e        *emitter
	f        *ir.Func
	body     strings.Builder
	allocas  strings.Builder
	tmp      int
	vals     map[*ir.Value]string // LLVM register names
	accs     map[*ir.Value]bool   // values defined by access_begin (they hold addresses)
	zeroArg  map[string]string    // first large zero argument of each type across calls
	addrs    map[*ir.Value]string // large aggregate values kept in memory: their private copy
	pstores  strings.Builder      // parameter stores into their slots (after the stack check)
	strs     map[*ir.Value][]byte // string literal values, for inline assembly templates
	tags     map[*ir.Value]int    // payload-free union literals (memory orderings): their tag
	packed   map[*ir.Value]bool   // accesses opened inside a packed struct (unaligned places)
	curLabel string               // the basic block being written (a predecessor of the trap block)
	traps    []trapEdge           // the checks that branch to the function's trap block
	dbgLoc   string               // the current instruction's !DILocation, "" without debug info
	align    int                  // alignment override for the next load/store (1 inside packed structs)
	retExit  bool                 // merge multi-ret aggregate returns through %ret.slot -> %ret.exit
	labels   map[*ir.Block]string
	cur      *ir.Block
	ssa      ssaPlan              // locals promoted directly to LLVM SSA registers
	ssaVal   map[*ir.Local]string // current SSA register/constant for each promoted local
	ssaStr   map[*ir.Local][]byte // propagated string literal bytes for promoted locals
	ssaTag   map[*ir.Local]int    // propagated payload-free union tags for promoted locals

	wideLatch *ir.Block // back edge of the long-input reduction loop
}

// trapEdge is one check's branch into the function's shared trap block:
// the block it comes from, and the kind and span its phi entries carry.
type trapEdge struct {
	from  string
	kind  int
	start string
	end   string
	file  string // the effective file of the check's block ("" for none); rendered at the landing block
}

func (fe *fnEmit) next(prefix string) string {
	fe.tmp++
	return fmt.Sprintf("%%%s%d", prefix, fe.tmp)
}

func (fe *fnEmit) v(x *ir.Value) string {
	if a, ok := fe.addrs[x]; ok {
		// a register use of a value kept in memory: materialize it here
		r := fe.next("t")
		fe.emit("%s = load %s, ptr %s", r, fe.e.lty(x.Type), a)
		return r
	}
	if s, ok := fe.vals[x]; ok {
		return s
	}
	return fmt.Sprintf("%%v%d", x.ID)
}

// largeThreshold is the aggregate size above which values are kept in
// memory and moved with memcpy rather than as LLVM aggregate registers.
const largeThreshold = 128

// isLarge reports whether values of t are kept in memory.
func (e *emitter) isLarge(t resolve.Type) bool {
	switch x := t.(type) {
	case *resolve.Array, *resolve.Tuple:
		return e.layout().Of(t).Size > largeThreshold
	case *resolve.Named:
		return !layout.Opaque(x) && e.layout().Of(t).Size > largeThreshold
	}
	return false
}

// transfer declares the LLVM bulk-memory intrinsic with a target-width count.
func (e *emitter) transfer(op string) string {
	name := "llvm." + op + ".p0.p0." + e.word()
	e.declare(name, "void (ptr, ptr, "+e.word()+", i1)")
	return name
}

// copyTo copies size bytes between places.
func (fe *fnEmit) copyTo(dst, src string, size int) {
	if size == 0 {
		return
	}
	fe.emit("call void @%s(ptr %s, ptr %s, %s %d, i1 false)", fe.e.transfer("memcpy"), dst, src, fe.e.word(), size)
}

// zeroTo clears size bytes at a place.
func (fe *fnEmit) zeroTo(dst string, size int) {
	if size == 0 {
		return
	}
	word := fe.e.word()
	name := "llvm.memset.p0." + word
	fe.e.declare(name, "void (ptr, i8, "+word+", i1)")
	fe.emit("call void @%s(ptr %s, i8 0, %s %d, i1 false)", name, dst, word, size)
}

// loadLarge gives dst a private copy of the aggregate at ptr.
func (fe *fnEmit) loadLarge(dst *ir.Value, ptr string) {
	a := fe.alloca(fe.e.mty(dst.Type))
	fe.copyTo(a, ptr, fe.e.layout().Of(dst.Type).Size)
	fe.addrs[dst] = a
}

// storeValue stores src to ptr, by memcpy or memset for values kept in
// memory and by a register store otherwise.
func (fe *fnEmit) storeValue(src *ir.Value, ptr string) {
	if a, ok := fe.addrs[src]; ok {
		fe.copyTo(ptr, a, fe.e.layout().Of(src.Type).Size)
		return
	}
	if fe.e.isLarge(src.Type) && fe.vals[src] == "zeroinitializer" {
		fe.zeroTo(ptr, fe.e.layout().Of(src.Type).Size)
		return
	}
	fe.storeTo(src.Type, fe.v(src), ptr)
}

func (fe *fnEmit) local(l *ir.Local) string { return fmt.Sprintf("%%l%d", l.ID) }

func (fe *fnEmit) emit(format string, args ...any) {
	if fe.dbgLoc == "" {
		fe.body.WriteString("  ")
		fmt.Fprintf(&fe.body, format, args...)
		fe.body.WriteByte('\n')
		return
	}
	line := fmt.Sprintf(format, args...)
	// instructions of a function with debug info carry their location;
	// labels and terminators of trap blocks are left alone
	if !strings.HasSuffix(line, ":") && !strings.HasPrefix(line, "unreachable") && !strings.HasPrefix(line, "%dead") {
		line += ", !dbg " + fe.dbgLoc
	}
	fe.body.WriteString("  ")
	fe.body.WriteString(line)
	fe.body.WriteByte('\n')
}

// alloca reserves entry-block storage and returns its pointer register.
func (fe *fnEmit) alloca(lty string) string {
	r := fe.next("a")
	fmt.Fprintf(&fe.allocas, "  %s = alloca %s\n", r, lty)
	return r
}

func (fe *fnEmit) fail(format string, args ...any) {
	fe.e.errs = append(fe.e.errs, fmt.Errorf("%s: %s", fe.f.Name, fmt.Sprintf(format, args...)))
}

// paramType maps a parameter to its LLVM type.
// envType is the LLVM type of a closure function's environment: a struct
// of its captured accesses' parameter types.
func (e *emitter) envType(f *ir.Func) string {
	var parts []string
	for i := 0; i < f.Captures && i < len(f.Params); i++ {
		parts = append(parts, e.paramType(f.Params[i]))
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

func (e *emitter) paramType(p *ir.Local) string {
	switch p.Conv {
	case ast.ConvView, ast.ConvEdit:
		return e.accessLty(p.Type)
	case ast.ConvOut:
		return "ptr"
	}
	return e.lty(p.Type)
}

// accessLty is the register type of an access to t: a sequence access is
// {ptr, len}; every other access is a pointer. t may be the access type
// itself or the type accessed (parameters record the latter).
func (e *emitter) accessLty(t resolve.Type) string {
	if seq, _ := accessInfo(t); seq {
		return e.seqTy()
	}
	return "ptr"
}

// accessInfo reports whether an access of (or to) t is a sequence access and
// the type it accesses.
func accessInfo(t resolve.Type) (seq bool, elem resolve.Type) {
	switch x := t.(type) {
	case *resolve.Access:
		if s, ok := x.Elem.(*resolve.Slice); ok {
			return true, s.Elem // view[[]T] is a sequence access too
		}
		return x.Seq, x.Elem
	case *resolve.Slice:
		return true, x.Elem
	}
	return false, t
}

// accessPlace builds the place an access register denotes.
func accessPlace(reg string, t resolve.Type) pl {
	seq, elem := accessInfo(t)
	if seq {
		return pl{ptr: reg, seq: true, elem: elem, ty: &resolve.Slice{Elem: elem}}
	}
	return pl{ptr: reg, ty: elem}
}

// globalSym is the symbol of a global: a thread_local or an aggregate constant.
func globalSym(g *ir.Global) string { return "@" + quote("g."+g.Name) }

// globalInit renders a global's constant initializer.
func (e *emitter) globalInit(g *ir.Global) string { return e.constInit(g.Type, g.Init) }

// constInit renders a folded initializer (ir.Global) as an LLVM constant of
// the memory type of t: a scalar, or an array or struct aggregate whose
// elements are rendered recursively, each with its own type; nil is the
// zero value at any depth.
func (e *emitter) constInit(t resolve.Type, init any) string {
	switch v := init.(type) {
	case int64:
		return fmt.Sprintf("%d", v)
	case float64:
		return fconst(t, v)
	case bool:
		if v {
			return "1"
		}
		return "0"
	case []any:
		switch x := t.(type) {
		case *resolve.Array:
			parts := make([]string, len(v))
			for i, el := range v {
				parts[i] = e.mty(x.Elem) + " " + e.constInit(x.Elem, el)
			}
			return "[" + strings.Join(parts, ", ") + "]"
		case *resolve.Named:
			if len(x.Decl.Fields) == 0 {
				return "zeroinitializer" // an empty struct is laid out as one byte
			}
			args := typeArgs(x)
			parts := make([]string, len(v))
			for i, f := range x.Decl.Fields {
				ft := resolve.Subst(f.Type, args)
				parts[i] = e.mty(ft) + " " + e.constInit(ft, v[i])
			}
			if x.Decl.Packed {
				return "<{ " + strings.Join(parts, ", ") + " }>"
			}
			return "{ " + strings.Join(parts, ", ") + " }"
		}
	}
	return "zeroinitializer"
}

// symOf is a function's definition symbol: the unmangled C name for an
// exported extern "C" function, the mangled name otherwise.
func (e *emitter) symOf(f *ir.Func) string {
	if f.Extern != "" {
		return "@" + bareName(f.Name)
	}
	return fnSym(f.Name)
}

// derefAttr returns the nonnull dereferenceable(N) suffix for a single-object
// pointer parameter of type t, or "" when t is zero-sized or saturated.
// Alignment is deliberately omitted because an unsafe caller may pass an
// access to a field inside a packed struct (docs/reports/perf-review.md §4.6).
func (e *emitter) derefAttr(t resolve.Type) string {
	sz := e.layout().Of(t).Size
	if sz <= 0 || sz >= e.layout().MaxSize() {
		return ""
	}
	return fmt.Sprintf(" nonnull dereferenceable(%d)", sz)
}

// paramDecls renders one parameter's LLVM declaration(s): a sequence access
// is two scalars (pointer, length) so that aliasing attributes apply to the
// pointer. Aliasing per spec §5.4: `edit` is noalias, a `view` of a
// non-Interior type is noalias readonly, a `view` of an Interior type
// carries nothing; `out` is noalias. Non-sequence accesses, `out`, and
// by-memory large aggregates also carry nonnull dereferenceable(N) so LLVM
// LICM can hoist conditional field loads out of loops.
func (e *emitter) paramDecls(f *ir.Func, p *ir.Local, i int) []string {
	switch p.Conv {
	case ast.ConvView, ast.ConvEdit:
		seq, elem := accessInfo(p.Type)
		attrs := ""
		if !resolve.IsInterior(elem) {
			attrs = " noalias"
			if p.Conv == ast.ConvView {
				attrs += " readonly"
			}
		}
		if seq {
			return []string{fmt.Sprintf("ptr%s %%p%d.p", attrs, i), fmt.Sprintf("%s %%p%d.n", e.word(), i)}
		}
		if !cABI(f) {
			attrs += e.derefAttr(elem)
		}
		return []string{fmt.Sprintf("ptr%s %%p%d", attrs, i)}
	case ast.ConvOut:
		attrs := " noalias"
		if !cABI(f) {
			attrs += e.derefAttr(p.Type)
		}
		return []string{fmt.Sprintf("ptr%s %%p%d", attrs, i)}
	}
	if !cABI(f) && e.isLarge(p.Type) {
		// the caller's copy, read once into this function's slot
		return []string{fmt.Sprintf("ptr noalias readonly%s %%p%d", e.derefAttr(p.Type), i)}
	}
	t := e.lty(p.Type)
	if t == "i1" && f.Extern != "" {
		t = "i1 zeroext" // C bool
	}
	return []string{fmt.Sprintf("%s %%p%d", t, i)}
}

// A large aggregate crosses a call of kern code in memory. A by-value (or
// own) parameter of such a type is a pointer to storage the caller owns and
// no longer writes, which the callee copies into its own slot; a function
// whose one result is of such a type takes, first, a pointer to storage for
// it and returns nothing. As a first-class LLVM value an aggregate was
// taken apart into its scalar leaves at every call and return: a struct of
// a thousand leaves was a thousand registers and stack slots, and clang
// spent most of such a program's compile selecting instructions for them
// (docs/reports/perf-review.md, 4.1). Functions under a C name keep C's
// convention: cABI below.

// retInMemory reports whether a function's results are returned through a
// pointer the caller passes: one result, of a large type.
func (e *emitter) retInMemory(rets []resolve.Type) bool {
	return len(rets) == 1 && e.isLarge(rets[0])
}

// isAggRet reports whether a function returns a non-empty by-value LLVM
// aggregate (struct, union, array, slice/sequence access, closure, or tuple).
func (e *emitter) isAggRet(f *ir.Func, rt string) bool {
	if rt == "void" || rt == "{}" {
		return false
	}
	if len(f.Rets) == 1 && e.layout().Of(f.Rets[0]).Size == 0 {
		return false
	}
	return strings.HasPrefix(rt, "%") || strings.HasPrefix(rt, "{") || strings.HasPrefix(rt, "[")
}

// countRets counts the *ir.Ret terminators in f.
func countRets(f *ir.Func) int {
	n := 0
	for _, b := range f.Blocks {
		if _, ok := b.Term.(*ir.Ret); ok {
			n++
		}
	}
	return n
}

// retSlot is the name of the pointer parameter a result in memory is
// written through.
const retSlot = "%ret.out"

// cABI reports whether f is called by C's convention: a function with a C
// name, defined here or elsewhere.
func cABI(f *ir.Func) bool { return f != nil && f.Extern != "" }

func (e *emitter) retType(f *ir.Func) string {
	if !cABI(f) && e.retInMemory(f.Rets) {
		return "void"
	}
	return e.retTypeOf(f.Rets)
}

// retTypeOf is the register type of results returned by value.
func (e *emitter) retTypeOf(rets []resolve.Type) string {
	switch len(rets) {
	case 0:
		return "void"
	case 1:
		if isUnit(rets[0]) {
			return "void"
		}
		return e.lty(rets[0])
	}
	return e.lty(&resolve.Tuple{Elems: rets})
}

func (e *emitter) function(f *ir.Func, imported bool) {
	if e.rec != nil {
		e.rec.f, e.rec.b, e.rec.in = f, nil, nil
		defer func() { e.rec.f, e.rec.b, e.rec.in = nil, nil, nil }()
	}
	var wideLatch *ir.Block
	if e.opts.Release && strings.HasPrefix(e.opts.Triple, "x86_64-") && !e.opts.Freestanding && e.dbg == nil && e.rec == nil {
		f, wideLatch = opt.VersionWordSum(f)
	}
	fe := &fnEmit{e: e, f: f, wideLatch: wideLatch, vals: map[*ir.Value]string{}, accs: map[*ir.Value]bool{}, addrs: map[*ir.Value]string{}, strs: map[*ir.Value][]byte{}, tags: map[*ir.Value]int{}, packed: map[*ir.Value]bool{}, labels: map[*ir.Block]string{}, ssa: planSSA(e, f), ssaVal: map[*ir.Local]string{}, ssaStr: map[*ir.Local][]byte{}, ssaTag: map[*ir.Local]int{}}
	for _, b := range f.Blocks {
		fe.labels[b] = fmt.Sprintf("bb%d", b.ID)
	}
	if rt := e.retType(f); e.opts.Release && e.isAggRet(f, rt) && countRets(f) > 1 {
		// Merge multiple aggregate returns through one entry-block slot and a
		// single exit block: LLVM's SROA splits the slot into scalar PHIs so
		// inlining into callers never introduces an unsplit aggregate PHI
		// (which otherwise blocks JumpThreading on Result/Option matches).
		fe.retExit = true
		fmt.Fprintf(&fe.allocas, "  %%ret.slot = alloca %s\n", rt)
	}
	var ps []string
	if !cABI(f) && e.retInMemory(f.Rets) {
		ps = append(ps, fmt.Sprintf("ptr noalias%s %s", e.derefAttr(f.Rets[0]), retSlot)) // where the result is written
	}
	if f.Closure {
		ps = append(ps, "ptr %env") // the captures, stored by MakeClosure
	}
	for i, p := range f.Params {
		if f.Closure && i < f.Captures {
			continue
		}
		ps = append(ps, e.paramDecls(f, p, i)...)
	}
	if f.Library {
		// the span and file of the user-level call that entered the
		// library: every trap inside reports them
		ps = append(ps, "i64 %span.s", "i64 %span.e", "ptr %span.f")
	}
	// locals: allocas for every slot not promoted to SSA; parameters are stored into theirs
	for _, l := range f.Locals {
		if fe.ssa.skipAlloca(l) {
			continue
		}
		switch l.Conv {
		case ast.ConvView, ast.ConvEdit, ast.ConvOut:
			if isParam(f, l) {
				fmt.Fprintf(&fe.allocas, "  %s = alloca %s\n", fe.local(l), e.paramType(l))
				continue
			}
		}
		fmt.Fprintf(&fe.allocas, "  %s = alloca %s\n", fe.local(l), e.mty(l.Type))
	}
	for i, p := range f.Params {
		pt := e.paramType(p)
		captured := f.Closure && i < f.Captures
		if captured {
			// a captured access arrives through the environment
			fmt.Fprintf(&fe.pstores, "  %%p%d.env = getelementptr %s, ptr %%env, i32 0, i32 %d\n  %%p%d = load %s, ptr %%p%d.env\n", i, e.envType(f), i, i, pt, i)
		}
		// The access slot holds a pointer or descriptor even when the
		// pointee has zero size (in particular, an out parameter).
		if p.Conv == ast.ConvOut || p.Conv == ast.ConvView || p.Conv == ast.ConvEdit {
			if !captured && pt == e.seqTy() {
				// a sequence access arrives as two scalars
				fmt.Fprintf(&fe.pstores, "  %%p%d.a = insertvalue %s undef, ptr %%p%d.p, 0\n  %%p%d = insertvalue %s %%p%d.a, %s %%p%d.n, 1\n", i, pt, i, i, pt, i, e.word(), i)
			}
			if fe.ssa.paramAddr[p] == "" {
				fmt.Fprintf(&fe.pstores, "  store %s %%p%d, ptr %s\n", pt, i, fe.local(p))
			}
			continue
		}
		if fe.ssa.paramVal[p] != "" {
			continue
		}
		if pt == "i1" {
			fmt.Fprintf(&fe.pstores, "  %%pz%d = zext i1 %%p%d to i8\n  store i8 %%pz%d, ptr %s\n", i, i, i, fe.local(p))
			continue
		}
		if !cABI(f) && e.isLarge(p.Type) {
			// passed in memory: copied from the caller's storage
			fmt.Fprintf(&fe.pstores, "  call void @%s(ptr %s, ptr %%p%d, %s %d, i1 false)\n", e.transfer("memcpy"), fe.local(p), i, e.word(), e.layout().Of(p.Type).Size)
			continue
		}
		if e.isZeroSize(p.Type) {
			continue
		}
		fmt.Fprintf(&fe.pstores, "  store %s %%p%d, ptr %s\n", pt, i, fe.local(p))
	}
	if e.dbg != nil {
		sub := e.dbg.subprogram(f)
		loc := e.dbg.location(f, nil, f.Pos)
		for _, l := range f.Locals {
			if l.Temp || l.Name == "" || l.Name == "_" || fe.ssa.deadLocal[l] {
				continue
			}
			pIdx := paramIndex(f, l)
			arg := 0
			if pIdx >= 0 && (!f.Closure || pIdx >= f.Captures) {
				if f.Closure {
					arg = pIdx - f.Captures + 1
				} else {
					arg = pIdx + 1
				}
			}
			varID := e.dbg.localVar(f, sub, l, pIdx >= 0, arg)
			e.declare("llvm.dbg.declare", "void (metadata, metadata, metadata)")
			addr := fe.ssa.paramVal[l]
			if addr == "" {
				addr = fe.local(l)
			}
			fmt.Fprintf(&fe.pstores, "  call void @llvm.dbg.declare(metadata ptr %s, metadata !%d, metadata !DIExpression()), !dbg %s\n", addr, varID, loc)
		}
	}
	skip, choices := fe.shareArms()
	for _, b := range f.Blocks {
		if skip[b] {
			continue
		}
		fe.cur = b
		fmt.Fprintf(&fe.body, "%s:\n", fe.labels[b])
		fe.curLabel = fe.labels[b]
		for _, in := range b.Instrs {
			if fe.ssa.discard != nil && fe.ssa.discard[in] {
				continue
			}
			if e.dbg != nil {
				fe.dbgLoc = e.dbg.location(f, b, instrPos(in))
			}
			if e.rec != nil {
				e.rec.f, e.rec.b, e.rec.in = f, b, in
			}
			fe.instr(in)
			if x, ok := in.(*ir.Const); ok {
				if c, shared := choices[x]; shared {
					fe.selectArmConstant(x, c)
				}
			}
		}
		if e.rec != nil {
			e.rec.b, e.rec.in = b, nil
		}
		if e.dbg != nil {
			fe.dbgLoc = e.dbg.location(f, nil, f.Pos)
		}
		fe.term(b.Term)
	}
	if fe.retExit {
		rt := e.retType(f)
		if e.dbg != nil {
			fe.dbgLoc = e.dbg.location(f, nil, f.Pos)
		}
		fmt.Fprintf(&fe.body, "ret.exit:\n")
		fe.emit("%%ret.val = load %s, ptr %%ret.slot", rt)
		fe.emit("ret %s %%ret.val", rt)
	}
	if len(fe.traps) > 0 {
		// one trap landing block per function: every check is a compare
		// and a branch here, and the kind and span it reports arrive by phi,
		// so the checks cost LLVM's inliner one call, not one per check
		// the file too, by phi, only when some check sits in a block the
		// inliner copied from another file; otherwise the function's own,
		// as a constant. The edges' operands are rendered here, after the
		// function's, so that a one-file program interns its file constant
		// at the same point as before and its output is byte-identical
		// (specs/cross-file-inlining/SPEC.md R11).
		file := fe.funcFile()
		var kinds, starts, ends, files []string
		differ := false
		for _, t := range fe.traps {
			op := file
			if !fe.f.Library {
				op = fe.fileOperand(t.file)
			}
			kinds = append(kinds, fmt.Sprintf("[ %d, %%%s ]", t.kind, t.from))
			starts = append(starts, fmt.Sprintf("[ %s, %%%s ]", t.start, t.from))
			ends = append(ends, fmt.Sprintf("[ %s, %%%s ]", t.end, t.from))
			files = append(files, fmt.Sprintf("[ %s, %%%s ]", op, t.from))
			differ = differ || op != file
		}
		fmt.Fprintf(&fe.body, "trap:\n")
		fe.emit("%%trap.kind = phi i32 %s", strings.Join(kinds, ", "))
		fe.emit("%%trap.start = phi i64 %s", strings.Join(starts, ", "))
		fe.emit("%%trap.end = phi i64 %s", strings.Join(ends, ", "))
		if differ {
			fe.emit("%%trap.file = phi ptr %s", strings.Join(files, ", "))
			file = "%trap.file"
		}
		fe.emit("call void @kern_trap(i32 %%trap.kind, i64 %%trap.start, i64 %%trap.end, ptr %s)", file)
		fe.emit("unreachable")
	}
	// the entry block: allocas (a stack-pointer adjustment only), then in
	// freestanding builds the stack-limit check before anything is written
	// into the frame (the limit sits a guard margin above the real bottom,
	// which covers the callee-saved spills LLVM makes at the frame's top;
	// no stack probes are emitted in that mode), then the parameter stores
	entry := fe.allocas.String()
	if e.opts.Wasm {
		entry += e.wasmStackCheck(fe.span(f.Pos)+", ptr "+fe.funcFile(), "frame")
	} else if e.opts.StackCheck {
		entry += fmt.Sprintf("  %%sp = call ptr @llvm.stacksave.p0()\n  %%lim = load ptr, ptr @kern_stack_limit\n  %%ovf = icmp ult ptr %%sp, %%lim\n  br i1 %%ovf, label %%stackovf, label %%frame\nstackovf:\n  call void @kern_trap(i32 %d, %s, ptr %s)\n  unreachable\nframe:\n", trapKind("stack"), fe.span(f.Pos), fe.funcFile())
	}
	entry += fe.pstores.String() + fmt.Sprintf("  br label %%bb%d\n", f.Entry.ID)
	dbgSuffix := ""
	if e.dbg != nil {
		dbgSuffix = " !dbg " + e.dbg.subprogram(f)
	}
	linkage, attrs := "", ""
	switch {
	case imported:
		linkage = "available_externally hidden "
	case e.kept[f] != nil:
		// only its caller, in this unit, names it: private, so that LLVM
		// passes the callback on into it and inlines it as in one unit
		linkage = "internal "
	case e.multiUnit:
		if f.Extern == "" {
			linkage = "hidden "
		}
		if f.Library && ir.ColdLibrary[baseName(f.Name)] {
			attrs = " noinline cold"
		} else if !f.Library && f.Cold && !e.opts.KeepFrames {
			attrs = " noinline cold"
		}
	case f.Library:
		linkage = "internal " // a library instantiation is private to the program: inlined and discarded
		if ir.ColdLibrary[baseName(f.Name)] {
			attrs = " noinline cold" // a growth or allocation path: kept out of the hot operations that call it
		}
	case (e.opts.Wasm || e.mod.Entry != "" || len(e.mod.Tests) > 0) && f.Extern == "":
		// a program's own functions are reached only from the module (the
		// entry through its wrapper, the rest by call or function value), so
		// they are private too, except one exported under a C name: LLVM then
		// inlines a function called from one place whatever its size and
		// discards the copy (docs/reports/gap-diagnosis.md)
		linkage = "internal "
		if f.Cold && !e.opts.KeepFrames {
			// a conditional heap-allocation slow path (opt.coldGrowthFuncs):
			// kept out of its hot caller's stack frame and register budget
			attrs = " noinline cold"
		}
	}
	if e.opts.KeepFrames && !f.Library {
		// a debug build made with --backtrace: every user function keeps
		// its own frame, so the backtrace lists the calls as written
		attrs += " noinline"
	}
	marker := ""
	if !imported {
		marker = fe.marker()
	}
	fmt.Fprintf(&e.sb, "define %s%s %s(%s)%s%s%s%s {\nentry:\n%s%s}\n\n", linkage, e.retType(f), e.symOf(f), strings.Join(ps, ", "), attrs, e.attrRef(), marker, dbgSuffix, entry, fe.body.String())
}

// locMagic opens a function's location marker (specs/native-trap-loc):
// "KERNLOC!" read as a little-endian word.
const locMagic = 0x21434f4c4e52454b

// marker places a hosted function in the kern text section with a prefix
// the runtime's fault handler reads to name the function a native `stack`
// trap, or a fault in safe code, happened in: the magic word, then the
// index of the function's location (its declaration's span and file) in
// the table the entry hands the runtime, or -1 for a library function,
// whose location is its caller's. A table of function addresses would be
// a use of each function and keep LLVM from discarding a function it
// inlined into its one caller, and a pointer in the prefix is a text
// relocation, which macOS refuses; an index is neither. A freestanding
// build checks the stack limit in every prologue instead, with the
// function's location, so it carries no marker.
func (fe *fnEmit) marker() string {
	e := fe.e
	if e.opts.Wasm || e.opts.Freestanding {
		return ""
	}
	if e.multiUnit {
		if fe.f.Library {
			return e.markerFor(-1)
		}
		return e.markerFor(e.globalFnLoc[fe.f.Name])
	}
	idx := int64(-1)
	if !fe.f.Library {
		idx = int64(len(e.fnLocs))
		e.fnLocIdx[fe.f.Name] = idx
		// the declaration's span and file, and the function's qualified
		// name for the backtrace (specs/runtime RE2)
		e.fnLocs = append(e.fnLocs, fmt.Sprintf("{ i64, i64, ptr, ptr } { i64 %d, i64 %d, ptr %s, ptr %s }", fe.f.Pos.Start, fe.f.Pos.End, fe.fileOperand(fe.f.File), e.nameSym(fe.f.Name)))
	}
	return e.markerFor(idx)
}

// entryMarker is the marker of the thunk that calls the entry function:
// a table entry of its own with main's span, file and name. The two
// entries share the name's constant, which is how the backtrace tells the
// thunk's frame behind main's from a second activation of main.
func (e *emitter) entryMarker(entry string) string {
	idx, ok := e.fnLocIdx[entry]
	if e.opts.Freestanding || !ok {
		return ""
	}
	e.fnLocs = append(e.fnLocs, e.fnLocs[idx])
	return e.markerFor(int64(len(e.fnLocs) - 1))
}

func (e *emitter) markerFor(idx int64) string {
	return fmt.Sprintf(" section \"%s\" prefix { i64, i64 } { i64 %d, i64 %d }", kernTextSection(e.opts.Triple), uint64(locMagic), idx)
}

// abiSymbol is the runtime's ABI symbol (kern_rt.h KERN_RT_ABI_SYMBOL,
// specs/runtime RA4): every program references it, so a program and a
// runtime of different ABI versions do not link.
const abiSymbol = "kern_rt_abi_3"

// startCall declares the startup entries and returns the call that
// initializes the runtime, passing the ABI symbol's address.
func (e *emitter) startCall() string {
	e.declare("kern_start", "void (ptr)")
	e.declare("kern_run_main", "i32 (ptr)")
	if !e.abiDeclared {
		e.abiDeclared = true
		fmt.Fprintf(&e.decls, "@%s = external constant i32\n", abiSymbol)
	}
	stack := ""
	if e.opts.Backtrace && !e.opts.Freestanding {
		e.declare("kern_set_backtrace", "void (i32)")
		stack = "  call void @kern_set_backtrace(i32 1)\n"
	}
	if e.opts.StackBytes > 0 && !e.opts.Freestanding {
		// the build's stack size, before the runtime reads its configuration
		e.declare("kern_set_stack_bytes", "void (i64)")
		stack += fmt.Sprintf("  call void @kern_set_stack_bytes(i64 %d)\n", e.opts.StackBytes)
	}
	return stack + fmt.Sprintf("  call void @kern_start(ptr @%s)\n", abiSymbol)
}

// fnLocTable emits the table of function locations the markers index and
// the call that hands it to the runtime, for the entry wrapper.
func (e *emitter) fnLocTable() string {
	if e.opts.Freestanding {
		return ""
	}
	e.declare("kern_set_fn_locs", "void (ptr, i64)")
	fmt.Fprintf(&e.tail, "@kern.fn_locs = private constant [%d x { i64, i64, ptr, ptr }] [%s]\n", len(e.fnLocs), strings.Join(e.fnLocs, ", "))
	return fmt.Sprintf("  call void @kern_set_fn_locs(ptr @kern.fn_locs, i64 %d)\n", len(e.fnLocs))
}

// nameSym is a constant holding a function's qualified name.
func (e *emitter) nameSym(name string) string {
	sym := fmt.Sprintf("@kern.fn.%d", len(e.fnLocs))
	fmt.Fprintf(&e.tail, "%s = private constant [%d x i8] c\"%s\\00\"\n", sym, len(name)+1, llvmString(name))
	return sym
}

// llvmString escapes s for an LLVM c"..." constant.
func llvmString(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c >= 0x7f || c == '"' || c == '\\' {
			fmt.Fprintf(&b, "\\%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// lineTables emits the program's line tables and returns the call that
// hands them to the runtime, for the entry code (specs/runtime RE1): one
// record per source file, { name, line starts, count, length }, where the
// name is the constant every trap site in the file passes.
func (e *emitter) lineTables() string {
	if len(e.mod.Files) == 0 {
		return ""
	}
	var recs []string
	for i, f := range e.mod.Files {
		starts := make([]string, len(f.LineStarts))
		for k, s := range f.LineStarts {
			starts[k] = fmt.Sprintf("i32 %d", s)
		}
		fmt.Fprintf(&e.tail, "@kern.lines.%d = private constant [%d x i32] [%s]\n", i, len(starts), strings.Join(starts, ", "))
		recs = append(recs, fmt.Sprintf("{ ptr, ptr, i64, i64 } { ptr %s, ptr @kern.lines.%d, i64 %d, i64 %d }", e.fileSym(f.Name), i, len(starts), f.Size))
	}
	e.declare("kern_set_lines", "void (ptr, i64)")
	fmt.Fprintf(&e.tail, "@kern.files = private constant [%d x { ptr, ptr, i64, i64 }] [%s]\n", len(recs), strings.Join(recs, ", "))
	return fmt.Sprintf("  call void @kern_set_lines(ptr @kern.files, i64 %d)\n", len(recs))
}

// kernTextSection is the section every hosted kern function is placed in,
// whose bounds the runtime reads from the linker's symbols for it.
func kernTextSection(triple string) string {
	if strings.Contains(triple, "apple") || strings.Contains(triple, "darwin") || strings.Contains(triple, "macos") {
		return "__TEXT,__kern_text,regular,pure_instructions"
	}
	return "kern_text"
}

func paramIndex(f *ir.Func, l *ir.Local) int {
	if l.ID >= 0 && l.ID < len(f.Params) && f.Params[l.ID] == l {
		return l.ID
	}
	for i, p := range f.Params {
		if p == l {
			return i
		}
	}
	return -1
}

func isParam(f *ir.Func, l *ir.Local) bool {
	return paramIndex(f, l) >= 0
}

// libraryThunk emits, once, a wrapper with the plain signature of a library
// function (no span parameters) so that it can be taken as a function value;
// traps inside report an empty span and the program's file.
func (e *emitter) libraryThunk(f *ir.Func) string {
	name := f.Name + ".fnptr"
	sym := fnSym(name)
	if e.glue[name] {
		return sym
	}
	e.glue[name] = true
	var ps, args []string
	if e.retInMemory(f.Rets) {
		retDecl := fmt.Sprintf("ptr noalias%s %s", e.derefAttr(f.Rets[0]), retSlot)
		ps = append(ps, retDecl)
		args = append(args, retDecl)
	}
	for i, p := range f.Params {
		decls := e.paramDecls(f, p, i)
		ps = append(ps, decls...)
		args = append(args, decls...)
	}
	args = append(args, "i64 0", "i64 0", "ptr null")
	ret := e.retType(f)
	var b strings.Builder
	fmt.Fprintf(&b, "define internal %s %s(%s)%s {\n%s", ret, sym, strings.Join(ps, ", "), e.attrRef(), e.glueEntry())
	if ret == "void" {
		fmt.Fprintf(&b, "  call void %s(%s)\n  ret void\n}\n", fnSym(f.Name), strings.Join(args, ", "))
	} else {
		fmt.Fprintf(&b, "  %%r = call %s %s(%s)\n  ret %s %%r\n}\n", ret, fnSym(f.Name), strings.Join(args, ", "), ret)
	}
	e.glueBody.WriteString(b.String())
	return sym
}

// externThunk is the value a function with a C name has as a kern function
// value: the function itself, or, when a large aggregate crosses its
// signature, a wrapper (emitted once) that takes it by kern's convention
// and calls the function by C's, so that a call through the value is the
// same whatever it holds.
func (e *emitter) externThunk(f *ir.Func) string {
	inMemory := e.retInMemory(f.Rets)
	for _, p := range f.Params {
		inMemory = inMemory || e.isLarge(p.Type)
	}
	if !inMemory {
		return "@" + bareName(f.Name)
	}
	name := f.Name + ".fnptr"
	sym := fnSym(name)
	if e.glue[name] {
		return sym
	}
	e.glue[name] = true
	var ps, args []string
	var b strings.Builder
	if e.retInMemory(f.Rets) {
		ps = append(ps, fmt.Sprintf("ptr noalias%s %s", e.derefAttr(f.Rets[0]), retSlot))
	}
	for i, p := range f.Params {
		t := e.lty(p.Type)
		if e.isLarge(p.Type) {
			ps = append(ps, fmt.Sprintf("ptr noalias readonly%s %%p%d", e.derefAttr(p.Type), i))
			fmt.Fprintf(&b, "  %%a%d = load %s, ptr %%p%d\n", i, t, i)
			args = append(args, fmt.Sprintf("%s %%a%d", t, i))
			continue
		}
		if t == "i1" {
			args = append(args, fmt.Sprintf("i1 zeroext %%p%d", i))
		} else {
			args = append(args, fmt.Sprintf("%s %%p%d", t, i))
		}
		ps = append(ps, fmt.Sprintf("%s %%p%d", t, i))
	}
	callee, cret := "@"+bareName(f.Name), e.retTypeOf(f.Rets)
	head := fmt.Sprintf("define internal %s %s(%s)%s {\n%s", e.retTypeOf(e.nonMemory(f.Rets)), sym, strings.Join(ps, ", "), e.attrRef(), e.glueEntry())
	switch {
	case e.retInMemory(f.Rets):
		fmt.Fprintf(&b, "  %%r = call %s %s(%s)\n  store %s %%r, ptr %s\n  ret void\n}\n", cret, callee, strings.Join(args, ", "), cret, retSlot)
	case cret == "void":
		fmt.Fprintf(&b, "  call void %s(%s)\n  ret void\n}\n", callee, strings.Join(args, ", "))
	default:
		fmt.Fprintf(&b, "  %%r = call %s %s(%s)\n  ret %s %%r\n}\n", cret, callee, strings.Join(args, ", "), cret)
	}
	e.glueBody.WriteString(head + b.String())
	return sym
}

// nonMemory is rets, or nothing when they are returned in memory.
func (e *emitter) nonMemory(rets []resolve.Type) []resolve.Type {
	if e.retInMemory(rets) {
		return nil
	}
	return rets
}

// baseName strips the specialization suffix: "Vec.grow[T=u64]" -> "Vec.grow".
func baseName(name string) string {
	if i := strings.Index(name, "["); i >= 0 {
		return name[:i]
	}
	return name
}
