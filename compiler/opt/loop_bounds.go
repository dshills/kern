package opt

import (
	"slices"

	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// For an index i that is always a multiple of a power of two S,
// i + (S-1) < n and i + S <= n both test i < (n & -S) after a
// successful addition. Keep the original arithmetic and overflow check,
// especially for i + S, which can overflow even for aligned i.
// Run after marking so the original guard still proves each byte read.
func (p *prover) alignLoopBounds(blocks []*ir.Block, headers []bool) {
	var alignment map[*ir.Local]uint64
	for _, b := range blocks {
		br, ok := b.Term.(*ir.CondBr)
		if !ok || !headers[b.ID] {
			continue
		}
		cmp, ok := p.defOf(br.Cond).(*ir.Binary)
		if !ok || (cmp.Op != "<" && cmp.Op != "<=") || !isPrim(cmp.L.Type, "usize") {
			continue
		}
		add, ok := p.defOf(cmp.L).(*ir.Binary)
		if !ok || add.Op != "+" || add.Mode != "" {
			continue
		}
		mask, ok := constU64(add.R, p.def)
		if !ok || mask == 0 {
			continue
		}
		if cmp.Op == "<=" {
			mask--
		}
		if mask == 0 || mask&(mask+1) != 0 {
			continue
		}
		idx, ok := p.defOf(add.L).(*ir.Load)
		if !ok || idx.Place.Local == nil || len(idx.Place.Path) != 0 {
			continue
		}
		if alignment == nil {
			alignment = p.indexAlignment()
		}
		if alignment[idx.Place.Local] < mask+1 {
			continue
		}
		at := slices.Index(b.Instrs, ir.Instr(cmp))
		if at < 0 {
			continue
		}
		m := &ir.Value{ID: p.f.NumValues, Type: cmp.R.Type}
		end := &ir.Value{ID: p.f.NumValues + 1, Type: cmp.R.Type}
		p.f.NumValues += 2
		b.Instrs = slices.Insert(b.Instrs, at, ir.Instr(&ir.Const{Dst: m, Int: ^mask}), ir.Instr(&ir.Binary{Dst: end, Op: "&", L: cmp.R, R: m}))
		cmp.Op, cmp.L, cmp.R = "<", add.L, end
	}
}

// The low set bit of the OR of all initial values and increments is
// their common power-of-two divisor. Reject any unknown write, including
// access through an alias. A parameter's incoming value is unknown too.
func (p *prover) indexAlignment() map[*ir.Local]uint64 {
	bits := make(map[*ir.Local]uint64)
	for _, l := range p.f.Params {
		bits[l] = 1
	}
	for _, b := range p.f.Blocks {
		for _, in := range b.Instrs {
			st, ok := in.(*ir.Store)
			if !ok || st.Place.Local == nil {
				continue
			}
			l := st.Place.Local
			if p.accessed[l] || len(st.Place.Path) != 0 {
				bits[l] = 1
				continue
			}
			v := st.Src
			if inc, ok := p.defOf(v).(*ir.Binary); ok && inc.Op == "+" && inc.Mode == "" {
				if ld, ok := p.defOf(inc.L).(*ir.Load); ok && ld.Place.Local == l && len(ld.Place.Path) == 0 {
					v = inc.R
				}
			}
			n, ok := constU64(v, p.def)
			if !ok {
				bits[l] = 1
				continue
			}
			bits[l] |= n
		}
	}
	for l, n := range bits {
		bits[l] = n & -n
	}
	return bits
}

func isPrim(t resolve.Type, name string) bool {
	p, ok := t.(*resolve.Prim)
	return ok && p.Name == name
}
