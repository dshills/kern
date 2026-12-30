package lower

import (
	"maps"
	"strings"

	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// Versions holds the latest checked replacement for each edited declaration.
// A later request for a new type must use that replacement, even if the
// declaration had no live instances when it was edited.
type Versions struct {
	funcs  map[*resolve.FuncDecl]version
	values map[string]resolve.Initializer
}

type version struct {
	Decl *resolve.FuncDecl
	Info *resolve.Info
}

// Updated shares unchanged maps with the last good snapshot. Keep one
// checked version per declaration even when it has no current readers.
func (v Versions) Updated(info *resolve.Info, bodies []resolve.Body, values []resolve.Initializer) Versions {
	if len(bodies) > 0 {
		next := make(map[*resolve.FuncDecl]version, len(v.funcs)+len(bodies))
		maps.Copy(next, v.funcs)
		for _, b := range bodies {
			next[b.Original] = version{Decl: info.Funcs[b.Decl], Info: info}
		}
		v.funcs = next
	}
	if len(values) > 0 {
		next := make(map[string]resolve.Initializer, len(v.values)+len(values))
		maps.Copy(next, v.values)
		for _, value := range values {
			next[value.SourceName()] = value
		}
		v.values = next
	}
	return v
}

// Record every request, including hits. Several callers can share the
// same specialization. Closure lowering keeps cur on its enclosing owner.
func (l *lowerer) dependency(name string) {
	if l.incremental && l.cur != "" {
		inst := l.done[l.cur].Instance
		inst.Dependencies = append(inst.Dependencies, name)
	}
}

// ReplaceBodies replays the previous roots into a fresh debug module.
// Unchanged functions supply their saved dependencies. Rebuilt functions
// issue real requests, which can add specializations or retire old ones.
func ReplaceBodies(old *ir.Module, originalInfo *resolve.Info, prog *resolve.Program, bodies []resolve.Body, edits []resolve.Initializer, versions Versions) (mod *ir.Module, reused int) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(lowerError); !ok {
				panic(r)
			}
			mod, reused = nil, 0
		}
	}()
	l := &lowerer{
		incremental: true, versions: versions, original: originalInfo,
		prog: prog, info: originalInfo, mod: &ir.Module{Target: prog.Target},
		done:     make(map[string]*ir.Func, len(old.Funcs)),
		retained: make(map[string]*ir.Global, len(old.Globals)),
		parent:   map[string]string{}, dtorType: map[string]*resolve.Named{},
	}
	if len(edits) == 0 {
		for _, g := range old.Globals {
			l.retained[g.Name] = g
		}
	}
	dirty := make(map[string]bool, len(edits))
	for _, v := range edits {
		dirty[v.SourceName()] = true
	}
	changed := make(map[*resolve.FuncDecl]bool, len(bodies))
	for _, b := range bodies {
		changed[b.Original] = true
	}

	// Exclude all instances of each edited definition before resolving
	// any caller. A nested closure is private to its outermost function.
	var work []string
	for _, f := range old.Funcs {
		if f.Instance == nil {
			return nil, 0
		}
		if f.Instance.Root {
			work = append(work, f.Name)
		}
		owner := f
		if f.Closure {
			name, _, _ := strings.Cut(f.Name, closureMarker)
			owner = old.Func(name)
			if owner == nil || owner.Instance == nil {
				return nil, 0
			}
		}
		if changed[owner.Instance.Decl] || readsChanged(owner.Instance, dirty) {
			continue
		}
		l.done[f.Name] = f
		for _, g := range f.Instance.Globals {
			l.retained[g.Name] = g
		}
	}

	live := make(map[string]bool, len(old.Funcs))
	for len(work) > 0 {
		name := work[0]
		work = work[1:]
		if live[name] {
			continue
		}
		live[name] = true
		f := l.done[name]
		if f == nil {
			// A retained caller knows the IR name. Recover the exact type
			// arguments, including receiver bindings, without parsing it.
			prev := old.Func(name)
			if prev == nil || prev.Instance.Decl == nil {
				return nil, 0
			}
			inst := prev.Instance
			if l.request(inst.Decl, inst.Subst, prev.File) != name {
				return nil, 0
			}
			l.drain()
			f = l.done[name]
		}
		if f.Instance == nil {
			return nil, 0
		}
		if prev := old.Func(name); prev != nil && f != prev {
			f.Instance.Root = prev.Instance.Root
		}
		work = append(work, f.Instance.Dependencies...)
	}
	if len(l.diags) != 0 || len(ir.Validate(l.mod)) != 0 {
		return nil, 0
	}

	// Preserve native unit order for retained names. Only reachable new
	// functions join the snapshot. Never mutate a prior module's index.
	m := &ir.Module{Target: old.Target, Name: old.Name, Entry: old.Entry, Tests: old.Tests, TestSetup: old.TestSetup, TestTeardown: old.TestTeardown, Files: sourceFiles(prog), Funcs: make([]*ir.Func, 0, len(live))}
	for _, f := range old.Funcs {
		if live[f.Name] {
			next := l.done[f.Name]
			m.Add(next)
			if next == f {
				reused++
			}
		}
	}
	for _, f := range l.mod.Funcs {
		if live[f.Name] && old.Func(f.Name) == nil {
			m.Add(f)
		}
	}
	if len(old.Globals)+len(l.mod.Globals) > 0 {
		assignSlots(m)
	}
	return m, reused
}
