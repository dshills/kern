package check

import (
	"maps"
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/resolve"
)

// On a failed Result, lower cleans initialized outputs after exiting
// local scopes. Workers in this function have joined, but a caller can
// still have outstanding loans when the destructor runs.
func (f *fn) failedOutputs(st *flow, pos ast.Pos) {
	if f.c.graph == nil {
		return
	}
	for _, o := range slices.Backward(f.outParams) {
		f.dropOutput(st, o, st.vars[o], pos)
	}
}

// Replacing or forwarding partial output storage destroys just its
// initialized fields. A complete object owns its own destructor too.
func (f *fn) dropOutput(st *flow, sym *resolve.Symbol, v *varState, pos ast.Pos) {
	if v == nil || v.st == stMoved {
		return
	}
	if v.st == stInit || v.outputs != nil && v.outputs.whole {
		f.dropAccess(st, sym.Type, pos)
		return
	}
	if n, ok := sym.Type.(*resolve.Named); ok {
		for _, field := range n.Decl.Fields {
			if v.ownsField(field.Name) {
				_, t := resolve.FieldType(n, field.Name)
				f.dropAccess(st, t, pos)
			}
		}
	}
}

// Forwarding starts after argument evaluation. A ? in a later argument
// can still leave the previous partial value to clean up.
func (f *fn) forwardOutputs(st *flow, args []*access, ret resolve.Type) {
	for _, a := range args {
		if a.kind != accInit || a.pl.root.Conv != ast.ConvOut {
			continue
		}
		v := st.get(a.pl.root)
		f.dropOutput(st, a.pl.root, v, a.pos)
		v.st, v.fields, v.outputs = stUninit, nil, nil
		if n, ok := ret.(*resolve.Named); !ok || n.Decl.Name != "Result" || n.Decl.Module != "core" {
			v.st = stInit
		}
	}
}

// Definite assignment intersects fields across predecessors. Cleanup
// needs to know what each predecessor may own. Simply unioning fields
// can invent a whole object, and a call to its destructor, when the
// fields were initialized on mutually exclusive paths.
type outputPaths struct {
	whole bool
	sets  []map[string]bool
}

func (v *varState) ownsField(name string) bool {
	return v.fields[name] || v.outputs != nil && (v.outputs.whole || slices.ContainsFunc(v.outputs.sets, func(s map[string]bool) bool { return s[name] }))
}

// A superset accounts for all the same field drops and can become a
// complete object with any sequence of stores that completes the subset.
func (p *outputPaths) include(s map[string]bool) {
	if len(s) == 0 {
		return
	}
	for _, other := range p.sets {
		if containsFields(other, s) {
			return
		}
	}
	p.sets = slices.DeleteFunc(p.sets, func(other map[string]bool) bool { return containsFields(s, other) })
	p.sets = append(p.sets, s)
	// Independent branches can produce exponentially many alternatives.
	// Widen only the cleanup summary, never definite initialization.
	const maxAlternatives = 64
	if len(p.sets) > maxAlternatives {
		union := map[string]bool{}
		for _, fields := range p.sets {
			maps.Copy(union, fields)
		}
		p.sets = []map[string]bool{union}
	}
}

func containsFields(a, b map[string]bool) bool {
	for field := range b {
		if !a[field] {
			return false
		}
	}
	return true
}

func mergeOutputPaths(a, b *varState) *outputPaths {
	var next outputPaths
	for _, v := range []*varState{a, b} {
		if v.st == stMoved {
			continue
		}
		if v.st == stInit || v.outputs != nil && v.outputs.whole {
			return &outputPaths{whole: true}
		}
		if v.outputs != nil {
			for _, s := range v.outputs.sets {
				next.include(s)
			}
		} else {
			next.include(maps.Clone(v.fields))
		}
	}
	if len(next.sets) == 0 {
		return nil
	}
	return &next
}

func (v *varState) storeOutputField(root *resolve.Symbol, name string) {
	if v.outputs == nil || v.outputs.whole {
		return
	}
	n, ok := root.Type.(*resolve.Named)
	if !ok {
		return
	}
	next := &outputPaths{}
	for _, s := range v.outputs.sets {
		fields := maps.Clone(s)
		fields[name] = true
		if len(fields) == len(n.Decl.Fields) {
			v.outputs = &outputPaths{whole: true}
			return
		}
		next.include(fields)
	}
	v.outputs = next
}
