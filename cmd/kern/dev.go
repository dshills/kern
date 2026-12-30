package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/testrun"
)

const devHelp = `usage: kern dev [--check-only | --build -o PATH] [--once] [--json] [files...]
       kern dev --stdio [-o PATH] [files...]

Watch the project and run its tests in the debug interpreter on each save.
  --check-only     check without executing tests
  --affected       rerun tests affected by body or initializer edits and prior failures
  --explain        show why --affected selected tests or ran the full suite
  --run=REGEX      select interpreter tests by name
  --build -o PATH  rebuild the hosted application instead, reusing LLVM objects
  --fuzz           guide generated inputs with interpreter edge coverage
  --capture        save failing property inputs in kern.regressions/
  --cases=N        override property trials (1..100000)
  --seed=N         set the property generator seed
  --replay=HEX     replay a choice tape (use --run to select a property)
  --opt=LEVEL      debug or release for budgets and native builds
  --once           run one cycle and exit
  --json           emit one JSON response per cycle
  --stdio          read check, test, capture, run or build commands (one per line), reply in JSON
                   run executes main in a fresh interpreter, optionally with
                   run {"args":["value"],"stdin":"text"}. Timeout is 10 seconds.
                   build requires -o PATH at startup. EOF ends the session.
`

type devOptions struct {
	mode              string
	named             []string
	opt, out          string
	filter            *regexp.Regexp
	once, stdio, json bool
	affected          bool
	explain           bool
	prop              propertyFlags
}

func parseDev(args []string) (devOptions, error) {
	o := devOptions{mode: "test"}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--check-only" || a == "--build":
			if o.mode != "test" {
				return o, fmt.Errorf("choose one of --check-only or --build")
			}
			o.mode = "check"
			if a == "--build" {
				o.mode = "build"
			}
		case o.prop.matches(a):
			if err := o.prop.parse(a); err != nil {
				return o, err
			}
		case a == "--explain":
			o.explain = true
		case a == "--affected":
			o.affected = true
		case a == "--once":
			o.once = true
		case a == "--stdio":
			o.stdio, o.json = true, true
		case a == "--json":
			o.json = true
		case a == "-o" && i+1 < len(args):
			i++
			o.out = args[i]
		case strings.HasPrefix(a, "--run="):
			r, err := regexp.Compile(strings.TrimPrefix(a, "--run="))
			if err != nil {
				return o, fmt.Errorf("--run: %w", err)
			}
			o.filter = r
		case a == "--opt=debug" || a == "--opt=release":
			o.opt = strings.TrimPrefix(a, "--opt=")
		case strings.HasPrefix(a, "-"):
			return o, fmt.Errorf("invalid dev option %q (see kern dev --help)", a)
		default:
			o.named = append(o.named, a)
		}
	}
	switch {
	case o.stdio && (o.once || o.mode != "test"):
		return o, fmt.Errorf("--stdio takes its action from stdin, omit --once, --check-only and --build")
	case o.mode == "build" && o.out == "":
		return o, fmt.Errorf("--build requires -o PATH")
	case o.out != "" && !o.stdio && o.mode != "build":
		return o, fmt.Errorf("-o requires --build or --stdio")
	case o.prop != (propertyFlags{}) && o.mode != "test":
		return o, fmt.Errorf("property flags require test mode")
	case o.explain && !o.affected:
		return o, fmt.Errorf("--explain requires --affected")
	case o.affected && (o.mode != "test" || o.once):
		return o, fmt.Errorf("--affected requires a persistent test session")
	case o.filter != nil && o.mode != "test":
		return o, fmt.Errorf("--run selects tests only")
	}
	return o, nil
}

// A session is sequential. Each action sees one complete project snapshot.
// Application builds exclude test files, even after a check or test request.
type devSession struct {
	input    devInput
	testRoot string
	devOptions
	cwd, cache    string
	watch, app    project.Watcher
	checks        incremental.Session
	tests         testrun.Session
	builds        devBuild
	units         llvm.DevUnits
	seq           int
	corpus        corpus
	corpusChanged bool
	pending       []testrun.TestResult
}

func devCommand(args []string, stdin io.Reader, stdout io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, _ = io.WriteString(stdout, devHelp)
		return 0
	}
	o, err := parseDev(args)
	if err != nil {
		return fail(stdout, "CLI_INVALID_FLAGS", "%v", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(stdout, "API_FILE_NOT_FOUND", "%v", err)
	}
	s := devSession{devOptions: o, cwd: cwd}
	defer func() {
		if s.cache != "" {
			_ = os.RemoveAll(s.cache)
		}
	}()
	if o.stdio {
		in := bufio.NewScanner(stdin)
		for in.Scan() {
			if code := s.request(strings.TrimSpace(in.Text()), stdout); code == 3 {
				return code
			}
		}
		if err := in.Err(); err != nil {
			return fail(stdout, "API_MALFORMED_REQUEST", "%v", err)
		}
		return 0
	}
	if o.once {
		return s.request(o.mode, stdout)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return s.watchLoop(ctx, stdout, 25*time.Millisecond)
}

func (s *devSession) poll(mode string) (project.Result, bool) {
	if mode == "build" || mode == "run" {
		return s.app.PollBuild(s.cwd, s.named)
	}
	pr, changed := s.watch.Poll(s.cwd, s.named)
	if mode == "test" && len(pr.Diags) == 0 {
		s.testRoot = pr.Root
		if s.prop.replay != "" && !s.prop.capture {
			return pr, changed
		}
		c := readCorpus(s.cwd, pr.Root)
		if s.corpus.dir != "" && !reflect.DeepEqual(c, s.corpus) {
			changed, s.corpusChanged = true, true
		}
		s.corpus = c
		pr.Diags = append(pr.Diags, c.diagnostics()...)
	}
	return pr, changed
}

type devInput struct {
	Args  []string `json:"args"`
	Stdin string   `json:"stdin"`
}

func (s *devSession) request(mode string, w io.Writer) int {
	if command, payload, ok := strings.Cut(mode, " "); ok && command == "run" {
		d := json.NewDecoder(strings.NewReader(payload))
		d.DisallowUnknownFields()
		var input *devInput
		if err := d.Decode(&input); err != nil || input == nil || d.Decode(new(any)) != io.EOF {
			return fail(w, "API_MALFORMED_REQUEST", "expected run with a JSON object containing optional args and stdin")
		}
		mode, s.input = "run", *input
		defer func() { s.input = devInput{} }()
	}
	switch mode {
	case "check", "test", "run":
	case "capture":
		// Persist the last observed failure, even if a rerun would pass.
		if len(s.pending) == 0 {
			return fail(w, "CLI_INVALID_FLAGS", "capture needs a preceding failing property test")
		}
		c := readCorpus(s.cwd, s.testRoot)
		if ds := c.diagnostics(); len(ds) > 0 {
			return endWith(false, diag.SchemaVersion, ds, w)
		}
		paths, ds := c.capture(s.pending)
		if len(ds) > 0 {
			return endWith(false, diag.SchemaVersion, ds, w)
		}
		s.pending = nil
		s.seq++
		if err := diag.Write(w, diag.Response{OK: true, Result: devResult{Sequence: s.seq, Action: "capture", Captured: paths, Rechecked: []string{}}}); err != nil {
			return 3
		}
		return 0
	case "build":
		if s.out == "" {
			return fail(w, "CLI_INVALID_FLAGS", "start dev --stdio with -o PATH to enable build")
		}
	default:
		return fail(w, "API_UNKNOWN_COMMAND", "expected check, test, capture, run or build")
	}
	start := time.Now()
	pr, _ := s.poll(mode)
	return s.cycle(mode, pr, start, w)
}

// Confirm a change with a quick second poll to coalesce multi-file saves
// without increasing the idle polling rate. Poll immediately after a run
// so edits during tests are not lost.
func (s *devSession) watchLoop(ctx context.Context, w io.Writer, interval time.Duration) int {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	var pending time.Time
	first := true
	for ctx.Err() == nil {
		start := time.Now()
		pr, changed := s.poll(s.mode)
		if first || (!pending.IsZero() && !changed) {
			if !first {
				start = pending
			}
			if s.cycle(s.mode, pr, start, w) == 3 {
				return 3
			}
			first, pending = false, time.Time{}
			continue
		}
		delay := interval
		if changed {
			pending = start
			delay = min(interval, 5*time.Millisecond)
		}
		timer.Reset(delay)
		select {
		case <-ctx.Done():
			return 0
		case <-timer.C:
		}
	}
	return 0
}

type devResult struct {
	Initializers    []string                       `json:"initializers,omitempty"`
	Selection       *testrun.Selection             `json:"selection,omitempty"`
	Run             *testrun.ProgramRun            `json:"run,omitempty"`
	Coverage        map[string]*testrun.GuideStats `json:"coverage,omitempty"`
	Captured        []string                       `json:"captured,omitempty"`
	RegressionCases int                            `json:"regression_cases,omitempty"`
	PropertyRetries int                            `json:"property_retries,omitempty"`
	PropertyCases   int                            `json:"property_cases,omitempty"`
	Sequence        int                            `json:"sequence"`
	Functions       []string                       `json:"functions,omitempty"`
	Function        string                         `json:"function,omitempty"`
	Action          string                         `json:"action"`
	Millis          float64                        `json:"elapsed_ms"`
	Modules         int                            `json:"modules"`
	Hits            int                            `json:"hits"`
	Rechecked       []string                       `json:"rechecked"`
	Tests           *testrun.Summary               `json:"tests,omitempty"`
	Failures        []testrun.TestResult           `json:"failures,omitempty"`
	Omitted         int                            `json:"omitted,omitempty"`
	IR              *testrun.Reuse                 `json:"ir,omitempty"`
	Objects         *native.ObjectStats            `json:"objects,omitempty"`
	Output          string                         `json:"output,omitempty"`
}

func (s *devSession) cycle(mode string, pr project.Result, start time.Time, w io.Writer) int {
	s.seq++
	r := devResult{Sequence: s.seq, Action: mode, Rechecked: []string{}}
	s.pending = nil
	ds, err := s.execute(pr, &r)
	if err == nil && len(ds) == 0 && len(r.Failures) > 0 {
		if s.prop.capture {
			r.Captured, ds = s.corpus.capture(r.Failures)
		} else if s.stdio {
			for _, f := range r.Failures {
				if capturable(f) {
					s.pending = append(s.pending, testrun.TestResult{Name: f.Name, Status: f.Status, Prop: f.Prop})
				}
			}
		}
	}
	code := 0
	switch {
	case err != nil:
		ds = []diag.Diagnostic{diag.New("INTERNAL", "", diag.Span{}, "%v", err)}
		code = 3
	case len(ds) > 0:
		code = 2
	case len(r.Failures) > 0 || r.Run != nil && r.Run.Outcome != "return":
		code = 1
	}
	r.Millis = float64(time.Since(start).Microseconds()) / 1000
	if s.json {
		if err := diag.Write(w, diag.Response{OK: code == 0, Result: r, Diagnostics: ds}); err != nil {
			return 3
		}
	} else {
		var buf strings.Builder
		for _, d := range ds {
			if d.File != "" {
				fmt.Fprintf(&buf, "%s: ", position(d.File, d.Span.Start, pr.Files))
			}
			fmt.Fprintf(&buf, "%s [%s]\n", d.Message, d.Code)
		}
		for _, t := range r.Failures {
			fmt.Fprintf(&buf, "FAIL %s: %s\n", t.Name, humanDetail(t, pr.Files, s.named))
		}
		for _, name := range slices.Sorted(maps.Keys(r.Coverage)) {
			fmt.Fprintf(&buf, "%s · %s\n", name, coverageSummary(r.Coverage[name]))
		}
		if sel := r.Selection; sel != nil {
			fmt.Fprintf(&buf, "selection %s\n", sel.Mode)
			for _, name := range slices.Sorted(maps.Keys(sel.Reasons)) {
				why := sel.Reasons[name]
				fmt.Fprintf(&buf, "  %s  %s", name, why.Reason)
				if why.Hook != "" {
					fmt.Fprintf(&buf, " via %s", why.Hook)
				}
				if len(why.Path) != 0 {
					fmt.Fprintf(&buf, "  %s", strings.Join(why.Path, " -> "))
				}
				buf.WriteByte('\n')
			}
		}
		status := "OK"
		if code != 0 {
			status = "FAILED"
		}
		fmt.Fprintf(&buf, "[%d] %s %s", r.Sequence, mode, status)
		if r.Modules > 0 {
			fmt.Fprintf(&buf, " · %d/%d module checks reused", r.Hits, r.Modules)
		}
		if r.Function != "" {
			fmt.Fprintf(&buf, " · checked %s", r.Function)
		} else if len(r.Functions) > 1 {
			fmt.Fprintf(&buf, " · checked %d functions", len(r.Functions))
		}
		if len(r.Initializers) > 0 {
			fmt.Fprintf(&buf, " · checked %s", strings.Join(r.Initializers, ", "))
		}
		if ir := r.IR; ir != nil {
			fmt.Fprintf(&buf, " · %d/%d IR functions reused", ir.Hits, ir.Functions)
		}
		if t := r.Tests; t != nil {
			if t.Pass+len(r.Failures)+t.Skipped == 0 {
				buf.WriteString(" · no tests selected")
			} else {
				fmt.Fprintf(&buf, " · interp/debug: %d passed, %d failed, %d skipped", t.Pass, len(r.Failures), t.Skipped)
			}
		}
		if r.RegressionCases > 0 {
			fmt.Fprintf(&buf, " · %s", counted(r.RegressionCases, "saved case"))
		}
		if r.PropertyRetries > 0 {
			fmt.Fprintf(&buf, " · retried %s", counted(r.PropertyRetries, "prior input"))
		}
		if r.PropertyCases > 0 {
			fmt.Fprintf(&buf, " · %s", counted(r.PropertyCases, "property case"))
		}
		if r.Omitted > 0 {
			fmt.Fprintf(&buf, " · %d omitted by --affected", r.Omitted)
		}
		if o := r.Objects; o != nil {
			fmt.Fprintf(&buf, " · %d/%d LLVM units reused · %d/%d objects reused", o.LLVMHits, o.Units, o.Hits, o.Units)
		}
		if r.Output != "" {
			fmt.Fprintf(&buf, " · %s", r.Output)
		}
		fmt.Fprintf(&buf, " · %.2f ms\n", r.Millis)
		if _, err := io.WriteString(w, buf.String()); err != nil {
			return 3
		}
	}
	return code
}

func (s *devSession) execute(pr project.Result, r *devResult) ([]diag.Diagnostic, error) {
	if len(pr.Diags) > 0 {
		return pr.Diags, nil
	}
	bo := BuildOptions{Opt: "debug", Env: "hosted", optSet: s.opt != ""}
	if bo.optSet {
		bo.Opt = s.opt
	}
	bo.applyManifest(pr.Manifest)
	selection, selErr := bo.buildTarget("", pr.Manifest, nil)
	if selErr != nil {
		return []diag.Diagnostic{diag.New("CLI_INVALID_FLAGS", "", diag.Span{}, "%v", selErr)}, nil
	}
	if selection.Library() && r.Action != "check" {
		return []diag.Diagnostic{diag.New("CLI_INVALID_FLAGS", "", diag.Span{}, wasmHostHint)}, nil
	}
	target := selection.Triple
	cfg := incremental.Config{Opt: bo.Opt, Env: selection.Env, Target: target}
	if cfg.Target == "" {
		cfg.Target = native.HostTriple()
	}
	if bo.Env == "freestanding" && r.Action != "check" {
		return []diag.Diagnostic{diag.New("CLI_INVALID_FLAGS", "", diag.Span{}, "freestanding projects require dev --check-only or kern build")}, nil
	}
	if r.Action == "build" || r.Action == "run" {
		return s.application(pr, bo, target, r)
	}
	var ds []diag.Diagnostic
	var stats incremental.Stats
	var plan *testrun.Plan
	var err error
	if r.Action == "check" {
		ds, stats, r.Function, err = s.checks.CheckEdits(pr.Files, cfg, s.watch.Tokens())
	} else {
		plan, ds, err = s.tests.Prepare(&s.checks, pr.Files, cfg, s.watch.Tokens(), testrun.Options{
			Cases: s.prop.cases, Seed: s.prop.seed, Replay: s.prop.replay,
			Fuzz:        s.prop.fuzz,
			Regressions: s.corpus.cases, Partial: len(s.named) > 0,
			Filter: s.filter, Timeout: 10 * time.Second, Jobs: runtime.NumCPU(),
		})
		stats, r.Function = plan.Stats, plan.Function
	}
	r.reportChecks(stats)
	if err != nil {
		return nil, err
	}
	ds, err = checkExtras(pr.Files, ds, cfg, freestandingTriple(target), checkDeps{budgetDefaults(), hostedDefaults(), pr.Manifest, pr.Entry})
	if err != nil || len(ds) > 0 || r.Action == "check" {
		return ds, err
	}
	var tests *testrun.Result
	if s.explain {
		r.Selection = &testrun.Selection{}
		plan.Selection = r.Selection
	}
	if s.affected && !s.corpusChanged {
		tests, ds, err = plan.RunAffected()
		r.Omitted = plan.Omitted
	} else {
		tests, ds, err = plan.Run()
		if s.explain && s.corpusChanged {
			r.Selection.Mode = "corpus_changed"
		}
	}
	s.corpusChanged = false
	if plan.IR.Functions > 0 {
		r.IR = &plan.IR
	}
	if tests != nil {
		r.Tests = &tests.Summary
		for _, t := range tests.Tests {
			if t.Prop != nil {
				if t.Prop.Coverage != nil {
					if r.Coverage == nil {
						r.Coverage = make(map[string]*testrun.GuideStats)
					}
					r.Coverage[t.Name] = t.Prop.Coverage
				}
				if t.Prop.Previous != "" {
					r.PropertyRetries++
				}
				r.RegressionCases += t.Prop.Regressions
				r.PropertyCases += t.Prop.Passed
				if t.Prop.Replay != "" && t.Prop.Previous != "fail" && t.Prop.Regression == "" {
					r.PropertyCases++
				}
			}
			if t.Status != "pass" && t.Status != "skipped" {
				r.Failures = append(r.Failures, t)
			}
		}
	}
	return ds, err
}

// Runs and builds share the application snapshot. Always enforce budgets
// and capability policies before either action, including on a cache hit.
func (s *devSession) application(pr project.Result, bo BuildOptions, target string, r *devResult) ([]diag.Diagnostic, error) {
	if r.Action == "build" && (strings.EqualFold(filepath.Ext(s.out), ".kern") || strings.EqualFold(filepath.Base(s.out), project.ManifestName)) {
		return []diag.Diagnostic{diag.New("CLI_INVALID_FLAGS", "", diag.Span{}, "choose a binary output, not a Kern source or manifest")}, nil
	}
	if target == "" {
		target = native.HostTriple()
	}
	if ds, err := budgetDiags(pr.Files, bo.Opt, target, budgetDefaults()); err != nil || len(ds) > 0 {
		return ds, err
	}
	if pr.Manifest != nil && pr.Manifest.Caps != nil {
		if ds, err := capsDiags(pr.Files, pr.Entry, pr.Manifest); err != nil || len(ds) > 0 {
			return ds, err
		}
	}
	opts := native.Options{Opt: bo.Opt, Triple: target, StackBytes: uint64(bo.StackBytes), Tokens: s.app.Tokens()}
	next, ds, err := s.builds.prepare(pr.Files, opts, r)
	if err != nil || len(ds) > 0 {
		return ds, err
	}
	if next.mod.Entry == "" {
		return []diag.Diagnostic{diag.New("CLI_INVALID_FLAGS", "", diag.Span{}, "program has no main function")}, nil
	}
	if r.Action == "run" {
		stack := bo.StackBytes
		if n, ok := stackBytesFromEnv(); ok {
			stack = n
		}
		r.Run, err = testrun.RunProgram(next.mod, pr.Files[0].Name, testrun.ProgramOptions{
			Opt: bo.Opt, Args: s.input.Args, Stdin: s.input.Stdin, StackBytes: stack,
			Backtrace: os.Getenv("KERN_BACKTRACE") == "1", Timeout: 10 * time.Second,
		})
		if err == nil {
			s.builds = next
		}
		return nil, err
	}
	if s.cache == "" {
		dir, err := os.MkdirTemp("", "kern-dev-")
		if err != nil {
			return nil, err
		}
		s.cache = dir
	}
	// Link beside the output. A failed build must leave the last working
	// executable untouched, including while another process is using it.
	dir, err := os.MkdirTemp(filepath.Dir(s.out), ".kern-dev-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	tmp := filepath.Join(dir, "app")
	stats := &native.ObjectStats{}
	opts.ObjectCache, opts.DevUnits, opts.ObjectStats = s.cache, &s.units, stats
	if err = native.BuildModule(next.mod, pr.Files, tmp, opts); err != nil {
		return nil, err
	}
	if err = os.Rename(tmp, s.out); err != nil {
		return nil, err
	}
	s.builds = next
	r.Output, r.Objects = s.out, stats
	return nil, nil
}

func (r *devResult) reportChecks(stats incremental.Stats) {
	r.Initializers = stats.Initializers
	if len(stats.Functions) == 1 {
		r.Function = stats.Functions[0]
	}
	if len(stats.Functions) > 1 {
		r.Functions = stats.Functions
	}
	r.Modules, r.Hits = stats.Modules, stats.Hits
	r.Rechecked = append(r.Rechecked, stats.Rechecked...)
}
