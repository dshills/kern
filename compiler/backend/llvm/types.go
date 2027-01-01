// Package llvm emits textual LLVM IR for the semantic IR (PLAN.md 2.1). The
// output is compiled and linked with the hosted C runtime by clang.
package llvm

import (
	"fmt"
	"strings"

	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/layout"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/target"
)

// emitter holds module-level state.
type emitter struct {
	mod      *ir.Module
	opts     Options
	sb       strings.Builder   // function bodies
	decls    strings.Builder   // type and global declarations
	types    map[string]bool   // emitted named types
	strs     []string          // string literal globals
	files    map[string]string // file-name constants for trap records, by file
	locs     map[string]string // location records of runtime entry points, by span and file operand
	fnLocs   []string          // the location records of the user functions, indexed by their markers
	fnLocIdx map[string]int64  // each user function's index in fnLocs
	tail     strings.Builder   // globals rendered after the functions (the location table)
	glue     map[string]bool   // emitted drop glue
	eqs      map[string]bool   // emitted equality glue
	glueBody strings.Builder
	runtime  map[string]bool // declared runtime functions
	// abiDeclared: the ABI symbol's declaration has been written
	abiDeclared bool
	errs        []error
	thunks      int
	loopIDs     int                   // distinct LLVM loop metadata nodes in this codegen unit
	dbg         *debugInfo            // DWARF metadata, nil without debug info
	rec         *recording            // runtime-entry requests, nil unless Options.Record
	multiUnit   bool                  // true in EmitUnits (parallel codegen units)
	unitFuncs   map[*ir.Func]bool     // functions defined or already declared in this unit
	globalFnLoc map[string]int64      // pre-assigned global fnLoc indices in multiUnit mode
	kept        map[*ir.Func]*ir.Func // callback functions in the unit of their only caller
}

// word is the integer type for addresses, offsets and lengths. Keep fixed
// i64 fields (in particular source spans) independent of the target width.
func (e *emitter) word() string {
	if e.layout().PtrSize() == 4 {
		return "i32"
	}
	return "i64"
}

func (e *emitter) seqTy() string {
	if e.layout().PtrSize() == 4 {
		return "{ ptr, i32 }"
	}
	return "{ ptr, i64 }"
}

func (e *emitter) layout() layout.Context { return layout.ForTarget(e.opts.Triple) }

// lty maps a type to its LLVM type in registers (bool is i1).
func (e *emitter) lty(t resolve.Type) string {
	switch x := t.(type) {
	case *resolve.Prim:
		switch x.Name {
		case "bool":
			return "i1"
		case "f32":
			return "float"
		case "f64":
			return "double"
		case "i8", "u8":
			return "i8"
		case "i16", "u16":
			return "i16"
		case "isize", "usize":
			return e.word()
		case "i32", "u32":
			return "i32"
		}
		return "i64"
	case *resolve.Unit:
		return "{}"
	case *resolve.Func:
		if x.Closure {
			return "{ ptr, ptr }" // the function and its environment
		}
		return "ptr"
	case *resolve.RawPtr:
		return "ptr"
	case *resolve.Access:
		if seq, _ := accessInfo(x); seq {
			return e.seqTy()
		}
		return "ptr"
	case *resolve.Slice:
		return e.seqTy()
	case *resolve.Array:
		e.sizeCheck(t)
		return fmt.Sprintf("[%d x %s]", x.Len, e.mty(x.Elem))
	case *resolve.Named:
		e.sizeCheck(t)
		return e.namedType(x)
	case *resolve.Tuple:
		parts := make([]string, len(x.Elems))
		for i, el := range x.Elems {
			parts[i] = e.lty(el)
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case *resolve.Bad:
		return "{}"
	}
	return "{}"
}

// sizeCheck reports a type whose layout saturated at the target limit.
func (e *emitter) sizeCheck(t resolve.Type) {
	if e.layout().Of(t).Size >= e.layout().MaxSize() {
		e.errs = append(e.errs, fmt.Errorf("type %s is too large for the target", t))
	}
}

// mty maps a type to its LLVM type in memory (bool is i8).
func (e *emitter) mty(t resolve.Type) string {
	if resolve.IsBool(t) {
		return "i8"
	}
	return e.lty(t)
}

// namedType returns the LLVM identified struct for a named type, emitting
// its definition once. The runtime-provided library objects are opaque pointers.
func (e *emitter) namedType(n *resolve.Named) string {
	if layout.Opaque(n) {
		return "ptr"
	}
	name := "%" + quote("T."+n.String())
	if e.types[name] {
		return name
	}
	e.types[name] = true
	args := typeArgs(n)
	switch n.Decl.Kind {
	case resolve.KindStruct:
		var fields []string
		for _, f := range n.Decl.Fields {
			fields = append(fields, e.mty(resolve.Subst(f.Type, args)))
		}
		if len(fields) == 0 {
			fmt.Fprintf(&e.decls, "%s = type {}\n", name)
		} else if n.Decl.Packed {
			fmt.Fprintf(&e.decls, "%s = type <{ %s }>\n", name, strings.Join(fields, ", "))
		} else {
			fmt.Fprintf(&e.decls, "%s = type { %s }\n", name, strings.Join(fields, ", "))
		}
	case resolve.KindUnion:
		// the whole union as words of its alignment: the tag and every
		// payload field are read and written through byte offsets, so the
		// shape only matters for the aggregate value passed and stored as a
		// whole, which this keeps to one store per word (a tag field followed
		// by a byte array of padding became a store per byte)
		li := e.layout().Of(n)
		unit := li.Align * 8
		if li.Align > 8 {
			unit = 64
		}
		fmt.Fprintf(&e.decls, "%s = type { [%d x i%d] }\n", name, li.Size/(unit/8), unit)
	}
	return name
}

func typeArgs(n *resolve.Named) map[string]resolve.Type {
	m := map[string]resolve.Type{}
	for i, tp := range n.Decl.TypeParams {
		if i < len(n.Args) {
			m[tp.Name] = n.Args[i]
		}
	}
	return m
}

// quote renders an identifier usable after @ or % in textual LLVM IR.
func quote(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `\22`) + `"`
}

func fnSym(name string) string { return "@" + quote(name) }

// needsDrop reports whether destroying a value of type t does anything.
func needsDrop(t resolve.Type) bool {
	return resolve.NeedsDrop(t)
}

func isUnit(t resolve.Type) bool {
	_, ok := t.(*resolve.Unit)
	return ok
}

// isZeroSize reports whether t occupies zero bytes in memory (unit, empty
// structs, zero-length arrays, or aggregates of zero-sized fields). Emitting
// an LLVM load or store of a 0-byte type triggers an AddressSanitizer bug at
// -O0 (checking address - 1), so zero-sized reads yield zeroinitializer and
// writes are no-ops.
func (e *emitter) isZeroSize(t resolve.Type) bool {
	return isUnit(t) || e.layout().Of(t).Size == 0
}

// Glue bodies are emitted once. The diagnostic belongs to every use,
// including a later request for glue first emitted in a different function.
type glueRecord struct {
	children   []*glueRecord
	symbols    []string
	destructor *ir.Func
}

func (r *recording) enterGlue(name string) func() {
	node := r.glue[name]
	if node == nil {
		node = &glueRecord{}
		r.glue[name] = node
	}
	parent := r.current
	if parent != nil {
		parent.children = append(parent.children, node)
	}
	r.current = node
	return func() {
		r.current = parent
		if parent != nil || r.in == nil {
			return
		}
		// Walk only after the outer body is complete. Recursive types may
		// refer back to a parent whose remaining fields were still pending.
		seen := make(map[*glueRecord]bool)
		work := []*glueRecord{node}
		for len(work) > 0 {
			g := work[0]
			work = work[1:]
			if seen[g] {
				continue
			}
			seen[g] = true
			for _, sym := range g.symbols {
				r.refs = append(r.refs, RuntimeRef{Symbol: sym, Func: r.f, Block: r.b, Instr: r.in})
			}
			if g.destructor != nil {
				r.destructors[r.in] = append(r.destructors[r.in], g.destructor)
			}
			work = append(work, g.children...)
		}
	}
}

// glueFor returns the symbol of the drop glue function `void(ptr)` for t,
// emitting it once, or "null" when t needs no destruction.
func (e *emitter) glueFor(t resolve.Type) string {
	if !needsDrop(t) {
		return "null"
	}
	name := "drop." + t.String()
	sym := fnSym(name)
	if e.rec != nil && e.rec.glue != nil {
		defer e.rec.enterGlue(name)()
	}
	if e.glue[name] {
		return sym
	}
	e.glue[name] = true
	var b strings.Builder
	fmt.Fprintf(&b, "define internal void %s(ptr %%p)%s {\n%s", sym, e.attrRef(), e.glueEntry())
	switch x := t.(type) {
	case *resolve.Array:
		eg := e.glueFor(x.Elem)
		if eg != "null" {
			// elements in reverse order
			fmt.Fprintf(&b, "  br label %%loop\nloop:\n  %%i = phi %s [ %d, %%entry ], [ %%next, %%body ]\n  %%done = icmp eq %[1]s %%i, 0\n  br i1 %%done, label %%exit, label %%body\nbody:\n  %%next = sub %[1]s %%i, 1\n  %%ep = getelementptr %[3]s, ptr %%p, %[1]s %%next\n  call void %[4]s(ptr %%ep)\n  br label %%loop\nexit:\n", e.word(), x.Len, e.mty(x.Elem), eg)
		}
	case *resolve.Named:
		e.namedGlue(&b, x)
	case *resolve.Tuple:
		// elements in reverse order
		for i := len(x.Elems) - 1; i >= 0; i-- {
			if eg := e.glueFor(x.Elems[i]); eg != "null" {
				fmt.Fprintf(&b, "  %%e%d = getelementptr %s, ptr %%p, i32 0, i32 %d\n  call void %s(ptr %%e%d)\n", i, e.lty(x), i, eg, i)
			}
		}
	}
	b.WriteString("  ret void\n}\n")
	e.glueBody.WriteString(b.String())
	return sym
}

// namedGlue emits the body of a named type's glue: the kern destructor
// (the type's own or a prelude container's), then fields in reverse
// declaration order; the opaque library objects call the runtime with their
// element glue.
func (e *emitter) namedGlue(b *strings.Builder, n *resolve.Named) {
	args := typeArgs(n)
	elem := func(i int) resolve.Type {
		if i < len(n.Args) {
			return n.Args[i]
		}
		return &resolve.Unit{}
	}
	if layout.Opaque(n) {
		eg := e.glueFor(elem(0))
		switch n.Decl.Name {
		case "Shared":
			e.declare("kern_shared_drop", "void (ptr, ptr)")
			fmt.Fprintf(b, "  %%h = load ptr, ptr %%p\n  call void @kern_shared_drop(ptr %%h, ptr %s)\n", eg)
		case "Mutex":
			e.declare("kern_mutex_drop", "void (ptr, ptr)")
			fmt.Fprintf(b, "  %%h = load ptr, ptr %%p\n  call void @kern_mutex_drop(ptr %%h, ptr %s)\n", eg)
		case "Condvar":
			e.declare("kern_condvar_drop", "void (ptr)")
			fmt.Fprintf(b, "  %%h = load ptr, ptr %%p\n  call void @kern_condvar_drop(ptr %%h)\n")
		case "Scope":
			e.declare("kern_scope_drop", "void (ptr)")
			fmt.Fprintf(b, "  %%h = load ptr, ptr %%p\n  call void @kern_scope_drop(ptr %%h)\n")
		case "Thread":
			// the result's destructor: a detached thread destroys its own
			// result when its function returns (Rule 5.5.2)
			e.declare("kern_thread_drop", "void (ptr, ptr)")
			fmt.Fprintf(b, "  %%h = load ptr, ptr %%p\n  call void @kern_thread_drop(ptr %%h, ptr %s)\n", eg)
		case "Join":
			e.declare("kern_join_drop", "void (ptr, ptr)")
			fmt.Fprintf(b, "  %%h = load ptr, ptr %%p\n  call void @kern_join_drop(ptr %%h, ptr %s)\n", eg)
		}
		return
	}
	ty := e.namedType(n)
	if df := e.mod.Func(n.String() + ".destructor"); df != nil && !df.Intrinsic {
		if e.rec != nil && e.rec.current != nil && df.Library {
			e.rec.current.destructor = df
		}
		e.declareCrossFunc(df)
		// a kern destructor: the type's own, or a prelude container's (a
		// library function, with no call site to report: an empty span)
		span := ""
		if df.Library {
			span = ", i64 0, i64 0, ptr null"
		}
		fmt.Fprintf(b, "  call void %s(ptr %%p%s)\n", fnSym(n.String()+".destructor"), span)
	}
	switch n.Decl.Kind {
	case resolve.KindStruct:
		for i := len(n.Decl.Fields) - 1; i >= 0; i-- {
			ft := resolve.Subst(n.Decl.Fields[i].Type, args)
			if g := e.glueFor(ft); g != "null" {
				fmt.Fprintf(b, "  %%f%d = getelementptr %s, ptr %%p, i32 0, i32 %d\n  call void %s(ptr %%f%d)\n", i, ty, i, g, i)
			}
		}
	case resolve.KindUnion:
		li := e.layout().Of(n)
		tagTy := "i8"
		if li.TagSize == 2 {
			tagTy = "i16"
		}
		fmt.Fprintf(b, "  %%tag = load %s, ptr %%p\n  %%t32 = zext %s %%tag to i32\n  switch i32 %%t32, label %%done [", tagTy, tagTy)
		for _, v := range n.Decl.Variants {
			fmt.Fprintf(b, " i32 %d, label %%v%d", v.Index, v.Index)
		}
		b.WriteString(" ]\n")
		for _, v := range n.Decl.Variants {
			fmt.Fprintf(b, "v%d:\n", v.Index)
			offs := e.layout().VariantLayout(n, v)
			for i := len(v.Fields) - 1; i >= 0; i-- {
				ft := resolve.Subst(v.Fields[i].Type, args)
				if g := e.glueFor(ft); g != "null" {
					fmt.Fprintf(b, "  %%v%d.f%d = getelementptr i8, ptr %%p, %s %d\n  call void %s(ptr %%v%d.f%d)\n", v.Index, i, e.word(), offs[i], g, v.Index, i)
				}
			}
			b.WriteString("  br label %done\n")
		}
		b.WriteString("done:\n")
	}
}

// declare records an external runtime function declaration.
func (e *emitter) declare(name, sig string) {
	// Bare-metal checks inventory just the kern_ runtime API. Wasm
	// has no console, so include unprefixed output calls as well.
	if e.rec != nil && (strings.HasPrefix(name, "kern_") || target.IsWasm(e.opts.Triple) && isRuntimeEntry(name)) {
		r := e.rec
		if r.current != nil {
			r.current.symbols = append(r.current.symbols, name)
		} else {
			r.refs = append(r.refs, RuntimeRef{Symbol: name, Func: r.f, Block: r.b, Instr: r.in})
		}
	}
	key := name
	if e.runtime[key] {
		return
	}
	e.runtime[key] = true
	if isRuntimeEntry(name) {
		sig = abiSig(sig, e.opts.Triple)
	}
	// sig is "ret (params)"
	i := strings.Index(sig, " (")
	ret, params := sig[:i], sig[i+2:len(sig)-1]
	fmt.Fprintf(&e.decls, "declare %s @%s(%s)\n", ret, name, params)
}

// IsRuntimeSymbol identifies names reserved for compiler-provided runtime calls.
func IsRuntimeSymbol(name string) bool { return isRuntimeEntry(name) }

// isRuntimeEntry reports whether name is an entry of the kern runtimes
// (runtime/hosted/src/kern_rt.h), as opposed to an LLVM intrinsic or a C
// library function.
func isRuntimeEntry(name string) bool {
	switch name {
	case "print_u64", "print_i64", "print_bool", "print_str", "eprint_str", "println":
		return true
	}
	return strings.HasPrefix(name, "kern_")
}

// smallInt reports whether t is an integer type narrower than 32 bits.
func smallInt(t string) bool { return t == "i1" || t == "i8" || t == "i16" }

// smallIntExt is the extension attribute a C function's unsigned small
// integer parameters and results carry on the target, "" when the calling
// convention leaves the extension to the callee. x86-64 (System V) and
// Apple's arm64 convention have the caller extend, and clang marks such
// values zeroext there; the standard AArch64 convention (Linux, bare
// metal) does not, and clang writes no attribute.
func smallIntExt(triple string) string {
	arm := strings.HasPrefix(triple, "aarch64") || strings.HasPrefix(triple, "arm64")
	apple := strings.Contains(triple, "apple") || strings.Contains(triple, "darwin") || strings.Contains(triple, "macos")
	if arm && !apple {
		return ""
	}
	return "zeroext"
}

// abiSig gives a runtime entry's signature the extension attributes the C
// side has on the target (specs/runtime RA3). Every runtime entry takes
// and returns its small integers unsigned (uint8_t, uint16_t); a caller
// that passed them unextended where the convention has the caller extend
// would leave the callee reading the register's upper bits.
// TestRuntimeABI checks the result against clang's own definitions.
func abiSig(sig, triple string) string {
	ext := smallIntExt(triple)
	if ext == "" {
		return sig
	}
	i := strings.Index(sig, " (")
	ret, params := sig[:i], sig[i+2:len(sig)-1]
	if smallInt(ret) {
		ret = ext + " " + ret
	}
	if params == "" {
		return ret + " ()"
	}
	ps := strings.Split(params, ", ")
	for k, p := range ps {
		if smallInt(p) {
			ps[k] = p + " " + ext
		}
	}
	return ret + " (" + strings.Join(ps, ", ") + ")"
}

// abiArgs is abiSig for a call's argument list ("i8 %x, ptr %p").
func abiArgs(args, triple string) string {
	ext := smallIntExt(triple)
	if ext == "" || args == "" || strings.ContainsAny(args, "{(") {
		return args // no runtime entry takes an aggregate; left alone if one ever does
	}
	as := strings.Split(args, ", ")
	for k, a := range as {
		if t, rest, ok := strings.Cut(a, " "); ok && smallInt(t) && !strings.HasPrefix(rest, ext+" ") {
			as[k] = t + " " + ext + " " + rest
		}
	}
	return strings.Join(as, ", ")
}
