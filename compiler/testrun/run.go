package testrun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// Config is one (engine, opt level) pair.
type Config struct {
	Engine string `json:"engine"` // "interp" or "native"
	Opt    string `json:"opt"`    // "debug" or "release"
}

// AllConfigs are the four configurations in the order of R6.
var AllConfigs = []Config{{"interp", "debug"}, {"interp", "release"}, {"native", "debug"}, {"native", "release"}}

// Skip names an engine left out and why (R6).
type Skip struct {
	Engine string `json:"engine"`
	Reason string `json:"reason"`
}

// TrapInfo is the compared part of a trap record (R8, R9).
type TrapInfo struct {
	Kind string    `json:"kind"`
	File string    `json:"file"`
	Span diag.Span `json:"span"`
}

// Run is one execution of one test in one configuration (R8, R11).
type Run struct {
	Engine  string    `json:"engine"`
	Opt     string    `json:"opt"`
	Outcome string    `json:"outcome"` // return | trap | exit | crash | timeout
	Status  int       `json:"status"`
	Trap    *TrapInfo `json:"trap"`
	// Message is what a failing expect_msg wrote before its trap
	// (specs/test-runs R1); absent for any other run.
	Message         string `json:"message,omitempty"`
	Stdout          string `json:"stdout"`
	StdoutTruncated bool   `json:"stdout_truncated"`
	Millis          int64  `json:"millis"`
	out             output // the captured output's head, length and digest, compared by Agree
}

// TestResult is one test's entry in the response (R11).
type TestResult struct {
	Name     string          `json:"name"`
	Loc      diag.Loc        `json:"loc"`
	Expect   Expect          `json:"expect"`
	Status   string          `json:"status"` // pass | fail | mismatch | timeout | skipped
	Runs     []Run           `json:"runs"`
	Prop     *PropResult     `json:"prop,omitempty"`
	DetSched *DetSchedResult `json:"det_sched,omitempty"`
}

// Summary counts the tests by status.
type Summary struct {
	Pass     int `json:"pass"`
	Fail     int `json:"fail"`
	Mismatch int `json:"mismatch"`
	Timeout  int `json:"timeout"`
	Skipped  int `json:"skipped"`
}

// Result is the response's result object (R11).
type Result struct {
	Configurations []Config     `json:"configurations"`
	Skipped        []Skip       `json:"skipped"`
	Tests          []TestResult `json:"tests"`
	Summary        Summary      `json:"summary"`
}

// OK reports whether every test passed or was skipped.
func (r *Result) OK() bool { return r.Summary.Fail+r.Summary.Mismatch+r.Summary.Timeout == 0 }

// Options select what Execute runs.
type Options struct {
	StackBytes  int     // effective hosted stack limit, zero for the runtime default
	VirtualTime *uint64 // optional initial nanoseconds, reset per interpreter run
	Fuzz        bool    // one interpreter configuration, coverage-guided property trials
	Regressions []Regression
	Partial     bool // selected source files or affected tests can omit other properties
	previous    map[string]regression
	Configs     []Config
	Skipped     []Skip
	Timeout     time.Duration
	Filter      *regexp.Regexp // nil: every test
	// Jobs is how many runs proceed at once (specs/test-runs R3); below 1
	// is one. The response does not depend on it, apart from the runs'
	// times.
	Jobs int
	// Seed overrides the default seed for //! prop: and //! det_sched: tests.
	Seed *uint64
	// Cases overrides each property case count. Zero uses the directive.
	Cases int
	// Replay runs property tests on one exact hex choice tape instead of
	// generating random cases.
	Replay string
	// DetSched forces deterministic concurrency scheduling on all tests in
	// the interpreter. DetRuns sets the number of schedules (default 16).
	// DetSeed pins a single deterministic schedule seed (1 run).
	DetSched bool
	DetRuns  int
	DetSeed  *uint64
}

// MaxStdout is how many bytes of a run's output the response carries.
const MaxStdout = 65536

// InternalError is a failure of the compiler or the toolchain, not of a
// test (R11: exit 3).
type InternalError struct{ Err error }

func (e *InternalError) Error() string { return e.Err.Error() }

// Execute compiles the program once per selected opt level with its tests
// as roots and runs every selected test in every selected configuration
// (§2.5). Diagnostics are returned when the program or its tests do not
// check, and nothing runs; an *InternalError when a pass or the native
// build fails.
func Execute(srcs []*source.File, o Options) (*Result, []diag.Diagnostic, error) {
	return execute(srcs, o, nil, nil)
}

// ExecuteChecked runs kern dev's debug interpreter tests after a successful
// incremental check. Pass the session's fresh debug program and sorted
// Stats.Rechecked for these immutable sources. A nil program (a complete
// cache hit) falls back to fresh resolution. Only compilation work is
// reused: each invocation runs all selected tests with fresh interpreters.
// The runner sets Configs and Skipped. Other options work as in Execute.
func ExecuteChecked(srcs []*source.File, prog *resolve.Program, rechecked []string, o Options) (*Result, []diag.Diagnostic, error) {
	return executeChecked(srcs, prog, rechecked, o, nil)
}

func executeChecked(srcs []*source.File, prog *resolve.Program, rechecked []string, o Options, plan *Plan) (*Result, []diag.Diagnostic, error) {
	o.Configs = []Config{{Engine: "interp", Opt: "debug"}}
	o.Skipped = nil
	if !slices.ContainsFunc(srcs, func(f *source.File) bool { return project.TestFile(f.Name) }) {
		if ds := o.checkSelection(nil); len(ds) > 0 {
			return nil, ds, nil
		}
		_, ds := o.savedCases(nil)
		return newResult(o), ds, nil
	}
	if prog == nil || !slices.Equal(prog.Sources, srcs) {
		prog = resolve.Resolve(srcs)
		rechecked = nil
	}
	if len(prog.Diags) > 0 {
		return nil, prog.Diags, nil
	}
	// A cached module's diagnostics suffice for checking, but lowering
	// needs ownership facts attached to this AST (drops, two-phase edits,
	// etc.). Populate them for every omitted module, including the prelude.
	ds := check.CheckModules(prog, func(name string) bool {
		_, done := slices.BinarySearch(rechecked, name)
		return !done
	})
	if len(ds) > 0 {
		return nil, ds, nil
	}
	return execute(srcs, o, prog, plan)
}

func newResult(o Options) *Result {
	res := &Result{Configurations: o.Configs, Skipped: o.Skipped, Tests: []TestResult{}}
	if res.Configurations == nil {
		res.Configurations = []Config{}
	}
	if res.Skipped == nil {
		res.Skipped = []Skip{}
	}
	return res
}

type level struct {
	mod   *ir.Module
	tests []Test
}

// Check the requested selection before narrowing it for an individual
// --affected edit. Only explicit property searches require a matching test.
func (o Options) checkSelection(tests []Test) []diag.Diagnostic {
	if !o.Fuzz && o.Replay == "" {
		return nil
	}
	for _, t := range tests {
		if t.Prop == nil {
			continue
		}
		for _, c := range o.Configs {
			if c.Opt != "release" || t.Expect.Outcome != "trap" || t.Expect.Kind != "identity" {
				return nil
			}
		}
	}
	flag := "--replay"
	if o.Fuzz {
		flag = "--fuzz"
	}
	return []diag.Diagnostic{diag.New("CLI_INVALID_FLAGS", "", diag.Span{}, "%s selected no runnable properties, check --run and the test files", flag)}
}

func execute(srcs []*source.File, o Options, checked *resolve.Program, plan *Plan) (*Result, []diag.Diagnostic, error) {
	levels := map[string]*level{}
	var tests []Test
	for _, c := range o.Configs {
		if levels[c.Opt] != nil {
			continue
		}
		prog := checked
		if prog == nil {
			prog = resolve.ResolveFor(srcs, c.Opt == "release")
			if len(prog.Diags) > 0 {
				return nil, prog.Diags, nil
			}
			if ds := check.Check(prog); len(ds) > 0 {
				return nil, ds, nil
			}
		}
		found, ds := Find(prog, srcs)
		if len(ds) > 0 {
			return nil, ds, nil
		}
		var kept []Test
		for _, t := range found {
			if o.Filter == nil || o.Filter.MatchString(t.Name) {
				kept = append(kept, t)
			}
		}
		if ds := o.checkSelection(kept); len(ds) > 0 {
			return nil, ds, nil
		}
		if checked != nil && len(kept) == 0 {
			_, ds := o.savedCases(nil)
			return newResult(o), ds, nil
		}
		decls := make([]*ast.FuncDecl, len(kept))
		setups, teardowns := make([]*ast.FuncDecl, len(kept)), make([]*ast.FuncDecl, len(kept))
		for i, t := range kept {
			decls[i], setups[i], teardowns[i] = t.Decl, t.Setup, t.Teardown
		}
		mod, lds := lower.LowerWith(prog, lower.Options{Incremental: plan != nil, Tests: decls, Setup: setups, Teardown: teardowns})
		if len(lds) > 0 {
			return nil, nil, &InternalError{fmt.Errorf("lowering: %s", lds[0].Message)}
		}
		if err := opt.Run(mod, opt.ExecOptionsFor(c.Opt)); err != nil {
			return nil, nil, &InternalError{fmt.Errorf("IR validation after %v", err)}
		}
		if len(mod.Tests) != len(kept) {
			return nil, nil, &InternalError{fmt.Errorf("lowering listed %d tests, want %d", len(mod.Tests), len(kept))}
		}
		for i, t := range kept {
			if mod.Tests[i] != t.Name {
				return nil, nil, &InternalError{fmt.Errorf("lowering named test %d %s, want %s", i, mod.Tests[i], t.Name)}
			}
		}
		levels[c.Opt] = &level{mod: mod, tests: kept}
		tests = kept
	}
	if plan != nil {
		plan.remember(checked, levels["debug"])
	}
	return runLevels(srcs, o, levels, tests)
}

func runLevels(srcs []*source.File, o Options, levels map[string]*level, tests []Test) (*Result, []diag.Diagnostic, error) {
	if o.Fuzz && (len(o.Configs) != 1 || o.Configs[0].Engine != "interp" || o.Replay != "") {
		return nil, []diag.Diagnostic{diag.New("CLI_INVALID_FLAGS", "", diag.Span{}, "--fuzz requires one interpreter configuration without --replay")}, nil
	}
	saved, ds := o.savedCases(tests)
	if len(ds) > 0 {
		return nil, ds, nil
	}
	var replayTape []uint64
	if o.Replay != "" {
		var err error
		replayTape, err = ParseTape(o.Replay)
		if err != nil {
			return nil, nil, &InternalError{err}
		}
		for _, t := range tests {
			if name := t.outsideRange(replayTape); name != "" {
				return nil, []diag.Diagnostic{diag.New("CLI_INVALID_FLAGS", t.File, t.Span, "--replay input for %s is outside range.%s", t.Name, name)}, nil
			}
		}
	}
	res := newResult(o)
	runs := make([][]Run, len(tests))
	propResults := make([]*PropResult, len(tests))
	detResults := make([]*DetSchedResult, len(tests))
	exes := map[string]string{}
	var dir string
	defer func() {
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
	}()
	// Build native executables needed across all tests first.
	for _, c := range o.Configs {
		lv := levels[c.Opt]
		if c.Engine == "native" && len(tests) > 0 && exes[c.Opt] == "" {
			if dir == "" {
				d, err := os.MkdirTemp("", "kern-test-")
				if err != nil {
					return nil, nil, &InternalError{err}
				}
				dir = d
			}
			exe := filepath.Join(dir, "tests-"+c.Opt)
			if err := native.BuildModule(lv.mod, srcs, exe, native.Options{Opt: c.Opt, StackBytes: uint64(o.StackBytes)}); err != nil {
				return nil, nil, &InternalError{fmt.Errorf("native build (%s): %v", c.Opt, err)}
			}
			exes[c.Opt] = exe
		}
		lv.mod.Func("") // build the module's name index before runs share it
	}

	// Regular tests run in parallel via jobs; property tests and
	// deterministic-schedule tests run their dedicated harnesses.
	type job struct{ test, cfg int }
	var jobs []job
	var special []int
	for i, t := range tests {
		isDet := t.DetSched != nil || o.DetSched || o.DetSeed != nil
		if t.Prop != nil || isDet {
			special = append(special, i)
			continue
		}
		for ci, c := range o.Configs {
			if c.Opt == "release" && t.Expect.Outcome == "trap" && t.Expect.Kind == "identity" {
				continue // identity tags exist only in debug builds (R6)
			}
			jobs = append(jobs, job{i, ci})
		}
	}
	done := make([]Run, len(jobs))
	errs := make([]error, len(jobs))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range max(1, min(o.Jobs, len(jobs))) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				k := int(next.Add(1) - 1)
				if k >= len(jobs) {
					return
				}
				c := o.Configs[jobs[k].cfg]
				lv, i := levels[c.Opt], jobs[k].test
				if c.Engine == "interp" {
					done[k], _, errs[k] = o.runInterpWith(lv.mod, lv.tests[i], i, c.Opt, nil, nil, nil)
				} else {
					done[k], errs[k] = runNative(exes[c.Opt], i, o.Timeout)
				}
				done[k].Engine, done[k].Opt = c.Engine, c.Opt
			}
		}()
	}
	wg.Wait()
	for k, j := range jobs {
		if errs[k] != nil {
			c := o.Configs[j.cfg]
			return nil, nil, &InternalError{fmt.Errorf("%s %s run of %s: %v", c.Engine, c.Opt, tests[j.test].Name, errs[k])}
		}
		runs[j.test] = append(runs[j.test], done[k])
	}

	// Execute property tests and deterministic-schedule tests.
	for _, i := range special {
		t := tests[i]
		var cfgs []Config
		for _, c := range o.Configs {
			if c.Opt == "release" && t.Expect.Outcome == "trap" && t.Expect.Kind == "identity" {
				continue
			}
			cfgs = append(cfgs, c)
		}
		if len(cfgs) == 0 {
			continue
		}
		var search *guide
		runOne := func(c Config, tape []uint64, detSeed *uint64) (Run, bool, error) {
			var env map[string]string
			if t.Prop != nil {
				env = map[string]string{"KERN_PROP_TAPE": FormatTape(tape)}
			}
			args := t.arguments(tape)
			lv := levels[c.Opt]
			var r Run
			var dl bool
			var err error
			if c.Engine == "interp" {
				var coverage *interp.Coverage
				if search != nil {
					coverage = &interp.Coverage{}
				}
				r, dl, err = o.runInterpWith(lv.mod, lv.tests[i], i, c.Opt, env, detSeed, coverage, args...)
				if search != nil && err == nil {
					search.observe(tape, coverage)
				}
			} else {
				r, err = runNativeWith(exes[c.Opt], i, o.Timeout, env, args...)
			}
			r.Engine, r.Opt = c.Engine, c.Opt
			return r, dl, err
		}
		if t.Prop != nil {
			seed := t.Prop.Seed
			if o.Seed != nil {
				seed = *o.Seed
			}
			cases := t.Prop.Cases
			if o.Cases > 0 {
				cases = o.Cases
			}
			// Saved cases precede generation and never shrink into a
			// different regression. An explicit replay runs only its tape.
			pr := &PropResult{Cases: cases, Seed: seed}
			if o.Fuzz {
				search = newGuide(seed)
			}
			prior := o.previous[t.Name]
			exact := saved[t.Name]
			if o.Replay != "" {
				pr.Cases = 1
				exact = []savedCase{{tape: replayTape, replay: replayString(replayTape)}}
			}
			for _, sc := range exact {
				if o.Replay == "" {
					pr.Regressions++
				}
				if slices.Equal(sc.tape, prior.tape) {
					prior = regression{}
				}
				trial := make([]Run, 0, len(cfgs))
				for _, c := range cfgs {
					r, _, err := runOne(c, sc.tape, nil)
					if err != nil {
						return nil, nil, &InternalError{fmt.Errorf("%s %s replay of %s: %v", c.Engine, c.Opt, t.Name, err)}
					}
					trial = append(trial, r)
				}
				if Status(t.Expect, trial) != "pass" {
					pr.Regression, pr.Replay, pr.Counterexample = sc.file, sc.replay, sc.tape
				} else if o.Replay != "" {
					pr.Passed = 1
				} else {
					continue
				}
				runs[i], propResults[i] = trial, pr
				break
			}
			if propResults[i] != nil {
				if search != nil {
					pr.Coverage = search.stats()
				}
				continue
			}
			// Prefer interpreter as the fast shrinking driver when available.
			driver := cfgs[0]
			for _, c := range cfgs {
				if c.Engine == "interp" && c.Opt == "debug" {
					driver = c
					break
				}
			}
			// Keep the observed driver result. A second execution can pass
			// after a side effect or timing change, hiding a real failure.
			complete := func(tape []uint64, observed Run) ([]Run, error) {
				trial := make([]Run, 0, len(cfgs))
				for _, c := range cfgs {
					if c == driver {
						trial = append(trial, observed)
						continue
					}
					cr, _, err := runOne(c, tape, nil)
					if err != nil {
						return nil, fmt.Errorf("%s %s run of %s: %v", c.Engine, c.Opt, t.Name, err)
					}
					trial = append(trial, cr)
				}
				return trial, nil
			}
			var failTape []uint64
			var failure *Run
			var lastRuns []Run
			// Replay the previous failure first, without displacing any
			// scheduled cases when the fix succeeds.
			start := 0
			if prior.matches(t) {
				start = -1
			}
			for k := start; k < cases; k++ {
				var tape []uint64
				if k < 0 {
					pr.Previous = "fail"
					tape = t.arguments(prior.tape)
				} else if search != nil {
					tape = search.next(t, uint64(k))
				} else {
					tape = t.trial(seed, uint64(k))
				}

				r, _, err := runOne(driver, tape, nil)
				if err != nil {
					return nil, nil, &InternalError{fmt.Errorf("%s %s run of %s: %v", driver.Engine, driver.Opt, t.Name, err)}
				}
				if !runMatchesExpect(t.Expect, r) {
					failTape = tape
					failure = &r
					break
				}
				lastRuns, err = complete(tape, r)
				if err != nil {
					return nil, nil, &InternalError{err}
				}
				if Status(t.Expect, lastRuns) != "pass" {
					failTape = tape
					break
				}
				if k < 0 {
					pr.Previous = "pass"
				} else {
					pr.Passed++
				}
			}
			if search != nil {
				pr.Coverage = search.stats()
				search = nil // shrink probes are not search trials
			}
			if failTape != nil {
				// Shrink counterexample tape on driver (or whichever config failed).
				var shrinkErr error
				budget := 256
				if (failure != nil && failure.Outcome == "timeout") || Status(t.Expect, lastRuns) == "timeout" {
					budget = 0
				}
				shrunk, shrinkSteps := t.shrink(failTape, func(cand []uint64) bool {
					if shrinkErr != nil {
						return false
					}

					r, _, err := runOne(driver, cand, nil)
					if err != nil {
						shrinkErr = err
						return false
					}
					if failure != nil {
						// Don't shrink one bug into an unrelated trap or timeout.
						if !sameFailure(*failure, r) {
							return false
						}
						failure = &r
						return true
					}
					if !runMatchesExpect(t.Expect, r) {
						return false
					}
					trial, err := complete(cand, r)
					if err != nil {
						shrinkErr = err
						return false
					}
					if Status(t.Expect, trial) != Status(t.Expect, lastRuns) {
						return false
					}
					lastRuns = trial
					return true
				}, budget)
				if shrinkErr != nil {
					return nil, nil, &InternalError{fmt.Errorf("shrinking %s: %v", t.Name, shrinkErr)}
				}
				pr.ShrinkSteps = shrinkSteps
				pr.Counterexample = shrunk
				pr.Replay = replayString(shrunk)
				if failure != nil {
					var err error
					lastRuns, err = complete(shrunk, *failure)
					if err != nil {
						return nil, nil, &InternalError{err}
					}
				}
			}
			runs[i] = lastRuns
			propResults[i] = pr
			continue
		}

		// Deterministic concurrency scheduling test.
		detRuns := 16
		detSeedBase := uint64(1)
		if t.DetSched != nil {
			detRuns = t.DetSched.Runs
			detSeedBase = t.DetSched.Seed
		}
		if o.DetRuns > 0 {
			detRuns = o.DetRuns
		}
		if o.Seed != nil {
			detSeedBase = *o.Seed
		}
		if o.DetSeed != nil {
			detSeedBase = *o.DetSeed
			detRuns = 1
		}
		dr := &DetSchedResult{Runs: detRuns, Seed: detSeedBase}
		// Run seeded schedules in every selected interpreter configuration.
		var interpCfgs []Config
		var nativeCfgs []Config
		for _, c := range cfgs {
			if c.Engine == "interp" {
				interpCfgs = append(interpCfgs, c)
			} else {
				nativeCfgs = append(nativeCfgs, c)
			}
		}
		if len(interpCfgs) > 0 {
			var finalRuns []Run
			for k := 0; k < detRuns; k++ {
				s := detSeedBase + uint64(k)
				seedCopy := s
				var iterRuns []Run
				failed := false
				deadlocked := false
				for _, c := range interpCfgs {
					r, dl, err := runOne(c, nil, &seedCopy)
					if err != nil {
						return nil, nil, &InternalError{fmt.Errorf("%s %s det_sched run of %s: %v", c.Engine, c.Opt, t.Name, err)}
					}
					if dl {
						deadlocked = true
					}
					if !runMatchesExpect(t.Expect, r) {
						failed = true
					}
					iterRuns = append(iterRuns, r)
				}
				if !failed && len(iterRuns) > 1 {
					for _, r := range iterRuns[1:] {
						if !Agree(iterRuns[0], r) {
							failed = true
							break
						}
					}
				}
				finalRuns = iterRuns
				if failed {
					failSeed := s
					dr.FailingSeed = &failSeed
					dr.Deadlock = deadlocked
					break
				}
				dr.Passed++
			}
			runs[i] = append(runs[i], finalRuns...)
		}
		// If native configs are also selected and no deterministic schedule
		// failed, run the native configs once for differential parity.
		if dr.FailingSeed == nil {
			for _, c := range nativeCfgs {
				r, _, err := runOne(c, nil, nil)
				if err != nil {
					return nil, nil, &InternalError{fmt.Errorf("%s %s run of %s: %v", c.Engine, c.Opt, t.Name, err)}
				}
				runs[i] = append(runs[i], r)
			}
		}
		detResults[i] = dr
	}

	for i, t := range tests {
		tr := TestResult{Name: t.Name, Loc: diag.Loc{File: t.File, Span: t.Span}, Expect: t.Expect, Runs: runs[i], Prop: propResults[i], DetSched: detResults[i]}
		if tr.Runs == nil {
			tr.Runs = []Run{}
		}
		tr.Status = Status(t.Expect, tr.Runs)
		if tr.Prop != nil && tr.Prop.Replay != "" {
			tr.Prop.Arguments = t.describe(tr.Prop.Counterexample)
		}
		switch tr.Status {
		case "pass":
			res.Summary.Pass++
		case "fail":
			res.Summary.Fail++
		case "mismatch":
			res.Summary.Mismatch++
		case "timeout":
			res.Summary.Timeout++
		case "skipped":
			res.Summary.Skipped++
		}
		res.Tests = append(res.Tests, tr)
	}
	return res, nil, nil
}

// capture keeps what a run wrote within bounded memory (R8, R9): the
// first MaxStdout bytes, and the length and SHA-256 of everything, which
// is what agreement compares; with tail set, also the last tail bytes
// (standard error, whose last trap record is the one used). It is safe
// for concurrent use: an interpreter run's threads write to it, and after
// a timeout Close freezes it, discarding later writes.
type capture struct {
	mu     sync.Mutex
	head   []byte
	n      int64
	sum    hash.Hash
	tail   int
	last   []byte
	closed bool
}

func newCapture(tail int) *capture { return &capture{sum: sha256.New(), tail: tail} }

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return len(p), nil
	}
	if room := MaxStdout + 1 - len(c.head); room > 0 {
		c.head = append(c.head, p[:min(room, len(p))]...)
	}
	c.n += int64(len(p))
	c.sum.Write(p)
	switch {
	case c.tail == 0:
	case len(p) >= c.tail:
		c.last = append(c.last[:0], p[len(p)-c.tail:]...) // only the write's own tail
	default:
		c.last = append(c.last, p...)
		if len(c.last) > 2*c.tail {
			c.last = append([]byte(nil), c.last[len(c.last)-c.tail:]...)
		}
	}
	return len(p), nil
}

// Close freezes the capture: what a timed-out run reports is what it had
// written at the timeout.
func (c *capture) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
}

// output is the captured head, total length and digest.
func (c *capture) output() output {
	c.mu.Lock()
	defer c.mu.Unlock()
	var d [sha256.Size]byte
	copy(d[:], c.sum.Sum(nil))
	return output{head: append([]byte(nil), c.head...), n: c.n, digest: d}
}

// tailBytes is the last bytes written (at most 2*tail).
func (c *capture) tailBytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.last...)
}

// output is a run's standard output as kept: what the response shows and
// what agreement compares.
type output struct {
	head   []byte // at most MaxStdout+1 bytes
	n      int64
	digest [sha256.Size]byte
}

// outputOf is the output of a byte slice held whole (tests, Classify).
func outputOf(b []byte) output {
	c := newCapture(0)
	_, _ = c.Write(b)
	return c.output()
}

// stopGrace is how long a stopped interpreter run may take to reach its
// next basic block before the runner leaves it.
const stopGrace = time.Second

// runInterpWith runs test index i of mod: its setup, the test and its
// teardown as one program (specs/test-runs R2).
func (o Options) runInterpWith(mod *ir.Module, t Test, i int, optLevel string, env map[string]string, detSeed *uint64, coverage *interp.Coverage, args ...uint64) (Run, bool, error) {
	names := []string{t.Name}
	if i < len(mod.TestSetup) && mod.TestSetup[i] != "" {
		names = append([]string{mod.TestSetup[i]}, names...)
	}
	if i < len(mod.TestTeardown) && mod.TestTeardown[i] != "" {
		names = append(names, mod.TestTeardown[i])
	}
	out, errb := newCapture(0), newCapture(MaxStderrTail)
	it := interp.New(mod, t.File, out, errb)
	it.SetIdentityTags(optLevel != "release")
	it.SetStackLimit(o.StackBytes)
	it.SetCoverage(coverage)
	if clock := o.VirtualTime; clock != nil {
		it.SetVirtualTime(*clock)
	}
	for k, v := range env {
		it.SetEnv(k, v)
	}
	if detSeed != nil {
		it.SetDetSched(*detSeed)
	}
	return executeInterp(it, out, errb, o.Timeout, func() int {
		return it.RunTestEntries(names, t.Name, args)
	})
}

// ProgramRun is a single hosted application run with bounded output.
type ProgramRun struct {
	Run
	Stderr          string `json:"stderr"`
	StderrTruncated bool   `json:"stderr_truncated"`
}

// ProgramOptions controls a single application execution.
type ProgramOptions struct {
	Opt        string
	Args       []string
	Stdin      string
	StackBytes int
	Backtrace  bool
	Timeout    time.Duration
}

// RunProgram starts a fresh interpreter using the same timeout, child
// cleanup and trap reporting as a test. stdin is independent of the driver.
func RunProgram(mod *ir.Module, file string, o ProgramOptions) (*ProgramRun, error) {
	out, errb := newCapture(0), newCapture(MaxStderrTail)
	it := interp.New(mod, file, out, errb)
	it.SetIdentityTags(o.Opt != "release")
	it.SetStackLimit(o.StackBytes)
	it.SetBacktrace(o.Backtrace)
	it.SetArgs(append([]string{file}, o.Args...))
	it.SetStdin(o.Stdin)
	r, _, err := executeInterp(it, out, errb, o.Timeout, it.Run)
	if err != nil {
		return nil, err
	}
	r.Engine, r.Opt = "interp", o.Opt
	if r.Status == 134 {
		// A program can also return 134 or print arbitrary trap-like text.
		r.Outcome, r.Trap = "exit", nil
		if tr := it.ProgramTrap(); tr != nil {
			r.Outcome = "trap"
			r.Trap = &TrapInfo{Kind: tr.Kind, File: tr.File, Span: diag.Span{Start: tr.Pos.Start, End: tr.Pos.End}}
		}
	}
	stderr, truncated := render(errb.output())
	return &ProgramRun{Run: r, Stderr: stderr, StderrTruncated: truncated}, nil
}

func executeInterp(it *interp.Interp, out, errb *capture, timeout time.Duration, run func() int) (Run, bool, error) {
	it.FlushCapturedOnReap()
	type done struct {
		status int
		panic  any
	}
	ch := make(chan done, 1)
	start := time.Now()
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ch <- done{panic: r}
			}
		}()
		ch <- done{status: run()}
	}()
	select {
	case d := <-ch:
		if d.panic != nil {
			return Run{}, false, fmt.Errorf("interpreter: %v", d.panic)
		}
		return classify(d.status, false, it.Signaled(), out.output(), errb.tailBytes(), time.Since(start)), it.Deadlocked(), nil
	case <-time.After(timeout):
		elapsed := time.Since(start)
		out.Close()
		errb.Close()
		it.Stop()
		it.KillChildren() // the run's children do not outlive it (specs/test-timeout-children)
		select {
		case <-ch: // it reached a block boundary, or woke in a lock or a wait, and ended
		case <-time.After(stopGrace): // inside one long intrinsic: left to finish on its own
		}
		return classify(-1, true, false, out.output(), nil, elapsed), it.Deadlocked(), nil
	}
}

// MaxStderrTail is how much of a run's standard error is kept: its end,
// where the trap record is.
const MaxStderrTail = 65536

func runNative(exe string, index int, timeout time.Duration) (Run, error) {
	return runNativeWith(exe, index, timeout, nil)
}

func runNativeWith(exe string, index int, timeout time.Duration, env map[string]string, args ...uint64) (Run, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	argv := []string{strconv.Itoa(index)}
	for _, v := range args {
		argv = append(argv, strconv.FormatUint(v, 16))
	}
	// Keep the ordinal and property inputs in their usual slots. Only a
	// supervised Linux test should opt out of the host's core collector.
	if runtime.GOOS == "linux" {
		argv = append(argv, "--kern-observed")
	}
	cmd := exec.CommandContext(ctx, exe, argv...)
	if len(env) > 0 {
		cmd.Env = os.Environ()
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	// the test runs in a process group of its own, which its children
	// inherit, and a timeout kills the whole group
	// (specs/test-timeout-children)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	out, errb := newCapture(0), newCapture(MaxStderrTail)
	cmd.Stdout, cmd.Stderr = out, errb
	cmd.WaitDelay = time.Second
	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)
	if ctx.Err() == context.DeadlineExceeded {
		return classify(-1, true, false, out.output(), nil, elapsed), nil
	}
	var exitErr *exec.ExitError
	// ErrWaitDelay means the test exited successfully but a descendant
	// kept a capture pipe open. Classify the completed test using the
	// bytes collected before the drain deadline, just as for a nonzero exit.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) && !errors.As(err, &exitErr) {
		return Run{}, err
	}
	status, signaled := 0, false
	if ps := cmd.ProcessState; ps != nil {
		status = ps.ExitCode()
		if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			status, signaled = 128+int(ws.Signal()), true
		}
	}
	return classify(status, false, signaled, out.output(), errb.tailBytes(), elapsed), nil
}

// Classify decides a run's outcome from what the run left (R8), its
// whole standard output and the end of its standard error.
func Classify(status int, timedOut, signaled bool, stdout, stderr []byte, elapsed time.Duration) Run {
	return classify(status, timedOut, signaled, outputOf(stdout), stderr, elapsed)
}

func classify(status int, timedOut, signaled bool, stdout output, stderr []byte, elapsed time.Duration) Run {
	r := Run{Status: status, out: stdout, Millis: elapsed.Milliseconds()}
	r.Stdout, r.StdoutTruncated = render(stdout)
	rec := lastRecord(stderr)
	if rec != nil {
		r.Message = lastExpect(stderr)
	}
	switch {
	case timedOut:
		r.Outcome, r.Status = "timeout", -1
	case status == 134 && rec != nil:
		r.Outcome, r.Trap = "trap", rec
	case signaled || status == 134:
		r.Outcome = "crash"
	case status == 0:
		r.Outcome = "return"
	default:
		r.Outcome = "exit"
	}
	return r
}

// render is the response's form of a run's output: at most MaxStdout
// bytes, invalid UTF-8 replaced by U+FFFD.
func render(o output) (string, bool) {
	b := o.head
	truncated := o.n > MaxStdout
	if len(b) > MaxStdout {
		b = b[:MaxStdout]
	}
	return strings.ToValidUTF8(string(b), string(utf8.RuneError)), truncated
}

// lastRecord parses the last line of stderr that is a §6 trap record.
func lastRecord(stderr []byte) *TrapInfo {
	var found *TrapInfo
	for _, line := range bytes.Split(stderr, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte(`{"trap"`)) {
			continue
		}
		var rec struct {
			Trap struct {
				Kind string    `json:"kind"`
				File string    `json:"file"`
				Span diag.Span `json:"span"`
			} `json:"trap"`
		}
		if json.Unmarshal(line, &rec) == nil && rec.Trap.Kind != "" {
			found = &TrapInfo{Kind: rec.Trap.Kind, File: rec.Trap.File, Span: rec.Trap.Span}
		}
	}
	return found
}

// lastExpect is the message of the last expect_msg line of stderr, the
// line {"expect":{"message":"..."}} it writes before trapping
// (specs/test-runs R1), or "". The record may follow what the test wrote
// to standard error without a newline, so it is found anywhere in a line.
func lastExpect(stderr []byte) string {
	msg := ""
	for _, line := range bytes.Split(stderr, []byte("\n")) {
		at := bytes.LastIndex(line, []byte(`{"expect":`))
		if at < 0 {
			continue
		}
		line = bytes.TrimSpace(line[at:])
		var rec struct {
			Expect struct {
				Message *string `json:"message"`
			} `json:"expect"`
		}
		if json.Unmarshal(line, &rec) == nil && rec.Expect.Message != nil {
			msg = *rec.Expect.Message
		}
	}
	return msg
}

// Agree reports whether two runs of one test agree (R9): the outcome, the
// whole output (by length and SHA-256), the status of an exit, and a trap's kind, file and span
// (neither the span nor the file of a stack trap, which the native fault
// handler cannot give, ADR-012). The record's thread is not compared.
func Agree(a, b Run) bool {
	if a.Outcome != b.Outcome || a.out.n != b.out.n || a.out.digest != b.out.digest {
		return false
	}
	switch a.Outcome {
	case "exit":
		return a.Status == b.Status
	case "trap":
		if a.Trap == nil || b.Trap == nil {
			return a.Trap == b.Trap
		}
		// a native stack record names the function the guard page was hit
		// in, which can differ from the interpreter's (ADR-012,
		// specs/native-trap-loc): neither its span nor its file is
		// compared (specs/runtime-trap-file R7)
		return a.Trap.Kind == b.Trap.Kind && (a.Trap.Kind == "stack" || a.Trap.File == b.Trap.File && a.Trap.Span == b.Trap.Span)
	}
	return true
}

// Status is a test's status from its runs (R10).
func Status(e Expect, runs []Run) string {
	if len(runs) == 0 {
		return "skipped"
	}
	for _, r := range runs {
		if r.Outcome == "timeout" {
			return "timeout"
		}
	}
	for _, r := range runs[1:] {
		if !Agree(runs[0], r) {
			return "mismatch"
		}
	}
	r := runs[0]
	switch {
	case e.Outcome == "return" && r.Outcome == "return":
		return "pass"
	case e.Outcome == "trap" && r.Outcome == "trap" && r.Trap != nil && r.Trap.Kind == e.Kind:
		return "pass"
	}
	return "fail"
}
