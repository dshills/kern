package opt

import (
	"math"
	"runtime"
	"sync"

	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// HoistChecks lifts loop-body bounds checks that execute on iteration 0
// before any observable side effect into a pre-loop check guarded by the
// loop header's own condition, whenever every loop-body update to the
// indexed local preserves the bound established by the check (loop-invariant,
// monotone decreasing via checked unsigned subtraction, or constant-bounded
// below the array length via mask/remainder). Prove then marks the in-loop
// check proven so the native backend omits it from the hot loop, while the
// pre-loop check preserves exact trap kind, span, and zero-iteration
// semantics (specs/prove-guards, ADR-008).
func HoistChecks(mod *ir.Module) {
	var todo []*ir.Func
	for _, f := range mod.Funcs {
		if f.Entry == nil || f.Intrinsic || f.Extern != "" || f.Inlined || !hasBoundsCheck(f) {
			continue
		}
		todo = append(todo, f)
	}
	if len(todo) < 8 || runtime.NumCPU() < 2 {
		for _, f := range todo {
			hoistChecksIn(f)
		}
		return
	}
	workers := runtime.NumCPU()
	if workers > len(todo) {
		workers = len(todo)
	}
	jobs := make(chan *ir.Func, len(todo))
	for _, f := range todo {
		jobs <- f
	}
	close(jobs)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range jobs {
				hoistChecksIn(f)
			}
		}()
	}
	wg.Wait()
}

func hoistChecksIn(f *ir.Func) {
	nb := 0
	for _, b := range f.Blocks {
		if b.ID+1 > nb {
			nb = b.ID + 1
		}
	}
	rpo := postorder(f.Entry, nb)
	if len(rpo) < 2 {
		return
	}
	inRPO := make([]bool, nb)
	order := make([]int, nb)
	for i, b := range rpo {
		inRPO[b.ID] = true
		order[b.ID] = i
	}
	preds := make([][]*ir.Block, nb)
	for _, b := range rpo {
		for _, s := range successors(b.Term) {
			if inRPO[s.ID] {
				preds[s.ID] = append(preds[s.ID], b)
			}
		}
	}
	idom := computeIdom(f.Entry, rpo, order, preds, nb)
	dom := func(a, b *ir.Block) bool {
		if a.ID >= nb || b.ID >= nb {
			return a == b
		}
		for cur := b; cur != nil; cur = idom[cur.ID] {
			if cur == a {
				return true
			}
			if cur == f.Entry {
				break
			}
		}
		return false
	}

	// Precompute defining block & instruction for every value, and which
	// locals ever have an access opened on them in f.
	defBlock := make([]*ir.Block, f.NumValues)
	defInstr := make([]ir.Instr, f.NumValues)
	fnAccessed := map[*ir.Local]bool{}
	fnEdited := map[*ir.Local]bool{}
	reborrow := map[*ir.Value]ir.Place{}
	for _, b := range rpo {
		for _, in := range b.Instrs {
			for _, d := range defs(in) {
				if d.ID >= 0 && d.ID < len(defBlock) {
					defBlock[d.ID] = b
					defInstr[d.ID] = in
				}
			}
			if ab, ok := in.(*ir.AccessBegin); ok {
				reborrow[ab.Dst] = ab.Place
				pl := resolvePlace(ab.Place, reborrow)
				if pl.Local != nil {
					fnAccessed[pl.Local] = true
					if ab.Edit || resolve.IsInterior(pl.Local.Type) {
						fnEdited[pl.Local] = true
					}
				}
			}
		}
	}
	strictDomVal := func(v *ir.Value, h *ir.Block) bool {
		if v == nil || v.ID < 0 || v.ID >= len(defBlock) {
			return false
		}
		db := defBlock[v.ID]
		return db != nil && db != h && dom(db, h)
	}

	nextID := nb
	for _, h := range rpo {
		if h == f.Entry {
			continue
		}
		var entries, backs []*ir.Block
		for _, pr := range preds[h.ID] {
			if dom(h, pr) {
				backs = append(backs, pr)
			} else {
				entries = append(entries, pr)
			}
		}
		if len(entries) == 0 || len(backs) == 0 {
			continue
		}
		cb, ok := h.Term.(*ir.CondBr)
		if !ok || cb.Then == cb.Else {
			continue
		}
		// Collect natural loop blocks (those reaching any back edge without passing h).
		loopBlocks := map[*ir.Block]bool{h: true}
		work := append([]*ir.Block(nil), backs...)
		for len(work) > 0 {
			cur := work[len(work)-1]
			work = work[:len(work)-1]
			if loopBlocks[cur] {
				continue
			}
			loopBlocks[cur] = true
			for _, pr := range preds[cur.ID] {
				if !loopBlocks[pr] {
					work = append(work, pr)
				}
			}
		}
		var body, exit *ir.Block
		bodyOnThen := false
		switch {
		case loopBlocks[cb.Then] && !loopBlocks[cb.Else]:
			body, exit, bodyOnThen = cb.Then, cb.Else, true
		case loopBlocks[cb.Else] && !loopBlocks[cb.Then]:
			body, exit, bodyOnThen = cb.Else, cb.Then, false
		default:
			continue
		}
		if !isPureHeader(h, cb.Cond, strictDomVal) {
			continue
		}

		// Analyze stores/moves/drops of locals within the loop.
		unsafeLocal := map[*ir.Local]bool{}
		loopStores := map[*ir.Local][]*ir.Store{}
		storeBlock := map[*ir.Store]*ir.Block{}
		for lb := range loopBlocks {
			for _, in := range lb.Instrs {
				switch x := in.(type) {
				case *ir.Store:
					if x.Place.Local != nil {
						if len(x.Place.Path) > 0 {
							unsafeLocal[x.Place.Local] = true
						} else {
							loopStores[x.Place.Local] = append(loopStores[x.Place.Local], x)
							storeBlock[x] = lb
						}
					}
				case *ir.Move:
					if x.Src.Local != nil {
						unsafeLocal[x.Src.Local] = true
					}
				case *ir.Drop:
					if x.Place.Local != nil {
						unsafeLocal[x.Place.Local] = true
					}
				}
			}
		}

		// Scan the leading trap-order-preserving prefix of body.
		writtenLocal := map[*ir.Local]bool{}
		clonable := map[*ir.Value]bool{}
		avail := func(v *ir.Value) bool {
			return clonable[v] || strictDomVal(v, h)
		}
		allAvail := func(in ir.Instr) bool {
			for _, u := range uses(in) {
				if !avail(u) {
					return false
				}
			}
			return true
		}
		isPrefixCheck := make([]bool, len(body.Instrs))
		lastBeneficial := -1

	scan:
		for idx, in := range body.Instrs {
			switch x := in.(type) {
			case *ir.Const:
				clonable[x.Dst] = true
			case *ir.Unary:
				if allAvail(in) {
					clonable[x.Dst] = true
				}
			case *ir.Binary:
				if allAvail(in) {
					clonable[x.Dst] = true
				}
			case *ir.Conv:
				if allAvail(in) {
					clonable[x.Dst] = true
				}
			case *ir.Load:
				if x.Place.Local != nil && len(x.Place.Path) == 0 && !writtenLocal[x.Place.Local] {
					clonable[x.Dst] = true
				}
				// Loads through an access or indexed array are pure reads (bounds
				// already checked above) and not cloned unless needed; skipping is safe.
			case *ir.Len:
				if allAvail(in) {
					if x.Place.Local == nil || !writtenLocal[x.Place.Local] {
						clonable[x.Dst] = true
					}
				}
			case *ir.Store:
				if x.Place.Local != nil && len(x.Place.Path) == 0 && !fnAccessed[x.Place.Local] {
					writtenLocal[x.Place.Local] = true
					continue
				}
				break scan
			case *ir.Init:
				if x.Place.Local != nil && !fnAccessed[x.Place.Local] {
					writtenLocal[x.Place.Local] = true
					continue
				}
				break scan
			case *ir.CheckOverflow, *ir.CheckConv:
				if !allAvail(in) {
					break scan
				}
				isPrefixCheck[idx] = true
			case *ir.CheckBounds:
				if x.Index == nil || !allAvail(in) {
					break scan
				}
				isPrefixCheck[idx] = true
				if x.Prov.Label == "proven" {
					continue
				}
				arrLen, ok := constArrayLen(x.Len, defInstr, reborrow)
				if !ok || arrLen == 0 {
					continue
				}
				loc, off, ok := indexLocalOffset(x.Index, defInstr, body, writtenLocal)
				if !ok {
					continue
				}
				if hoistBeneficial(loc, off, arrLen, fnEdited, unsafeLocal, loopStores, storeBlock, defInstr) {
					lastBeneficial = idx
				}
			default:
				break scan
			}
		}
		if lastBeneficial < 0 {
			continue
		}

		// Compute minimal needed subset of body.Instrs[:lastBeneficial+1]
		// preserving every prefix check in exact order.
		needed := make([]bool, lastBeneficial+1)
		defIdxInBody := map[*ir.Value]int{}
		for i := 0; i <= lastBeneficial; i++ {
			for _, d := range defs(body.Instrs[i]) {
				defIdxInBody[d] = i
			}
			if isPrefixCheck[i] {
				needed[i] = true
			}
		}
		for i := lastBeneficial; i >= 0; i-- {
			if !needed[i] {
				continue
			}
			for _, u := range uses(body.Instrs[i]) {
				if di, ok := defIdxInBody[u]; ok {
					needed[di] = true
				}
			}
		}

		guard := &ir.Block{ID: nextID, Name: "hoist.guard", File: h.File}
		pre := &ir.Block{ID: nextID + 1, Name: "hoist.pre", File: body.File}
		nextID += 2

		vmap := map[*ir.Value]*ir.Value{}
		remap := func(v *ir.Value) *ir.Value {
			if nv, ok := vmap[v]; ok {
				return nv
			}
			return v
		}
		newVal := func(v *ir.Value) *ir.Value {
			nv := &ir.Value{ID: f.NumValues, Type: v.Type}
			f.NumValues++
			vmap[v] = nv
			return nv
		}

		for _, in := range h.Instrs {
			guard.Instrs = append(guard.Instrs, clonePureInstr(in, remap, newVal))
		}
		if bodyOnThen {
			guard.Term = &ir.CondBr{Cond: remap(cb.Cond), Then: pre, Else: exit}
		} else {
			guard.Term = &ir.CondBr{Cond: remap(cb.Cond), Then: exit, Else: pre}
		}

		vmap = map[*ir.Value]*ir.Value{}
		for i := 0; i <= lastBeneficial; i++ {
			if !needed[i] {
				continue
			}
			pre.Instrs = append(pre.Instrs, clonePureInstr(body.Instrs[i], remap, newVal))
		}
		pre.Term = &ir.Br{Target: h}

		for _, e := range entries {
			replaceTermTarget(e.Term, h, guard)
		}
		if exit.ID < nb && inRPO[exit.ID] {
			preds[exit.ID] = append(preds[exit.ID], guard)
		}
		f.Blocks = append(f.Blocks, guard, pre)
	}
}

// computeIdom computes immediate dominators (Cooper-Harvey-Kennedy).
func computeIdom(entry *ir.Block, rpo []*ir.Block, order []int, preds [][]*ir.Block, nb int) []*ir.Block {
	idom := make([]*ir.Block, nb)
	idom[entry.ID] = entry
	intersect := func(b1, b2 *ir.Block) *ir.Block {
		f1, f2 := b1, b2
		for f1 != f2 {
			for order[f1.ID] > order[f2.ID] {
				f1 = idom[f1.ID]
			}
			for order[f2.ID] > order[f1.ID] {
				f2 = idom[f2.ID]
			}
		}
		return f1
	}
	changed := true
	for changed {
		changed = false
		for _, b := range rpo {
			if b == entry {
				continue
			}
			var newIdom *ir.Block
			for _, p := range preds[b.ID] {
				if idom[p.ID] == nil {
					continue
				}
				if newIdom == nil {
					newIdom = p
				} else {
					newIdom = intersect(p, newIdom)
				}
			}
			if newIdom != nil && idom[b.ID] != newIdom {
				idom[b.ID] = newIdom
				changed = true
			}
		}
	}
	return idom
}

func resolvePlace(pl ir.Place, reborrow map[*ir.Value]ir.Place) ir.Place {
	for pl.Access != nil {
		base, ok := reborrow[pl.Access]
		if !ok {
			return pl
		}
		path := append(append([]ir.PathElem(nil), base.Path...), pl.Path...)
		pl = ir.Place{Local: base.Local, Access: base.Access, Global: base.Global, Path: path}
	}
	return pl
}

// isPureHeader reports whether h computes its branch condition using only
// non-trapping, side-effect-free instructions whose external operands
// strictly dominate h.
func isPureHeader(h *ir.Block, cond *ir.Value, strictDomVal func(*ir.Value, *ir.Block) bool) bool {
	inH := map[*ir.Value]bool{}
	avail := func(v *ir.Value) bool { return inH[v] || strictDomVal(v, h) }
	for _, in := range h.Instrs {
		for _, u := range uses(in) {
			if !avail(u) {
				return false
			}
		}
		switch x := in.(type) {
		case *ir.Const:
			inH[x.Dst] = true
		case *ir.Load:
			if x.Place.Local == nil || len(x.Place.Path) > 0 {
				return false
			}
			inH[x.Dst] = true
		case *ir.Len:
			inH[x.Dst] = true
		case *ir.Unary:
			if x.Op != "!" && x.Op != "~" {
				return false
			}
			inH[x.Dst] = true
		case *ir.Binary:
			if x.Mode == "" && !isNonTrappingBinOp(x.Op) {
				return false
			}
			inH[x.Dst] = true
		default:
			return false
		}
	}
	return avail(cond)
}

func isNonTrappingBinOp(op string) bool {
	switch op {
	case "==", "!=", "<", "<=", ">", ">=", "&", "|", "^":
		return true
	}
	return false
}

func constArrayLen(v *ir.Value, defInstr []ir.Instr, reborrow map[*ir.Value]ir.Place) (uint64, bool) {
	if v == nil || v.ID < 0 || v.ID >= len(defInstr) {
		return 0, false
	}
	ln, ok := defInstr[v.ID].(*ir.Len)
	if !ok {
		return 0, false
	}
	return arrayLen(resolvePlace(ln.Place, reborrow))
}

// indexLocalOffset decomposes an index computed in body as load(loc) + off
// via checked unsigned constant addition/subtraction.
func indexLocalOffset(v *ir.Value, defInstr []ir.Instr, body *ir.Block, writtenLocal map[*ir.Local]bool) (*ir.Local, int64, bool) {
	if v == nil || v.ID < 0 || v.ID >= len(defInstr) {
		return nil, 0, false
	}
	inBlock := map[*ir.Value]bool{}
	for _, in := range body.Instrs {
		for _, d := range defs(in) {
			inBlock[d] = true
		}
	}
	var walk func(x *ir.Value, depth int) (*ir.Local, int64, bool)
	walk = func(x *ir.Value, depth int) (*ir.Local, int64, bool) {
		if x == nil || depth > 8 || !inBlock[x] || x.ID < 0 || x.ID >= len(defInstr) {
			return nil, 0, false
		}
		switch d := defInstr[x.ID].(type) {
		case *ir.Load:
			if d.Place.Local != nil && len(d.Place.Path) == 0 && !writtenLocal[d.Place.Local] && unsigned(x.Type) {
				return d.Place.Local, 0, true
			}
		case *ir.Binary:
			if (d.Op == "+" || d.Op == "-") && d.Mode == "" && unsigned(d.L.Type) {
				var other *ir.Value
				var k uint64
				if c, ok := constU64(d.R, defInstr); ok {
					other, k = d.L, c
				} else if d.Op == "+" {
					if c, ok := constU64(d.L, defInstr); ok {
						other, k = d.R, c
					}
				}
				if other != nil && k <= 1<<62 {
					loc, off, ok := walk(other, depth+1)
					if !ok {
						return nil, 0, false
					}
					delta := int64(k) //nolint:gosec // bounded above
					if d.Op == "-" {
						delta = -delta
					}
					sum := off + delta
					if (delta >= 0 && sum >= off) || (delta < 0 && sum < off) {
						return loc, sum, true
					}
				}
			}
		}
		return nil, 0, false
	}
	return walk(v, 0)
}

func constU64(v *ir.Value, defInstr []ir.Instr) (uint64, bool) {
	if v == nil || v.ID < 0 || v.ID >= len(defInstr) {
		return 0, false
	}
	c, ok := defInstr[v.ID].(*ir.Const)
	if !ok || c.Neg || c.Bool || c.Unit || c.Bytes != nil || !unsigned(v.Type) || c.Int > 1<<62 {
		return 0, false
	}
	return c.Int, true
}

// hoistBeneficial reports whether every loop-body store to loc preserves the
// constant array bound established by checking loc + off < arrLen on iter 0.
func hoistBeneficial(loc *ir.Local, off int64, arrLen uint64, fnEdited, unsafeLocal map[*ir.Local]bool, loopStores map[*ir.Local][]*ir.Store, storeBlock map[*ir.Store]*ir.Block, defInstr []ir.Instr) bool {
	if fnEdited[loc] || unsafeLocal[loc] {
		return false
	}
	for _, st := range loopStores[loc] {
		if isMonotoneSub(st, loc, storeBlock[st], defInstr) {
			continue
		}
		if ub, ok := staticUpper(st.Src, defInstr, 0); ok {
			m := ub
			if off > 0 {
				if ub > math.MaxUint64-uint64(off) {
					return false
				}
				m = ub + uint64(off)
			} else if off < 0 {
				d := uint64(-off)
				if d <= ub {
					m = ub - d
				} else {
					m = 0
				}
			}
			if m < arrLen {
				continue
			}
		}
		return false
	}
	return true
}

// isMonotoneSub reports whether st writes checked unsigned (load(loc) - r)
// with the load in the same block and no intervening store to loc.
func isMonotoneSub(st *ir.Store, loc *ir.Local, b *ir.Block, defInstr []ir.Instr) bool {
	if st.Src == nil || st.Src.ID < 0 || st.Src.ID >= len(defInstr) {
		return false
	}
	bin, ok := defInstr[st.Src.ID].(*ir.Binary)
	if !ok || bin.Op != "-" || bin.Mode != "" || !unsigned(bin.Dst.Type) {
		return false
	}
	if bin.L == nil || bin.L.ID < 0 || bin.L.ID >= len(defInstr) {
		return false
	}
	ld, ok := defInstr[bin.L.ID].(*ir.Load)
	if !ok || ld.Place.Local != loc || len(ld.Place.Path) != 0 {
		return false
	}
	seenLoad := false
	for _, in := range b.Instrs {
		if in == ld {
			seenLoad = true
			continue
		}
		if in == st {
			return seenLoad
		}
		if seenLoad {
			if other, ok := in.(*ir.Store); ok && other.Place.Local == loc {
				return false
			}
		}
	}
	return false
}

// staticUpper computes a context-independent constant upper bound for v.
func staticUpper(v *ir.Value, defInstr []ir.Instr, depth int) (uint64, bool) {
	if v == nil || depth > 16 || v.ID < 0 || v.ID >= len(defInstr) {
		return 0, false
	}
	if c, ok := constU64(v, defInstr); ok {
		return c, true
	}
	switch d := defInstr[v.ID].(type) {
	case *ir.Binary:
		if !unsigned(d.Dst.Type) {
			return 0, false
		}
		switch d.Op {
		case "&":
			a, oka := staticUpper(d.L, defInstr, depth+1)
			b, okb := staticUpper(d.R, defInstr, depth+1)
			switch {
			case oka && okb:
				return min(a, b), true
			case oka:
				return a, true
			case okb:
				return b, true
			}
		case "%":
			if c, ok := constU64(d.R, defInstr); ok && c >= 1 {
				if a, ok := staticUpper(d.L, defInstr, depth+1); ok && a < c-1 {
					return a, true
				}
				return c - 1, true
			}
		case "-":
			if d.Mode == "" {
				if a, ok := staticUpper(d.L, defInstr, depth+1); ok {
					if b, ok := constU64(d.R, defInstr); ok {
						if b <= a {
							return a - b, true
						}
						return 0, true
					}
					return a, true
				}
			}
		}
	case *ir.Conv:
		if unsigned(d.Dst.Type) && unsigned(d.X.Type) {
			return staticUpper(d.X, defInstr, depth+1)
		}
	}
	return 0, false
}

func clonePureInstr(in ir.Instr, remap, newVal func(*ir.Value) *ir.Value) ir.Instr {
	remapPlace := func(pl ir.Place) ir.Place {
		out := ir.Place{Local: pl.Local, Global: pl.Global}
		if pl.Access != nil {
			out.Access = remap(pl.Access)
		}
		if len(pl.Path) > 0 {
			out.Path = make([]ir.PathElem, len(pl.Path))
			for i, e := range pl.Path {
				pe := e
				if pe.Index != nil {
					pe.Index = remap(pe.Index)
				}
				if pe.Lo != nil {
					pe.Lo = remap(pe.Lo)
				}
				if pe.Hi != nil {
					pe.Hi = remap(pe.Hi)
				}
				out.Path[i] = pe
			}
		}
		return out
	}
	switch x := in.(type) {
	case *ir.Const:
		c := *x
		c.Dst = newVal(x.Dst)
		return &c
	case *ir.Load:
		return &ir.Load{Dst: newVal(x.Dst), Place: remapPlace(x.Place), Pos: x.Pos}
	case *ir.Len:
		return &ir.Len{Dst: newVal(x.Dst), Place: remapPlace(x.Place)}
	case *ir.Unary:
		return &ir.Unary{Dst: newVal(x.Dst), Op: x.Op, X: remap(x.X)}
	case *ir.Binary:
		return &ir.Binary{Dst: newVal(x.Dst), Op: x.Op, Mode: x.Mode, L: remap(x.L), R: remap(x.R)}
	case *ir.Conv:
		return &ir.Conv{Dst: newVal(x.Dst), To: x.To, X: remap(x.X), Truncate: x.Truncate, Saturate: x.Saturate}
	case *ir.CheckBounds:
		cb := &ir.CheckBounds{Len: remap(x.Len), Prov: x.Prov, Pos: x.Pos}
		if x.Index != nil {
			cb.Index = remap(x.Index)
		}
		if x.Lo != nil {
			cb.Lo = remap(x.Lo)
		}
		if x.Hi != nil {
			cb.Hi = remap(x.Hi)
		}
		return cb
	case *ir.CheckOverflow:
		co := &ir.CheckOverflow{Op: x.Op, L: remap(x.L), Type: x.Type, Prov: x.Prov, Pos: x.Pos}
		if x.R != nil {
			co.R = remap(x.R)
		}
		return co
	case *ir.CheckConv:
		return &ir.CheckConv{X: remap(x.X), To: x.To, Prov: x.Prov, Pos: x.Pos}
	}
	panic("hoist: unexpected instruction kind")
}

func replaceTermTarget(t ir.Term, old, nw *ir.Block) {
	switch x := t.(type) {
	case *ir.Br:
		if x.Target == old {
			x.Target = nw
		}
	case *ir.CondBr:
		if x.Then == old {
			x.Then = nw
		}
		if x.Else == old {
			x.Else = nw
		}
	case *ir.Switch:
		for k, b := range x.Cases {
			if b == old {
				x.Cases[k] = nw
			}
		}
		if x.Default == old {
			x.Default = nw
		}
	}
}
