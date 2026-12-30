package llvm

import (
	"fmt"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// ssaPlan classifies a function's locals that can bypass stack allocas and
// memory loads/stores by living directly in LLVM SSA registers.
type ssaPlan struct {
	refs map[*ir.Local]int // references including address-taking operations
	// paramAddr maps view/edit/out parameters directly to their incoming LLVM
	// pointer (or {ptr, usize} sequence) register, eliminating their stack slot
	// and every reload in place().
	paramAddr map[*ir.Local]string
	// paramVal maps non-mutated, non-address-taken by-value parameters directly
	// to their incoming LLVM value register.
	paramVal map[*ir.Local]string
	// localPromoted marks non-parameter locals promoted to LLVM SSA registers
	// (same-block locals and entry-block single-def locals).
	localPromoted map[*ir.Local]bool
	// deadLocal marks unreferenced non-parameter locals whose stack alloca can
	// be omitted altogether.
	deadLocal map[*ir.Local]bool
}

func planSSA(e *emitter, f *ir.Func) ssaPlan {
	// Keep all stack allocas intact when emitting DWARF debug info so
	// llvm.dbg.declare always has a stable stack home for every variable.
	if e.dbg != nil {
		return ssaPlan{}
	}
	plan := ssaPlan{
		paramAddr:     make(map[*ir.Local]string, len(f.Params)),
		paramVal:      make(map[*ir.Local]string, len(f.Params)),
		localPromoted: make(map[*ir.Local]bool, len(f.Locals)),
		deadLocal:     make(map[*ir.Local]bool),
	}
	paramIdx := make(map[*ir.Local]int, len(f.Params))
	for i, p := range f.Params {
		paramIdx[p] = i
	}

	nLoc := len(f.Locals)
	refs := make(map[*ir.Local]int, nLoc)
	plan.refs = refs
	addrTaken := make(map[*ir.Local]bool, nLoc)
	stores := make(map[*ir.Local]int, nLoc)
	defBlk := make(map[*ir.Local]*ir.Block, nLoc)
	seenBlk := make(map[*ir.Local]*ir.Block, nLoc)
	multiBlk := make(map[*ir.Local]bool, nLoc)
	usedBeforeStore := make(map[*ir.Local]bool, nLoc)
	typeMismatch := make(map[*ir.Local]bool, nLoc)

	noteBlk := func(l *ir.Local, b *ir.Block) {
		if prev := seenBlk[l]; prev == nil {
			seenBlk[l] = b
		} else if prev != b {
			multiBlk[l] = true
		}
	}

	for _, b := range f.Blocks {
		for _, in := range b.Instrs {
			switch i := in.(type) {
			case *ir.Load:
				if l := i.Place.Local; l != nil {
					refs[l]++
					noteBlk(l, b)
					if len(i.Place.Path) > 0 {
						addrTaken[l] = true
					} else {
						if stores[l] == 0 {
							usedBeforeStore[l] = true
						}
						if e.lty(i.Dst.Type) != e.lty(l.Type) {
							typeMismatch[l] = true
						}
					}
				}
			case *ir.Move:
				if l := i.Src.Local; l != nil {
					refs[l]++
					noteBlk(l, b)
					if len(i.Src.Path) > 0 {
						addrTaken[l] = true
					} else {
						if stores[l] == 0 {
							usedBeforeStore[l] = true
						}
						if e.lty(i.Dst.Type) != e.lty(l.Type) {
							typeMismatch[l] = true
						}
					}
				}
			case *ir.Store:
				if l := i.Place.Local; l != nil {
					refs[l]++
					noteBlk(l, b)
					if len(i.Place.Path) > 0 {
						addrTaken[l] = true
					} else {
						stores[l]++
						if defBlk[l] == nil {
							defBlk[l] = b
						}
						if e.lty(i.Src.Type) != e.lty(l.Type) {
							typeMismatch[l] = true
						}
					}
				}
			case *ir.Drop:
				if l := i.Place.Local; l != nil && needsDrop(i.Type) {
					refs[l]++
					addrTaken[l] = true
				}
			case *ir.AccessBegin:
				if l := i.Place.Local; l != nil {
					refs[l]++
					addrTaken[l] = true
				}
			case *ir.Len:
				if l := i.Place.Local; l != nil {
					refs[l]++
					addrTaken[l] = true
				}
			case *ir.Tag:
				if l := i.Place.Local; l != nil {
					refs[l]++
					addrTaken[l] = true
				}
			}
		}
	}

	entryFirst := len(f.Blocks) > 0 && f.Blocks[0] == f.Entry
	for _, l := range f.Locals {
		if idx, isP := paramIdx[l]; isP {
			switch l.Conv {
			case ast.ConvView, ast.ConvEdit, ast.ConvOut:
				// The parameter's address/fat-pointer register is immutable for
				// the lifetime of the function; place() can read %p<idx> directly.
				plan.paramAddr[l] = fmt.Sprintf("%%p%d", idx)
			default:
				if f.Closure && idx < f.Captures {
					continue
				}
				if _, isAcc := l.Type.(*resolve.Access); isAcc {
					continue
				}
				if !addrTaken[l] && stores[l] == 0 && !typeMismatch[l] && !e.isLarge(l.Type) && !isUnit(l.Type) {
					plan.paramVal[l] = fmt.Sprintf("%%p%d", idx)
				}
			}
			continue
		}
		if refs[l] == 0 {
			plan.deadLocal[l] = true
			continue
		}
		if addrTaken[l] || typeMismatch[l] || stores[l] == 0 || e.isLarge(l.Type) || isUnit(l.Type) {
			continue
		}
		if _, isAcc := l.Type.(*resolve.Access); isAcc {
			continue
		}
		sameBlock := !multiBlk[l] && !usedBeforeStore[l]
		entrySingleDef := entryFirst && stores[l] == 1 && defBlk[l] == f.Entry && !usedBeforeStore[l]
		if sameBlock || entrySingleDef {
			plan.localPromoted[l] = true
		}
	}
	return plan
}

func (p *ssaPlan) skipAlloca(l *ir.Local) bool {
	if p.paramAddr[l] != "" || p.paramVal[l] != "" {
		return true
	}
	return p.localPromoted[l] || p.deadLocal[l]
}
