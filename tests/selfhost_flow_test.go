package tests

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

// Describe each action by its effect on a single local. Neither compiler
// supplies the expected diagnostics. Each branch starts at the same state.
type flowAction struct {
	text, site string
	after      string
	code       diag.Code
}

func flowActions(entry string) []flowAction {
	var read, write diag.Code
	switch entry {
	case "empty":
		read = "INIT_UNINITIALIZED_READ"
	case "moved":
		read = "OWN_USE_AFTER_MOVE"
	case "live":
		write = "ACC_CONFLICT"
	}
	return []flowAction{
		{"", "", entry, ""},
		{"fill(out x)", "out x", "live", write},
		{"drop(x)", "drop(x)", "moved", read},
		{"x = 1u64", "", "live", ""},
		{"return Ok(())", "", "return", ""},
		{"print_u64(x)", "x", entry, read},
		{"each(|| { x = 1u64 })", "x", entry, read},
		{"make(out x)?", "out x", "live", write},
	}
}

func flowJoin(a, b flowAction) diag.Code {
	if a.code != "" || b.code != "" || a.after == "return" || b.after == "return" || (a.after == "live") == (b.after == "live") {
		return ""
	}
	if a.after == "moved" || b.after == "moved" {
		return "OWN_CONDITIONAL_MOVE"
	}
	return "INIT_CONDITIONAL"
}

type flowFinding struct {
	code diag.Code
	span diag.Span
}

// 3 starting states × 8 actions on each arm × 4 ways of joining.
// Compile accepted functions separately so a stray rejection cannot
// hide behind a failure expected from a neighbor in the same module.
func TestSelfhostFlowRecovery(t *testing.T) {
	const header = `module demo
func fill(x: out u64) { x = 2u64 }
func make(x: out u64) -> Result[bool, u8] { x = 2u64; return Ok(true) }
func each(f: closure()) { f(); f() }
`
	for _, initial := range []struct{ state, decl string }{
		{"empty", "var x: u64"}, {"live", "x := 1u64"}, {"moved", "x := 1u64; drop(x)"},
	} {
		for _, shape := range []struct{ name, prefix, between, suffix string }{
			{"branch", "if b { ", " } else { ", " }"},
			{"match", "match opt { Some(k) => { ", " }; None => { ", " } }"},
			{"break", "while true { if b { ", "; break }; ", "; break }"},
			{"continue", "while b { if b { ", "; continue }; ", "; break }"},
		} {
			t.Run(initial.state+"/"+shape.name, func(t *testing.T) {
				var good, bad strings.Builder
				good.WriteString(header)
				bad.WriteString(header)
				var want []flowFinding
				actions := flowActions(initial.state)
				for i, a := range actions {
					for j, b := range actions {
						join := flowJoin(a, b)
						if shape.name == "continue" {
							// The left path must restore the entry state.
							// The right path joins with zero iterations.
							join = flowJoin(flowAction{after: initial.state}, b)
							if a.code == "" && a.after != "return" && a.after != initial.state {
								join = "OWN_CONDITIONAL_MOVE"
							}
						}
						out := &good
						if join != "" || a.code != "" || b.code != "" {
							out = &bad
						}
						fmt.Fprintf(out, "func f%d_%d(b: bool, opt: Option[u64]) -> Result[(), u8] { %s; ", i, j, initial.decl)
						start := out.Len()
						out.WriteString(shape.prefix)
						emit := func(act flowAction, tail string) {
							if act.code != "" {
								at := out.Len() + strings.Index(act.text, act.site)
								want = append(want, flowFinding{act.code, diag.Span{Start: at, End: at + len(act.site)}})
							}
							out.WriteString(act.text)
							if act.text == "" {
								tail = strings.TrimPrefix(tail, ";")
							}
							out.WriteString(tail)
						}
						// The join precedes both arm spans in source order.
						idx := len(want)
						emit(a, shape.between)
						emit(b, shape.suffix)
						if join != "" {
							want = slices.Insert(want, idx, flowFinding{join, diag.Span{Start: start, End: out.Len()}})
						}
						out.WriteString("; return Ok(()) }\n")
					}
				}
				checkFlowFindings(t, good.String(), nil)
				checkFlowFindings(t, bad.String(), want)
			})
		}
	}
}

func checkFlowFindings(t *testing.T, src string, want []flowFinding, names ...string) {
	t.Helper()
	_, write, run := selfhostJSONProject(t)
	write("main.kern", src)
	files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}}
	status := 0
	if len(want) > 0 {
		status = 2
	}
	for _, mode := range []string{"debug", "release"} {
		ref := checkFilesAt(files, "hosted", mode)
		native := run(status, &diag.CheckResult{}, "check", "--opt="+mode, "main.kern")
		for engine, ds := range map[string][]diag.Diagnostic{"Go": ref, "Kern": native} {
			if len(ds) != len(want) {
				t.Fatalf("%s %s: got %d findings, want %d", engine, mode, len(ds), len(want))
			}
			for i, d := range ds {
				if i < len(names) && !strings.HasPrefix(d.Message, names[i]+" ") {
					t.Fatalf("%s %s diagnostic %d: expected binding %s, got %q", engine, mode, i, names[i], d.Message)
				}
				if d.File != "main.kern" || d.Code != want[i].code || d.Span != want[i].span {
					t.Fatalf("%s %s diagnostic %d: %s at %+v, expected %+v on %q", engine, mode, i, d.Code, d.Span, want[i], src[want[i].span.Start:want[i].span.End])
				}
			}
		}
	}
}

// A join is the primary error for each inconsistent binding. Subsequent
// reads should only diagnose independent failures, including new lifetimes.
func TestSelfhostFlowJoinRecovery(t *testing.T) {
	const prefix = `module demo
func consume(v: own u64) -> bool { return true }
func demo(b: bool, opt: Option[u64]) {
    y := 2u64
    x := 1u64
    var z: u64
    `
	for _, tc := range []struct {
		name, join, after, last string
		code, later             diag.Code
		names                   string
	}{
		{"if", "if b { drop(x) }", "print_u64(x)", "z", "OWN_CONDITIONAL_MOVE", "INIT_UNINITIALIZED_READ", "x"},
		{"match", "match opt { Some(k) => { z = k }; None => {} }", "print_u64(z); drop(y)", "y", "INIT_CONDITIONAL", "OWN_USE_AFTER_MOVE", "z"},
		{"short circuit", "ok := b || consume(move x)", "print_u64(x)", "z", "OWN_CONDITIONAL_MOVE", "INIT_UNINITIALIZED_READ", "x"},
		{"break", "while true { if b { drop(x); break }; break }", "print_u64(x)", "z", "OWN_CONDITIONAL_MOVE", "INIT_UNINITIALIZED_READ", "x"},
		{"back edge", "while b { drop(y); drop(x) }", "print_u64(x); print_u64(y)", "z", "OWN_CONDITIONAL_MOVE", "INIT_UNINITIALIZED_READ", "x y"},
		{"continue and break", "while b { if b { drop(y); continue }; drop(x); break }", "print_u64(y); print_u64(x)", "z", "OWN_CONDITIONAL_MOVE", "INIT_UNINITIALIZED_READ", "x y"},
		{"two continues", "while b { drop(x); if b { continue }; continue }", "print_u64(x)", "z", "OWN_CONDITIONAL_MOVE", "INIT_UNINITIALIZED_READ", "x"},
		{"restored", "if b { drop(x) }", "x = 3u64; drop(x)", "x", "OWN_CONDITIONAL_MOVE", "OWN_USE_AFTER_MOVE", "x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := prefix + tc.join + "; " + tc.after + "; print_u64(" + tc.last + ")\n}\n"
			// A short-circuit join belongs to the expression itself.
			join := strings.TrimPrefix(tc.join, "ok := ")
			end := len(prefix) + len(tc.join)
			start := strings.LastIndex(src, tc.last+")")
			names := strings.Fields(tc.names)
			var want []flowFinding
			for range names {
				want = append(want, flowFinding{tc.code, diag.Span{Start: end - len(join), End: end}})
			}
			want = append(want, flowFinding{tc.later, diag.Span{Start: start, End: start + len(tc.last)}})
			checkFlowFindings(t, src, want, append(names, tc.last)...)
		})
	}
}

// A failed read does not change which fields are initialized. Both arm
// orders must retain the same outstanding obligation at the return.
func TestSelfhostFlowOutputRecovery(t *testing.T) {
	const prefix = `module demo
struct Pair { a: u64; b: u64 }
func demo(p: out Pair, b: bool) `
	for _, tc := range []struct {
		name, body string
		incomplete bool
	}{
		{"complete after read", "print_u64(p.a); p.a = 1u64; p.b = 2u64", false},
		{"partial read twice", "p.a = 1u64; print_u64(p.b); print_u64(p.b); p.b = 2u64", false},
		{"left incomplete", "if b { print_u64(p.a) } else { p.a = 1u64 }; p.b = 2u64", true},
		{"right incomplete", "if b { p.a = 1u64 } else { print_u64(p.a) }; p.b = 2u64", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := prefix + "{ " + tc.body + " }"
			var want []flowFinding
			if tc.incomplete {
				want = append(want, flowFinding{"INIT_OUT_NOT_SET", diag.Span{Start: len(prefix), End: len(src)}})
			}
			at := strings.Index(src, "print_u64(") + len("print_u64(")
			want = append(want, flowFinding{"INIT_UNINITIALIZED_READ", diag.Span{Start: at, End: at + len("p.a")}})
			checkFlowFindings(t, src+"\n", want)
		})
	}
}

// A successful replacement re-establishes the binding. Checking a later
// read must resume even if the old value was diagnosed in this block.
func TestSelfhostFlowRestore(t *testing.T) {
	for _, restore := range []string{"x = 9u64", "fill(out x)", "make(out x)?"} {
		t.Run(restore, func(t *testing.T) {
			src := `module demo
func fill(x: out u64) { x = 5u64 }
func make(x: out u64) -> Result[(), u8] { x = 2u64; return Ok(()) }
func run() -> Result[(), u8] {
    var x: u64
    drop(x)
    ` + restore + `
    drop(x)
    print_u64(x)
    return Ok(())
}
`
			start := strings.Index(src, "drop(x)")
			last := strings.LastIndex(src, "x)")
			checkFlowFindings(t, src, []flowFinding{
				{"INIT_UNINITIALIZED_READ", diag.Span{Start: start, End: start + len("drop(x)")}},
				{"OWN_USE_AFTER_MOVE", diag.Span{Start: last, End: last + 1}},
			})
		})
	}
}

// A failure for x must not hide y's inconsistent initialization at the
// same join. Repairing one arm leaves just the other arm's own error.
func TestSelfhostDevFlowRecovery(t *testing.T) {
	const prefix = `module demo
func run(b: bool) {
    var x: u64
    var y: u64
    `
	const branch = "if b { drop(x); y = 1u64 } else { print_u64(x) }"
	both := strings.Replace(branch, "print_u64(x)", "print_u64(x); y = 2u64", 1)
	one := strings.Replace(both, "drop(x)", "x = 3u64", 1)
	good := strings.Replace(one, "print_u64(x)", "x = 4u64", 1)
	dir, write, clean := selfhostJSONProject(t)
	dev := nativeDev(t, dir, "--stdio", "main.kern")
	join := flowFinding{"INIT_CONDITIONAL", diag.Span{Start: len(prefix), End: len(prefix) + len(branch)}}
	at := len(prefix) + strings.Index(branch, "drop(x)")
	drop := flowFinding{"INIT_UNINITIALIZED_READ", diag.Span{Start: at, End: at + len("drop(x)")}}
	read := func(body string) flowFinding {
		at := len(prefix) + strings.Index(body, "print_u64(x)") + len("print_u64(")
		return flowFinding{"INIT_UNINITIALIZED_READ", diag.Span{Start: at, End: at + 1}}
	}
	for i, step := range []struct {
		branch string
		want   []flowFinding
	}{
		{good, nil},
		{branch, []flowFinding{join, drop, read(branch)}},
		{both, []flowFinding{drop, read(both)}},
		{one, []flowFinding{read(one)}},
		{good, nil},
	} {
		src := prefix + step.branch + "\n}\n"
		write("main.kern", src)
		checkFlowFindings(t, src, step.want)
		r := dev("check")
		status := 0
		if len(step.want) != 0 {
			status = 2
		}
		ds := clean(status, &diag.CheckResult{}, "check", "main.kern")
		if r.OK != (status == 0) || r.Result == nil || (i == 1 && r.Result.Function != "demo.run") || !reflect.DeepEqual(ds, r.Diagnostics) {
			t.Fatalf("step %d: %+v, diagnostics %+v, clean %+v", i, r.Result, r.Diagnostics, ds)
		}
	}
}
