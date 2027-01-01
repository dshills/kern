package incremental

import (
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// Track edits using independent bytes and offsets. Resolution rewrites syntax trees,
// and callers may edit a source buffer in place between requests.
type cleanSnapshot struct {
	cfg     Config
	modules int
	files   []cleanFile
}

type cleanFile struct {
	name, text string
	spans      []editSpan
}

// Keep the original declaration identity across edits. The current byte
// span can change independently of the declaration and its type parameters.
type editSpan struct {
	ast.Pos
	original *resolve.FuncDecl
	constant *resolve.ConstDecl
	global   *resolve.GlobalDecl
}

func initializer(d ast.Decl) ast.Expr {
	switch d := d.(type) {
	case *ast.ConstDecl:
		return d.Value
	case *ast.GlobalDecl:
		return d.Value
	}
	return nil
}

func functions(d ast.Decl) []*ast.FuncDecl {
	switch d := d.(type) {
	case *ast.FuncDecl:
		return []*ast.FuncDecl{d}
	case *ast.ImplDecl:
		return d.Funcs
	}
	return nil
}

func snapshot(prog *resolve.Program, cfg Config, n int) *cleanSnapshot {
	c := &cleanSnapshot{cfg: cfg, modules: n, files: make([]cleanFile, len(prog.Sources))}
	index := make(map[string]*cleanFile, len(c.files))
	for i, src := range prog.Sources {
		if index[src.Name] != nil {
			return nil
		}
		c.files[i] = cleanFile{name: src.Name, text: string(src.Bytes)}
		index[src.Name] = &c.files[i]
	}
	for _, m := range prog.Modules {
		if m.Std {
			continue
		}
		for _, f := range m.Files {
			file := index[f.Name]
			if file == nil {
				return nil
			}
			for _, d := range f.Decls {
				switch decl := d.(type) {
				case *ast.ConstDecl:
					file.spans = append(file.spans, editSpan{Pos: decl.Value.Span(), constant: m.Consts[decl.Name]})
				case *ast.GlobalDecl:
					file.spans = append(file.spans, editSpan{Pos: decl.Value.Span(), global: m.Globals[decl.Name]})
				}
				for _, fn := range functions(d) {
					if fn.Body == nil {
						continue
					}
					fd := prog.Info.Funcs[fn]
					if fd == nil || fd.File != f.Name {
						return nil
					}
					file.spans = append(file.spans, editSpan{Pos: fn.Body.Pos, original: fd})
				}
			}
		}
	}
	return c
}

type batch struct {
	bodies       []resolve.Body
	values       []resolve.Initializer
	names        []string
	initializers []string
}

// changes compares the gaps between parsed bodies and initializers byte for byte. This
// includes all headers, imports, directives and the outer braces. A new
// declaration hidden in what used to be a body cannot slip through.
func (c *cleanSnapshot) changes(srcs []*source.File, tokens parser.TokenCache, lowering bool) (*cleanSnapshot, batch) {
	if len(c.files) != len(srcs) {
		return nil, batch{}
	}
	next := c
	var edits batch
	for i, src := range srcs {
		prev := c.files[i]
		if src.Name != prev.name {
			return nil, batch{}
		}
		if string(src.Bytes) == prev.text {
			continue
		}
		file, ds := tokens.Parse(src)
		if file == nil || len(ds) != 0 {
			return nil, batch{}
		}
		now := cleanFile{name: src.Name, text: string(src.Bytes)}
		oldEnd, newEnd := 0, 0
		// Only the interior of a function body, or the expression
		// after an initializer's equals sign, is allowed to change.
		match := func(cur ast.Pos, border int) (editSpan, bool, bool) {
			if len(now.spans) >= len(prev.spans) {
				return editSpan{}, false, false
			}
			old := prev.spans[len(now.spans)]
			if (old.original != nil) != (border == 1) || prev.text[oldEnd:old.Start+border] != now.text[newEnd:cur.Start+border] {
				return editSpan{}, false, false
			}
			span := old
			span.Pos = cur
			now.spans = append(now.spans, span)
			oldEnd, newEnd = old.End-border, cur.End-border
			return old, prev.text[old.Start:oldEnd] != now.text[cur.Start:newEnd], true
		}
		for _, d := range file.Decls {
			if value := initializer(d); value != nil {
				old, changed, ok := match(value.Span(), 0)
				if !ok || (old.constant == nil && old.global == nil) {
					return nil, batch{}
				}
				v := resolve.Initializer{File: src.Name, Const: old.constant, Global: old.global, Value: value}
				if changed {
					edits.initializers = append(edits.initializers, v.SourceName())
				}
				if changed || (lowering && old.Start != value.Span().Start) {
					edits.values = append(edits.values, v)
				}
				continue
			}
			fns := functions(d)
			if lowering && oldEnd != newEnd && len(fns) == 0 {
				return nil, batch{}
			}
			// Destructors have their own resolver and emitted locations.
			// Do not move one while refreshing the surrounding methods.
			var destructor *ast.Destructor
			if impl, ok := d.(*ast.ImplDecl); ok {
				destructor = impl.Destructor
			}
			for _, fn := range fns {
				if fn.Body == nil {
					if lowering && oldEnd != newEnd {
						return nil, batch{}
					}
					continue
				}
				cur := fn.Body.Pos
				if destructor != nil && destructor.Start < cur.Start {
					if lowering && oldEnd != newEnd {
						return nil, batch{}
					}
					destructor = nil
				}
				old, changed, ok := match(cur, 1)
				if !ok {
					return nil, batch{}
				}
				if changed {
					edits.names = append(edits.names, old.original.SourceName())
				}
				if changed || (lowering && old.Start != cur.Start) {
					edits.bodies = append(edits.bodies, resolve.Body{Original: old.original, Decl: fn})
				}
			}
			if lowering && destructor != nil && oldEnd != newEnd {
				return nil, batch{}
			}
		}
		if len(prev.spans) != len(now.spans) || prev.text[oldEnd:] != now.text[newEnd:] {
			return nil, batch{}
		}
		if next == c {
			copy := *c
			copy.files = slices.Clone(c.files)
			next = &copy
		}
		next.files[i] = now
	}
	slices.Sort(edits.names)
	slices.Sort(edits.initializers)
	return next, edits
}

// CheckEdits is diagnostic-only. Preserve the single-function return for
// callers of that API. Stats lists function and initializer edits separately. Never
// put partial facts into the module cache or expose them through Program.
func (s *Session) CheckEdits(srcs []*source.File, cfg Config, tokens parser.TokenCache) ([]diag.Diagnostic, Stats, string, error) {
	s.prog = nil
	if c := s.bodies.clean; c != nil && c.cfg == cfg {
		next, edits := c.changes(srcs, tokens, false)
		if next != nil {
			bodies, names := edits.bodies, edits.names
			var name string
			if len(names) == 1 {
				name = names[0]
			}
			if edit, ok := s.bodies.checked(srcs, next, edits, tokens); ok {
				s.bodies = edit.Next
				return []diag.Diagnostic{}, edit.Stats, name, nil
			}
			// Refresh declarations for an error or unsupported body. This
			// also keeps diagnostic locations and suggested fixes exact.
			if len(bodies) == 1 && len(edits.values) == 0 && !s.bodies.reachesCallers(edits) {
				body := bodies[0]
				if prog, fn := resolve.ResolveBodyForTarget(srcs, tokens, body.Original.File, body.Decl.Body.Pos, cfg.Target); fn != nil {
					ds := prog.Diags
					if len(ds) == 0 {
						ds = check.CheckFunction(prog, body.Original.File, fn)
					}
					if len(ds) == 0 {
						s.bodies = NewBodies(prog, cfg, c.modules)
						ds = []diag.Diagnostic{}
					}
					return ds, bodyStats(c.modules, edits), name, nil
				}
			}
		}
	}
	ds, st, err := s.CheckWithTokens(srcs, cfg, tokens)
	if s.prog != nil {
		s.bodies = NewBodies(s.prog, cfg, st.Modules)
		s.prog = nil
	}
	return ds, st, "", err
}
