package lower

import (
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// Reuse a slot only when the initializer is unchanged. Readers of a
// replaced initializer get new storage without modifying the old snapshot.
func (l *lowerer) storage(name string, t resolve.Type, init any, readOnly bool) *ir.Global {
	if g := l.retained[name]; g != nil {
		return g
	}
	g := &ir.Global{ID: len(l.mod.Globals), Name: name, Type: t, Init: init, ReadOnly: readOnly}
	if l.original != nil {
		g.ID = -1 // assign after traversal, when the live slots are known
	}
	l.mod.Globals = append(l.mod.Globals, g)
	return g
}

func (l *lowerer) readValue(name string, g *ir.Global) bool {
	inst := l.done[l.cur].Instance
	if inst.Values == nil {
		inst.Values = make(map[string]bool)
	}
	// A folded dependency may later also be read directly. Only the
	// direct read needs a storage slot.
	if g != nil && !slices.Contains(inst.Globals, g) {
		inst.Globals = append(inst.Globals, g)
	}
	first := !inst.Values[name]
	inst.Values[name] = true
	return first
}

// An aggregate can be folded without ever lowering its input expressions.
// Include those inputs in the reader's dependency set too.
func (l *lowerer) foldedInputs(k *resolve.ConstDecl) {
	for _, dep := range l.folder.References[k] {
		if l.readValue(dep.Module+"."+dep.Name, nil) {
			l.foldedInputs(dep)
		}
	}
}

func (fl *fnLower) constant(k *resolve.ConstDecl, t resolve.Type) operand {
	l := fl.l
	g := l.constGlobal(k)
	expr := k.Value
	info := l.info
	if l.incremental {
		name := k.Module + "." + k.Name
		if l.readValue(name, g) && g != nil {
			l.foldedInputs(k)
		}
		// An edited function's partial typing maps only cover its body.
		// Evaluate a constant using the facts from its own latest check.
		if v, ok := l.versions.values[name]; ok {
			expr, info = v.Value, v.Info
		} else if l.original != nil {
			info = l.original
		}
	}
	if g != nil {
		return operand{pl: ir.Place{Global: g}, perm: ast.ConvView}
	}
	if l.evaluating == nil {
		l.evaluating = make(map[*resolve.ConstDecl]bool)
	}
	if l.evaluating[k] {
		fl.fail(expr.Span(), "cyclic constant %s", k.Name)
	}
	l.evaluating[k] = true
	prev := l.info
	l.info = info
	result := fl.expr(expr, t)
	l.info = prev
	delete(l.evaluating, k)
	return result
}

func readsChanged(inst *ir.Instance, dirty map[string]bool) bool {
	for name := range inst.Values {
		if dirty[name] {
			return true
		}
	}
	return false
}

// Preserve IDs embedded in retained functions. New globals take the
// lowest free IDs, so the slot count is bounded by the peak live set.
// A dead slot leaves no initializer or symbol in the rebuilt module.
func assignSlots(m *ir.Module) {
	var fresh []*ir.Global
	seen := map[*ir.Global]bool{}
	for _, f := range m.Funcs {
		for _, g := range f.Instance.Globals {
			if seen[g] {
				continue
			}
			seen[g] = true
			if g.ID < 0 {
				fresh = append(fresh, g)
				continue
			}
			for len(m.Globals) <= g.ID {
				m.Globals = append(m.Globals, nil)
			}
			m.Globals[g.ID] = g
		}
	}
	next := 0
	for _, g := range fresh {
		for next < len(m.Globals) && m.Globals[next] != nil {
			next++
		}
		if next == len(m.Globals) {
			m.Globals = append(m.Globals, nil)
		}
		g.ID, m.Globals[next] = next, g
	}
	m.Globals = slices.DeleteFunc(m.Globals, func(g *ir.Global) bool { return g == nil })
}
