// Package testrun implements `kern test` (specs/test-command/SPEC.md):
// it finds the test functions of a program's test files, runs each in the
// interpreter and natively in both opt levels, and compares the runs.
package testrun

import (
	"bytes"
	"sort"
	"strconv"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// TrapKinds are the trap kinds of spec §6, the kinds a directive may name.
var TrapKinds = []string{"bounds", "overflow", "div_zero", "shift", "conversion", "generation", "vacant", "identity", "disjoint", "oom", "stack", "explicit", "unreachable"}

// Expect is a test's expectation (§2.3): a return, or a trap of a kind.
type Expect struct {
	Outcome string `json:"outcome"`        // "return" or "trap"
	Kind    string `json:"kind,omitempty"` // the trap kind, for "trap"
}

// PropSpec configures a property test declared with `//! prop: ...`.
type PropSpec struct {
	ranges []string
	Cases  int    `json:"cases"`
	Seed   uint64 `json:"seed"`
}

// DetSchedSpec configures deterministic concurrency scheduling declared with
// `//! det_sched: ...`.
type DetSchedSpec struct {
	Runs int    `json:"runs"`
	Seed uint64 `json:"seed"`
}

// Test is one test function.
type Test struct {
	Name     string // qualified: <module>.<function>
	Decl     *ast.FuncDecl
	File     string    // the test file's display name
	Span     diag.Span // the declaration's span in File
	Expect   Expect
	inputs   []scalar
	Prop     *PropSpec
	DetSched *DetSchedSpec
	// Setup and Teardown are the functions named setup and teardown that
	// the test's file declares, or nil (specs/test-runs R2).
	Setup, Teardown *ast.FuncDecl
}

// Find returns the test functions of the program's test files, in the
// order of §2.2 (file name, then position), and the TEST_SIGNATURE and
// TEST_DIRECTIVE diagnostics of R3 and R4. srcs supply the bytes the
// directive lines are read from.
func Find(prog *resolve.Program, srcs []*source.File) ([]Test, []diag.Diagnostic) {
	var files []*ast.File
	for _, m := range prog.Modules {
		if m.Std {
			continue
		}
		for _, f := range m.Files {
			if project.TestFile(f.Name) {
				files = append(files, f)
			}
		}
	}
	return FindFiles(files, srcs)
}

// StaticDiags is the TEST_SIGNATURE and TEST_DIRECTIVE diagnostics of the
// test files among srcs, from parsing alone (specs/editor-nav R6), for
// `kern check` and the editor: a test file that does not parse is left to
// the check, which reports its parse errors.
func StaticDiags(srcs []*source.File) []diag.Diagnostic {
	var files []*ast.File
	for _, f := range srcs {
		if !project.TestFile(f.Name) {
			continue
		}
		af, ds := parser.Parse(f)
		if len(ds) > 0 || af == nil {
			continue
		}
		af.Name = f.Name
		files = append(files, af)
	}
	_, ds := FindFiles(files, srcs)
	return ds
}

// FindFiles is Find over parsed test files: their test functions in §2.2's
// order and their diagnostics.
func FindFiles(files []*ast.File, srcs []*source.File) ([]Test, []diag.Diagnostic) {
	bytesOf := map[string][]byte{}
	for _, f := range srcs {
		bytesOf[f.Name] = f.Bytes
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	var tests []Test
	var ds []diag.Diagnostic
	for _, f := range files {
		src := bytesOf[f.Name]
		// the file's setup and teardown: run around each of its tests, with
		// a test function's signature
		var hooks [2]*ast.FuncDecl
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Name != "setup" && fd.Name != "teardown" {
				continue
			}
			if why := badSignature(fd); why != "" {
				ds = append(ds, diag.New("TEST_SIGNATURE", f.Name, diag.Span{Start: fd.Start, End: fd.End}, "%s function of a test file %s; it takes no parameters, has no type parameters and no results, and has a body", fd.Name, why))
				continue
			}
			if fd.Name == "setup" {
				hooks[0] = fd
			} else {
				hooks[1] = fd
			}
		}
		first := len(tests)
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			isTest := strings.HasPrefix(fd.Name, "test_")
			span := diag.Span{Start: fd.Start, End: fd.End}
			exp, propSpec, detSpec, dirs, dds := directive(f.Name, src, fd.Start)
			if !isTest {
				for _, at := range dirs {
					ds = append(ds, diag.New("TEST_DIRECTIVE", f.Name, at, "test directive is only allowed on a test function, and %s is not one (its name does not begin with test_)", fd.Name))
				}
				continue
			}
			ds = append(ds, dds...)
			var inputs []scalar
			if propSpec != nil && len(fd.Params) > 0 {
				var reason string
				inputs, reason = propertyInputs(fd)
				if reason != "" {
					ds = append(ds, diag.New("TEST_SIGNATURE", f.Name, span, "%s", reason))
					continue
				}
			}
			if propSpec != nil {
				if err := applyRanges(inputs, propSpec.ranges); err != nil {
					ds = append(ds, diag.New("TEST_DIRECTIVE", f.Name, span, "%s", err))
					continue
				}
			}
			if why := testSignature(fd, propSpec != nil); why != "" {
				ds = append(ds, diag.New("TEST_SIGNATURE", f.Name, span, "test function %s %s; only //! prop: tests accept parameters, and tests require a body, no type parameters and no results", fd.Name, why))
				continue
			}
			tests = append(tests, Test{inputs: inputs, Name: f.Module + "." + fd.Name, Decl: fd, File: f.Name, Span: span, Expect: exp, Prop: propSpec, DetSched: detSpec})
		}
		for i := first; i < len(tests); i++ {
			tests[i].Setup, tests[i].Teardown = hooks[0], hooks[1]
		}
	}
	diag.Sort(ds)
	return tests, ds
}

func badSignature(fd *ast.FuncDecl) string { return testSignature(fd, false) }
func testSignature(fd *ast.FuncDecl, property bool) string {
	switch {
	case fd.Extern != "":
		return "is extern"
	case fd.Body == nil:
		return "has no body"
	case len(fd.TypeParams) > 0:
		return "has type parameters"
	case len(fd.Needs) > 0:
		return "requires capabilities the runner cannot supply"
	case !property && len(fd.Params) > 0:
		return "has parameters"
	case len(fd.Ret) > 0:
		return "has results"
	}
	return ""
}

// directive reads the test directives of the function declared at offset at:
// among the comment lines directly above its line (contiguous, no blank
// line), lines beginning with `//! expect:`, `//! prop:`, or `//! det_sched:`.
func directive(file string, src []byte, at int) (Expect, *PropSpec, *DetSchedSpec, []diag.Span, []diag.Diagnostic) {
	exp := Expect{Outcome: "return"}
	if at > len(src) {
		return exp, nil, nil, nil, nil
	}
	lineStart := bytes.LastIndexByte(src[:at], '\n') + 1
	if len(bytes.TrimSpace(src[lineStart:at])) > 0 {
		return exp, nil, nil, nil, nil // the declaration does not begin its line
	}
	var allSpans []diag.Span
	var expSpans []diag.Span
	var expTexts []string
	var propSpans []diag.Span
	var propTexts []string
	var detSpans []diag.Span
	var detTexts []string
	for end := lineStart - 1; end >= 0; {
		start := bytes.LastIndexByte(src[:end], '\n') + 1
		line := strings.TrimRight(string(src[start:end]), "\r")
		trimmed := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(trimmed, "//") {
			break
		}
		s := start + len(line) - len(trimmed)
		sp := diag.Span{Start: s, End: start + len(line)}
		switch {
		case strings.HasPrefix(trimmed, "//! expect:"):
			allSpans = append([]diag.Span{sp}, allSpans...)
			expSpans = append([]diag.Span{sp}, expSpans...)
			expTexts = append([]string{strings.TrimSpace(strings.TrimPrefix(trimmed, "//! expect:"))}, expTexts...)
		case strings.HasPrefix(trimmed, "//! prop:"):
			allSpans = append([]diag.Span{sp}, allSpans...)
			propSpans = append([]diag.Span{sp}, propSpans...)
			propTexts = append([]string{strings.TrimSpace(strings.TrimPrefix(trimmed, "//! prop:"))}, propTexts...)
		case strings.HasPrefix(trimmed, "//! det_sched:"):
			allSpans = append([]diag.Span{sp}, allSpans...)
			detSpans = append([]diag.Span{sp}, detSpans...)
			detTexts = append([]string{strings.TrimSpace(strings.TrimPrefix(trimmed, "//! det_sched:"))}, detTexts...)
		}
		end = start - 1
	}
	var ds []diag.Diagnostic
	if len(expSpans) > 1 {
		for _, s := range expSpans[1:] {
			ds = append(ds, diag.New("TEST_DIRECTIVE", file, s, "a test function has at most one expect directive"))
		}
	}
	if len(expSpans) > 0 {
		e, ok := parseExpect(expTexts[0])
		if !ok {
			ds = append(ds, diag.New("TEST_DIRECTIVE", file, expSpans[0], "expect directive %q is neither `return` nor `trap <kind>` with a kind of spec §6 (%s)", expTexts[0], strings.Join(TrapKinds, ", ")))
		} else {
			exp = e
		}
	}
	var propSpec *PropSpec
	if len(propSpans) > 1 {
		for _, s := range propSpans[1:] {
			ds = append(ds, diag.New("TEST_DIRECTIVE", file, s, "a test function has at most one prop directive"))
		}
	}
	if len(propSpans) > 0 {
		p, errMsg := parseProp(propTexts[0])
		if errMsg != "" {
			ds = append(ds, diag.New("TEST_DIRECTIVE", file, propSpans[0], "prop directive %q: %s", propTexts[0], errMsg))
		} else {
			propSpec = p
		}
	}
	var detSpec *DetSchedSpec
	if len(detSpans) > 1 {
		for _, s := range detSpans[1:] {
			ds = append(ds, diag.New("TEST_DIRECTIVE", file, s, "a test function has at most one det_sched directive"))
		}
	}
	if len(detSpans) > 0 {
		d, errMsg := parseDetSched(detTexts[0])
		if errMsg != "" {
			ds = append(ds, diag.New("TEST_DIRECTIVE", file, detSpans[0], "det_sched directive %q: %s", detTexts[0], errMsg))
		} else {
			detSpec = d
		}
	}
	if propSpec != nil && detSpec != nil {
		ds = append(ds, diag.New("TEST_DIRECTIVE", file, detSpans[0], "a test cannot combine prop and det_sched directives"))
	}
	return exp, propSpec, detSpec, allSpans, ds
}

func parseProp(text string) (*PropSpec, string) {
	spec := &PropSpec{Cases: 100, Seed: 1}
	for _, f := range strings.Fields(text) {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			return nil, "expected key=value (cases=N, seed=S)"
		}
		switch k {
		case "cases":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 100000 {
				return nil, "cases must be an integer from 1 to 100000"
			}
			spec.Cases = n
		case "seed":
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return nil, "seed must be an unsigned 64-bit integer"
			}
			spec.Seed = n
		default:
			if strings.HasPrefix(k, "range.") {
				spec.ranges = append(spec.ranges, strings.TrimPrefix(f, "range."))
				continue
			}
			return nil, "unknown option " + k + " (expected cases, seed or range.NAME)"
		}
	}
	return spec, ""
}

func parseDetSched(text string) (*DetSchedSpec, string) {
	spec := &DetSchedSpec{Runs: 16, Seed: 1}
	for _, f := range strings.Fields(text) {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			return nil, "expected key=value (runs=N, seed=S)"
		}
		switch k {
		case "runs":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 10000 {
				return nil, "runs must be an integer from 1 to 10000"
			}
			spec.Runs = n
		case "seed":
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return nil, "seed must be an unsigned 64-bit integer"
			}
			spec.Seed = n
		default:
			return nil, "unknown option " + k + " (expected runs or seed)"
		}
	}
	return spec, ""
}

func parseExpect(text string) (Expect, bool) {
	fields := strings.Fields(text)
	switch {
	case len(fields) == 1 && fields[0] == "return":
		return Expect{Outcome: "return"}, true
	case len(fields) == 2 && fields[0] == "trap":
		for _, k := range TrapKinds {
			if fields[1] == k {
				return Expect{Outcome: "trap", Kind: k}, true
			}
		}
	}
	return Expect{}, false
}
