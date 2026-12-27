package llvm

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/layout"
	"github.com/dshills/kern/compiler/resolve"
)

// debugInfo accumulates DWARF metadata: one compile unit, one DIFile per
// source file, one DISubprogram per function, DIType/DILocalVariable nodes
// for parameters and locals, and a DILocation per distinct (function, line,
// column) an instruction carries (PLAN.md Phase 5).
type debugInfo struct {
	sources  map[string][]byte
	lines    map[string][]int // newline offsets per file, for binary search
	files    map[string]int   // file name -> metadata id
	subs     map[string]int   // function name -> DISubprogram id
	lexical  map[string]int   // "sub:file" -> DILexicalBlockFile id, for blocks copied from another file
	locs     map[string]int   // "scope:line:col" -> DILocation id
	types    map[string]int   // canonical type key -> DIType metadata id
	nodes    []string         // metadata nodes in id order
	cuID     int
	typeID   int
	voidPtr  int // cached !DIDerivedType for opaque/recursive pointers
	inStruct int // nesting depth inside composite types, to break RawPtr cycles
}

func newDebugInfo(sources map[string][]byte) *debugInfo {
	d := &debugInfo{
		sources: sources,
		lines:   map[string][]int{},
		files:   map[string]int{},
		subs:    map[string]int{},
		lexical: map[string]int{},
		locs:    map[string]int{},
		types:   map[string]int{},
		voidPtr: -1,
	}
	d.cuID = d.add("") // filled once the main file is known
	d.typeID = d.add("!DISubroutineType(types: !{null})")
	return d
}

func (d *debugInfo) add(node string) int {
	d.nodes = append(d.nodes, node)
	return len(d.nodes) - 1
}

func (d *debugInfo) file(name string) int {
	if id, ok := d.files[name]; ok {
		return id
	}
	dir, base := ".", name
	if i := strings.LastIndex(name, "/"); i >= 0 {
		dir, base = name[:i], name[i+1:]
	}
	id := d.add(fmt.Sprintf("!DIFile(filename: \"%s\", directory: \"%s\")", mdEscape(base), mdEscape(dir)))
	d.files[name] = id
	if d.nodes[d.cuID] == "" {
		d.nodes[d.cuID] = fmt.Sprintf("distinct !DICompileUnit(language: DW_LANG_C, file: !%d, producer: \"kern\", isOptimized: false, runtimeVersion: 0, emissionKind: FullDebug)", id)
	}
	return id
}

// lineCol maps a byte offset of a file to 1-based line and column, with
// the file's newline offsets computed once and searched by bisection.
func (d *debugInfo) lineCol(file string, off int) (int, int) {
	src := d.sources[file]
	if off > len(src) {
		off = len(src)
	}
	if off < 0 {
		off = 0
	}
	nl, ok := d.lines[file]
	if !ok {
		for i, c := range src {
			if c == '\n' {
				nl = append(nl, i)
			}
		}
		d.lines[file] = nl
	}
	// the number of newlines before off
	n := sort.SearchInts(nl, off)
	lineStart := 0
	if n > 0 {
		lineStart = nl[n-1] + 1
	}
	return n + 1, off - lineStart + 1
}

// mdEscape renders a string for an LLVM metadata string field: quotes,
// backslashes and control bytes as \XX.
func mdEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c < 0x7f && c != '"' && c != '\\' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "\\%02X", c)
		}
	}
	return b.String()
}

// subprogram returns the metadata reference of a function's DISubprogram.
func (d *debugInfo) subprogram(f *ir.Func) string {
	if id, ok := d.subs[f.Name]; ok {
		return fmt.Sprintf("!%d", id)
	}
	fid := d.file(f.File)
	line, _ := d.lineCol(f.File, f.Pos.Start)
	id := d.add(fmt.Sprintf("distinct !DISubprogram(name: \"%s\", linkageName: \"%s\", scope: !%d, file: !%d, line: %d, type: !%d, scopeLine: %d, spFlags: DISPFlagDefinition, unit: !%d)", mdEscape(bareName(f.Name)), mdEscape(f.Name), fid, fid, line, d.typeID, line, d.cuID))
	d.subs[f.Name] = id
	return fmt.Sprintf("!%d", id)
}

// localVar creates a !DILocalVariable for a parameter (arg > 0) or local
// variable (arg == 0) of f.
func (d *debugInfo) localVar(f *ir.Func, sub string, l *ir.Local, isParam bool, arg int) int {
	fid := d.file(f.File)
	line, _ := d.lineCol(f.File, f.Pos.Start)
	tid := d.diLocalType(l, isParam)
	if arg > 0 {
		return d.add(fmt.Sprintf("!DILocalVariable(name: \"%s\", arg: %d, scope: %s, file: !%d, line: %d, type: !%d)", mdEscape(l.Name), arg, sub, fid, line, tid))
	}
	return d.add(fmt.Sprintf("!DILocalVariable(name: \"%s\", scope: %s, file: !%d, line: %d, type: !%d)", mdEscape(l.Name), sub, fid, line, tid))
}

// diLocalType returns the DWARF type id matching the storage held in local
// slot %l<id> (access/out parameters store pointers or slice headers).
func (d *debugInfo) diLocalType(l *ir.Local, isParam bool) int {
	if isParam {
		switch l.Conv {
		case ast.ConvOut:
			return d.ptrTo(l.Type)
		case ast.ConvView, ast.ConvEdit:
			if seq, elem := accessInfo(l.Type); seq {
				return d.sliceType(elem)
			} else {
				return d.ptrTo(elem)
			}
		}
	}
	return d.diType(l.Type)
}

func isPrimType(t resolve.Type) bool {
	_, ok := t.(*resolve.Prim)
	return ok
}

func (d *debugInfo) voidPtrID() int {
	if d.voidPtr < 0 {
		d.voidPtr = d.add("!DIDerivedType(tag: DW_TAG_pointer_type, baseType: null, size: 64)")
	}
	return d.voidPtr
}

func (d *debugInfo) primType(name string) int {
	key := "prim:" + name
	if id, ok := d.types[key]; ok {
		return id
	}
	var size int
	var enc string
	switch name {
	case "bool":
		size, enc = 8, "DW_ATE_boolean"
	case "i8":
		size, enc = 8, "DW_ATE_signed"
	case "i16":
		size, enc = 16, "DW_ATE_signed"
	case "i32":
		size, enc = 32, "DW_ATE_signed"
	case "i64", "isize":
		size, enc = 64, "DW_ATE_signed"
	case "u8":
		size, enc = 8, "DW_ATE_unsigned"
	case "u16":
		size, enc = 16, "DW_ATE_unsigned"
	case "u32":
		size, enc = 32, "DW_ATE_unsigned"
	case "u64", "usize":
		size, enc = 64, "DW_ATE_unsigned"
	case "f32":
		size, enc = 32, "DW_ATE_float"
	case "f64":
		size, enc = 64, "DW_ATE_float"
	default:
		size, enc = 64, "DW_ATE_unsigned"
	}
	id := d.add(fmt.Sprintf("!DIBasicType(name: \"%s\", size: %d, encoding: %s)", mdEscape(name), size, enc))
	d.types[key] = id
	return id
}

func (d *debugInfo) ptrTo(elem resolve.Type) int {
	// Inside composite types, stop at non-primitive pointees to avoid cycles
	// through RawPtr[Self] (e.g. Box/Vec of recursive structs).
	if d.inStruct > 0 && !isPrimType(elem) {
		return d.voidPtrID()
	}
	key := "ptr:" + elem.String()
	if id, ok := d.types[key]; ok {
		return id
	}
	base := d.diType(elem)
	id := d.add(fmt.Sprintf("!DIDerivedType(tag: DW_TAG_pointer_type, baseType: !%d, size: 64)", base))
	d.types[key] = id
	return id
}

func (d *debugInfo) sliceType(elem resolve.Type) int {
	cacheable := d.inStruct == 0 || isPrimType(elem)
	key := "slice:" + elem.String()
	if cacheable {
		if id, ok := d.types[key]; ok {
			return id
		}
	}
	ptrID := d.ptrTo(elem)
	lenID := d.primType("usize")
	mPtr := d.add(fmt.Sprintf("!DIDerivedType(tag: DW_TAG_member, name: \"ptr\", baseType: !%d, size: 64, offset: 0)", ptrID))
	mLen := d.add(fmt.Sprintf("!DIDerivedType(tag: DW_TAG_member, name: \"len\", baseType: !%d, size: 64, offset: 64)", lenID))
	elems := d.add(fmt.Sprintf("!{!%d, !%d}", mPtr, mLen))
	id := d.add(fmt.Sprintf("!DICompositeType(tag: DW_TAG_structure_type, name: \"%s\", size: 128, align: 64, elements: !%d)", mdEscape("[]"+elem.String()), elems))
	if cacheable {
		d.types[key] = id
	}
	return id
}

func (d *debugInfo) unitType() int {
	const key = "unit"
	if id, ok := d.types[key]; ok {
		return id
	}
	elems := d.add("!{}")
	id := d.add(fmt.Sprintf("!DICompositeType(tag: DW_TAG_structure_type, name: \"()\", size: 0, elements: !%d)", elems))
	d.types[key] = id
	return id
}

func (d *debugInfo) closureType() int {
	const key = "closure"
	if id, ok := d.types[key]; ok {
		return id
	}
	vp := d.voidPtrID()
	mFn := d.add(fmt.Sprintf("!DIDerivedType(tag: DW_TAG_member, name: \"fn\", baseType: !%d, size: 64, offset: 0)", vp))
	mEnv := d.add(fmt.Sprintf("!DIDerivedType(tag: DW_TAG_member, name: \"env\", baseType: !%d, size: 64, offset: 64)", vp))
	elems := d.add(fmt.Sprintf("!{!%d, !%d}", mFn, mEnv))
	id := d.add(fmt.Sprintf("!DICompositeType(tag: DW_TAG_structure_type, name: \"closure\", size: 128, align: 64, elements: !%d)", elems))
	d.types[key] = id
	return id
}

func (d *debugInfo) diType(t resolve.Type) int {
	switch x := t.(type) {
	case *resolve.Prim:
		return d.primType(x.Name)
	case *resolve.Unit, *resolve.Bad:
		return d.unitType()
	case *resolve.RawPtr:
		return d.ptrTo(x.Elem)
	case *resolve.Func:
		if x.Closure {
			return d.closureType()
		}
		return d.voidPtrID()
	case *resolve.Slice:
		return d.sliceType(x.Elem)
	case *resolve.Access:
		if seq, elem := accessInfo(x); seq {
			return d.sliceType(elem)
		} else {
			return d.ptrTo(elem)
		}
	case *resolve.Array:
		key := "arr:" + x.String()
		if id, ok := d.types[key]; ok {
			return id
		}
		li := layout.Of(x)
		d.inStruct++
		elemID := d.diType(x.Elem)
		d.inStruct--
		sub := d.add(fmt.Sprintf("!DISubrange(count: %d)", x.Len))
		elems := d.add(fmt.Sprintf("!{!%d}", sub))
		id := d.add(fmt.Sprintf("!DICompositeType(tag: DW_TAG_array_type, baseType: !%d, size: %d, elements: !%d)", elemID, uint64(li.Size)*8, elems))
		d.types[key] = id
		return id
	case *resolve.Tuple:
		key := "tup:" + x.String()
		if id, ok := d.types[key]; ok {
			return id
		}
		li := layout.Of(x)
		d.inStruct++
		var members []string
		for i, el := range x.Elems {
			fli := layout.Of(el)
			ftID := d.diType(el)
			mID := d.add(fmt.Sprintf("!DIDerivedType(tag: DW_TAG_member, name: \"_%d\", baseType: !%d, size: %d, offset: %d)", i, ftID, uint64(fli.Size)*8, uint64(li.Fields[i])*8))
			members = append(members, fmt.Sprintf("!%d", mID))
		}
		d.inStruct--
		elems := d.add("!{" + strings.Join(members, ", ") + "}")
		id := d.add(fmt.Sprintf("!DICompositeType(tag: DW_TAG_structure_type, name: \"%s\", size: %d, align: %d, elements: !%d)", mdEscape(x.String()), uint64(li.Size)*8, uint64(li.Align)*8, elems))
		d.types[key] = id
		return id
	case *resolve.Named:
		if layout.Opaque(x) {
			return d.voidPtrID()
		}
		key := "named:" + x.String()
		if id, ok := d.types[key]; ok {
			return id
		}
		li := layout.Of(x)
		switch x.Decl.Kind {
		case resolve.KindStruct:
			args := typeArgs(x)
			d.inStruct++
			var members []string
			for i, f := range x.Decl.Fields {
				ft := resolve.Subst(f.Type, args)
				fli := layout.Of(ft)
				ftID := d.diType(ft)
				mID := d.add(fmt.Sprintf("!DIDerivedType(tag: DW_TAG_member, name: \"%s\", baseType: !%d, size: %d, offset: %d)", mdEscape(f.Name), ftID, uint64(fli.Size)*8, uint64(li.Fields[i])*8))
				members = append(members, fmt.Sprintf("!%d", mID))
			}
			d.inStruct--
			elems := d.add("!{" + strings.Join(members, ", ") + "}")
			id := d.add(fmt.Sprintf("!DICompositeType(tag: DW_TAG_structure_type, name: \"%s\", size: %d, align: %d, elements: !%d)", mdEscape(x.String()), uint64(li.Size)*8, uint64(li.Align)*8, elems))
			d.types[key] = id
			return id
		case resolve.KindUnion:
			tagPrim := "u8"
			if li.TagSize == 2 {
				tagPrim = "u16"
			}
			tagID := d.primType(tagPrim)
			mTag := d.add(fmt.Sprintf("!DIDerivedType(tag: DW_TAG_member, name: \"tag\", baseType: !%d, size: %d, offset: 0)", tagID, uint64(li.TagSize)*8))
			elems := d.add(fmt.Sprintf("!{!%d}", mTag))
			id := d.add(fmt.Sprintf("!DICompositeType(tag: DW_TAG_structure_type, name: \"%s\", size: %d, align: %d, elements: !%d)", mdEscape(x.String()), uint64(li.Size)*8, uint64(li.Align)*8, elems))
			d.types[key] = id
			return id
		}
	}
	return d.unitType()
}

// location returns the DILocation reference for a position p of an
// instruction in block b of f. A block the inliner copied from a callee
// in another file (b.File set) scopes its locations in a
// DILexicalBlockFile for that file, the form for code from another file
// inside one function, with line and column computed against that file;
// b nil (a terminator) or an empty position (replaced by f's) is in f's
// own file and scope (specs/cross-file-inlining/SPEC.md R7).
func (d *debugInfo) location(f *ir.Func, b *ir.Block, p ast.Pos) string {
	sub := d.subprogram(f)
	scope, file := sub, f.File
	if p.Start == 0 && p.End == 0 {
		p = f.Pos
	} else if b != nil && b.File != "" && b.File != f.File {
		file = b.File
		key := sub + ":" + file
		id, ok := d.lexical[key]
		if !ok {
			id = d.add(fmt.Sprintf("!DILexicalBlockFile(scope: %s, file: !%d, discriminator: 0)", sub, d.file(file)))
			d.lexical[key] = id
		}
		scope = fmt.Sprintf("!%d", id)
	}
	line, col := d.lineCol(file, p.Start)
	key := fmt.Sprintf("%s:%d:%d", scope, line, col)
	if id, ok := d.locs[key]; ok {
		return fmt.Sprintf("!%d", id)
	}
	id := d.add(fmt.Sprintf("!DILocation(line: %d, column: %d, scope: %s)", line, col, scope))
	d.locs[key] = id
	return fmt.Sprintf("!%d", id)
}

// metadata renders the module-level debug metadata.
func (d *debugInfo) metadata() string {
	var b strings.Builder
	if d.nodes[d.cuID] == "" {
		d.file("unknown.kern")
	}
	flags := d.add(`!{i32 2, !"Dwarf Version", i32 4}`)
	ver := d.add(`!{i32 2, !"Debug Info Version", i32 3}`)
	fmt.Fprintf(&b, "\n!llvm.dbg.cu = !{!%d}\n!llvm.module.flags = !{!%d, !%d}\n", d.cuID, flags, ver)
	for i, n := range d.nodes {
		fmt.Fprintf(&b, "!%d = %s\n", i, n)
	}
	return b.String()
}

// instrPos is the source position an instruction carries, or an empty
// position (the function's line is used).
func instrPos(in ir.Instr) ast.Pos {
	switch i := in.(type) {
	case *ir.Call:
		return i.Pos
	case *ir.CheckBounds:
		return i.Pos
	case *ir.CheckOverflow:
		return i.Pos
	case *ir.CheckConv:
		return i.Pos
	case *ir.Trap:
		return i.Pos
	case *ir.Load:
		return i.Pos
	case *ir.Drop:
		return i.Pos
	case *ir.AccessBegin:
		return i.Pos
	case *ir.MakeClosure:
		return i.Pos
	}
	return ast.Pos{}
}
