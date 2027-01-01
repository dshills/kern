package llvm

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// ---- places ----

// pl is a computed place: a pointer with the pointee's static type, or a
// sequence {ptr, len} with its element type.
type pl struct {
	ptr    string // register holding ptr, or the {ptr, usize} aggregate when seq
	ty     resolve.Type
	seq    bool
	elem   resolve.Type
	direct bool // the place is an access-typed local itself: a load yields the access
	align  int  // 1 inside a packed struct (unaligned access), else 0
}

func (fe *fnEmit) place(p ir.Place) pl {
	var cur pl
	if p.Local != nil {
		l := p.Local
		if (l.Conv == ast.ConvView || l.Conv == ast.ConvEdit || l.Conv == ast.ConvOut) && isParam(fe.f, l) {
			r := fe.ssa.paramAddr[l]
			if r == "" {
				r = fe.next("t")
				pt := fe.e.paramType(l)
				fe.emit("%s = load %s, ptr %s", r, pt, fe.local(l))
			}
			if l.Conv == ast.ConvOut {
				cur = pl{ptr: r, ty: l.Type}
			} else {
				cur = accessPlace(r, l.Type)
			}
		} else if _, isAcc := l.Type.(*resolve.Access); isAcc {
			// a local of access type holds the access itself
			r := fe.next("t")
			fe.emit("%s = load %s, ptr %s", r, fe.e.lty(l.Type), fe.local(l))
			cur = accessPlace(r, l.Type)
			cur.direct = len(p.Path) == 0
		} else {
			cur = pl{ptr: fe.local(l), ty: l.Type}
		}
	} else if p.Global != nil {
		cur = pl{ptr: globalSym(p.Global), ty: p.Global.Type}
	} else {
		cur = accessPlace(fe.v(p.Access), p.Access.Type)
		if fe.packed[p.Access] {
			cur.align = 1
		}
	}
	for _, el := range p.Path {
		cur = fe.step(cur, el)
	}
	return cur
}

// step derives a sub-place; the alignment override of a packed access is
// kept through every path element.
func (fe *fnEmit) step(cur pl, el ir.PathElem) pl {
	next := fe.step1(cur, el)
	if cur.align != 0 && next.align == 0 {
		next.align = cur.align
	}
	return next
}

// LLVM's inbounds GEP treats its scaled offset as signed. A valid wasm32
// sequence can cross the signed 2 GiB boundary, so retain the bounds
// checks but do not promise LLVM that the scaled offset fits in an i32.
func (e *emitter) indexedGEP() string {
	if e.layout().PtrSize() == 4 {
		return "getelementptr"
	}
	return "getelementptr inbounds"
}

func (fe *fnEmit) step1(cur pl, el ir.PathElem) pl {
	switch el.Kind {
	case ir.PathField:
		n, ok := cur.ty.(*resolve.Named)
		if !ok {
			fe.fail("field of %s", cur.ty)
			return cur
		}
		_, ft := resolve.FieldType(n, el.Name)
		r := fe.next("t")
		fe.emit("%s = getelementptr inbounds %s, ptr %s, i32 0, i32 %d", r, fe.e.namedType(n), cur.ptr, el.Field)
		al := cur.align
		if n.Decl.Packed {
			al = 1
		}
		return pl{ptr: r, ty: ft, align: al}
	case ir.PathVariant:
		n, ok := cur.ty.(*resolve.Named)
		if !ok {
			fe.fail("variant of %s", cur.ty)
			return cur
		}
		vd := n.Decl.Variants[el.Tag]
		offs := fe.e.layout().VariantLayout(n, vd)
		fts := resolve.VariantFieldTypes(n, vd)
		r := fe.next("t")
		fe.emit("%s = %s i8, ptr %s, %s %d", r, fe.e.indexedGEP(), cur.ptr, fe.e.word(), offs[el.Field])
		return pl{ptr: r, ty: fts[el.Field]}
	case ir.PathIndex:
		idx := fe.v(el.Index)
		if cur.seq {
			base := fe.next("t")
			fe.emit("%s = extractvalue %s %s, 0", base, fe.e.seqTy(), cur.ptr)
			r := fe.next("t")
			fe.emit("%s = %s %s, ptr %s, %s %s", r, fe.e.indexedGEP(), fe.e.mty(cur.elem), base, fe.e.word(), idx)
			return pl{ptr: r, ty: cur.elem}
		}
		arr, ok := cur.ty.(*resolve.Array)
		if !ok {
			fe.fail("index of %s", cur.ty)
			return cur
		}
		r := fe.next("t")
		fe.emit("%s = %s %s, ptr %s, %s 0, %s %s", r, fe.e.indexedGEP(), fe.e.lty(arr), cur.ptr, fe.e.word(), fe.e.word(), idx)
		return pl{ptr: r, ty: arr.Elem}
	case ir.PathSlice:
		lo, hi := fe.v(el.Lo), fe.v(el.Hi)
		var base string
		var elem resolve.Type
		if cur.seq {
			b := fe.next("t")
			fe.emit("%s = extractvalue %s %s, 0", b, fe.e.seqTy(), cur.ptr)
			base, elem = b, cur.elem
		} else {
			arr, ok := cur.ty.(*resolve.Array)
			if !ok {
				fe.fail("slice of %s", cur.ty)
				return cur
			}
			base, elem = cur.ptr, arr.Elem
		}
		p := fe.next("t")
		fe.emit("%s = %s %s, ptr %s, %s %s", p, fe.e.indexedGEP(), fe.e.mty(elem), base, fe.e.word(), lo)
		ln := fe.next("t")
		fe.emit("%s = sub %s %s, %s", ln, fe.e.word(), hi, lo)
		s1 := fe.next("t")
		fe.emit("%s = insertvalue %s undef, ptr %s, 0", s1, fe.e.seqTy(), p)
		s2 := fe.next("t")
		fe.emit("%s = insertvalue %s %s, %s %s, 1", s2, fe.e.seqTy(), s1, fe.e.word(), ln)
		return pl{ptr: s2, seq: true, elem: elem, ty: &resolve.Slice{Elem: elem}}
	}
	return cur
}

// loadVal loads a value into dst from ptr, bypassing memory for zero-sized
// types so LLVM never emits a 0-byte load.
func (fe *fnEmit) loadVal(dst *ir.Value, ptr string) {
	if fe.e.isZeroSize(dst.Type) {
		fe.vals[dst] = "zeroinitializer"
		return
	}
	fe.loadFrom(fe.v(dst), dst.Type, ptr)
}

// loadFrom loads a value of type t from a pointer (bool: i8 -> i1).
func (fe *fnEmit) loadFrom(dst string, t resolve.Type, ptr string) {
	if resolve.IsBool(t) {
		r := fe.next("t")
		fe.emit("%s = load i8, ptr %s%s", r, ptr, fe.alignSuffix())
		fe.emit("%s = trunc i8 %s to i1", dst, r)
		return
	}
	fe.emit("%s = load %s, ptr %s%s", dst, fe.e.lty(t), ptr, fe.alignSuffix())
}

// alignSuffix renders the alignment override of the current access.
func (fe *fnEmit) alignSuffix() string {
	if fe.align > 0 {
		return fmt.Sprintf(", align %d", fe.align)
	}
	return ""
}

// storeTo stores a value of type t to a pointer (bool: i1 -> i8).
func (fe *fnEmit) storeTo(t resolve.Type, val, ptr string) {
	if resolve.IsBool(t) {
		r := fe.next("t")
		fe.emit("%s = zext i1 %s to i8", r, val)
		fe.emit("store i8 %s, ptr %s", r, ptr)
		return
	}
	if fe.e.isZeroSize(t) {
		return
	}
	fe.emit("store %s %s, ptr %s%s", fe.e.lty(t), val, ptr, fe.alignSuffix())
}

// ---- instructions ----

// check emits `br i1 cond, trap, cont`: the trap block is the function's
// shared landing block, which reports kind and the span by phi.
func (fe *fnEmit) check(cond string, kind string, pos ast.Pos) {
	fe.tmp++
	c := fmt.Sprintf("ok%d", fe.tmp)
	fe.emit("br i1 %s, label %%trap, label %%%s", cond, c)
	start, end := fe.spanParts(pos)
	fe.traps = append(fe.traps, trapEdge{from: fe.curLabel, kind: trapKind(kind), start: start, end: end, file: fe.blockFile()})
	fmt.Fprintf(&fe.body, "%s:\n", c)
	fe.curLabel = c
}

var trapKinds = []string{"bounds", "overflow", "div_zero", "shift", "conversion", "generation", "vacant", "identity", "disjoint", "oom", "stack", "explicit", "unreachable"}

func trapKind(k string) int {
	for i, n := range trapKinds {
		if n == k {
			return i
		}
	}
	return len(trapKinds) - 1
}

func (e *emitter) intBits(t resolve.Type) (int, bool) {
	p, ok := t.(*resolve.Prim)
	if !ok {
		return 0, false
	}
	switch p.Name {
	case "i8", "u8":
		return 8, p.Name[0] == 'i'
	case "i16", "u16":
		return 16, p.Name[0] == 'i'
	case "i32", "u32":
		return 32, p.Name[0] == 'i'
	case "isize", "usize":
		return 8 * e.layout().PtrSize(), p.Name[0] == 'i'
	case "i64", "u64":
		return 64, p.Name[0] == 'i'
	}
	return 0, false
}

func (fe *fnEmit) loadParam(l *ir.Local, dst *ir.Value) bool {
	reg := fe.ssa.paramVal[l]
	if reg == "" {
		return false
	}
	if l.Conv == ast.ConvOwn && fe.e.isLarge(l.Type) {
		fe.addrs[dst] = reg
	} else {
		fe.vals[dst] = reg
	}
	return true
}

func (fe *fnEmit) instr(in ir.Instr) {
	e := fe.e
	switch i := in.(type) {
	case *ir.Const:
		fe.constant(i)
	case *ir.Load:
		if i.Place.Local != nil && len(i.Place.Path) == 0 {
			l := i.Place.Local
			if fe.loadParam(l, i.Dst) {
				return
			}
			if fe.ssa.localPromoted[l] {
				fe.vals[i.Dst] = fe.ssaVal[l]
				if bs, ok := fe.ssaStr[l]; ok {
					fe.strs[i.Dst] = bs
				}
				if tag, ok := fe.ssaTag[l]; ok {
					fe.tags[i.Dst] = tag
				}
				return
			}
		}
		p := fe.place(i.Place)
		if p.seq || p.direct {
			fe.vals[i.Dst] = p.ptr
			return
		}
		if fe.e.isLarge(i.Dst.Type) {
			fe.loadLarge(i.Dst, p.ptr)
			return
		}
		fe.align = p.align
		fe.loadVal(i.Dst, p.ptr)
		fe.align = 0
	case *ir.Store:
		if i.Place.Local != nil && len(i.Place.Path) == 0 && fe.ssa.localPromoted[i.Place.Local] {
			l := i.Place.Local
			fe.ssaVal[l] = fe.v(i.Src)
			if bs, ok := fe.strs[i.Src]; ok {
				fe.ssaStr[l] = bs
			} else {
				delete(fe.ssaStr, l)
			}
			if tag, ok := fe.tags[i.Src]; ok {
				fe.ssaTag[l] = tag
			} else {
				delete(fe.ssaTag, l)
			}
			return
		}
		p := fe.place(i.Place)
		fe.align = p.align
		fe.storeValue(i.Src, p.ptr)
		fe.align = 0
	case *ir.Move:
		if i.Src.Local != nil && len(i.Src.Path) == 0 {
			l := i.Src.Local
			if fe.loadParam(l, i.Dst) {
				return
			}
			if fe.ssa.localPromoted[l] {
				fe.vals[i.Dst] = fe.ssaVal[l]
				if bs, ok := fe.ssaStr[l]; ok {
					fe.strs[i.Dst] = bs
				}
				if tag, ok := fe.ssaTag[l]; ok {
					fe.tags[i.Dst] = tag
				}
				return
			}
		}
		p := fe.place(i.Src)
		if fe.e.isLarge(i.Dst.Type) {
			fe.loadLarge(i.Dst, p.ptr)
			return
		}
		fe.align = p.align
		fe.loadVal(i.Dst, p.ptr)
		fe.align = 0
	case *ir.Drop:
		if g := e.glueFor(i.Type); g != "null" {
			p := fe.place(i.Place)
			fe.emit("call void %s(ptr %s)", g, p.ptr)
		}
	case *ir.AccessBegin:
		fe.accs[i.Dst] = true
		p := fe.place(i.Place)
		if p.align == 1 {
			fe.packed[i.Dst] = true
		}
		if seq, _ := accessInfo(i.Dst.Type); seq && !p.seq {
			// an array place coerced to a sequence access
			arr, ok := p.ty.(*resolve.Array)
			if !ok {
				fe.fail("sequence access of %s", p.ty)
				return
			}
			s1 := fe.next("t")
			fe.emit("%s = insertvalue %s undef, ptr %s, 0", s1, fe.e.seqTy(), p.ptr)
			fe.emit("%s = insertvalue %s %s, %s %d, 1", fe.v(i.Dst), fe.e.seqTy(), s1, fe.e.word(), arr.Len)
			return
		}
		fe.vals[i.Dst] = p.ptr
	case *ir.AccessEnd:
		if i.Release != "" {
			fe.release(i)
		}
	case *ir.Call:
		fe.call(i)
	case *ir.Binary:
		fe.binary(i)
	case *ir.Unary:
		t := e.lty(i.X.Type)
		if i.Op == "!" {
			fe.emit("%s = xor i1 %s, true", fe.v(i.Dst), fe.v(i.X))
		} else if intr, ok := bitCountIntrinsics[i.Op]; ok {
			// ctz/clz of zero is the width (is_zero_poison false); the result is u32
			bits := fe.e.layout().Of(i.X.Type).Size * 8
			r := fe.next("t")
			if i.Op == "popcount" {
				fe.e.declare(intr+"."+t, t+" ("+t+")")
				fe.emit("%s = call %s @%s.%s(%s %s)", r, t, intr, t, t, fe.v(i.X))
			} else {
				fe.e.declare(intr+"."+t, t+" ("+t+", i1)")
				fe.emit("%s = call %s @%s.%s(%s %s, i1 false)", r, t, intr, t, t, fe.v(i.X))
			}
			switch {
			case bits < 32:
				fe.emit("%s = zext %s %s to i32", fe.v(i.Dst), t, r)
			case bits > 32:
				fe.emit("%s = trunc %s %s to i32", fe.v(i.Dst), t, r)
			default:
				fe.vals[i.Dst] = r
			}
		} else if i.Op == "sqrt" {
			intr := "llvm.sqrt." + fltName(t)
			fe.e.declare(intr, t+" ("+t+")")
			fe.emit("%s = call %s @%s(%s %s)", fe.v(i.Dst), t, intr, t, fe.v(i.X))
		} else if resolve.IsFloat(i.X.Type) {
			fe.emit("%s = fneg %s %s", fe.v(i.Dst), t, fe.v(i.X))
		} else {
			fe.emit("%s = sub %s 0, %s", fe.v(i.Dst), t, fe.v(i.X))
		}
	case *ir.Conv:
		fe.conv(i)
	case *ir.CheckOverflow:
		if e.opts.ElideChecks {
			return
		}
		fe.checkOverflow(i)
	case *ir.CheckBounds:
		if e.opts.ElideChecks || i.Prov.Label == "proven" {
			// a proven check (spec §7 invariant 3): the lowering recorded
			// the fact that makes it redundant; the interpreter still
			// executes it, which the differential harness relies on
			return
		}
		if i.Index != nil {
			// Fold only a successful comparison between literal usize
			// operands. Keep failing and dynamic checks on the usual
			// trap path, including their source positions.
			index, length := fe.v(i.Index), fe.v(i.Len)
			if literalLess(index, length) {
				return
			}
			c := fe.next("t")
			fe.emit("%s = icmp uge %s %s, %s", c, fe.e.word(), index, length)
			fe.check(c, "bounds", i.Pos)
			return
		}
		c1 := fe.next("t")
		fe.emit("%s = icmp ugt %s %s, %s", c1, fe.e.word(), fe.v(i.Lo), fe.v(i.Hi))
		c2 := fe.next("t")
		fe.emit("%s = icmp ugt %s %s, %s", c2, fe.e.word(), fe.v(i.Hi), fe.v(i.Len))
		c := fe.next("t")
		fe.emit("%s = or i1 %s, %s", c, c1, c2)
		fe.check(c, "bounds", i.Pos)
	case *ir.CheckConv:
		if e.opts.ElideChecks {
			return
		}
		fe.checkConv(i)
	case *ir.Len:
		p := fe.place(i.Place)
		if p.seq {
			fe.emit("%s = extractvalue %s %s, 1", fe.v(i.Dst), fe.e.seqTy(), p.ptr)
			return
		}
		if arr, ok := p.ty.(*resolve.Array); ok {
			fe.vals[i.Dst] = fmt.Sprintf("%d", arr.Len)
			return
		}
		fe.fail("len of %s", p.ty)
	case *ir.MakeStruct:
		n := i.Dst.Type.(*resolve.Named)
		ty := e.namedType(n)
		if fe.e.isLarge(i.Dst.Type) {
			tmp := fe.alloca(ty)
			for k, f := range i.Fields {
				p := fe.next("t")
				fe.emit("%s = getelementptr inbounds %s, ptr %s, i32 0, i32 %d", p, ty, tmp, k)
				if n.Decl.Packed {
					fe.align = 1
				}
				fe.storeValue(f, p)
				fe.align = 0
			}
			fe.addrs[i.Dst] = tmp
			return
		}
		cur := "zeroinitializer"
		args := typeArgs(n)
		for k, f := range i.Fields {
			ft := resolve.Subst(n.Decl.Fields[k].Type, args)
			val := fe.v(f)
			if resolve.IsBool(ft) {
				z := fe.next("t")
				fe.emit("%s = zext i1 %s to i8", z, val)
				val = z
			}
			r := fe.next("t")
			fe.emit("%s = insertvalue %s %s, %s %s, %d", r, ty, cur, e.mty(ft), val, k)
			cur = r
		}
		fe.vals[i.Dst] = cur
	case *ir.MakeUnion:
		fe.makeUnion(i)
	case *ir.MakeArray:
		arr := i.Dst.Type.(*resolve.Array)
		ty := e.lty(arr)
		if fe.repeatArray(i, arr, ty) {
			return
		}
		if fe.e.isLarge(i.Dst.Type) {
			tmp := fe.alloca(ty)
			for k, el := range i.Elems {
				p := fe.next("t")
				fe.emit("%s = %s %s, ptr %s, %s 0, %s %d", p, fe.e.indexedGEP(), ty, tmp, fe.e.word(), fe.e.word(), k)
				fe.storeValue(el, p)
			}
			fe.addrs[i.Dst] = tmp
			return
		}
		cur := "zeroinitializer"
		for k, el := range i.Elems {
			val := fe.v(el)
			if resolve.IsBool(arr.Elem) {
				z := fe.next("t")
				fe.emit("%s = zext i1 %s to i8", z, val)
				val = z
			}
			r := fe.next("t")
			fe.emit("%s = insertvalue %s %s, %s %s, %d", r, ty, cur, e.mty(arr.Elem), val, k)
			cur = r
		}
		fe.vals[i.Dst] = cur
	case *ir.Zero:
		if resolve.IsBool(i.Dst.Type) {
			fe.vals[i.Dst] = "false"
		} else if resolve.IsFloat(i.Dst.Type) {
			fe.vals[i.Dst] = "0.0"
		} else if b, ok := fe.e.intBits(i.Dst.Type); ok && b > 0 {
			fe.vals[i.Dst] = "0"
		} else {
			fe.vals[i.Dst] = "zeroinitializer"
		}
	case *ir.Tag:
		p := fe.place(i.Place)
		n := p.ty.(*resolve.Named)
		li := fe.e.layout().Of(n)
		tagTy := "i8"
		if li.TagSize == 2 {
			tagTy = "i16"
		}
		r := fe.next("t")
		align := ""
		if p.align == 1 {
			align = ", align 1"
		}
		fe.emit("%s = load %s, ptr %s%s", r, tagTy, p.ptr, align)
		fe.emit("%s = zext %s %s to i32", fe.v(i.Dst), tagTy, r)
	case *ir.MakeClosure:
		// the environment is a frame slot holding the captured accesses;
		// the value pairs the closure function with it
		cf := e.mod.Func(i.Name)
		if cf == nil {
			fe.fail("unknown closure %s", i.Name)
			return
		}
		e.declareCrossFunc(cf)
		envTy := e.envType(cf)
		env := fe.next("env")
		fmt.Fprintf(&fe.allocas, "  %s = alloca %s\n", env, envTy)
		for k, c := range i.Captures {
			g := fe.next("t")
			fe.emit("%s = getelementptr %s, ptr %s, i32 0, i32 %d", g, envTy, env, k)
			fe.emit("store %s %s, ptr %s", e.paramType(cf.Params[k]), fe.v(c), g)
		}
		a := fe.next("t")
		fe.emit("%s = insertvalue { ptr, ptr } undef, ptr %s, 0", a, fnSym(i.Name))
		fe.emit("%s = insertvalue { ptr, ptr } %s, ptr %s, 1", fe.v(i.Dst), a, env)
	case *ir.FuncRef:
		f := e.mod.Func(i.Name)
		e.declareCrossFunc(f)
		if f != nil && f.Extern != "" {
			fe.vals[i.Dst] = e.externThunk(f)
		} else if f != nil && f.Library {
			fe.vals[i.Dst] = e.libraryThunk(f)
		} else {
			fe.vals[i.Dst] = fnSym(i.Name)
		}
	case *ir.Trap:
		fe.emit("call void @kern_trap(i32 %d, %s)", trapKind(i.Kind), fe.spanFile(i.Pos))
	case *ir.Copy:
		if a, ok := fe.addrs[i.Src]; ok {
			fe.loadLarge(i.Dst, a)
			return
		}
		fe.vals[i.Dst] = fe.v(i.Src)
	case *ir.UnsafeBegin, *ir.UnsafeEnd, *ir.Init:
	default:
		fe.fail("unsupported instruction %T", in)
	}
}

func literalLess(index, length string) bool {
	if strings.HasPrefix(index, "%") || strings.HasPrefix(length, "%") {
		return false
	}
	i, err := strconv.ParseUint(index, 10, 64)
	n, lenErr := strconv.ParseUint(length, 10, 64)
	return err == nil && lenErr == nil && i < n
}

func (fe *fnEmit) constant(c *ir.Const) {
	switch {
	case c.Unit:
		fe.vals[c.Dst] = "zeroinitializer"
	case c.Bytes != nil:
		e := fe.e
		name := fmt.Sprintf("@.str%d", len(e.strs))
		var sb strings.Builder
		for _, b := range c.Bytes {
			if b >= 0x20 && b < 0x7f && b != '"' && b != '\\' {
				sb.WriteByte(b)
			} else {
				fmt.Fprintf(&sb, "\\%02X", b)
			}
		}
		e.strs = append(e.strs, fmt.Sprintf("%s = private unnamed_addr constant [%d x i8] c\"%s\"\n", name, len(c.Bytes), sb.String()))
		s1 := fe.next("t")
		fe.emit("%s = insertvalue %s undef, ptr %s, 0", s1, fe.e.seqTy(), name)
		fe.emit("%s = insertvalue %s %s, %s %d, 1", fe.v(c.Dst), fe.e.seqTy(), s1, fe.e.word(), len(c.Bytes))
		fe.strs[c.Dst] = c.Bytes
	case resolve.IsBool(c.Dst.Type):
		if c.Bool {
			fe.vals[c.Dst] = "true"
		} else {
			fe.vals[c.Dst] = "false"
		}
	case resolve.IsFloat(c.Dst.Type):
		fe.vals[c.Dst] = fconst(c.Dst.Type, c.Float)
	default:
		v := c.Int
		if c.Neg {
			v = -v
		}
		bits, _ := fe.e.intBits(c.Dst.Type)
		if bits > 0 && bits < 64 {
			v &= 1<<uint(bits) - 1
		}
		if c.Neg {
			fe.vals[c.Dst] = fmt.Sprintf("%d", int64(v))
		} else {
			fe.vals[c.Dst] = fmt.Sprintf("%d", v)
		}
	}
}

func (fe *fnEmit) makeUnion(i *ir.MakeUnion) {
	n := i.Dst.Type.(*resolve.Named)
	if len(i.Fields) == 0 {
		fe.tags[i.Dst] = i.Tag // a constant an atomic operation may take as its ordering
	}
	ty := fe.e.namedType(n)
	li := fe.e.layout().Of(n)
	tmp := fe.alloca(ty)
	if fe.e.isLarge(i.Dst.Type) {
		fe.zeroTo(tmp, li.Size)
	} else {
		fe.emit("store %s zeroinitializer, ptr %s", ty, tmp)
	}
	tagTy := "i8"
	if li.TagSize == 2 {
		tagTy = "i16"
	}
	fe.emit("store %s %d, ptr %s", tagTy, i.Tag, tmp)
	vd := n.Decl.Variants[i.Tag]
	offs := fe.e.layout().VariantLayout(n, vd)
	for k, f := range i.Fields {
		p := fe.next("t")
		fe.emit("%s = getelementptr i8, ptr %s, %s %d", p, tmp, fe.e.word(), offs[k])
		fe.storeValue(f, p)
	}
	if fe.e.isLarge(i.Dst.Type) {
		fe.addrs[i.Dst] = tmp
		return
	}
	fe.emit("%s = load %s, ptr %s", fe.v(i.Dst), ty, tmp)
}

var intOps = map[string]string{"+": "add", "-": "sub", "*": "mul", "&": "and", "|": "or", "^": "xor", "<<": "shl"}
var cmpOps = map[string]string{"==": "eq", "!=": "ne", "<": "lt", "<=": "le", ">": "gt", ">=": "ge"}
var fops = map[string]string{"+": "fadd", "-": "fsub", "*": "fmul", "/": "fdiv", "%": "frem"}
var fcmps = map[string]string{"==": "oeq", "!=": "une", "<": "olt", "<=": "ole", ">": "ogt", ">=": "oge"}

func (fe *fnEmit) binary(i *ir.Binary) {
	t := i.L.Type
	lt := fe.e.lty(t)
	l, r := fe.v(i.L), fe.v(i.R)
	dst := fe.v(i.Dst)
	if resolve.IsBool(t) {
		switch i.Op {
		case "&&":
			fe.emit("%s = and i1 %s, %s", dst, l, r)
		case "||":
			fe.emit("%s = or i1 %s, %s", dst, l, r)
		case "==":
			fe.emit("%s = icmp eq i1 %s, %s", dst, l, r)
		case "!=":
			fe.emit("%s = icmp ne i1 %s, %s", dst, l, r)
		}
		return
	}
	if resolve.IsFloat(t) {
		if op, ok := fops[i.Op]; ok {
			fe.emit("%s = %s %s %s, %s", dst, op, lt, l, r)
			return
		}
		fe.emit("%s = fcmp %s %s %s, %s", dst, fcmps[i.Op], lt, l, r)
		return
	}
	if _, raw := t.(*resolve.RawPtr); raw && (i.Op == "==" || i.Op == "!=") {
		// A raw pointer has scalar identity. Aggregate equality glue would
		// see no fields and incorrectly report every pair as equal.
		fe.emit("%s = icmp %s ptr %s, %s", dst, cmpOps[i.Op], l, r)
		return
	}
	bits, signed := fe.e.intBits(t)
	if bits == 0 {
		// aggregate equality: structural, through the type's equality glue
		if i.Op == "==" || i.Op == "!=" {
			a := fe.spill(i.L)
			b := fe.spill(i.R)
			c := fe.next("t")
			fe.emit("%s = call i1 %s(ptr %s, ptr %s)", c, fe.e.eqFor(t), a, b)
			if i.Op == "==" {
				fe.vals[i.Dst] = c
			} else {
				fe.emit("%s = xor i1 %s, true", dst, c)
			}
			return
		}
		fe.fail("binary %s on %s", i.Op, t)
		return
	}
	if op, ok := cmpOps[i.Op]; ok {
		if op != "eq" && op != "ne" {
			if signed {
				op = "s" + op
			} else {
				op = "u" + op
			}
		}
		fe.emit("%s = icmp %s %s %s, %s", dst, op, lt, l, r)
		return
	}
	switch i.Op {
	case "/":
		if signed {
			fe.emit("%s = sdiv %s %s, %s", dst, lt, l, r)
		} else {
			fe.emit("%s = udiv %s %s, %s", dst, lt, l, r)
		}
	case "%":
		if signed {
			fe.emit("%s = srem %s %s, %s", dst, lt, l, r)
		} else {
			fe.emit("%s = urem %s %s, %s", dst, lt, l, r)
		}
	case ">>":
		c := fe.shiftCount(i.R, lt, bits, i.Mode)
		if signed {
			fe.emit("%s = ashr %s %s, %s", dst, lt, l, c)
		} else {
			fe.emit("%s = lshr %s %s, %s", dst, lt, l, c)
		}
	case "<<":
		c := fe.shiftCount(i.R, lt, bits, i.Mode)
		fe.emit("%s = shl %s %s, %s", dst, lt, l, c)
	default:
		fe.emit("%s = %s %s %s, %s", dst, intOps[i.Op], lt, l, r)
	}
}

// bitCountIntrinsics maps the bit-count unary operations to LLVM intrinsics.
var bitCountIntrinsics = map[string]string{"ctz": "llvm.cttz", "clz": "llvm.ctlz", "popcount": "llvm.ctpop"}

// shiftCount converts a u32 shift count to the operand width (wrapping
// shifts mask it to width-1).
func (fe *fnEmit) shiftCount(r *ir.Value, lt string, bits int, mode string) string {
	c := fe.v(r)
	cur := "i32"
	if mode == "wrapping" {
		m := fe.next("t")
		fe.emit("%s = and i32 %s, %d", m, c, bits-1)
		c = m
	}
	if lt == cur {
		return c
	}
	out := fe.next("t")
	if bits < 32 {
		fe.emit("%s = trunc i32 %s to %s", out, c, lt)
	} else {
		fe.emit("%s = zext i32 %s to %s", out, c, lt)
	}
	return out
}

func (fe *fnEmit) checkOverflow(i *ir.CheckOverflow) {
	t := i.L.Type
	bits, signed := fe.e.intBits(t)
	if bits == 0 {
		return
	}
	lt := fe.e.lty(t)
	l, r := fe.v(i.L), fe.v(i.R)
	switch i.Op {
	case "+", "-", "*":
		name := map[string]string{"+": "add", "-": "sub", "*": "mul"}[i.Op]
		pre := "u"
		if signed {
			pre = "s"
		}
		intr := fmt.Sprintf("llvm.%s%s.with.overflow.%s", pre, name, lt)
		fe.e.declare(intr, fmt.Sprintf("{ %s, i1 } (%s, %s)", lt, lt, lt))
		res := fe.next("t")
		fe.emit("%s = call { %s, i1 } @%s(%s %s, %s %s)", res, lt, intr, lt, l, lt, r)
		ov := fe.next("t")
		fe.emit("%s = extractvalue { %s, i1 } %s, 1", ov, lt, res)
		fe.check(ov, "overflow", i.Pos)
	case "/", "%":
		z := fe.next("t")
		fe.emit("%s = icmp eq %s %s, 0", z, lt, r)
		fe.check(z, "div_zero", i.Pos)
		if signed {
			minv := fmt.Sprintf("%d", -(int64(1) << uint(bits-1)))
			a := fe.next("t")
			fe.emit("%s = icmp eq %s %s, %s", a, lt, l, minv)
			b := fe.next("t")
			fe.emit("%s = icmp eq %s %s, -1", b, lt, r)
			c := fe.next("t")
			fe.emit("%s = and i1 %s, %s", c, a, b)
			fe.check(c, "overflow", i.Pos)
		}
	case "<<", ">>":
		big := fe.next("t")
		fe.emit("%s = icmp uge i32 %s, %d", big, r, bits)
		fe.check(big, "shift", i.Pos)
		if i.Op == "<<" {
			c := fe.shiftCount(i.R, lt, bits, "")
			s := fe.next("t")
			fe.emit("%s = shl %s %s, %s", s, lt, l, c)
			// a set bit of the representation shifted out traps (spec §4.1),
			// for signed values too: the bits come back logically, so
			// -1 << 1 traps where an arithmetic shift back would pass it
			back := fe.next("t")
			fe.emit("%s = lshr %s %s, %s", back, lt, s, c)
			ne := fe.next("t")
			fe.emit("%s = icmp ne %s %s, %s", ne, lt, back, l)
			fe.check(ne, "overflow", i.Pos)
		}
	}
}

func (fe *fnEmit) checkConv(i *ir.CheckConv) {
	src := i.X.Type
	to := &resolve.Prim{Name: i.To}
	x := fe.v(i.X)
	if resolve.IsFloat(src) {
		if resolve.IsFloat(to) {
			return
		}
		st := fe.e.lty(src)
		nan := fe.next("t")
		fe.emit("%s = fcmp uno %s %s, %s", nan, st, x, x)
		fe.check(nan, "conversion", i.Pos)
		tb, tsigned := fe.e.intBits(to)
		var lo, hi float64
		if tsigned {
			lo, hi = -ldexp(tb-1), ldexp(tb-1)
		} else {
			lo, hi = 0, ldexp(tb)
		}
		tr := fe.next("t")
		fe.e.declare("llvm.trunc."+fltName(st), st+" ("+st+")")
		fe.emit("%s = call %s @llvm.trunc.%s(%s %s)", tr, st, fltName(st), st, x)
		c1 := fe.next("t")
		fe.emit("%s = fcmp olt %s %s, %s", c1, st, tr, fconst(src, lo))
		c2 := fe.next("t")
		fe.emit("%s = fcmp oge %s %s, %s", c2, st, tr, fconst(src, hi))
		c := fe.next("t")
		fe.emit("%s = or i1 %s, %s", c, c1, c2)
		fe.check(c, "conversion", i.Pos)
		return
	}
	sb, ssigned := fe.e.intBits(src)
	if resolve.IsFloat(to) || sb == 0 {
		return
	}
	tb, tsigned := fe.e.intBits(to)
	// widen the source to i64 (sign- or zero-extended) and compare against the target range
	w := x
	if sb < 64 {
		w = fe.next("t")
		if ssigned {
			fe.emit("%s = sext %s %s to i64", w, fe.e.lty(src), x)
		} else {
			fe.emit("%s = zext %s %s to i64", w, fe.e.lty(src), x)
		}
	}
	var conds []string
	if tsigned {
		lo := -(int64(1) << uint(tb-1))
		hi := int64(math.MaxInt64)
		if tb < 64 {
			hi = (int64(1) << uint(tb-1)) - 1
		}
		switch {
		case ssigned && tb < 64:
			c1 := fe.next("t")
			fe.emit("%s = icmp slt i64 %s, %d", c1, w, lo)
			c2 := fe.next("t")
			fe.emit("%s = icmp sgt i64 %s, %d", c2, w, hi)
			conds = append(conds, c1, c2)
		case !ssigned:
			// an unsigned source must not exceed the signed maximum (also for i64)
			c2 := fe.next("t")
			fe.emit("%s = icmp ugt i64 %s, %d", c2, w, hi)
			conds = append(conds, c2)
		}
	} else {
		if ssigned {
			c1 := fe.next("t")
			fe.emit("%s = icmp slt i64 %s, 0", c1, w)
			conds = append(conds, c1)
		}
		if tb < 64 {
			hi := (int64(1) << uint(tb)) - 1
			c2 := fe.next("t")
			fe.emit("%s = icmp ugt i64 %s, %d", c2, w, hi)
			conds = append(conds, c2)
		}
	}
	if len(conds) == 0 {
		return
	}
	c := conds[0]
	for _, more := range conds[1:] {
		n := fe.next("t")
		fe.emit("%s = or i1 %s, %s", n, c, more)
		c = n
	}
	fe.check(c, "conversion", i.Pos)
}

// fconst renders a floating-point constant exactly: LLVM hexadecimal
// constants carry the IEEE bits (a float constant is the double that holds
// its exact value).
func fconst(t resolve.Type, v float64) string {
	if p, ok := t.(*resolve.Prim); ok && p.Name == "f32" {
		v = float64(float32(v))
	}
	return fmt.Sprintf("0x%016X", math.Float64bits(v))
}

func ldexp(e int) float64 {
	v := 1.0
	for k := 0; k < e; k++ {
		v *= 2
	}
	return v
}

func fltName(lt string) string {
	if lt == "float" {
		return "f32"
	}
	return "f64"
}

func (fe *fnEmit) conv(i *ir.Conv) {
	src := i.X.Type
	to := &resolve.Prim{Name: i.To}
	st, tt := fe.e.lty(src), fe.e.lty(to)
	x := fe.v(i.X)
	dst := fe.v(i.Dst)
	switch {
	case resolve.IsFloat(src) && resolve.IsFloat(to):
		if st == tt {
			fe.vals[i.Dst] = x
		} else if tt == "double" {
			fe.emit("%s = fpext float %s to double", dst, x)
		} else {
			fe.emit("%s = fptrunc double %s to float", dst, x)
		}
	case resolve.IsFloat(src):
		_, tsigned := fe.e.intBits(to)
		if i.Saturate {
			fe.e.declare(fmt.Sprintf("llvm.fpto%si.sat.%s.%s", map[bool]string{true: "s", false: "u"}[tsigned], tt, fltName(st)), tt+" ("+st+")")
			fe.emit("%s = call %s @llvm.fpto%si.sat.%s.%s(%s %s)", dst, tt, map[bool]string{true: "s", false: "u"}[tsigned], tt, fltName(st), st, x)
			return
		}
		if tsigned {
			fe.emit("%s = fptosi %s %s to %s", dst, st, x, tt)
		} else {
			fe.emit("%s = fptoui %s %s to %s", dst, st, x, tt)
		}
	case resolve.IsFloat(to):
		_, ssigned := fe.e.intBits(src)
		if ssigned {
			fe.emit("%s = sitofp %s %s to %s", dst, st, x, tt)
		} else {
			fe.emit("%s = uitofp %s %s to %s", dst, st, x, tt)
		}
	default:
		sb, ssigned := fe.e.intBits(src)
		tb, _ := fe.e.intBits(to)
		switch {
		case sb == tb:
			fe.vals[i.Dst] = x
		case sb > tb:
			fe.emit("%s = trunc %s %s to %s", dst, st, x, tt)
		case ssigned:
			fe.emit("%s = sext %s %s to %s", dst, st, x, tt)
		default:
			fe.emit("%s = zext %s %s to %s", dst, st, x, tt)
		}
	}
}

// ---- terminators ----

func (fe *fnEmit) term(t ir.Term) {
	switch x := t.(type) {
	case *ir.Br:
		if fe.cur == fe.wideLatch {
			fe.emit("br label %%%s, !llvm.loop !%d", fe.labels[x.Target], fe.e.reductionHint())
		} else {
			fe.emit("br label %%%s", fe.labels[x.Target])
		}
	case *ir.CondBr:
		fe.emit("br i1 %s, label %%%s, label %%%s", fe.v(x.Cond), fe.labels[x.Then], fe.labels[x.Else])
	case *ir.Switch:
		keys := make([]int, 0, len(x.Cases))
		for k := range x.Cases {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("i32 %d, label %%%s", k, fe.labels[x.Cases[k]]))
		}
		fe.emit("switch i32 %s, label %%%s [ %s ]", fe.v(x.Tag), fe.labels[x.Default], strings.Join(parts, " "))
	case *ir.Ret:
		if !cABI(fe.f) && fe.e.retInMemory(fe.f.Rets) && len(x.Vals) == 1 {
			fe.storeValue(x.Vals[0], retSlot)
			fe.emit("ret void")
			return
		}
		rt := fe.e.retType(fe.f)
		if rt == "void" {
			fe.emit("ret void")
			return
		}
		if len(x.Vals) == 1 {
			v := fe.v(x.Vals[0])
			if fe.retExit {
				fe.emit("store %s %s, ptr %%ret.slot", rt, v)
				fe.emit("br label %%ret.exit")
				return
			}
			fe.emit("ret %s %s", rt, v)
			return
		}
		cur := "undef"
		for k, val := range x.Vals {
			r := fe.next("t")
			fe.emit("%s = insertvalue %s %s, %s %s, %d", r, rt, cur, fe.e.lty(val.Type), fe.v(val), k)
			cur = r
		}
		if fe.retExit {
			fe.emit("store %s %s, ptr %%ret.slot", rt, cur)
			fe.emit("br label %%ret.exit")
			return
		}
		fe.emit("ret %s %s", rt, cur)
	case *ir.Unreachable:
		fe.emit("unreachable")
	}
}
