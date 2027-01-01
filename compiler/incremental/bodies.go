package incremental

import (
	"slices"
	"strings"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// Bodies retains the declaration environment and source boundaries of a
// successful compilation. Only lowering sessions keep edited typing facts
// so they can specialize these declarations for types requested later.
type Bodies struct {
	clean    *cleanSnapshot
	base     *resolve.Program
	versions lower.Versions
}

func NewBodies(prog *resolve.Program, cfg Config, modules int) Bodies {
	return Bodies{clean: snapshot(prog, cfg, modules), base: &resolve.Program{Core: prog.Core, Main: prog.Main, Modules: prog.Modules}}
}

// Replacement is one atomic batch. Bodies includes functions whose source
// locations moved. Only actual edits seed affected-test selection.
type Replacement struct {
	Next    Bodies
	Program *resolve.Program
	Bodies  []resolve.Body
	Values  []resolve.Initializer
	Stats   Stats
}

func bodyStats(n int, edits batch) Stats {
	st := Stats{Modules: n, Functions: edits.names, Initializers: edits.initializers}
	for _, name := range slices.Concat(edits.names, edits.initializers) {
		module, _, _ := strings.Cut(name, ".")
		st.Rechecked = append(st.Rechecked, module)
	}
	slices.Sort(st.Rechecked)
	st.Rechecked = slices.Compact(st.Rechecked)
	st.Hits = n - len(st.Rechecked)
	return st
}

// Recheck never mutates the old snapshot. Publish Next only after lowering
// and validation succeed. On any uncertainty use the normal compiler, also
// the sole source of diagnostics for rejected edits.
func (b Bodies) Recheck(srcs []*source.File, cfg Config, tokens parser.TokenCache) (Replacement, bool) {
	c := b.clean
	if c == nil || c.modules == 0 || cfg != c.cfg {
		return Replacement{}, false
	}
	next, edits := c.changes(srcs, tokens, true)
	if next == nil {
		return Replacement{}, false
	}
	edit, ok := b.checked(srcs, next, edits, tokens)
	if ok && edit.Program != nil {
		edit.Next.versions = b.versions.Updated(edit.Program.Info, edits.bodies, edits.values)
	}
	return edit, ok
}

// reachesCallers reports whether an edit can change what a call does to a
// thread_local. That decides conflicts in unchanged callers, in any module,
// so the program must be checked as a whole. A constant matters only if it
// can hold a function.
func (b Bodies) reachesCallers(edits batch) bool {
	declared := false
	for _, m := range b.base.Modules {
		declared = declared || len(m.Globals) > 0
	}
	return declared && (len(edits.names) > 0 || slices.ContainsFunc(edits.values, func(v resolve.Initializer) bool {
		if v.Const == nil {
			return false
		}
		_, prim := v.Const.Type.(*resolve.Prim)
		return !prim
	}))
}

func (b Bodies) checked(srcs []*source.File, next *cleanSnapshot, edits batch, tokens parser.TokenCache) (Replacement, bool) {
	b.clean = next
	bodies := edits.bodies
	edit := Replacement{Next: b, Bodies: bodies, Values: edits.values, Stats: bodyStats(next.modules, edits)}
	if len(bodies) == 0 && len(edits.values) == 0 {
		return edit, true
	}
	prog := resolve.RecheckBodies(b.base, srcs, bodies, edits.values)
	if prog == nil {
		return Replacement{}, false
	}
	for _, body := range bodies {
		if len(check.CheckFunction(prog, body.Original.File, body.Decl)) != 0 {
			return Replacement{}, false
		}
	}
	if b.reachesCallers(edits) {
		// The partial program has facts only about the edited bodies.
		full := resolve.ResolveWithTokensForTarget(srcs, false, tokens, next.cfg.Target)
		if len(full.Diags) != 0 || len(check.CheckModules(full, func(n string) bool { return !full.IsStd(n) })) != 0 {
			return Replacement{}, false
		}
	}
	edit.Program = prog
	return edit, true
}

// Lower replaces the batch in an unoptimized debug program. Inlining
// or other cross-function transforms could bake stale callees into callers.
func (edit Replacement) Lower(old *ir.Module, original *resolve.Info) (*ir.Module, int) {
	if opt.ExecOptionsFor("debug") != (opt.Options{SkipProve: true}) {
		return nil, 0
	}
	if len(edit.Bodies) == 0 && len(edit.Values) == 0 {
		return old, len(old.Funcs)
	}
	return lower.ReplaceBodies(old, original, edit.Program, edit.Bodies, edit.Values, edit.Next.versions)
}
