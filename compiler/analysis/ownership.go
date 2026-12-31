package analysis

import (
	"sort"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// ExplainOwnership is the result of the explain-ownership machine command
// (spec §16) for a checked program and its lowered, validated IR: for
// every owned local, parameter or access binding of file whose
// declaration intersects span, its owner, state, the accesses the IR
// opens on it, its static drop point, and the contract of the function
// (when any), in declaration order. The IR is the lowering as written:
// inlining would rename a helper's locals and drop its body, and the
// symbols are matched to IR locals by ID, in the declaring function
// only (every instantiation of it): the innermost function of the file,
// library code excluded, whose span holds the declaration
// (specs/language-server/SPEC.md R13).
func ExplainOwnership(prog *resolve.Program, mod *ir.Module, file string, span diag.Span) diag.ExplainOwnershipResult {
	res := diag.ExplainOwnershipResult{Places: []diag.Place{}}
	intersects := func(p ast.Pos) bool { return p.Start < span.End && span.Start < p.End }
	var syms []*resolve.Symbol
	seen := make(map[*resolve.Symbol]bool)
	for _, sym := range prog.Info.Decls {
		if sym == nil || sym.File != file || !intersects(sym.Pos) {
			continue
		}
		// Cursor lowering introduces #at, #cur and borrowed intermediates.
		// A destructor and its receiver also share one source declaration.
		if strings.HasPrefix(sym.Name, "#") || seen[sym] {
			continue
		}
		switch sym.Kind {
		case resolve.SymLocal, resolve.SymParam, resolve.SymAccess:
		default:
			continue
		}
		seen[sym] = true
		syms = append(syms, sym)
	}
	sort.Slice(syms, func(i, j int) bool {
		if syms[i].Pos.Start != syms[j].Pos.Start {
			return syms[i].Pos.Start < syms[j].Pos.Start
		}
		return syms[i].ID < syms[j].ID
	})
	for _, sym := range syms {
		res.Places = append(res.Places, place(mod, file, sym))
	}
	return res
}

// place is the explain-ownership place of one symbol.
func place(mod *ir.Module, file string, sym *resolve.Symbol) diag.Place {
	loc := diag.Loc{File: file, Span: diag.Span{Start: sym.Pos.Start, End: sym.Pos.End}}
	p := diag.Place{Loc: loc, Owner: loc, State: "owned", Accesses: []diag.AccessEntry{}, Label: diag.LabelProven}
	if sym.Kind == resolve.SymAccess || (sym.Kind == resolve.SymParam && (sym.Conv == ast.ConvView || sym.Conv == ast.ConvEdit)) {
		p.State = "access"
	}
	// Block numbering differs between lowering implementations. Collect
	// accesses by source position, keeping the move site until after sorting.
	for _, f := range declaring(mod, file, sym.Pos) {
		var local *ir.Local
		for _, l := range f.Locals {
			if l.DeclID == sym.ID && l.DeclID != 0 {
				local = l
				break
			}
		}
		if local == nil {
			continue
		}
		// Output initialization can split a block into several versions.
		// Count a forwarded output once per source site per instantiation.
		var forwarded map[ast.Pos]bool
		if sym.Conv == ast.ConvOut {
			forwarded = make(map[ast.Pos]bool)
		}
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				switch i := in.(type) {
				case *ir.AccessBegin:
					if i.Place.Local == local {
						if forwarded != nil {
							if forwarded[i.Pos] {
								continue
							}
							forwarded[i.Pos] = true
						}
						kind := "view"
						if i.Edit {
							kind = "edit"
						}
						p.Accesses = append(p.Accesses, diag.AccessEntry{Kind: kind, Span: diag.Span{Start: i.Pos.Start, End: i.Pos.End}, Root: loc})
					}
				case *ir.Move:
					if i.Src.Local == local && len(i.Src.Path) == 0 {
						p.Accesses = append(p.Accesses, diag.AccessEntry{Kind: "consume", Span: diag.Span{Start: i.Pos.Start, End: i.Pos.End}, Root: loc})
					}
				case *ir.Drop:
					if i.Place.Local == local && len(i.Place.Path) == 0 {
						// Prefer the first source drop or replacement. An
						// implicit cleanup on an early exit is a fallback.
						site := diag.Span{Start: i.Pos.Start, End: i.Pos.End}
						if p.DropAt == nil || p.DropAt.Span == loc.Span || (site != loc.Span && site.Start < p.DropAt.Span.Start) {
							p.DropAt = &diag.Loc{File: file, Span: site}
						}
					}
				}
			}
		}
		if f.Contract != nil {
			p.Contract = &diag.Contract{Invariant: f.Contract.Invariant, Requires: f.Contract.Requires, Ensures: f.Contract.Ensures}
		}
	}
	sort.SliceStable(p.Accesses, func(i, j int) bool {
		a, b := p.Accesses[i].Span, p.Accesses[j].Span
		if a.Start != b.Start {
			return a.Start < b.Start
		}
		return a.End < b.End
	})
	for j, a := range p.Accesses {
		if a.Kind == "consume" {
			p.Accesses[j].Span = loc.Span
		}
	}
	return p
}

// declaring returns the IR functions a declaration at pos of file belongs
// to: of the non-library functions of file whose span holds pos, those
// with the narrowest span, which are the instantiations of one function
// (a closure, lowered to a function of its own, is narrower than the
// function it is written in).
func declaring(mod *ir.Module, file string, pos ast.Pos) []*ir.Func {
	var out []*ir.Func
	width := -1
	for _, f := range mod.Funcs {
		if f.Library || f.File != file || f.Pos.Start > pos.Start || pos.End > f.Pos.End {
			continue
		}
		w := f.Pos.End - f.Pos.Start
		switch {
		case width < 0 || w < width:
			out, width = []*ir.Func{f}, w
		case w == width && f.Pos == out[0].Pos:
			out = append(out, f)
		}
	}
	return out
}
