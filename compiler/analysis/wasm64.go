package analysis

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/target"
)

// SelectWasmEntry selects the module of the first project entry before
// lowering. Discovery appends dependencies after the entry files, whereas
// the executable resolver defaults to the last module when main is absent.
func SelectWasmEntry(prog *resolve.Program) error {
	if len(prog.Sources) != 0 {
		for _, m := range prog.Modules {
			if m.Std {
				continue
			}
			for _, f := range m.Files {
				if f.Name == prog.Sources[0].Name {
					prog.Main = m
					return nil
				}
			}
		}
	}
	return errors.New("wasm64: missing entry module")
}

// WasmLibrary checks Rule 6.11 on the validated, unoptimized program
// without test files. The returned module has a fresh index and shares
// the live bodies with plain, which the caller can now optimize in place.
func WasmLibrary(prog *resolve.Program, plain *ir.Module) (*ir.Module, []target.Export, []diag.Diagnostic, error) {
	const entry = `a wasm64 library needs an extern "C" definition and no main function`
	var roots []*ir.Func
	for _, file := range prog.Main.Files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if fn.Name == "main" {
				return nil, nil, []diag.Diagnostic{diag.New("WASM_ENTRY", file.Name, diag.Span(fn.Pos), entry)}, nil
			}
			if fn.Extern != "" && fn.Body != nil {
				f := plain.Func(prog.Main.Name + "." + fn.Name)
				if f == nil || f.Extern == "" || len(f.Blocks) == 0 {
					return nil, nil, nil, fmt.Errorf("missing lowered Wasm root %s", fn.Name)
				}
				roots = append(roots, f)
			}
		}
	}
	if len(roots) == 0 {
		return nil, nil, []diag.Diagnostic{diag.New("WASM_ENTRY", prog.Main.Files[0].Name, diag.Span{}, entry)}, nil
	}

	// The cost gate treats every C definition as live. Reuse its edges,
	// but compute the closure from just the entry module's definitions.
	cs := NewCallStructure(prog, plain)
	live := cs.closure(roots)
	mod := &ir.Module{Name: plain.Name, Files: plain.Files}
	var foreign []*resolve.FuncDecl
	globals := make(map[*ir.Global]bool)
	for _, f := range plain.Funcs {
		if !live[f] {
			continue
		}
		mod.Add(f)
		if f.Extern != "" {
			pkg, name, _ := strings.Cut(f.Name, ".")
			foreign = append(foreign, prog.Modules[pkg].Funcs[name])
		}
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				if g := wasmGlobal(in); g != nil {
					globals[g] = true
				}
			}
		}
	}
	for _, g := range plain.Globals {
		if globals[g] {
			mod.Globals = append(mod.Globals, g)
		}
	}
	if ds := wasmSymbols(foreign); len(ds) != 0 {
		return nil, nil, ds, nil
	}
	var exports []target.Export
	var ds []diag.Diagnostic
	for _, fd := range foreign {
		if fd.Module == prog.Main.Name && fd.AST.Body != nil {
			ex, d := wasmExport(fd)
			if d != nil {
				ds = append(ds, *d)
			} else {
				exports = append(exports, ex)
			}
		}
	}
	if len(ds) != 0 {
		return nil, nil, ds, nil
	}
	if errs := ir.Validate(mod); len(errs) != 0 {
		return nil, nil, nil, fmt.Errorf("wasm64 reachability: %w", errors.Join(errs...))
	}
	if ds, err := wasmUnavailable(cs, mod); err != nil || len(ds) > 0 {
		return nil, nil, ds, err
	}
	return mod, exports, nil, nil
}

var wasmIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func wasmReserved(name string) bool {
	switch name {
	case "memory", "_start", "_initialize",
		"fmod", "fmodf", "memcpy", "memmove", "memset", "memcmp", "bcmp", "memchr", "bzero":
		return true
	}
	return strings.HasPrefix(name, "__") || llvm.IsRuntimeSymbol(name)
}

// Process declarations in source order, independent of IR traversal order.
func wasmSymbols(decls []*resolve.FuncDecl) []diag.Diagnostic {
	sort.Slice(decls, func(i, j int) bool {
		a, b := decls[i], decls[j]
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Pos.Start < b.Pos.Start
	})
	seen := map[string]*resolve.FuncDecl{}
	var ds []diag.Diagnostic
	for _, fd := range decls {
		name, span := fd.Name, diag.Span(fd.AST.NamePos)
		switch prev := seen[name]; {
		case !wasmIdentifier.MatchString(name):
			ds = append(ds, diag.New("WASM_SYMBOL", fd.File, span, "wasm64 symbol %q must be an ASCII C identifier", name))
		case wasmReserved(name):
			ds = append(ds, diag.New("WASM_SYMBOL", fd.File, span, "wasm64 reserves symbol %q for the compiler or linker", name))
		case prev != nil:
			p := prev.AST.NamePos
			ds = append(ds, diag.New("WASM_SYMBOL", fd.File, span, "wasm64 symbol %q already declared at %s:%d-%d", name, prev.File, p.Start, p.End))
		default:
			seen[name] = fd
		}
	}
	return ds
}

// wasmValueType returns the core Wasm binary value type, or zero for
// types that need a user-written boundary adapter.
func wasmValueType(t resolve.Type) byte {
	switch t := t.(type) {
	case *resolve.RawPtr:
		return 0x7e
	case *resolve.Prim:
		switch t.Name {
		case "i32", "u32":
			return 0x7f
		case "i64", "u64", "isize", "usize":
			return 0x7e
		case "f32":
			return 0x7d
		case "f64":
			return 0x7c
		}
	}
	return 0
}

func wasmExport(fd *resolve.FuncDecl) (target.Export, *diag.Diagnostic) {
	ex := target.Export{Name: fd.Name, File: fd.File, Span: diag.Span(fd.AST.NamePos), Function: fd.Module + "." + fd.Name}
	bad := func(pos ast.Pos, where string, t resolve.Type) *diag.Diagnostic {
		d := diag.New("WASM_ABI", fd.File, diag.Span(pos),
			"wasm64 export %q %s has type %s, use i32, u32, i64, u64, isize, usize, f32, f64 or RawPtr[T]", fd.Name, where, t)
		return &d
	}
	for i, p := range fd.Params {
		b := wasmValueType(p.Type)
		if b == 0 {
			return ex, bad(fd.AST.Params[i].Type.Span(), fmt.Sprintf("parameter %d", i+1), p.Type)
		}
		ex.Params = append(ex.Params, b)
	}
	for i, t := range fd.Ret {
		if _, unit := t.(*resolve.Unit); unit {
			continue
		}
		b := wasmValueType(t)
		if i != 0 || b == 0 {
			return ex, bad(fd.AST.Ret[i].Span(), "result", t)
		}
		ex.Results = append(ex.Results, b)
	}
	return ex, nil
}

// wasmGlobal finds places backed by a module variable or aggregate constant.
func wasmGlobal(in ir.Instr) *ir.Global {
	switch i := in.(type) {
	case *ir.Load:
		return i.Place.Global
	case *ir.Store:
		return i.Place.Global
	case *ir.Move:
		return i.Src.Global
	case *ir.Drop:
		return i.Place.Global
	case *ir.AccessBegin:
		return i.Place.Global
	case *ir.Len:
		return i.Place.Global
	case *ir.Tag:
		return i.Place.Global
	case *ir.Init:
		return i.Place.Global
	}
	return nil
}

type wasmSite struct {
	f  *ir.Func
	b  *ir.Block
	in ir.Instr
}

func (s wasmSite) loc() diag.Loc {
	pos := posOf(s.in)
	switch i := s.in.(type) {
	case *ir.Load:
		pos = i.Pos
	case *ir.AccessBegin:
		pos = i.Pos
	case *ir.MakeClosure:
		pos = i.Pos
	}
	if pos == (ast.Pos{}) {
		return diag.Loc{File: s.f.File, Span: diag.Span(s.f.Pos)}
	}
	return loc(s.f, s.b, pos)
}

// wasmUnavailable combines the emitter's actual runtime requests with
// operations that don't go through a runtime call (e.g. atomic loads).
// Propagate a library cause backwards to each first user site only.
func wasmUnavailable(cs *CallStructure, mod *ir.Module) ([]diag.Diagnostic, error) {
	refs, errs := llvm.EmitRecorded(mod, llvm.Options{Triple: target.Wasm64, Freestanding: true})
	if len(errs) != 0 {
		return nil, fmt.Errorf("wasm64 requirements: %w", errors.Join(errs...))
	}
	callers := map[*ir.Func][]wasmSite{}
	type cause struct {
		site wasmSite
		name string
	}
	var work []cause
	for _, ref := range refs {
		if ref.Func != nil && ref.Symbol != "kern_trap" {
			work = append(work, cause{wasmSite{ref.Func, ref.Block, ref.Instr}, ref.Symbol})
		}
	}
	for _, f := range mod.Funcs {
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				s := wasmSite{f, b, in}
				if g := wasmGlobal(in); g != nil && !g.ReadOnly {
					work = append(work, cause{s, "thread_local " + g.Name})
				}
				if i, ok := in.(*ir.Call); ok {
					n := i.Intrinsic
					if n == "asm" || n == "fence" || strings.HasPrefix(n, "Atomic.") || strings.HasPrefix(n, "simd_") {
						work = append(work, cause{s, n})
					}
				}
				cs.wasmCalls(in, func(g *ir.Func) {
					switch {
					case g == nil:
					case g.Library:
						callers[g] = append(callers[g], s)
					case g.Extern != "" && len(g.Blocks) == 0:
						work = append(work, cause{s, g.Name})
					}
				})
			}
		}
	}

	reached := map[*ir.Func]map[string]bool{}
	at := map[diag.Loc]map[string]bool{}
	for len(work) != 0 {
		c := work[len(work)-1]
		work = work[:len(work)-1]
		f := c.site.f
		if !f.Library {
			l := c.site.loc()
			if at[l] == nil {
				at[l] = map[string]bool{}
			}
			at[l][c.name] = true
			continue
		}
		if reached[f] == nil {
			reached[f] = map[string]bool{}
		}
		if !reached[f][c.name] {
			reached[f][c.name] = true
			for _, site := range callers[f] {
				work = append(work, cause{site, c.name})
			}
		}
	}
	var ds []diag.Diagnostic
	for l, names := range at {
		name := sortedKeys(names)[0]
		if len(names) > 1 {
			name += fmt.Sprintf(" and %d more", len(names)-1)
		}
		ds = append(ds, diag.New("WASM_UNAVAILABLE", l.File, l.Span, "operation requires %s, unavailable on %s", name, target.Wasm64))
	}
	// diag.Sort is stable. Break ties before sorting by file/start/code.
	sort.Slice(ds, func(i, j int) bool { return ds[i].Span.End < ds[j].Span.End })
	diag.Sort(ds)
	return ds, nil
}

// wasmCalls mirrors the cost gate's direct and implicit edges at an
// individual instruction so that a library requirement retains its span.
func (cs *CallStructure) wasmCalls(in ir.Instr, visit func(*ir.Func)) {
	callback := func(v *ir.Value) {
		if v == nil {
			return
		}
		if ft, ok := v.Type.(*resolve.Func); ok {
			for _, c := range cs.creations[signatureKey(ft)] {
				if sameSignature(c.t, ft) {
					visit(c.fn)
				}
			}
		}
	}
	drop := func(t resolve.Type) {
		for _, g := range destructorsOf(cs.mod, t) {
			visit(g)
		}
	}
	switch i := in.(type) {
	case *ir.Call:
		visit(calleeOf(cs.mod, i))
		visit(cs.mod.Func(i.Release))
		callback(i.Fn)
		if i.Intrinsic != "" {
			for _, t := range i.TypeArgs {
				drop(t)
			}
			for _, v := range i.Args {
				callback(v)
			}
		}
	case *ir.AccessEnd:
		visit(cs.mod.Func(i.Release))
	case *ir.Drop:
		drop(i.Type)
	case *ir.FuncRef:
		visit(cs.mod.Func(i.Name))
	case *ir.MakeClosure:
		visit(cs.mod.Func(i.Name))
	}
}
