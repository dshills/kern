package opt

import (
	"slices"

	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// VersionWordSum gives the x86-64 backend a separate loop for slices
// large enough for two 128-bit loads. LLVM can fully unroll a small
// constant trip count on the original path. Only the new back edge
// gets a vectorization hint. The input function remains unchanged.
func VersionWordSum(f *ir.Func) (*ir.Func, *ir.Block) {
	if f.Entry == nil || len(f.Params) != 1 {
		return f, nil
	}
	param, ok := f.Params[0].Type.(*resolve.Access)
	if !ok || param.Edit || !param.Seq || !isPrim(param.Elem, "u8") {
		return f, nil
	}
	first, ok := f.Entry.Term.(*ir.Br)
	if !ok {
		return f, nil
	}
	head := first.Target
	branch, ok := head.Term.(*ir.CondBr)
	if !ok || head == f.Entry {
		return f, nil
	}
	// Use the incoming view length, without speculating a load or a check.
	var view *ir.Value
	for _, in := range f.Entry.Instrs {
		if a, ok := in.(*ir.AccessBegin); ok && a.Place.Local == f.Params[0] && len(a.Place.Path) == 0 {
			view = a.Dst
		}
	}
	if view == nil {
		return f, nil
	}

	// Only copy the straight-line loop. A temporary defined by the
	// original loop must not be live on the shared exit path.
	loop := wordSumLoop(head, branch)
	if loop == nil || loopLiveOut(f, loop) {
		return f, nil
	}
	return splitWordSum(f, loop, view, branch)
}

func splitWordSum(f *ir.Func, loop []*ir.Block, view *ir.Value, branch *ir.CondBr) (*ir.Func, *ir.Block) {
	head := loop[0]
	g := *f
	entry := *f.Entry
	g.Entry = &entry
	g.Blocks = slices.Clone(f.Blocks)
	m := ir.Copier{Func: &g, Values: map[*ir.Value]*ir.Value{}, Locals: map[*ir.Local]*ir.Local{}, Blocks: map[*ir.Block]*ir.Block{branch.Else: branch.Else}}
	for _, l := range f.Locals {
		m.Locals[l] = l
	}
	for _, in := range entry.Instrs {
		for _, v := range defs(in) {
			m.Values[v] = v
		}
	}
	next := 0
	for i, b := range f.Blocks {
		next = max(next, b.ID+1)
		if b == f.Entry {
			g.Blocks[i] = &entry
		}
	}
	for i, b := range loop {
		dst := &ir.Block{ID: next + i, Name: b.Name + ".wide", File: b.File}
		g.Blocks = append(g.Blocks, dst)
		m.Blocks[b] = dst
	}
	for _, b := range loop {
		dst := m.Blocks[b]
		for _, in := range b.Instrs {
			dst.Instrs = append(dst.Instrs, m.Instr(in))
		}
		dst.Term = m.Term(b.Term)
	}
	usizeType := &resolve.Prim{Name: "usize"}
	n := &ir.Value{ID: g.NumValues, Type: usizeType}
	minBytes := &ir.Value{ID: g.NumValues + 1, Type: usizeType}
	wide := &ir.Value{ID: g.NumValues + 2, Type: branch.Cond.Type}
	g.NumValues += 3
	entry.Instrs = append(slices.Clone(entry.Instrs),
		&ir.Len{Dst: n, Place: ir.Place{Access: view}},
		&ir.Const{Dst: minBytes, Int: 32},
		&ir.Binary{Dst: wide, Op: ">=", L: n, R: minBytes},
	)
	entry.Term = &ir.CondBr{Cond: wide, Then: m.Blocks[head], Else: head}
	if errs := ir.Validate(&ir.Module{Funcs: []*ir.Func{&g}}); len(errs) != 0 {
		return f, nil
	}
	return &g, m.Blocks[loop[len(loop)-1]]
}

func loopLiveOut(f *ir.Func, loop []*ir.Block) bool {
	vals := map[*ir.Value]bool{}
	for _, b := range loop {
		for _, in := range b.Instrs {
			for _, v := range defs(in) {
				vals[v] = true
			}
		}
	}
	live := func(v *ir.Value) bool { return vals[v] }
	for _, b := range f.Blocks {
		if slices.Contains(loop, b) {
			continue
		}
		for _, in := range b.Instrs {
			if slices.ContainsFunc(uses(in), live) {
				return true
			}
		}
		switch t := b.Term.(type) {
		case *ir.CondBr:
			if live(t.Cond) {
				return true
			}
		case *ir.Switch:
			if live(t.Tag) {
				return true
			}
		case *ir.Ret:
			if slices.ContainsFunc(t.Vals, live) {
				return true
			}
		}
	}
	return false
}

// Match a straight-line reduction, allowing the small extra blocks
// introduced by inlining an endian reader. Require an aligned bound and
// a two-byte stride. Checked sums and unproved loads keep the normal loop.
func wordSumLoop(head *ir.Block, branch *ir.CondBr) []*ir.Block {
	var index *ir.Local
	var limit, mask, step, current, nextIndex *ir.Value
	for _, in := range head.Instrs {
		switch x := in.(type) {
		case *ir.Load:
			if index == nil && len(x.Place.Path) == 0 && isPrim(x.Dst.Type, "usize") {
				index = x.Place.Local
				current = x.Dst
			}
		case *ir.Const:
			if x.Int == ^uint64(1) {
				mask = x.Dst
			}
		case *ir.Binary:
			if x.Op == "&" && x.R == mask {
				limit = x.Dst
			}
			if x.Dst == branch.Cond && (x.Op != "<" || x.L != current || x.R != limit) {
				return nil
			}
		case *ir.CheckOverflow, *ir.Len:
		default:
			return nil
		}
	}
	if index == nil || limit == nil {
		return nil
	}
	loop := []*ir.Block{head}
	var acc *ir.Load
	var word, widened, sum *ir.Value
	var stored, advanced bool
	b := branch.Then
	for range 6 {
		loop = append(loop, b)
		for _, in := range b.Instrs {
			switch x := in.(type) {
			case *ir.Load:
				if x.Place.Local == index {
					current = x.Dst
				}
				if x.Place.Local != nil && len(x.Place.Path) == 0 && isPrim(x.Dst.Type, "u32") {
					if acc != nil {
						return nil
					}
					acc = x
				}
			case *ir.Call:
				if word != nil || x.Intrinsic != "load_be" || len(x.Dsts) != 1 || !isPrim(x.Dsts[0].Type, "u16") {
					return nil
				}
				word = x.Dsts[0]
			case *ir.Conv:
				if x.X == word && x.To == "u32" {
					widened = x.Dst
				}
			case *ir.Const:
				if x.Int == 2 && isPrim(x.Dst.Type, "usize") {
					step = x.Dst
				}
			case *ir.Binary:
				if x.Op == "+" && x.L == current && x.R == step {
					nextIndex = x.Dst
				}
				if acc != nil && widened != nil && x.Mode == "wrapping" && x.Op == "+" &&
					(x.L == acc.Dst && x.R == widened || x.R == acc.Dst && x.L == widened) {
					sum = x.Dst
				}
			case *ir.Store:
				if x.Place.Local == nil || len(x.Place.Path) != 0 {
					return nil
				}
				if x.Place.Local == index {
					if advanced || x.Src != nextIndex {
						return nil
					}
					advanced = true
				}
				if acc != nil && x.Place.Local == acc.Place.Local {
					if stored || x.Src != sum {
						return nil
					}
					stored = true
				}
			case *ir.AccessEnd:
				if x.Release != "" {
					return nil
				}
			case *ir.CheckBounds:
				if x.Prov.Label != "proven" {
					return nil
				}
			case *ir.Len, *ir.AccessBegin, *ir.Init, *ir.CheckConv, *ir.CheckOverflow:
			default:
				return nil
			}
		}
		next, ok := b.Term.(*ir.Br)
		if !ok {
			return nil
		}
		if next.Target == head {
			if stored && advanced {
				return loop
			}
			return nil
		}
		b = next.Target
	}
	return nil
}
