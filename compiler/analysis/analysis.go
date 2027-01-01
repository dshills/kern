// Package analysis computes the §16 machine-API facts of Phase 2 from the
// resolved program and the semantic IR: layouts, copies, allocation sites and
// bounds checks. Every label is derived from IR provenance, never from
// heuristics (spec §7).
package analysis

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/layout"
	"github.com/dshills/kern/compiler/resolve"
)

// Layout reports the §4.1 layout of every non-generic struct and union
// declared by the program's non-prelude modules, in declaration order per
// module, modules sorted by name.
func Layout(prog *resolve.Program, target string) diag.ShowLayoutResult {
	res := diag.ShowLayoutResult{Target: target, Types: []diag.TypeLayout{}}
	var names []string
	for name, m := range prog.Modules {
		if m == prog.Core || name == "core" || m.Std {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		m := prog.Modules[name]
		var decls []*resolve.TypeDecl
		for _, td := range m.Types {
			// a module's table also names what an impl made for a primitive
			// type (`impl Hashable for u64`): a declaration with no source
			// and no fields that carries the impl's methods, and has no
			// layout of its own
			if td.AST == nil {
				continue
			}
			if len(td.TypeParams) == 0 && (td.Kind == resolve.KindStruct || td.Kind == resolve.KindUnion) {
				decls = append(decls, td)
			}
		}
		sort.Slice(decls, func(i, j int) bool { return decls[i].Pos.Start < decls[j].Pos.Start })
		for _, td := range decls {
			n := &resolve.Named{Decl: td}
			if layout.Opaque(n) {
				continue
			}
			li := layout.ForTarget(target).Of(n)
			tl := diag.TypeLayout{Name: td.QualName(), Size: li.Size, Align: li.Align, Fields: []diag.FieldLayout{}}
			switch td.Kind {
			case resolve.KindStruct:
				for i, f := range td.Fields {
					tl.Fields = append(tl.Fields, diag.FieldLayout{Name: f.Name, Offset: li.Fields[i], Size: layout.ForTarget(target).Of(f.Type).Size})
				}
			case resolve.KindUnion:
				tl.Fields = append(tl.Fields, diag.FieldLayout{Name: "tag", Offset: 0, Size: li.TagSize})
				for _, v := range td.Variants {
					offs := layout.ForTarget(target).VariantLayout(n, v)
					fts := resolve.VariantFieldTypes(n, v)
					for i, f := range v.Fields {
						tl.Fields = append(tl.Fields, diag.FieldLayout{Name: v.Name + "." + f.Name, Offset: offs[i], Size: layout.ForTarget(target).Of(fts[i]).Size})
					}
				}
			}
			res.Types = append(res.Types, tl)
		}
	}
	return res
}

// loc locates a position of an instruction in block b of f: in the
// block's effective file, which is the callee's for a block the inliner
// copied from another file (specs/cross-file-inlining/SPEC.md R8).
func loc(f *ir.Func, b *ir.Block, p ast.Pos) diag.Loc {
	return diag.Loc{File: b.FileIn(f), Span: diag.Span{Start: p.Start, End: p.End}}
}

// Copies reports every bitwise copy of an aggregate Copy value (a load of a
// struct, union, array or tuple into a value) and every explicit deep copy
// (`clone`). Facts come from the IR, so they are proven.
func Copies(mod *ir.Module, target string) diag.ShowCopiesResult {
	res := diag.ShowCopiesResult{Target: target, Copies: []diag.Copy{}}
	for _, f := range mod.Funcs {
		if f.Library || f.Inlined {
			continue // user-level facts only (§2.3(a)); the library's internals are not the program's copies
		}
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				switch i := in.(type) {
				case *ir.Load:
					if isAggregateCopy(i.Dst.Type) {
						res.Copies = append(res.Copies, diag.Copy{Loc: loc(f, b, i.Pos), Type: i.Dst.Type.String(), Bytes: layout.ForTarget(target).Of(i.Dst.Type).Size, Kind: diag.CopyBitwise, Heap: false, Label: diag.LabelProven})
					}
				case *ir.Call:
					if (i.Intrinsic == "clone" || isCloneCall(mod, i)) && len(i.Dsts) == 1 {
						t := i.Dsts[0].Type
						res.Copies = append(res.Copies, diag.Copy{Loc: loc(f, b, i.Pos), Type: t.String(), Bytes: layout.ForTarget(target).Of(t).Size, Kind: diag.CopyExplicitDeep, Heap: !resolve.IsCopy(t), Label: diag.LabelProven})
					}
				}
			}
		}
	}
	res.Copies = dedupe(res.Copies, func(c diag.Copy) string {
		return c.Loc.File + "|" + c.Kind + "|" + c.Type + "|" + fmt.Sprint(c.Loc.Span)
	})
	sortByLoc(res.Copies, func(c diag.Copy) diag.Loc { return c.Loc })
	return res
}

// dedupe keeps the first entry per key: a location reported once however
// many IR occurrences it has (PLAN.md 6.3).
func dedupe[T any](xs []T, key func(T) string) []T {
	seen := map[string]bool{}
	out := xs[:0]
	for _, x := range xs {
		k := key(x)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, x)
	}
	return out
}

func isAggregateCopy(t resolve.Type) bool {
	if !resolve.IsCopy(t) {
		return false
	}
	switch x := t.(type) {
	case *resolve.Array, *resolve.Tuple:
		return true
	case *resolve.Named:
		return !layout.Opaque(x)
	}
	return false
}

// allocating maps allocating library operations (intrinsics, or the kern
// containers' methods by their unspecialized name) to whether the
// allocation is unconditional (a constructor) or conditional (growth,
// pooled slots).
// The containers are kern code that allocate lazily: Vec.new, Pool.new and
// Arena.new allocate nothing and are not entries, and Vec.with_capacity(n)
// allocates only when n is above 0 (specs/alloc-sites-std/SPEC.md R1). A
// library entry yields a site only when its callee's effect summary
// allocates, which TestAllocationTableEntriesAllocate pins.
var allocating = map[string]bool{
	"Box.new": true, "Vec.with_capacity": false,
	"Shared.new": true, "Mutex.new": true, "Condvar.new": true, "thread.scope": true,
	"Shared.try_new": true, "Mutex.try_new": true, "Condvar.try_new": true,
	"Vec.push": false, "Pool.alloc": false, "Arena.alloc": false, "thread.spawn": false, "scope.spawn": false,
	"SystemAllocator.alloc": false, "SystemAllocator.realloc": false, "SystemAllocator.alloc_zeroed": false, "clone": false,
	// std/mem: pages mapped from the operating system
	"mem_map": false, "mem_map_file": false,
}

// Allocations reports every allocation site of the user functions
// (specs/alloc-sites-std/SPEC.md §2): a table site is an allocating
// intrinsic, a library operation of the allocation table, or a deep clone,
// with the size of the stored element when it is static (a constructor),
// proven when the allocation is unconditional and unknown when it is
// conditional; a library site is any other statically resolved call to a
// library function whose effect summary allocates, unknown with no size,
// since the callee may or may not allocate on a given call. The library's
// own allocations are attributed to the user-level call.
func Allocations(mod *ir.Module) diag.ShowAllocationsResult {
	target := mod.Target
	res := diag.ShowAllocationsResult{Sites: []diag.AllocationSite{}}
	summaries, _ := effectSummaries(mod, "")
	for _, f := range mod.Funcs {
		if f.Library || f.Inlined {
			continue // the library's own allocations are attributed to the user-level call
		}
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				c, ok := in.(*ir.Call)
				if !ok {
					continue
				}
				key := c.Intrinsic
				if key == "" {
					if isCloneCall(mod, c) {
						key = "clone"
					} else if lib := mod.Func(c.Callee); lib != nil && lib.Library {
						key = baseName(c.Callee)
					}
				}
				always, known := allocating[key]
				if known && c.Intrinsic == "" && key != "clone" {
					// a library entry: only where the callee may allocate
					if e := summaries[c.Callee]; e == nil || !e.allocates {
						continue
					}
				}
				if !known {
					// a library site: a library callee that may allocate
					if c.Fn == nil && c.Intrinsic == "" {
						if lib := mod.Func(c.Callee); lib != nil && lib.Library {
							if e := summaries[lib.Name]; e != nil && e.allocates {
								res.Sites = append(res.Sites, diag.AllocationSite{Loc: loc(f, b, c.Pos), Allocator: "system", Label: diag.LabelUnknown})
							}
						}
					}
					continue
				}
				if key == "clone" && (len(c.Dsts) != 1 || resolve.IsCopy(c.Dsts[0].Type)) {
					continue
				}
				site := diag.AllocationSite{Loc: loc(f, b, c.Pos), Allocator: "system", Label: diag.LabelUnknown}
				if always {
					site.Label = diag.LabelProven
					if len(c.TypeArgs) > 0 && c.TypeArgs[0] != nil {
						n := layout.ForTarget(target).Of(c.TypeArgs[0]).Size
						site.Size = &n
					} else if len(c.Args) == 1 {
						n := layout.ForTarget(target).Of(c.Args[0].Type).Size
						site.Size = &n
					}
				}
				res.Sites = append(res.Sites, site)
			}
		}
	}
	res.Sites = dedupe(res.Sites, func(s diag.AllocationSite) string {
		return s.Loc.File + "|" + s.Allocator + "|" + fmt.Sprint(s.Loc.Span)
	})
	sortByLoc(res.Sites, func(s diag.AllocationSite) diag.Loc { return s.Loc })
	return res
}

// checking maps intrinsics that perform a runtime generation or disjointness
// check to the check kind.
// checking maps the library operations that perform a generation or
// disjointness check (by their unspecialized name) to the check kind.
var checking = map[string]string{
	"Pool.get": diag.CheckGeneration, "Pool.at": diag.CheckGeneration, "Pool.free": diag.CheckGeneration,
	"Pool.get2": diag.CheckDisjoint, "Pool.at2": diag.CheckDisjoint,
}

// BoundsChecks reports every bounds, overflow, generation and disjointness
// check with its provenance label: one entry per source location and kind,
// aggregated over the IR occurrences of that location (generic
// instantiations, the copies inlining makes in each caller, and the
// retained callee when it is still reachable): proven, with the first
// proven occurrence's fact, when every occurrence is proven, and
// runtime-checked otherwise (PLAN.md 6.3).
func BoundsChecks(mod *ir.Module) diag.ShowBoundsChecksResult {
	return Snapshot(mod).Result
}

// BoundsSnapshot is one collection of a module's checks: the
// show-bounds-checks result and, for the unproven-reasons classification
// (specs/unproven-reasons), which unproven bounds entries have a
// runtime-checked slice occurrence whose high bound is not proven, and
// which entries have a slice occurrence, proven or not, whose high bound
// the proof pass read as a value minus a literal (specs/prove-nonstrict
// C2).
type BoundsSnapshot struct {
	Result       diag.ShowBoundsChecksResult
	highFailed   []bool // parallel to Result.Checks
	highNegative []bool // parallel to Result.Checks
}

// Snapshot collects mod's checks once, for BoundsChecks and for a
// Classifier.
func Snapshot(mod *ir.Module) *BoundsSnapshot {
	res := diag.ShowBoundsChecksResult{Checks: []diag.BoundsCheck{}}
	type key struct {
		loc  diag.Loc
		kind string
	}
	index := map[key]int{}
	highFailed := map[key]bool{}
	highNegative := map[key]bool{}
	add := func(f *ir.Func, b *ir.Block, p ast.Pos, kind string, prov ir.Provenance, sliceHighFailed, sliceHighNegative bool) {
		c := diag.BoundsCheck{Loc: loc(f, b, p), Kind: kind, Label: diag.Label(prov.Label)}
		if prov.Label == "proven" && prov.ProvenBy != "" {
			by := prov.ProvenBy
			c.ProvenBy = &by
		}
		k := key{c.Loc, kind}
		if c.Label != diag.Label("proven") && sliceHighFailed {
			highFailed[k] = true
		}
		if sliceHighNegative {
			highNegative[k] = true // any occurrence, proven or not
		}
		if i, seen := index[k]; seen {
			prev := &res.Checks[i]
			if c.Label != diag.Label("proven") {
				prev.Label, prev.ProvenBy = c.Label, nil // one unproven occurrence makes the location runtime-checked
			}
			return
		}
		index[k] = len(res.Checks)
		res.Checks = append(res.Checks, c)
	}
	for _, f := range mod.Funcs {
		if f.Library || f.Inlined {
			continue // the library's checks are reported at the user-level call that performs them
		}
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				switch i := in.(type) {
				case *ir.CheckBounds:
					add(f, b, i.Pos, diag.CheckBounds, i.Prov, i.Index == nil && !i.HighProven, i.Index == nil && i.HighNegative)
				case *ir.CheckOverflow:
					add(f, b, i.Pos, diag.CheckOverflow, i.Prov, false, false)
				case *ir.Call:
					key := i.Intrinsic
					if key == "" {
						if lib := mod.Func(i.Callee); lib != nil && lib.Library {
							key = baseName(i.Callee)
						}
					}
					if kind, ok := checking[key]; ok {
						add(f, b, i.Pos, kind, ir.RuntimeChecked, false, false)
					}
				}
			}
		}
	}
	sortByLoc(res.Checks, func(c diag.BoundsCheck) diag.Loc { return c.Loc })
	snap := &BoundsSnapshot{Result: res, highFailed: make([]bool, len(res.Checks)), highNegative: make([]bool, len(res.Checks))}
	for i, c := range res.Checks {
		snap.highFailed[i] = highFailed[key{c.Loc, c.Kind}]
		snap.highNegative[i] = highNegative[key{c.Loc, c.Kind}]
	}
	return snap
}

func sortByLoc[T any](xs []T, key func(T) diag.Loc) {
	sort.SliceStable(xs, func(i, j int) bool {
		a, b := key(xs[i]), key(xs[j])
		if a.File != b.File {
			return strings.Compare(a.File, b.File) < 0
		}
		if a.Span.Start != b.Span.Start {
			return a.Span.Start < b.Span.Start
		}
		return a.Span.End < b.Span.End
	})
}

// baseName strips the specialization suffix: "Vec.push[T=u64]" -> "Vec.push".
func baseName(name string) string {
	if i := strings.Index(name, "["); i >= 0 {
		return name[:i]
	}
	return name
}

// isCloneCall reports a call to a container's kern clone method (the deep
// copy behind copy(x)); a user method named clone is an ordinary call.
func isCloneCall(mod *ir.Module, c *ir.Call) bool {
	if c.Intrinsic != "" || c.Callee == "" {
		return false
	}
	lib := mod.Func(c.Callee)
	return lib != nil && lib.Library && strings.HasSuffix(baseName(c.Callee), ".clone")
}
