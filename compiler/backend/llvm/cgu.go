package llvm

import (
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// CGU thresholds gate parallel codegen-unit splitting so small programs avoid
// extra clang process launches and a separate link invocation.
const (
	cguMinFuncs          = 16
	cguDebugMinInstrs    = 20000
	cguDebugInstrsPerCGU = 18000
	cguDebugMaxUnits     = 8
	cguRelMinInstrs      = 3000
	cguRelInstrsPerCGU   = 8000
	cguRelMaxUnits       = 16
)

// RecommendedCGUs returns how many codegen units mod should be split into for
// parallel compilation (1 means monolithic single-unit emission).
func RecommendedCGUs(mod *ir.Module, release bool) int {
	nFuncs, totalInstrs := 0, 0
	for _, f := range mod.Funcs {
		if f.Intrinsic || f.Inlined || (f.Extern != "" && len(f.Blocks) == 0) {
			continue
		}
		nFuncs++
		totalInstrs += funcWeight(f)
	}
	cpus := runtime.NumCPU()
	if cpus < 2 || nFuncs < cguMinFuncs {
		return 1
	}
	minInstrs := cguDebugMinInstrs
	instrsPerCGU := cguDebugInstrsPerCGU
	maxUnits := cguDebugMaxUnits
	if release {
		minInstrs = cguRelMinInstrs
		instrsPerCGU = cguRelInstrsPerCGU
		maxUnits = cguRelMaxUnits
	}
	if totalInstrs < minInstrs {
		return 1
	}
	byWork := (totalInstrs + instrsPerCGU - 1) / instrsPerCGU
	byFuncs := nFuncs / 2
	k := cpus
	if k > maxUnits {
		k = maxUnits
	}
	if byWork < k {
		k = byWork
	}
	if byFuncs < k {
		k = byFuncs
	}
	if k < 2 {
		return 1
	}
	return k
}

func funcWeight(f *ir.Func) int {
	w := 1
	for _, b := range f.Blocks {
		w += len(b.Instrs) + 1
	}
	return w
}

// EmitUnits partitions mod into up to maxUnits balanced LLVM IR modules and
// emits all units in parallel. Unit 0 owns globals, main/testMain, the global
// function-location table, and line tables; every unit uses consistent global
// function-location indices so stack traps and backtraces match single-unit
// builds identically. When maxUnits <= 1, it falls back to EmitWith.
func EmitUnits(mod *ir.Module, opts Options, maxUnits int) ([]string, []error) {
	var mu sync.Mutex
	var units []string
	errs := EmitUnitsEach(mod, opts, maxUnits, func(idx, total int, text string) error {
		mu.Lock()
		if units == nil {
			units = make([]string, total)
		}
		units[idx] = text
		mu.Unlock()
		return nil
	})
	return units, errs
}

// EmitUnitsEach partitions mod into up to maxUnits balanced LLVM IR modules,
// emits each unit in parallel, and invokes fn immediately on each unit's
// worker goroutine so downstream compilation overlaps with emission.
func EmitUnitsEach(mod *ir.Module, opts Options, maxUnits int, fn func(idx, total int, text string) error) []error {
	return emitUnitsEach(mod, opts, maxUnits, fn, nil)
}

func emitUnitsEach(mod *ir.Module, opts Options, maxUnits int, fn func(idx, total int, text string) error, dev *DevUnits) []error {
	if maxUnits <= 1 || opts.Record || opts.Freestanding || opts.Wasm {
		text, errs := EmitWith(mod, opts)
		if len(errs) > 0 {
			return errs
		}
		if err := fn(0, 1, text); err != nil {
			return []error{err}
		}
		return nil
	}
	// Build mod's function name index before worker goroutines read it.
	mod.Func("")

	var emitted []*ir.Func
	var externs []*ir.Func
	for _, f := range mod.Funcs {
		if f.Extern != "" && len(f.Blocks) == 0 {
			externs = append(externs, f)
			continue
		}
		if f.Intrinsic || f.Inlined {
			continue
		}
		emitted = append(emitted, f)
	}
	if len(emitted) < 2 {
		text, errs := EmitWith(mod, opts)
		if len(errs) > 0 {
			return errs
		}
		if err := fn(0, 1, text); err != nil {
			return []error{err}
		}
		return nil
	}
	if maxUnits > len(emitted) {
		maxUnits = len(emitted)
	}

	// Pre-assign deterministic global fnLoc indices for every non-library
	// function so unit 0's @kern.fn_locs matches every unit's prefix markers.
	var allUser []*ir.Func
	globalFnLoc := make(map[string]int64, len(emitted))
	for _, f := range emitted {
		if !f.Library {
			globalFnLoc[f.Name] = int64(len(allUser))
			allUser = append(allUser, f)
		}
	}

	// Pin entry and test roots to unit 0 so @kern.entry / @main can still
	// inline main just like a single-unit build.
	pinned := map[*ir.Func]bool{}
	if mod.Entry != "" {
		if f := mod.Func(mod.Entry); f != nil {
			pinned[f] = true
		}
	}
	for _, name := range mod.Tests {
		if f := mod.Func(name); f != nil {
			pinned[f] = true
		}
	}
	for _, name := range append(append([]string(nil), mod.TestSetup...), mod.TestTeardown...) {
		if name != "" {
			if f := mod.Func(name); f != nil {
				pinned[f] = true
			}
		}
	}

	// Greedy largest-first bin-packing across maxUnits shards by effective
	// compile weight. In release mode, account for in-CGU LLVM inlining of
	// small high-fan-in callees so a single CGU does not absorb hundreds of
	// extra inlined copies and become a multicore straggler.
	type weighted struct {
		funcs []*ir.Func // a function, then the callback functions kept with it
		w     int
	}
	fnWeight := make(map[*ir.Func]int, len(emitted))
	for _, f := range emitted {
		fnWeight[f] = funcWeight(f)
	}
	var callCounts map[*ir.Func]map[*ir.Func]int
	var sharedSmall map[*ir.Func]bool
	var unitImports map[*ir.Func][]*ir.Func
	var kept map[*ir.Func]*ir.Func
	if opts.Release {
		callCounts = make(map[*ir.Func]map[*ir.Func]int, len(emitted))
		var floatLeaves map[*ir.Func]bool
		if dev == nil && opts.Sources == nil && !opts.KeepFrames {
			floatLeaves = make(map[*ir.Func]bool)
			for _, g := range emitted {
				if fnWeight[g] <= 256 && importableFloatLeaf(g) {
					floatLeaves[g] = true
				}
			}
		}
		totalCalls := make(map[*ir.Func]int, len(emitted))
		for _, f := range emitted {
			var cm map[*ir.Func]int
			for _, b := range f.Blocks {
				for _, in := range b.Instrs {
					if ref, ok := in.(*ir.FuncRef); ok && dev == nil && opts.Sources == nil && !opts.KeepFrames {
						g := mod.Func(ref.Name)
						if g != nil && fnWeight[g] > 0 && fnWeight[g] <= 64 && importableCallback(g) {
							if unitImports == nil {
								unitImports = make(map[*ir.Func][]*ir.Func)
							}
							unitImports[f] = append(unitImports[f], g)
						}
					}
					c, ok := in.(*ir.Call)
					if !ok || c.Fn != nil || c.Intrinsic != "" || c.Callee == "" {
						continue
					}
					g := mod.Func(c.Callee)
					if g == nil || g == f || g.Intrinsic || g.Inlined || g.Extern != "" || g.Cold {
						continue
					}
					if floatLeaves[g] {
						if unitImports == nil {
							unitImports = make(map[*ir.Func][]*ir.Func)
						}
						unitImports[f] = append(unitImports[f], g)
					}
					if fnWeight[g] <= 64 {
						if cm == nil {
							cm = map[*ir.Func]int{}
						}
						cm[g]++
						totalCalls[g]++
					}
				}
			}
			if cm != nil {
				callCounts[f] = cm
			}
		}
		sharedSmall = map[*ir.Func]bool{}
		for g, cnt := range totalCalls {
			if cnt >= 64 && fnWeight[g] <= 64 {
				sharedSmall[g] = true
			}
		}
		if dev == nil && opts.Sources == nil && !opts.KeepFrames {
			kept = keepWithCaller(mod, emitted, fnWeight, func(f *ir.Func) bool { return pinned[f] || sharedSmall[f] })
		}
	}

	buckets := make([][]*ir.Func, maxUnits)
	bucketSet := make([]map[*ir.Func]bool, maxUnits)
	for u := range bucketSet {
		bucketSet[u] = map[*ir.Func]bool{}
	}
	weights := make([]int, maxUnits)
	var rest []weighted
	members := map[*ir.Func][]*ir.Func{}
	for _, f := range emitted {
		if root := kept[f]; root != nil {
			members[root] = append(members[root], f)
		}
	}
	for i, f := range emitted {
		if kept[f] != nil {
			continue // placed with its root
		}
		// Reuse singleton storage without letting append overwrite emitted.
		group := append(emitted[i:i+1:i+1], members[f]...)
		w := 0
		for _, g := range group {
			w += fnWeight[g]
		}
		if pinned[f] || sharedSmall[f] {
			for _, g := range group {
				buckets[0] = append(buckets[0], g)
				bucketSet[0][g] = true
			}
			weights[0] += w
		} else if dev != nil {
			u := devBucket(f.Name, maxUnits)
			buckets[u] = append(buckets[u], f)
		} else {
			rest = append(rest, weighted{funcs: group, w: w})
		}
	}
	sort.SliceStable(rest, func(i, j int) bool {
		if rest[i].w != rest[j].w {
			return rest[i].w > rest[j].w
		}
		return rest[i].funcs[0].Name < rest[j].funcs[0].Name
	})
	for _, item := range rest {
		best := 0
		bestCost := -1
		for u := 0; u < maxUnits; u++ {
			cost := weights[u] + item.w
			for _, f := range item.funcs {
				for g, cnt := range callCounts[f] {
					if bucketSet[u][g] {
						// Penalize placing a heavy caller alongside a small
						// callee it calls many times, matching LLVM's in-CGU
						// inlining expansion cost.
						cost += cnt * fnWeight[g] * 8
					}
				}
			}
			if bestCost < 0 || cost < bestCost {
				best = u
				bestCost = cost
			}
		}
		for _, f := range item.funcs {
			buckets[best] = append(buckets[best], f)
			bucketSet[best][f] = true
		}
		weights[best] = bestCost
	}

	// Drop any empty trailing buckets (shouldn't happen when maxUnits <= len(emitted),
	// unless all functions were pinned to unit 0).
	var active [][]*ir.Func
	for _, b := range buckets {
		if len(b) > 0 {
			active = append(active, b)
		}
	}
	if len(active) <= 1 {
		text, errs := EmitWith(mod, opts)
		if len(errs) > 0 {
			return errs
		}
		if err := fn(0, 1, text); err != nil {
			return []error{err}
		}
		return nil
	}

	// Emit all units concurrently and hand each directly to fn.
	total := len(active)
	var cached []string
	if dev != nil {
		if len(active) == maxUnits {
			cached = dev.reusable(mod, opts, active)
		}
		for _, text := range cached {
			if text != "" {
				dev.hits++
			}
		}
	}
	unitErrs := make([][]error, total)
	var wg sync.WaitGroup
	for u := range active {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if len(cached) > 0 && cached[idx] != "" {
				if err := fn(idx, total, cached[idx]); err != nil {
					unitErrs[idx] = []error{err}
				}
				return
			}
			text, ue := emitSingleUnit(mod, opts, idx, active[idx], externs, allUser, globalFnLoc, unitImports, kept)
			if len(ue) > 0 {
				unitErrs[idx] = ue
				return
			}
			if err := fn(idx, total, text); err != nil {
				unitErrs[idx] = []error{err}
			}
		}(u)
	}
	wg.Wait()

	var errs []error
	for _, ue := range unitErrs {
		errs = append(errs, ue...)
	}
	return errs
}

// A library function value uses a local thunk that supplies its hidden
// location arguments. Let LLVM inline short leaf callbacks through that
// thunk regardless of which unit owns the definition. Exclude calls and
// private constants so the copy has no additional symbol dependencies.
func importableCallback(f *ir.Func) bool {
	if !f.Library || f.Closure || f.Extern != "" || f.Cold || ir.ColdLibrary[baseName(f.Name)] {
		return false
	}
	for _, b := range f.Blocks {
		for _, in := range b.Instrs {
			switch in.(type) {
			case *ir.Load, *ir.Binary, *ir.Unary, *ir.Copy:
			default:
				return false
			}
		}
	}
	return true
}

// Expose small scalar math kernels to inlining without moving the owning
// definition. Restrict copies to library bodies with no further calls or
// private data. Bounds checks retain the library caller location arguments.
func importableFloatLeaf(f *ir.Func) bool {
	if !f.Library || f.Closure || f.Extern != "" || f.Cold || len(f.Rets) != 1 || !resolve.IsFloat(f.Rets[0]) || ir.ColdLibrary[baseName(f.Name)] {
		return false
	}
	for _, b := range f.Blocks {
		for _, in := range b.Instrs {
			switch i := in.(type) {
			case *ir.Const:
				if i.Bytes != nil {
					return false
				}
			case *ir.AccessBegin, *ir.AccessEnd, *ir.Binary, *ir.CheckBounds, *ir.Init,
				*ir.Len, *ir.Load, *ir.MakeArray, *ir.MakeStruct, *ir.Store, *ir.Unary, *ir.Copy:
			default:
				return false
			}
		}
	}
	return true
}

// keepWithCaller finds the functions that take a function value and are
// called from one function only, such as the instance of sort.by for one
// element type, and maps each to the function whose unit it must share.
// Split from that caller, every use of the callback is an indirect call.
// Together, and private to the unit as in a single-unit build, LLVM sees
// the one callback that reaches it. Chains (a caller, its sort, that
// sort's helpers) map to the outermost caller, which is not itself a key.
//
// A caller brings at most one unit's share of work with it, so that units
// stay balanced; what is past that is placed on its own. fixed functions
// already have a unit, so they can only be callers.
func keepWithCaller(mod *ir.Module, emitted []*ir.Func, weight map[*ir.Func]int, fixed func(*ir.Func) bool) map[*ir.Func]*ir.Func {
	var takers []*ir.Func
	caller := map[*ir.Func]*ir.Func{} // the one caller of each, nil for several or none
	for _, f := range emitted {
		if f.Extern != "" || f.Closure || f.Cold || fixed(f) || f.Library && ir.ColdLibrary[baseName(f.Name)] {
			continue
		}
		if takesFunc(f) {
			takers = append(takers, f)
		}
	}
	if len(takers) == 0 {
		return nil
	}

	use := func(name string, by *ir.Func) {
		g := mod.Func(name)
		if g == nil || g == by {
			return
		}
		if prev, seen := caller[g]; seen && prev != by {
			by = nil
		}
		caller[g] = by
	}
	for _, f := range emitted {
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				switch in := in.(type) {
				case *ir.Call:
					if in.Fn == nil && in.Intrinsic == "" && in.Callee != "" {
						use(in.Callee, f)
					}
				case *ir.FuncRef:
					use(in.Name, nil) // its value may be called from anywhere
				}
			}
		}
	}

	root := map[*ir.Func]*ir.Func{}
	find := func(f *ir.Func) *ir.Func {
		for root[f] != nil {
			f = root[f]
		}
		return f
	}
	brought := map[*ir.Func]int{} // weight kept with each root
	for _, g := range takers {
		if caller[g] == nil {
			continue
		}
		to := find(caller[g])
		w := weight[g] + brought[g]
		if to == g || brought[to]+w > cguRelInstrsPerCGU {
			continue // g is in a cycle, or too much for one unit
		}
		root[g] = to
		brought[to] += w
	}
	kept := make(map[*ir.Func]*ir.Func, len(root))
	for g := range root {
		kept[g] = find(g)
	}
	return kept
}

func takesFunc(f *ir.Func) bool {
	for _, p := range f.Params {
		if _, ok := p.Type.(*resolve.Func); ok {
			return true
		}
	}
	return false
}

func emitSingleUnit(
	mod *ir.Module,
	opts Options,
	unitIdx int,
	owned []*ir.Func,
	externs []*ir.Func,
	allUser []*ir.Func,
	globalFnLoc map[string]int64,
	unitImports map[*ir.Func][]*ir.Func,
	kept map[*ir.Func]*ir.Func,
) (string, []error) {
	e := &emitter{
		mod:         mod,
		opts:        opts,
		types:       map[string]bool{},
		glue:        map[string]bool{},
		runtime:     map[string]bool{},
		files:       map[string]string{},
		locs:        map[string]string{},
		fnLocIdx:    map[string]int64{},
		multiUnit:   true,
		globalFnLoc: globalFnLoc,
		kept:        kept,
	}
	if opts.Sources != nil {
		e.dbg = newDebugInfo(opts.Sources)
	}
	e.runtime["kern_trap"] = true
	e.decls.WriteString("declare void @kern_trap(i32, i64, i64, ptr) noreturn cold\n")
	if opts.StackCheck {
		e.decls.WriteString("@kern_stack_limit = external global ptr\n")
		e.declare("llvm.stacksave.p0", "ptr ()")
	}

	// Globals: unit 0 defines them (hidden linkage), other units declare external.
	for _, g := range mod.Globals {
		ty := e.mty(g.Type)
		if unitIdx == 0 {
			initVal := e.globalInit(g)
			if g.ReadOnly {
				fmt.Fprintf(&e.decls, "%s = hidden constant %s %s\n", globalSym(g), ty, initVal)
			} else {
				fmt.Fprintf(&e.decls, "%s = hidden thread_local global %s %s\n", globalSym(g), ty, initVal)
			}
		} else {
			if g.ReadOnly {
				fmt.Fprintf(&e.decls, "%s = external hidden constant %s\n", globalSym(g), ty)
			} else {
				// A hidden declaration alone leaves an undefined NOTYPE
				// symbol in an ELF object when this unit has no surviving
				// uses. That conflicts with unit zero's TLS definition.
				// dso_local keeps local addressing without forcing a symbol.
				fmt.Fprintf(&e.decls, "%s = external dso_local thread_local global %s\n", globalSym(g), ty)
			}
		}
	}

	for _, f := range externs {
		e.externDecl(f)
	}

	// Emit declarations on first reference instead of repeating every
	// signature in every unit. Entry and test wrappers call local roots.
	e.unitFuncs = make(map[*ir.Func]bool, len(owned))
	for _, f := range owned {
		e.unitFuncs[f] = true
	}

	// Register every copy before emitting any direct-call declarations.
	var imports []*ir.Func
	if len(unitImports) != 0 {
		for _, f := range owned {
			for _, g := range unitImports[f] {
				if !e.unitFuncs[g] {
					e.unitFuncs[g] = true
					imports = append(imports, g)
				}
			}
		}
	}

	// Emit owned functions.
	for _, f := range owned {
		e.function(f, false)
	}
	for _, f := range imports {
		e.function(f, true)
	}

	// Unit 0 owns the global fn_locs table, line tables, and main/testMain.
	if unitIdx == 0 {
		for i, f := range allUser {
			e.fnLocIdx[f.Name] = int64(i)
			fileOp := "null"
			if f.File != "" {
				fileOp = e.fileSym(f.File)
			}
			e.fnLocs = append(e.fnLocs, fmt.Sprintf("{ i64, i64, ptr, ptr } { i64 %d, i64 %d, ptr %s, ptr %s }", f.Pos.Start, f.Pos.End, fileOp, e.nameSym(f.Name)))
		}
		if len(mod.Tests) > 0 {
			e.testMain(mod)
		} else if mod.Entry != "" {
			e.emitHostedEntry(mod)
		}
	}

	var out strings.Builder
	fmt.Fprintf(&out, "; kern %s unit %d\ntarget triple = \"%s\"\n\n", mod.Name, unitIdx, opts.Triple)
	for _, s := range e.strs {
		out.WriteString(s)
	}
	out.WriteString(e.decls.String())
	out.WriteString("\n")
	out.WriteString(e.glueBody.String())
	out.WriteString(e.sb.String())
	out.WriteString(e.tail.String())
	if e.dbg != nil {
		out.WriteString(e.dbg.metadata())
	}
	if attrs := e.fnAttrs(); attrs != "" {
		fmt.Fprintf(&out, "attributes #0 = {%s }\n", attrs)
	}
	return out.String(), e.errs
}

// declareCrossFunc writes an LLVM `declare` for a function defined in another CGU.
func (e *emitter) declareCrossFunc(f *ir.Func) {
	if e.unitFuncs == nil || f == nil || len(f.Blocks) == 0 || e.unitFuncs[f] {
		return
	}
	e.unitFuncs[f] = true
	ret := e.retType(f)
	var ps []string
	if !cABI(f) && e.retInMemory(f.Rets) {
		ps = append(ps, fmt.Sprintf("ptr noalias%s", e.derefAttr(f.Rets[0])))
	}
	if f.Closure {
		ps = append(ps, "ptr")
	}
	for i, p := range f.Params {
		if f.Closure && i < f.Captures {
			continue
		}
		for _, pd := range e.paramDecls(f, p, i) {
			ps = append(ps, stripParamName(pd))
		}
	}
	if f.Library {
		ps = append(ps, "i64", "i64", "ptr")
	}
	linkage := "hidden "
	if f.Extern != "" {
		linkage = ""
	}
	fmt.Fprintf(&e.decls, "declare %s%s %s(%s)\n", linkage, ret, e.symOf(f), strings.Join(ps, ", "))
}

// stripParamName removes a trailing `%name` token from an LLVM parameter decl.
func stripParamName(pd string) string {
	if i := strings.LastIndexByte(pd, ' '); i >= 0 && i+1 < len(pd) && pd[i+1] == '%' {
		return pd[:i]
	}
	return pd
}
