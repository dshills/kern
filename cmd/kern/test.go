package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/testrun"
)

// testCommand implements `kern test [--opt=O] [--engine=E] [--run=RE]
// [--timeout=S] [--jobs=N] [--human] [files...]` (specs/test-command/SPEC.md,
// specs/test-runs/SPEC.md): the
// test functions of the program's test files, run in the interpreter and
// natively in both opt levels, compared run against run. Exit 0 when every
// test passes (or is skipped), 1 when one does not, 2 on diagnostics or a
// flag error, 3 on an internal error.
func testCommand(args []string, stdout, stderr io.Writer) int {
	optLevel, engine := "", ""
	human := false
	timeout := 10 * time.Second
	jobs := runtime.NumCPU()
	var prop propertyFlags
	detSched := false
	detRuns := 0
	var detSeed, clock *uint64
	var filter *regexp.Regexp
	var named []string
	for _, a := range args {
		k, v, hasValue := strings.Cut(a, "=")
		switch {
		case a == "--human":
			human = true
		case k == "--clock-ns" && hasValue:
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil || clock != nil {
				return fail(stdout, "CLI_INVALID_FLAGS", "supply one unsigned --clock-ns value")
			}
			clock = &n
		case a == "--det-sched":
			detSched = true
		case k == "--det-runs" && hasValue:
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 10000 {
				return fail(stdout, "CLI_INVALID_FLAGS", "--det-runs must be a whole number from 1 to 10000")
			}
			detRuns = n
			detSched = true
		case k == "--det-seed" && hasValue:
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return fail(stdout, "CLI_INVALID_FLAGS", "--det-seed must be an unsigned 64-bit integer")
			}
			detSeed = &n
			detSched = true
		case prop.matches(a):
			if err := prop.parse(a); err != nil {
				return fail(stdout, "CLI_INVALID_FLAGS", "%v", err)
			}
		case k == "--opt" && hasValue:
			if v != "debug" && v != "release" {
				return fail(stdout, "CLI_INVALID_FLAGS", "--opt must be debug or release")
			}
			optLevel = v
		case k == "--engine" && hasValue:
			if v != "interp" && v != "native" {
				return fail(stdout, "CLI_INVALID_FLAGS", "--engine must be interp or native")
			}
			engine = v
		case k == "--run" && hasValue:
			re, err := regexp.Compile(v)
			if err != nil {
				return fail(stdout, "CLI_INVALID_FLAGS", "--run: %v", err)
			}
			filter = re
		case k == "--timeout" && hasValue:
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 3600 {
				return fail(stdout, "CLI_INVALID_FLAGS", "--timeout must be a whole number of seconds from 1 to 3600")
			}
			timeout = time.Duration(n) * time.Second
		case k == "--jobs" && hasValue:
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 256 {
				return fail(stdout, "CLI_INVALID_FLAGS", "--jobs must be a whole number from 1 to 256")
			}
			jobs = n
		case k == "--env" && hasValue:
			if v != "hosted" {
				return fail(stdout, "CLI_INVALID_FLAGS", "kern test runs hosted only")
			}
		case a == "--test-hooks":
			return fail(stdout, "CLI_INVALID_FLAGS", "kern test does not take --test-hooks")
		case strings.HasPrefix(a, "-"):
			return fail(stdout, "CLI_INVALID_FLAGS", "unknown flag %s", a)
		default:
			named = append(named, a)
		}
	}
	if clock != nil {
		if engine == "native" {
			return fail(stdout, "CLI_INVALID_FLAGS", "--clock-ns needs the interpreter")
		}
		engine = "interp"
	}
	if prop.fuzz {
		if engine == "native" || detSched {
			return fail(stdout, "CLI_INVALID_FLAGS", "--fuzz uses the interpreter without deterministic scheduling")
		}
		engine = "interp"
		if optLevel == "" {
			optLevel = "debug"
		}
	}
	cwd, _ := os.Getwd()
	pr := project.LoadTests(cwd, named)
	if len(pr.Diags) > 0 {
		return endWith(human, diag.SchemaVersion, pr.Diags, stdout)
	}
	if wasmProject(pr.Manifest) {
		return fail(stdout, "CLI_INVALID_FLAGS", wasmHostHint)
	}
	if m := pr.Manifest; m != nil && m.Env != nil && *m.Env == "freestanding" {
		return fail(stdout, "CLI_INVALID_FLAGS", "kern test runs hosted only, and %s sets env freestanding", project.ManifestName)
	}
	if pr.Manifest != nil && pr.Manifest.Caps != nil {
		cds, err := capsDiags(pr.Files, pr.Entry, pr.Manifest)
		if err != nil {
			req := Request{SchemaVersion: diag.SchemaVersion, Command: "test", Files: pr.Names()}
			return internal(req, diag.SchemaVersion, err, stdout, stderr)
		}
		if len(cds) > 0 {
			return endWith(human, diag.SchemaVersion, cds, stdout)
		}
	}
	var configs []testrun.Config
	var skipped []testrun.Skip
	_, clangErr := exec.LookPath("clang")
	if engine == "native" && clangErr != nil {
		return fail(stdout, "CLI_INVALID_FLAGS", "--engine=native needs clang, which is not on PATH")
	}
	for _, c := range testrun.AllConfigs {
		if optLevel != "" && c.Opt != optLevel || engine != "" && c.Engine != engine {
			continue
		}
		if c.Engine == "native" && clangErr != nil {
			continue
		}
		configs = append(configs, c)
	}
	if engine == "" && clangErr != nil {
		skipped = append(skipped, testrun.Skip{Engine: "native", Reason: "clang not found on PATH"})
	}
	var saved corpus
	if prop.replay == "" || prop.capture {
		saved = readCorpus(cwd, pr.Root)
		if ds := saved.diagnostics(); len(ds) != 0 {
			return endWith(human, diag.SchemaVersion, ds, stdout)
		}
	}
	var bo BuildOptions
	bo.applyManifest(pr.Manifest)
	res, ds, err := testHook(pr.Files, testrun.Options{
		StackBytes:  bo.effectiveStackBytes(),
		Fuzz:        prop.fuzz,
		Regressions: saved.cases,
		Partial:     len(named) > 0,
		Configs:     configs,
		Skipped:     skipped,
		Timeout:     timeout,
		Filter:      filter,
		Jobs:        jobs,
		Seed:        prop.seed,
		Cases:       prop.cases,
		Replay:      prop.replay,
		DetSched:    detSched,
		DetRuns:     detRuns,
		DetSeed:     detSeed,
		VirtualTime: clock,
	})
	if err != nil {
		var ie *testrun.InternalError
		if !errors.As(err, &ie) {
			ie = &testrun.InternalError{Err: err}
		}
		req := Request{SchemaVersion: diag.SchemaVersion, Command: "test", Files: pr.Names()}
		return internal(req, diag.SchemaVersion, &InternalError{Err: ie.Err}, stdout, stderr)
	}
	if len(ds) > 0 {
		return endWith(human, diag.SchemaVersion, ds, stdout)
	}
	code := 0
	if !res.OK() {
		code = 1
	}
	if prop.capture {
		if _, ds = saved.capture(res.Tests); len(ds) > 0 {
			code = 2
		}
	}
	if human {
		for _, d := range ds {
			_, _ = fmt.Fprintln(stdout, diag.Render(d))
		}
		writeHumanTests(stdout, res, pr.Files, named)
		return code
	}
	if ds == nil {
		ds = []diag.Diagnostic{}
	}
	if err := diag.Write(stdout, diag.Response{SchemaVersion: diag.SchemaVersion, OK: code == 0, Result: res, Diagnostics: ds}); err != nil {
		return 3
	}
	return code
}

// testHook runs the tests; CLI tests replace it to inject failures.
var testHook = testrun.Execute

// writeHumanTests writes one line per test and a summary (R11).
func writeHumanTests(w io.Writer, res *testrun.Result, srcs []*source.File, named []string) {
	label := map[string]string{"pass": "PASS", "fail": "FAIL", "mismatch": "MISMATCH", "timeout": "TIMEOUT", "skipped": "SKIP"}
	for _, t := range res.Tests {
		line := label[t.Status] + " " + t.Name
		if t.Status == "pass" && t.Prop != nil {
			line += fmt.Sprintf(" [%s, seed %d]", counted(t.Prop.Passed, "property case"), t.Prop.Seed)
			if t.Prop.Regressions > 0 {
				line += " [" + counted(t.Prop.Regressions, "saved case") + "]"
			}
		}
		if t.Status != "pass" && t.Status != "skipped" {
			line += ": " + humanDetail(t, srcs, named)
		}
		if t.Prop != nil && t.Prop.Coverage != nil {
			line += "\n  " + coverageSummary(t.Prop.Coverage)
		}
		_, _ = fmt.Fprintln(w, line)
	}
	s := res.Summary
	_, _ = fmt.Fprintf(w, "%d passed, %d failed, %d mismatched, %d timed out, %d skipped\n", s.Pass, s.Fail, s.Mismatch, s.Timeout, s.Skipped)
}

// humanDetail names the first run that disagrees with the first one or
// misses the expectation.
func humanDetail(t testrun.TestResult, srcs []*source.File, named []string) string {
	pick := t.Runs[0]
	for _, r := range t.Runs {
		if r.Outcome == "timeout" || !testrun.Agree(t.Runs[0], r) {
			pick = r
			break
		}
	}
	s := pick.Engine + "/" + pick.Opt + " " + pick.Outcome
	switch pick.Outcome {
	case "trap":
		s += " " + pick.Trap.Kind + " at " + position(pick.Trap.File, pick.Trap.Span.Start, srcs)
	case "exit", "crash":
		s += " " + strconv.Itoa(pick.Status)
	}
	if pick.Message != "" {
		s += " " + strconv.Quote(pick.Message)
	}
	if t.Status == "mismatch" {
		s += " (" + t.Runs[0].Engine + "/" + t.Runs[0].Opt + " " + t.Runs[0].Outcome + ")"
	} else if t.Expect.Outcome == "trap" {
		s += ", expected trap " + t.Expect.Kind
	}
	if t.Prop != nil && t.Prop.Replay != "" {
		for _, a := range t.Prop.Arguments {
			s += " " + a.Name + "=" + a.Value
		}
		if t.Prop.Regression != "" {
			s += " [saved case " + t.Prop.Regression + "]"
		} else if t.Prop.Previous == "fail" {
			s += " [previous input still fails]"
		} else {
			s += fmt.Sprintf(" [prop %d/%d passed, seed %d, %d shrinks]", t.Prop.Passed, t.Prop.Cases, t.Prop.Seed, t.Prop.ShrinkSteps)
		}
		s += fmt.Sprintf("\n  kern test --run='^%s$' --replay=%s", regexp.QuoteMeta(t.Name), t.Prop.Replay)
		// Keep the original entry files when running without a manifest.
		for _, file := range named {
			s += " '" + strings.ReplaceAll(file, "'", `'"'"'`) + "'"
		}
		if t.Prop.Captured != "" {
			s += "\n  Saved " + t.Prop.Captured
		} else if t.Prop.Regression == "" && t.Status != "timeout" {
			s += "\n  Add --capture to save the failing input."
		}
	}
	if t.DetSched != nil && t.DetSched.FailingSeed != nil {
		kind := "schedule"
		if t.DetSched.Deadlock {
			kind = "deadlock"
		}
		s += fmt.Sprintf(" [det_sched %s, %d/%d passed, --det-seed=%d]", kind, t.DetSched.Passed, t.DetSched.Runs, *t.DetSched.FailingSeed)
	}
	return s
}

// position renders file:line:col for a byte offset of a program file.
func position(file string, off int, srcs []*source.File) string {
	for _, f := range srcs {
		if f.Name == file && off <= len(f.Bytes) {
			line := bytes.Count(f.Bytes[:off], []byte("\n")) + 1
			col := off - (bytes.LastIndexByte(f.Bytes[:off], '\n') + 1) + 1
			return fmt.Sprintf("%s:%d:%d", file, line, col)
		}
	}
	return fmt.Sprintf("%s@%d", file, off)
}
