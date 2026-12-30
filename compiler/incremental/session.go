package incremental

import (
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// Session is a single caller's in-memory check cache. Its zero value is
// ready for use. It retains one entry per module of the last resolved
// snapshot, regardless of how many edits the caller makes.
type Session struct {
	cfg     Config
	digest  string
	entries map[string]*entry
	prog    *resolve.Program
	bodies  Bodies
}

// Program returns the fresh debug resolution of the last successful Check,
// or nil on an unchanged snapshot or after any failure. Before lowering,
// run check.CheckModules for the modules outside Stats.Rechecked (including
// core and std) to populate their ownership facts. No later Check reuses
// any part of this program.
func (s *Session) Program() *resolve.Program { return s.prog }

// Check checks a complete source snapshot without accessing a cache
// directory. A change requires fresh resolution, but reuses the ownership
// diagnostics of modules whose source and imported interfaces still match.
func (s *Session) Check(srcs []*source.File, cfg Config) ([]diag.Diagnostic, Stats, error) {
	return s.CheckWithTokens(srcs, cfg, nil)
}

// CheckWithTokens accepts an optional token cache from project discovery.
func (s *Session) CheckWithTokens(srcs []*source.File, cfg Config, tokens parser.TokenCache) ([]diag.Diagnostic, Stats, error) {
	s.prog = nil
	digest := hashFiles(srcs)
	if s.cfg == cfg && s.digest == digest {
		n := len(s.entries)
		st := Stats{Modules: n, Hits: n, Ifaces: make(map[string]string, n)}
		ds := []diag.Diagnostic{}
		for name, e := range s.entries {
			st.Ifaces[name] = e.Iface
			ds = append(ds, e.Diags...)
		}
		diag.Sort(ds)
		detachDiagnostics(ds)
		return ds, st, nil
	}

	prog := resolve.ResolveWithTokensForTarget(srcs, false, tokens, cfg.Target)
	if ds := prog.Diags; len(ds) > 0 {
		// A broken intermediate edit must neither replace good entries
		// nor expose a previous program for testing.
		diag.Sort(ds)
		return ds, Stats{}, nil
	}
	parsed := make(map[string]*ast.File, len(srcs))
	for _, m := range prog.Modules {
		if !m.Std {
			for _, f := range m.Files {
				parsed[f.Name] = f
			}
		}
	}
	mods, _ := group(srcs, parsed)
	order, ok := depOrder(mods)
	if !ok {
		return fullForTarget(srcs, cfg.Target), Stats{Modules: len(mods), Rechecked: names(mods)}, nil
	}

	// Unlike persistent entries these cannot outlive their compiler, so
	// there is no need to read and hash the executable on first use.
	next := make(map[string]*entry, len(order))
	ds, st, err := checkResolved(prog, order, cfg, "", func(name, key string) *entry {
		if e := s.entries[name]; e != nil && e.Key == key {
			next[name] = e
			return e
		}
		return nil
	}, func(name string, e *entry) error {
		next[name] = e
		return nil
	})
	if err == nil {
		s.cfg, s.digest, s.entries = cfg, digest, next
		if len(ds) == 0 {
			s.prog = prog
		}
	}
	detachDiagnostics(ds)
	return ds, st, err
}

// The result slice is fresh, but its diagnostics can contain pointers
// into the cache. A caller may edit a quick fix before applying it.
func detachDiagnostics(ds []diag.Diagnostic) {
	for i := range ds {
		d := &ds[i]
		d.Related = slices.Clone(d.Related)
		if d.OpIndex != nil {
			idx := *d.OpIndex
			d.OpIndex = &idx
		}
		if d.Fix == nil {
			continue
		}
		d.Fix = &diag.StructuredEdit{Ops: slices.Clone(d.Fix.Ops)}
		for j := range d.Fix.Ops {
			op := &d.Fix.Ops[j]
			if op.At != nil {
				at := *op.At
				op.At = &at
			}
			if op.Span != nil {
				span := *op.Span
				op.Span = &span
			}
		}
	}
}
