package llvm

import (
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// A large match can repeat the same computation with different immediates.
// Share pairs of such arms before LLVM has to promote their locals, build
// PHIs at the common exit and run instruction selection on both copies.
// Only the emitted labels change. The validated IR stays intact.
type armChoice struct {
	tag   *ir.Value
	key   int
	other *ir.Const
}

func (fe *fnEmit) selectArmConstant(x *ir.Const, c armChoice) {
	fe.constant(c.other)
	test, sel := fe.next("t"), fe.next("t")
	fe.emit("%s = icmp eq i32 %s, %d", test, fe.v(c.tag), c.key)
	ty := fe.e.lty(x.Dst.Type)
	fe.emit("%s = select i1 %s, %s %s, %s %s", sel, test, ty, fe.v(x.Dst), ty, fe.v(c.other.Dst))
	fe.vals[x.Dst] = sel
}

func (fe *fnEmit) shareArms() (map[*ir.Block]bool, map[*ir.Const]armChoice) {
	if !fe.e.opts.Release || fe.e.opts.Freestanding || fe.e.dbg != nil || fe.e.rec != nil || len(fe.f.Blocks) < 8 {
		return nil, nil
	}
	var switches []*ir.Switch
	for _, b := range fe.f.Blocks {
		if sw, ok := b.Term.(*ir.Switch); ok && len(sw.Cases) >= 8 {
			switches = append(switches, sw)
		}
	}
	if len(switches) == 0 {
		return nil, nil
	}
	edges := map[*ir.Block]int{fe.f.Entry: 1}
	for _, b := range fe.f.Blocks {
		switch t := b.Term.(type) {
		case *ir.Br:
			edges[t.Target]++
		case *ir.CondBr:
			edges[t.Then]++
			edges[t.Else]++
		case *ir.Switch:
			edges[t.Default]++
			for _, c := range t.Cases {
				edges[c]++
			}
		}
	}
	skip := map[*ir.Block]bool{}
	choices := map[*ir.Const]armChoice{}
	for _, sw := range switches {
		var keys []int
		for k := range sw.Cases {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		// Try one previous candidate per leading load to bound the work
		// even for a switch with thousands of nearly identical cases.
		prev := map[*ir.Local]int{}
		for _, k := range keys {
			b := sw.Cases[k]
			if len(b.Instrs) == 0 {
				continue
			}
			load, ok := b.Instrs[0].(*ir.Load)
			if !ok || load.Place.Local == nil {
				continue
			}
			l := load.Place.Local
			j, found := prev[l]
			prev[l] = k
			if !found {
				continue
			}
			a := sw.Cases[j]
			left, exit := armBlocks(a, edges)
			right, end := armBlocks(b, edges)
			if exit == nil || exit != end || len(left) != len(right) {
				continue
			}
			m := armMatch{fe: fe, vals: map[*ir.Value]*ir.Value{}}
			if !m.same(left, right) {
				continue
			}
			fe.labels[b] = fe.labels[a]
			for _, block := range right {
				skip[block] = true
			}
			if m.x != nil {
				choices[m.x] = armChoice{sw.Tag, j, m.y}
			}
			delete(prev, l)
		}
	}
	return skip, choices
}

// Accept a single block or a diamond with a private join. Count edges,
// including default and duplicate case targets, so no other path can
// enter a removed block. Both arms must go to the same continuation.
// Neither can dominate that continuation, so SSA results cannot escape.
func armBlocks(b *ir.Block, edges map[*ir.Block]int) ([]*ir.Block, *ir.Block) {
	if edges[b] != 1 {
		return nil, nil
	}
	if next, ok := b.Term.(*ir.Br); ok {
		return []*ir.Block{b}, next.Target
	}
	c, ok := b.Term.(*ir.CondBr)
	if !ok || edges[c.Then] != 1 || edges[c.Else] != 1 {
		return nil, nil
	}
	t, ok1 := c.Then.Term.(*ir.Br)
	e, ok2 := c.Else.Term.(*ir.Br)
	if !ok1 || !ok2 || t.Target != e.Target || edges[t.Target] != 2 {
		return nil, nil
	}
	exit, ok := t.Target.Term.(*ir.Br)
	if !ok {
		return nil, nil
	}
	return []*ir.Block{b, c.Then, c.Else, t.Target}, exit.Target
}

type armMatch struct {
	fe           *fnEmit
	vals         map[*ir.Value]*ir.Value
	x, y         *ir.Const
	local, other *ir.Local
	refs         int
}

func (m *armMatch) same(a, b []*ir.Block) bool {
	for k, block := range a {
		if len(block.Instrs) != len(b[k].Instrs) {
			return false
		}
		for j, x := range block.Instrs {
			if !m.instr(x, b[k].Instrs[j], k == 0) {
				return false
			}
		}
		if c, ok := block.Term.(*ir.CondBr); ok && m.vals[c.Cond] != b[k].Term.(*ir.CondBr).Cond {
			return false
		}
	}
	return m.local == nil || m.refs == m.fe.ssa.refs[m.local] && m.refs == m.fe.ssa.refs[m.other]
}

func (m *armMatch) def(a, b *ir.Value) bool {
	m.vals[a] = b
	return resolve.Identical(a.Type, b.Type)
}

func (m *armMatch) place(a, b ir.Place, firstStore bool) bool {
	if a.Local == nil || b.Local == nil || len(a.Path) != len(b.Path) {
		return false
	}
	if a.Local != b.Local {
		// Allow one private integer temporary, initialized before any
		// reads. All references on both sides must be accounted for.
		if m.local == nil && firstStore && a.Local.Conv == ast.ConvValue && b.Local.Conv == ast.ConvValue &&
			resolve.IsInteger(a.Local.Type) && resolve.Identical(a.Local.Type, b.Local.Type) &&
			!isParam(m.fe.f, a.Local) && !isParam(m.fe.f, b.Local) {
			m.local, m.other = a.Local, b.Local
		}
		if a.Local != m.local || b.Local != m.other || len(a.Path) != 0 {
			return false
		}
		m.refs++
	}
	for k, p := range a.Path {
		q := b.Path[k]
		if p.Kind != ir.PathIndex || q.Kind != ir.PathIndex || m.vals[p.Index] != q.Index {
			return false
		}
	}
	return true
}

// Whitelist instructions whose source position cannot affect diagnostics.
// In particular, a runtime check or a library call prevents sharing.
func (m *armMatch) instr(a, b ir.Instr, entry bool) bool {
	switch x := a.(type) {
	case *ir.Const:
		y, ok := b.(*ir.Const)
		if !ok || !resolve.IsInteger(x.Dst.Type) || !m.def(x.Dst, y.Dst) {
			return false
		}
		if x.Int != y.Int || x.Neg != y.Neg {
			if m.x != nil {
				return false
			}
			m.x, m.y = x, y
		}
		return true
	case *ir.Binary:
		y, ok := b.(*ir.Binary)
		return ok && x.Op == y.Op && x.Mode == y.Mode && m.vals[x.L] == y.L && m.vals[x.R] == y.R && m.def(x.Dst, y.Dst)
	case *ir.Load:
		y, ok := b.(*ir.Load)
		return ok && m.place(x.Place, y.Place, false) && m.def(x.Dst, y.Dst)
	case *ir.Store:
		y, ok := b.(*ir.Store)
		return ok && m.vals[x.Src] == y.Src && m.place(x.Place, y.Place, entry)
	case *ir.Init:
		// Init only affects validation.
		_, ok := b.(*ir.Init)
		return ok
	case *ir.Len:
		y, ok := b.(*ir.Len)
		return ok && m.place(x.Place, y.Place, false) && m.def(x.Dst, y.Dst)
	case *ir.CheckBounds:
		y, ok := b.(*ir.CheckBounds)
		return ok && x.Prov.Label == "proven" && y.Prov.Label == "proven"
	case *ir.Call:
		y, ok := b.(*ir.Call)
		if !ok || x.Fn != nil || y.Fn != nil || x.Intrinsic != "" || y.Intrinsic != "" ||
			x.Callee != y.Callee || len(x.Dsts) != 1 || len(y.Dsts) != 1 {
			return false
		}
		g := m.fe.e.mod.Func(x.Callee)
		return g != nil && !g.Library && !g.Intrinsic && g.Extern == "" && g.Entry != nil &&
			slices.EqualFunc(x.Args, y.Args, func(u, v *ir.Value) bool { return m.vals[u] == v }) && m.def(x.Dsts[0], y.Dsts[0])
	}
	return false
}
