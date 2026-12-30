// Package opt holds the IR-to-IR passes that run after lowering (PLAN.md
// Phase 6): inlining of small leaf functions, so that the lowering's proof
// facts can reach across calls. The passes keep every §7 invariant;
// ir.Validate must pass after each of them.
package opt

import (
	"fmt"
	"sort"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// MaxCalleeSize is the largest callee the inliner copies: its size, the
// number of instructions over its blocks plus one per block for the
// terminator, as the function was lowered, before the pass inlined the
// callee's own callees into it. Judging the callee as written keeps the
// callees-first order from defeating the limit: a small function that
// absorbs two small helpers is still the small function the limit was
// set for, and what its copies cost the caller is bounded by MaxGrowth.
// Counting blocks keeps a chain of empty functions that call their
// predecessor twice from doubling the caller's control flow at every
// step. A callee with a loop is judged like any other, except that it is
// not copied into a call site that lies inside a loop of the caller: a
// loop nested by the copy ran slower than clang's own inlining of the
// same function (page_frame_allocator's alloc_frame), while a loop copied
// into straight-line code let clang see through it (hash_table's probe,
// 61, which the first inliner's limit of 48 and loop exclusion kept out;
// docs/reports/inliner-loops.md).
var MaxCalleeSize = 64

// MaxGrowth bounds the net instruction growth of one function through
// inlining, measured on the callee as it is when copied; a site whose
// rewrite would exceed it stays a call, as do every later site in that
// function.
var MaxGrowth = 512

// InlineSingleSite admits a callee of any size at its only call site
// when nothing else references it. The copy replaces the body, so the
// module does not grow by it, and for the same reason the copy is not
// charged against the caller's MaxGrowth: charging it would starve the
// small helpers at the sites after it (docs/reports/inliner-sizing.md
// has the measurement). The callee is otherwise judged like any other
// (no out parameters, a returned access only as accessRetOK allows, not
// recursive, not library).
// A callee declared in another file is judged like any other: the copied
// blocks carry its file (specs/cross-file-inlining/SPEC.md).
var InlineSingleSite = true

// MaxCallerSize bounds a function's size through single-site copies: a
// single-site callee is outside MaxGrowth only while the caller's size
// after the copy stays within it (past that, the site is judged by the
// budget like any other). Without the bound a chain of functions each
// calling its predecessor once would be copied level by level into its
// last member, quadratic work in the chain's length; with it the work
// is linear in the module's size.
var MaxCallerSize = 2048

// MaxPureCalleeExpansion bounds module-wide duplication of a multi-site pure
// callee (one with no bounds checks and no access parameters or returns).
// Inlining such a callee cannot expose any bounds-check proof facts to Prove,
// so duplicating a high-fan-in utility helper thousands of times before LLVM
// only bloats IR and slows optimization; LLVM's own cost-modeled inliner still
// handles it within each codegen unit.
var MaxPureCalleeExpansion = 4096

// A loop shared by many specializations is expensive to optimize in
// every caller, even when each copy fits easily within MaxGrowth.
// Count distinct callers so repeated uses in one function still get
// the usual per-caller budget. Straight-line helpers remain eligible
// inside the shared loop (docs/reports/compile-time.md).
const sharedLoopCallers = 16

// Inline rewrites every eligible direct call site of the module (PLAN.md
// 6.2, 6.3), callees before callers, and marks the functions nothing
// references afterwards as Inlined. The result is a function of the module
// alone: functions are visited in a deterministic order and a function's
// call sites in block then instruction order.
func Inline(mod *ir.Module) {
	funcs := append([]*ir.Func(nil), mod.Funcs...)
	sort.Slice(funcs, func(i, j int) bool { return funcs[i].Name < funcs[j].Name })
	sites, callers := callSites(mod, funcs)
	cold := coldGrowthFuncs(mod, funcs, sites)
	for g := range cold {
		g.Cold = true
	}
	in := &inliner{
		mod:       mod,
		recursive: recursiveFuncsSkip(mod, funcs, cold),
		sizes:     make(map[*ir.Func]int, len(funcs)),
		sites:     sites,
		cold:      cold,
		loops:     make(map[*ir.Func]bool, len(funcs)),
		shared:    make(map[*ir.Func]bool),
	}
	for _, f := range funcs {
		sz := size(f)
		in.sizes[f] = sz
		if sites[f] > 1 && sites[f]*sz > MaxPureCalleeExpansion && isPureNoCheck(f) {
			in.shared[f] = true
		}
	}
	for _, f := range callOrderSkip(mod, funcs, cold) {
		if f.Entry == nil {
			continue
		}
		in.inlineInto(f)
		// Check after rewriting so a loop absorbed from a single-site
		// helper also counts. Callees precede callers.
		if callers[f] >= sharedLoopCallers && in.hasLoopCached(f) {
			in.shared[f] = true
		}
	}
	markInlined(mod, funcs)
}

// inliner holds what the pass decides eligibility from, recorded before
// any function is rewritten: the functions in recursive components, every
// function's size as lowered, its direct call sites over the module, and
// any detected cold growth slow paths.
type inliner struct {
	mod       *ir.Module
	recursive map[*ir.Func]bool
	sizes     map[*ir.Func]int // size as lowered, before the pass
	sites     map[*ir.Func]int // direct call sites as lowered; -1 when otherwise referenced
	cold      map[*ir.Func]bool
	loops     map[*ir.Func]bool
	rawWr     map[*ir.Func]bool
	shared    map[*ir.Func]bool
}

// isPureNoCheck reports whether g contains no bounds checks and takes/returns
// no accesses, so pre-LLVM inlining of g cannot expose proof facts to Prove.
func isPureNoCheck(g *ir.Func) bool {
	if g.Entry == nil {
		return false
	}
	for _, p := range g.Params {
		if p.Conv == ast.ConvView || p.Conv == ast.ConvEdit || p.Conv == ast.ConvOut {
			return false
		}
		if _, isAcc := p.Type.(*resolve.Access); isAcc {
			return false
		}
	}
	for _, r := range g.Rets {
		if _, isAcc := r.(*resolve.Access); isAcc {
			return false
		}
	}
	return !hasBoundsCheck(g)
}

func (in *inliner) hasLoopCached(g *ir.Func) bool {
	if v, ok := in.loops[g]; ok {
		return v
	}
	v := hasLoop(g)
	in.loops[g] = v
	return v
}

// callSites counts each function's direct call sites and distinct callers as
// lowered. A function the module also references another way, by
// func_ref, as a release function, as the entry, a destructor or an
// exported symbol, keeps its body whatever the pass does at its calls, so
// it counts as referenced (-1) rather than called.
func callSites(mod *ir.Module, funcs []*ir.Func) (sites, callers map[*ir.Func]int) {
	sites = map[*ir.Func]int{}
	callers = map[*ir.Func]int{}
	last := map[*ir.Func]*ir.Func{}
	referenced := roots(mod)
	for _, f := range funcs {
		if f.Release != "" {
			referenced[f.Release] = true
		}
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				switch i := in.(type) {
				case *ir.Call:
					if i.Fn == nil && i.Intrinsic == "" {
						if g := mod.Func(i.Callee); g != nil {
							sites[g]++
							if last[g] != f {
								callers[g]++
								last[g] = f
							}
						}
					}
					if i.Release != "" {
						referenced[i.Release] = true
					}
				case *ir.AccessEnd:
					if i.Release != "" {
						referenced[i.Release] = true
					}
				case *ir.FuncRef:
					referenced[i.Name] = true
				case *ir.MakeClosure:
					referenced[i.Name] = true
				}
			}
		}
	}
	for _, f := range funcs {
		if referenced[f.Name] || f.Extern != "" || isDestructor(f.Name) {
			sites[f] = -1
		}
	}
	return sites, callers
}

// roots are the functions the module is entered at: the entry and the
// test functions (kern test), referenced whatever calls them.
func roots(mod *ir.Module) map[string]bool {
	out := map[string]bool{mod.Entry: true}
	for _, t := range mod.Tests {
		out[t] = true
	}
	for _, t := range append(append([]string(nil), mod.TestSetup...), mod.TestTeardown...) {
		if t != "" {
			out[t] = true
		}
	}
	return out
}

// eligible reports whether a call from f to g may be inlined (PLAN.md 6.2).
func (in *inliner) eligible(f, g *ir.Func) bool {
	recursive := in.recursive
	switch {
	case g == nil || g == f || g.Entry == nil:
		return false
	case g.Library || g.Extern != "" || g.Intrinsic:
		return false // library bodies keep their call-site trap spans and reporting
	case g.Release != "":
		return false
	case in.cold[g]:
		return false // a cold growth slow path stays out of its hot caller
	case recursive[g]:
		return false // a recursive function, or one in a recursive component, is never copied
	case in.shared[g]:
		return false // avoid duplicating widely shared bodies before LLVM
	}
	for _, p := range g.Params {
		if p.Conv == ast.ConvOut {
			return false // the callee writes through the parameter slot
		}
		if ft, ok := p.Type.(*resolve.Func); ok && ft.Closure {
			return false // a closure argument is second-class: the copy would store it in a slot
		}
	}
	if g.Closure {
		return false // only ever called through its value
	}
	if in.sizes[g] > MaxCalleeSize {
		return InlineSingleSite && in.sites[g] == 1 // the copy replaces the body
	}
	return true
}

// accessRetOK reports whether a callee's returned accesses can be copied
// to the site (specs/inline-access): they can when the copy defines the
// call's destinations directly (one ret, its values distinct, defined by
// the callee's own instructions and none of them a parameter's access),
// so the caller's access_end of a destination ends the copied access; a
// returned parameter access, or a projection carried through result
// locals, cannot be.
func accessRetOK(c *ir.Call, g *ir.Func) bool {
	for _, r := range g.Rets {
		if _, ok := r.(*resolve.Access); ok {
			direct, _ := retPlan(c, g, paramAccesses(g))
			return direct
		}
	}
	return true
}

// size counts a function's instructions plus one per block (its terminator).
func size(f *ir.Func) int {
	n := 0
	for _, b := range f.Blocks {
		n += len(b.Instrs) + 1
	}
	return n
}

// onCycle reports whether block b lies inside a loop: some path through
// its successors leads back to it.
func onCycle(b *ir.Block) bool {
	seen := map[*ir.Block]bool{}
	stack := successors(b.Term)
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if s == b {
			return true
		}
		if seen[s] {
			continue
		}
		seen[s] = true
		stack = append(stack, successors(s.Term)...)
	}
	return false
}

// hasLoop reports a back edge in the function's control-flow graph.
func hasLoop(f *ir.Func) bool {
	const (
		unseen = iota
		active
		done
	)
	state := map[*ir.Block]int{}
	var visit func(b *ir.Block) bool
	visit = func(b *ir.Block) bool {
		state[b] = active
		for _, s := range successors(b.Term) {
			switch state[s] {
			case active:
				return true
			case unseen:
				if visit(s) {
					return true
				}
			}
		}
		state[b] = done
		return false
	}
	return visit(f.Entry)
}

func successors(t ir.Term) []*ir.Block {
	switch x := t.(type) {
	case *ir.Br:
		return []*ir.Block{x.Target}
	case *ir.CondBr:
		return []*ir.Block{x.Then, x.Else}
	case *ir.Switch:
		keys := make([]int, 0, len(x.Cases))
		for k := range x.Cases {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		var out []*ir.Block
		for _, k := range keys {
			out = append(out, x.Cases[k])
		}
		if x.Default != nil {
			out = append(out, x.Default)
		}
		return out
	}
	return nil
}

// directCalleesSkip lists the functions f calls directly, excluding skip, in call order.
func directCalleesSkip(mod *ir.Module, f *ir.Func, skip map[*ir.Func]bool) []*ir.Func {
	var out []*ir.Func
	for _, b := range f.Blocks {
		for _, in := range b.Instrs {
			if c, ok := in.(*ir.Call); ok && c.Fn == nil && c.Intrinsic == "" {
				if g := mod.Func(c.Callee); g != nil && !skip[g] {
					out = append(out, g)
				}
			}
		}
	}
	return out
}

// components computes the strongly connected components of the direct
// call graph (Tarjan), numbering each function with its component.
func components(mod *ir.Module, funcs []*ir.Func, skip map[*ir.Func]bool) map[*ir.Func]int {
	index := map[*ir.Func]int{}
	low := map[*ir.Func]int{}
	onStack := map[*ir.Func]bool{}
	comp := map[*ir.Func]int{}
	var stack []*ir.Func
	next, ncomp := 0, 0
	var strong func(f *ir.Func)
	strong = func(f *ir.Func) {
		index[f] = next
		low[f] = next
		next++
		stack = append(stack, f)
		onStack[f] = true
		for _, g := range directCalleesSkip(mod, f, skip) {
			if _, seen := index[g]; !seen {
				strong(g)
				if low[g] < low[f] {
					low[f] = low[g]
				}
			} else if onStack[g] && index[g] < low[f] {
				low[f] = index[g]
			}
		}
		if low[f] == index[f] {
			for {
				g := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[g] = false
				comp[g] = ncomp
				if g == f {
					break
				}
			}
			ncomp++
		}
	}
	for _, f := range funcs {
		if _, seen := index[f]; !seen {
			strong(f)
		}
	}
	return comp
}

// recursiveFuncs reports the functions in a component of more than one
// member, or that call themselves: never inlined anywhere (which also
// keeps a component's members from inlining one another).
func recursiveFuncs(mod *ir.Module, funcs []*ir.Func) map[*ir.Func]bool {
	return recursiveFuncsSkip(mod, funcs, nil)
}

func recursiveFuncsSkip(mod *ir.Module, funcs []*ir.Func, skip map[*ir.Func]bool) map[*ir.Func]bool {
	componentOf := components(mod, funcs, skip)
	members := map[int]int{}
	for _, c := range componentOf {
		members[c]++
	}
	rec := map[*ir.Func]bool{}
	for _, f := range funcs {
		if members[componentOf[f]] > 1 {
			rec[f] = true
			continue
		}
		for _, g := range directCalleesSkip(mod, f, skip) {
			if g == f {
				rec[f] = true
			}
		}
	}
	return rec
}

// callOrder lists the functions callees before callers (a topological
// order of the component graph; ties by name, which the input order
// already is).
func callOrder(mod *ir.Module, funcs []*ir.Func) []*ir.Func {
	return callOrderSkip(mod, funcs, nil)
}

func callOrderSkip(mod *ir.Module, funcs []*ir.Func, skip map[*ir.Func]bool) []*ir.Func {
	var order []*ir.Func
	seen := map[*ir.Func]bool{}
	var visit func(f *ir.Func)
	visit = func(f *ir.Func) {
		if seen[f] {
			return
		}
		seen[f] = true
		for _, g := range directCalleesSkip(mod, f, skip) {
			visit(g)
		}
		order = append(order, f)
	}
	for _, f := range funcs {
		visit(f)
	}
	return order
}

// inlineInto rewrites the eligible call sites of f, in block then
// instruction order, within the growth budget; a single-site callee's
// copy is outside the budget while f stays within MaxCallerSize (see
// InlineSingleSite). Sites are considered in the original blocks' order and
// then in the spliced blocks' (work), while the layout (f.Blocks) places
// each splice right after its call block.
func (in *inliner) inlineInto(f *ir.Func) {
	growth := 0
	curSize := size(f)
	work := append([]*ir.Block(nil), f.Blocks...)
	for bi := 0; bi < len(work); bi++ {
		b := work[bi]
		for k := 0; k < len(b.Instrs); k++ {
			c, ok := b.Instrs[k].(*ir.Call)
			if !ok || c.Fn != nil || c.Intrinsic != "" {
				continue
			}
			g := in.mod.Func(c.Callee)
			if !in.eligible(f, g) || !accessRetOK(c, g) {
				continue
			}
			if in.hasLoopCached(g) && onCycle(b) {
				continue // a loop is not nested into the caller's loop by a copy
			}
			delta := growthOf(c, g)
			single := InlineSingleSite && in.sites[g] == 1 && curSize+delta <= MaxCallerSize
			if growth+delta > MaxGrowth && !single {
				return // this site and the ones after it stay calls
			}
			work = append(work, rewrite(f, b, k, c, g)...)
			delete(in.loops, f)
			after := size(f)
			if after-curSize != delta {
				panic(fmt.Sprintf("opt: inline: growth of %s at %d is %d, estimated %d", c.Callee, c.Pos.Start, after-curSize, delta))
			}
			curSize = after
			if !single {
				growth += delta
			}
			break // the rest of b moved to the continuation block, visited later
		}
	}
}

// retPlan decides how the callee's returns reach the call's destinations:
// directly, when there is one ret whose values are distinct, defined by the
// callee's own instructions and not an aliased parameter access (the
// copied instruction then defines the destination), or through result
// locals otherwise. It also lists the callee's returning blocks.
func retPlan(c *ir.Call, g *ir.Func, aliased map[*ir.Value]bool) (bool, []*ir.Block) {
	var rets []*ir.Block
	for _, blk := range g.Blocks {
		if _, ok := blk.Term.(*ir.Ret); ok {
			rets = append(rets, blk)
		}
	}
	if len(rets) != 1 || len(c.Dsts) == 0 {
		return false, rets
	}
	seen := map[*ir.Value]bool{}
	for _, v := range rets[0].Term.(*ir.Ret).Vals {
		if seen[v] || aliased[v] || !definedIn(g, v) {
			return false, rets
		}
		seen[v] = true
	}
	return true, rets
}

// paramAccesses finds the access values the callee's view and edit
// parameters open in its entry block: the values the rewrite aliases.
func paramAccesses(g *ir.Func) map[*ir.Value]bool {
	aliased := map[*ir.Value]bool{}
	for _, p := range g.Params {
		if p.Conv != ast.ConvView && p.Conv != ast.ConvEdit {
			continue
		}
		for _, in := range g.Entry.Instrs {
			if ab, ok := in.(*ir.AccessBegin); ok && ab.Place.Local == p && len(ab.Place.Path) == 0 {
				aliased[ab.Dst] = true
				break
			}
		}
	}
	return aliased
}

// growthOf is the net size growth of the caller when c is rewritten to
// g's body: the copied blocks and instructions, less the parameter access
// begins and ends the aliasing drops, plus the parameter stores and
// inits, the result stores and inits, the destination loads or moves and
// the continuation block, less the call itself.
func growthOf(c *ir.Call, g *ir.Func) int {
	aliased := paramAccesses(g)
	n := size(g) - 1 + 1 // minus the call, plus the continuation block
	for _, blk := range g.Blocks {
		for _, in := range blk.Instrs {
			switch i := in.(type) {
			case *ir.AccessBegin:
				if aliased[i.Dst] {
					n--
				}
			case *ir.AccessEnd:
				if aliased[i.Access] {
					n--
				}
			}
		}
	}
	for _, p := range g.Params {
		if p.Conv != ast.ConvView && p.Conv != ast.ConvEdit {
			n += 2
		}
	}
	if direct, rets := retPlan(c, g, aliased); !direct {
		for _, blk := range rets {
			n += 2 * len(blk.Term.(*ir.Ret).Vals)
		}
		n += len(c.Dsts)
	}
	for _, d := range retDepths(g) {
		n += d
	}
	return n
}

// retDepths is the unsafe depth at each of g's returns. A function may
// return from inside an unsafe block (the exit closes the region), but
// once inlined the return is a branch to the join, so the copy closes
// the open regions there. Validation guarantees one depth per block.
func retDepths(g *ir.Func) map[*ir.Block]int {
	entry := map[*ir.Block]int{g.Entry: 0}
	out := map[*ir.Block]int{}
	var visit func(b *ir.Block)
	visit = func(b *ir.Block) {
		d := entry[b]
		for _, in := range b.Instrs {
			switch in.(type) {
			case *ir.UnsafeBegin:
				d++
			case *ir.UnsafeEnd:
				d--
			}
		}
		if _, ok := b.Term.(*ir.Ret); ok {
			out[b] = d
		}
		for _, s := range successors(b.Term) {
			if _, seen := entry[s]; seen {
				continue
			}
			entry[s] = d
			visit(s)
		}
	}
	visit(g.Entry)
	return out
}

// rewrite inlines the call c, the k-th instruction of block b of f, to g
// (PLAN.md 6.3).
func rewrite(f *ir.Func, b *ir.Block, k int, c *ir.Call, g *ir.Func) []*ir.Block {
	m := &ir.Copier{Func: f, Values: map[*ir.Value]*ir.Value{}, Locals: map[*ir.Local]*ir.Local{}, Blocks: map[*ir.Block]*ir.Block{}}
	nextBlock := 0
	for _, x := range f.Blocks {
		if x.ID >= nextBlock {
			nextBlock = x.ID + 1
		}
	}
	// locals: fresh copies named after the call site
	suffix := fmt.Sprintf("@%d", c.Pos.Start)
	for _, l := range g.Locals {
		name := l.Name
		if name != "" {
			name += suffix
		}
		nl := &ir.Local{ID: len(f.Locals), Name: name, Type: l.Type, Conv: l.Conv, Temp: l.Temp}
		f.Locals = append(f.Locals, nl)
		m.Locals[l] = nl
	}
	// access parameters alias the caller's argument accesses: their
	// AccessBegin in the entry block and the AccessEnds of that value go
	var prologue []ir.Instr
	drop := map[ir.Instr]bool{}
	aliased := paramAccesses(g)
	for i, p := range g.Params {
		arg := c.Args[i]
		switch p.Conv {
		case ast.ConvView, ast.ConvEdit:
			for _, in := range g.Entry.Instrs {
				if ab, ok := in.(*ir.AccessBegin); ok && aliased[ab.Dst] && ab.Place.Local == p {
					m.Values[ab.Dst] = arg
					drop[in] = true
					break
				}
			}
		default:
			nl := m.Locals[p]
			prologue = append(prologue, &ir.Store{Place: ir.Place{Local: nl}, Src: arg}, &ir.Init{Place: ir.Place{Local: nl}})
		}
	}
	for _, blk := range g.Blocks {
		for _, in := range blk.Instrs {
			if ae, ok := in.(*ir.AccessEnd); ok && aliased[ae.Access] {
				drop[in] = true
			}
		}
	}
	// returns: a single ret whose values are distinct and defined in g
	// defines the call's destinations directly; otherwise result locals
	direct, rets := retPlan(c, g, aliased)
	depths := retDepths(g)
	if direct {
		for i, v := range rets[0].Term.(*ir.Ret).Vals {
			m.Values[v] = c.Dsts[i]
		}
	}
	var results []*ir.Local
	if !direct {
		for _, d := range c.Dsts {
			rl := &ir.Local{ID: len(f.Locals), Name: "ret" + suffix, Type: d.Type, Temp: true}
			f.Locals = append(f.Locals, rl)
			results = append(results, rl)
		}
	}
	// blocks: a copy carries its source block's file when that is not the
	// caller's declaring file, so that the positions it copies verbatim
	// (offsets in the callee's file) are reported against the right file;
	// an override carried from an earlier copy into g is normalized the
	// same way (empty again when the copy returns to its own file). The
	// continuation holds the rest of b and is in b's file.
	for _, blk := range g.Blocks {
		nb := &ir.Block{ID: nextBlock, Name: blk.Name}
		if file := blk.FileIn(g); file != f.File {
			nb.File = file
		}
		m.Blocks[blk] = nb
		nextBlock++
	}
	cont := &ir.Block{ID: nextBlock, Name: "inline.join", File: b.File}
	for _, blk := range g.Blocks {
		nb := m.Blocks[blk]
		if blk == g.Entry {
			nb.Instrs = append(nb.Instrs, prologue...)
		}
		for _, in := range blk.Instrs {
			if drop[in] {
				continue
			}
			nb.Instrs = append(nb.Instrs, m.Instr(in))
		}
		if r, ok := blk.Term.(*ir.Ret); ok {
			if !direct {
				for i, v := range r.Vals {
					nb.Instrs = append(nb.Instrs, &ir.Store{Place: ir.Place{Local: results[i]}, Src: m.Value(v)}, &ir.Init{Place: ir.Place{Local: results[i]}})
				}
			}
			for d := depths[blk]; d > 0; d-- {
				nb.Instrs = append(nb.Instrs, &ir.UnsafeEnd{})
			}
			nb.Term = &ir.Br{Target: cont}
			continue
		}
		nb.Term = m.Term(blk.Term)
	}
	// the continuation: the call's destinations, then the rest of b
	for i, d := range c.Dsts {
		if direct {
			break
		}
		if resolve.IsCopy(d.Type) {
			cont.Instrs = append(cont.Instrs, &ir.Load{Dst: d, Place: ir.Place{Local: results[i]}, Pos: c.Pos})
		} else {
			cont.Instrs = append(cont.Instrs, &ir.Move{Dst: d, Src: ir.Place{Local: results[i]}})
		}
	}
	cont.Instrs = append(cont.Instrs, b.Instrs[k+1:]...)
	cont.Term = b.Term
	b.Instrs = append([]ir.Instr(nil), b.Instrs[:k]...)
	b.Term = &ir.Br{Target: m.Blocks[g.Entry]}
	// the splice goes right after b, so blocks stay in an order where a
	// definition precedes the blocks after it: the backend records a
	// constant's literal when it reaches the definition, and the rest of b
	// (now cont) may define constants the blocks after b use
	spliced := make([]*ir.Block, 0, len(g.Blocks)+1)
	for _, blk := range g.Blocks {
		spliced = append(spliced, m.Blocks[blk])
	}
	spliced = append(spliced, cont)
	at := len(f.Blocks)
	for i, x := range f.Blocks {
		if x == b {
			at = i + 1
			break
		}
	}
	f.Blocks = append(f.Blocks[:at:at], append(spliced, f.Blocks[at:]...)...)
	return spliced
}

// definedIn reports whether v is defined by an instruction of f.
func definedIn(f *ir.Func, v *ir.Value) bool {
	for _, b := range f.Blocks {
		for _, in := range b.Instrs {
			for _, d := range defs(in) {
				if d == v {
					return true
				}
			}
		}
	}
	return false
}

func defs(in ir.Instr) []*ir.Value { return ir.Defs(in) }

// markInlined marks the functions nothing references after inlining: not
// the entry, not called directly, not taken by func_ref, not named as a
// release function (by an accessor, a call to one, or an AccessEnd), not a
// destructor, not exported under the C ABI, and not a library
// instantiation (which the backend discards on its own when unused).
func markInlined(mod *ir.Module, funcs []*ir.Func) {
	referenced := roots(mod)
	for _, f := range funcs {
		if f.Release != "" {
			referenced[f.Release] = true
		}
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				switch i := in.(type) {
				case *ir.Call:
					if i.Callee != "" {
						referenced[i.Callee] = true
					}
					if i.Release != "" {
						referenced[i.Release] = true
					}
				case *ir.AccessEnd:
					if i.Release != "" {
						referenced[i.Release] = true
					}
				case *ir.FuncRef:
					referenced[i.Name] = true
				case *ir.MakeClosure:
					referenced[i.Name] = true
				}
			}
		}
	}
	for _, f := range funcs {
		if referenced[f.Name] || f.Extern != "" || f.Library || f.Intrinsic || isDestructor(f.Name) {
			continue
		}
		f.Inlined = true
	}
}

func isDestructor(name string) bool {
	const suffix = ".destructor"
	return len(name) > len(suffix) && name[len(name)-len(suffix):] == suffix
}
