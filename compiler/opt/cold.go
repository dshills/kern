package opt

import "github.com/dshills/kern/compiler/ir"

// allocPrimitives names the heap-allocating and resizing intrinsics and
// library functions (by base name, without type-argument suffixes). A user
// function whose every non-trapping path reaches one of these always
// performs a heap allocation when called.
var allocPrimitives = map[string]bool{
	"SystemAllocator.alloc":        true,
	"SystemAllocator.alloc_zeroed": true,
	"SystemAllocator.realloc":      true,
	"mem_map":                      true,
	"mem_map_file":                 true,
	"Vec.resize":                   true,
	"Vec.reserve":                  true,
	"Vec.grow":                     true,
	"Vec.grow_to":                  true,
	"Pool.grow":                    true,
	"Arena.grow":                   true,
	"core.heap_alloc":              true,
	"core.heap_alloc_zeroed":       true,
	"core.heap_realloc":            true,
}

// coldGrowthFuncs identifies private user growth/reallocation slow paths
// (such as a growable hash table's grow/rehash helper):
//   - private, non-library, non-closure, called at least once (sites[g] > 0);
//   - every non-trapping path through g performs a heap allocation (mustAlloc);
//   - every direct caller calls g only conditionally (can reach a Ret without
//     passing through any block that calls g);
//   - at least one direct caller is hot (called inside a loop, or calls g
//     from inside a loop).
//
// Keeping such cold slow paths out of their hot callers avoids inflating the
// hot caller's stack frame and callee-saved register spills on every fast-path
// call (docs/reports/perf-review.md §4.5).
func coldGrowthFuncs(mod *ir.Module, funcs []*ir.Func, sites map[*ir.Func]int) map[*ir.Func]bool {
	mustAlloc := computeMustAlloc(mod, funcs)
	callers := map[*ir.Func][]*ir.Func{}
	calledInLoop := map[*ir.Func]bool{}
	callSiteInLoop := map[*ir.Func]bool{}
	for _, f := range funcs {
		if f.Entry == nil {
			continue
		}
		seen := map[*ir.Func]bool{}
		for _, b := range f.Blocks {
			var inLoop *bool
			for _, in := range b.Instrs {
				c, ok := in.(*ir.Call)
				if !ok || c.Fn != nil || c.Intrinsic != "" {
					continue
				}
				g := mod.Func(c.Callee)
				if g == nil {
					continue
				}
				if !seen[g] {
					seen[g] = true
					callers[g] = append(callers[g], f)
				}
				if !calledInLoop[g] {
					if inLoop == nil {
						v := onCycle(b)
						inLoop = &v
					}
					if *inLoop {
						calledInLoop[g] = true
						callSiteInLoop[g] = true
					}
				}
			}
		}
	}

	cold := map[*ir.Func]bool{}
	for _, g := range funcs {
		if g.Library || g.Extern != "" || g.Intrinsic || g.Closure || g.Entry == nil || sites[g] <= 0 {
			continue
		}
		if !mustAlloc[g] {
			continue
		}
		cs := callers[g]
		if len(cs) == 0 {
			continue
		}
		allConditional := true
		hotCaller := callSiteInLoop[g]
		for _, caller := range cs {
			if !canBypassCallee(mod, caller, g) {
				allConditional = false
				break
			}
			if calledInLoop[caller] {
				hotCaller = true
			}
		}
		if allConditional && hotCaller {
			cold[g] = true
		}
	}
	return cold
}

// computeMustAlloc finds every function in funcs whose every non-trapping
// path from Entry to Ret directly or transitively calls an allocation
// primitive.
func computeMustAlloc(mod *ir.Module, funcs []*ir.Func) map[*ir.Func]bool {
	must := map[*ir.Func]bool{}
	for _, f := range funcs {
		if allocPrimitives[baseName(f.Name)] {
			must[f] = true
		}
	}
	isAllocCall := func(in ir.Instr) bool {
		c, ok := in.(*ir.Call)
		if !ok || c.Fn != nil {
			return false
		}
		if c.Intrinsic != "" {
			return allocPrimitives[c.Intrinsic]
		}
		if allocPrimitives[baseName(c.Callee)] {
			return true
		}
		if g := mod.Func(c.Callee); g != nil && must[g] {
			return true
		}
		return false
	}
	blockAllocates := func(b *ir.Block) bool {
		for _, in := range b.Instrs {
			if isAllocCall(in) {
				return true
			}
		}
		return false
	}
	for {
		changed := false
		for _, f := range funcs {
			if must[f] || f.Entry == nil {
				continue
			}
			hasAlloc := false
			for _, b := range f.Blocks {
				if blockAllocates(b) {
					hasAlloc = true
					break
				}
			}
			if !hasAlloc {
				continue
			}
			// BFS from Entry stopping at any allocating block: if no Ret is
			// reachable without allocating, every normal return allocates.
			seen := map[*ir.Block]bool{}
			stack := []*ir.Block{f.Entry}
			reachesRet := false
			for len(stack) > 0 {
				b := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if seen[b] {
					continue
				}
				seen[b] = true
				if blockAllocates(b) {
					continue
				}
				if _, ok := b.Term.(*ir.Ret); ok {
					reachesRet = true
					break
				}
				stack = append(stack, successors(b.Term)...)
			}
			if !reachesRet {
				must[f] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return must
}

// canBypassCallee reports whether caller can reach a Ret block from its
// Entry without entering any block that directly calls g.
func canBypassCallee(mod *ir.Module, caller, g *ir.Func) bool {
	if caller.Entry == nil {
		return false
	}
	callsG := func(b *ir.Block) bool {
		for _, in := range b.Instrs {
			if c, ok := in.(*ir.Call); ok && c.Fn == nil && c.Intrinsic == "" && mod.Func(c.Callee) == g {
				return true
			}
		}
		return false
	}
	seen := map[*ir.Block]bool{}
	stack := []*ir.Block{caller.Entry}
	for len(stack) > 0 {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[b] {
			continue
		}
		seen[b] = true
		if callsG(b) {
			continue
		}
		if _, ok := b.Term.(*ir.Ret); ok {
			return true
		}
		stack = append(stack, successors(b.Term)...)
	}
	return false
}
