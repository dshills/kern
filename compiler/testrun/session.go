package testrun

import (
	"slices"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// Session keeps one validated debug test program. It holds no interpreter,
// passing results or mutable runtime state. Like incremental.Session, use it
// sequentially and keep sources immutable for the duration of a request.
type Session struct {
	bodies       incremental.Bodies
	originalInfo *resolve.Info
	level        *level
	filter       string
	stackBytes   int
	failed       []string
	previous     map[string]regression
}

// Reuse counts IR functions, including library functions and intrinsics.
type Reuse struct {
	Hits      int `json:"hits"`
	Functions int `json:"functions"`
}

// Selection explains why a session ran all tests or kept particular ones.
type Selection struct {
	Mode    string                         `json:"mode"`
	Reasons map[string]analysis.TestReason `json:"reasons,omitempty"`
}

// Plan separates checking from execution so the driver can enforce project
// policies, budgets and test directives on every request, including a hit.
type Plan struct {
	Stats     incremental.Stats
	Function  string
	IR        Reuse
	Selection *Selection // optional, set before RunAffected to collect the explanation
	Omitted   int        // tests excluded by RunAffected, never counted as passes

	session *Session
	srcs    []*source.File
	cfg     incremental.Config
	opts    Options
	prog    *resolve.Program
	ready   *level
	next    incremental.Bodies
}

func filterKey(o Options) string {
	if o.Filter == nil {
		return ""
	}
	return o.Filter.String()
}

func (s *Session) Prepare(checks *incremental.Session, srcs []*source.File, cfg incremental.Config, tokens parser.TokenCache, o Options) (*Plan, []diag.Diagnostic, error) {
	p := &Plan{session: s, srcs: srcs, cfg: cfg, opts: o}
	if s.level != nil && s.filter == filterKey(o) && s.stackBytes == o.StackBytes {
		if edit, ok := s.bodies.Recheck(srcs, cfg, tokens); ok && p.reuse(edit) {
			return p, nil, nil
		}
	}
	ds, stats, err := checks.CheckWithTokens(srcs, cfg, tokens)
	p.Stats, p.prog = stats, checks.Program()
	return p, ds, err
}

func (p *Plan) reuse(edit incremental.Replacement) bool {
	s := p.session
	lv := s.level
	hits := len(lv.mod.Funcs)
	if len(edit.Bodies) > 0 || len(edit.Values) > 0 {
		mod, reused := edit.Lower(lv.mod, s.originalInfo)
		if mod == nil {
			return false
		}
		if len(edit.Stats.Functions) == 1 {
			p.Function = edit.Stats.Functions[0]
		}
		decls := make(map[string]*ast.FuncDecl, len(edit.Bodies))
		for _, body := range edit.Bodies {
			decls[body.Original.SourceName()] = body.Decl
		}
		tests := slices.Clone(lv.tests)
		for i, t := range tests {
			if fn := decls[t.Name]; fn != nil {
				tests[i].Span = diag.Span{Start: fn.Start, End: fn.End}
				tests[i].Decl = fn
			}
		}
		lv = &level{mod: mod, tests: tests}
		hits = reused
	}
	p.Stats, p.IR, p.ready = edit.Stats, Reuse{hits, len(lv.mod.Funcs)}, lv
	p.next = edit.Next
	return true
}

func (p *Plan) remember(prog *resolve.Program, lv *level) {
	p.IR = Reuse{Functions: len(lv.mod.Funcs)}
	*p.session = Session{originalInfo: prog.Info, bodies: incremental.NewBodies(prog, p.cfg, p.Stats.Modules), level: lv, filter: filterKey(p.opts), stackBytes: p.opts.StackBytes}
}

// Run executes every selected test, including when all functions were reused.
func (p *Plan) Run() (*Result, []diag.Diagnostic, error) { return p.run(false) }

// RunAffected selects tests that reach edited bodies or initializers and
// previous failures. Call Run for tests that depend on external inputs.
func (p *Plan) RunAffected() (*Result, []diag.Diagnostic, error) { return p.run(true) }

func (p *Plan) run(affected bool) (*Result, []diag.Diagnostic, error) {
	s := p.session
	p.opts.previous = s.previous
	var result *Result
	var ds []diag.Diagnostic
	var err error
	changed := p.Stats.Functions
	if len(p.Stats.Initializers) > 0 {
		changed = slices.Concat(changed, p.Stats.Initializers)
	}
	if p.Selection != nil {
		switch {
		case !affected:
			p.Selection.Mode = "full"
		case p.ready == nil:
			p.Selection.Mode = "full_compile"
		case len(changed) == 0:
			p.Selection.Mode = "unchanged"
		default:
			p.Selection.Mode = "single_test"
		}
	}
	if p.ready == nil {
		result, ds, err = executeChecked(p.srcs, p.prog, p.Stats.Rechecked, p.opts, p)
	} else {
		// Publish only after the caller has checked project policies.
		s.level, s.bodies = p.ready, p.next
		lv := p.ready
		if affected && len(changed) > 0 && len(lv.tests) > 1 {
			lv = selectAffected(lv, changed, s.failed, p.Selection)
			p.Omitted = len(p.ready.tests) - len(lv.tests)
		}
		o := p.opts
		o.Partial = o.Partial || p.Omitted > 0
		o.Configs = []Config{{Engine: "interp", Opt: "debug"}}
		o.Skipped = nil
		result, ds, err = runLevels(p.srcs, o, map[string]*level{"debug": lv}, lv.tests)
	}
	if err != nil || len(ds) > 0 || result == nil || len(result.Tests) == 0 {
		*s = Session{}
	} else {
		s.failed = nil
		s.previous = nil
		for _, t := range result.Tests {
			if t.Status != "pass" {
				s.failed = append(s.failed, t.Name)
				if p.opts.Replay == "" && t.Prop != nil && len(t.Prop.Arguments) > 0 {
					if s.previous == nil {
						s.previous = make(map[string]regression)
					}
					s.previous[t.Name] = regression{slices.Clone(t.Prop.Arguments), slices.Clone(t.Prop.Counterexample)}
				}
			}
		}
	}
	return result, ds, err
}

func selectAffected(lv *level, changed, failed []string, selection *Selection) *level {
	var why map[string]analysis.TestReason
	if selection != nil {
		why = make(map[string]analysis.TestReason)
		selection.Mode = "unknown_callers"
	}
	keep := analysis.AffectedWithReasons(lv.mod, why, changed...)
	if len(keep) == 0 {
		return lv
	}
	if selection != nil {
		selection.Mode, selection.Reasons = "affected", why
	}
	for _, name := range failed {
		if why != nil && !keep[name] {
			why[name] = analysis.TestReason{Reason: "previous_failure"}
		}
		keep[name] = true
	}
	if len(keep) == len(lv.tests) {
		return lv
	}
	// Keep test and hook indexes aligned; never narrow the cached module.
	mod := *lv.mod
	mod.Tests, mod.TestSetup, mod.TestTeardown = nil, nil, nil
	var tests []Test
	for i, t := range lv.tests {
		if keep[t.Name] {
			tests = append(tests, t)
			mod.Tests = append(mod.Tests, t.Name)
			mod.TestSetup = append(mod.TestSetup, lv.mod.TestSetup[i])
			mod.TestTeardown = append(mod.TestTeardown, lv.mod.TestTeardown[i])
		}
	}
	return &level{mod: &mod, tests: tests}
}
