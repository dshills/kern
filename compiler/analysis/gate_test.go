package analysis_test

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/diag"
)

// specBaseline is specs/cost-gate/SPEC.md §3's example.
const specBaseline = `{
  "gate_version": 1,
  "opt": "release",
  "roots": [
    {
      "name": "p.hot_checked",
      "label": "proven",
      "counts": {"allocations": 1, "bounds_checks": 1, "copies": 0, "unsafe_ops": 0, "foreign_calls": 0, "indirect_calls": 0},
      "entries": [
        {"class": "allocations", "function": "p.grow", "text": "v.push(x)"},
        {"class": "bounds_checks", "function": "p.sum_checked", "text": "xs[idx[i]]"}
      ]
    }
  ]
}
`

func TestBaselineRoundTrip(t *testing.T) {
	b, fault := analysis.ParseBaseline([]byte(specBaseline))
	if fault != "" {
		t.Fatalf("the specification's example: %s", fault)
	}
	if got := string(b.Marshal()); got != specBaseline {
		t.Errorf("the example is not written as it is read:\n%s", got)
	}
	// texts that need escaping, a cut text, two equal entries, a root with
	// no entry, and roots given out of order
	odd := &analysis.Baseline{Opt: "debug", Roots: []analysis.BaselineRoot{
		analysis.BaselineRootOf("z.last", nil),
		analysis.BaselineRootOf("a.first", []diag.ReachEntry{
			{Class: diag.ClassUnsafeOps, Function: "a.f", Text: "ptr_store(p, \"q\\\\\tü<&>\")"},
			{Class: diag.ClassAllocations, Function: "a.g", Text: "v.push(x)"},
			{Class: diag.ClassAllocations, Function: "a.g", Text: "v.push(x)"},
			{Class: diag.ClassAllocations, Function: "a.f", Text: "a_very_long_call(with, many, arguments, t..."},
		}),
	}}
	bytes1 := odd.Marshal()
	back, fault := analysis.ParseBaseline(bytes1)
	if fault != "" {
		t.Fatalf("what Marshal wrote does not parse: %s\n%s", fault, bytes1)
	}
	if string(back.Marshal()) != string(bytes1) || string(odd.Marshal()) != string(bytes1) {
		t.Errorf("Marshal is not stable:\n%s", bytes1)
	}
	if len(back.Roots) != 2 || back.Roots[0].Name != "a.first" || back.Roots[1].Name != "z.last" {
		t.Fatalf("roots %+v", back.Roots)
	}
	r := back.Roots[0]
	if r.Label != diag.LabelAssumedUnsafe || r.Counts != (diag.ReachCounts{Allocations: 3, UnsafeOps: 1}) || len(r.Entries) != 4 {
		t.Errorf("root %+v", r)
	}
	if r.Entries[3].Text != "ptr_store(p, \"q\\\\\tü<&>\")" || r.Entries[0].Function != "a.f" || r.Entries[1] != r.Entries[2] {
		t.Errorf("entries %+v", r.Entries)
	}
	if !strings.Contains(string(bytes1), `ü<&>`) || !strings.Contains(string(bytes1), `\t`) {
		t.Errorf("a non-ASCII letter or HTML is escaped, or a tab is not:\n%s", bytes1)
	}
	if !strings.Contains(string(bytes1), "\"entries\": []\n") {
		t.Errorf("a root with no entry:\n%s", bytes1)
	}
}

// TestBaselineFaults is R6's list: one file for each kind of fault, then
// which is reported of two.
func TestBaselineFaults(t *testing.T) {
	change := func(old, new string) string {
		if !strings.Contains(specBaseline, old) {
			t.Fatalf("the example lacks %q", old)
		}
		return strings.Replace(specBaseline, old, new, 1)
	}
	cases := []struct{ name, text, want string }{
		{"not JSON", "{", "it is not one JSON object"},
		{"an array", "[]", "it is not one JSON object"},
		{"two documents", specBaseline + "{}", "something follows the object"},
		{"a key twice", change(`"opt": "release",`, `"opt": "release", "opt": "debug",`), `the file holds the key "opt" twice`},
		{"a key twice in an entry", change(`"function": "p.grow", "text"`, `"function": "p.grow", "function": "p.g", "text"`), `roots[0].entries[0] holds the key "function" twice`},
		{"a key missing", change(`"opt": "release",`, ``), `the file lacks the key "opt"`},
		{"a count missing", change(`"copies": 0, `, ``), `roots[0].counts lacks the key "copies"`},
		{"an extra key", change(`"label": "proven",`, `"label": "proven", "note": 1,`), `roots[0] holds the key "note"`},
		{"a wrong type", change(`"gate_version": 1`, `"gate_version": "1"`), `"gate_version" is not a number`},
		{"a count that is not one", change(`"allocations": 1`, `"allocations": -1`), `"allocations" is not a count`},
		{"an entry that is not an object", change(`{"class": "allocations", "function": "p.grow", "text": "v.push(x)"}`, `7`), `roots[0].entries[0] is not an object`},
		{"another version", change(`"gate_version": 1`, `"gate_version": 2`), `gate_version is 2`},
		{"another level", change(`"opt": "release"`, `"opt": "fast"`), `opt is "fast"`},
		{"an unknown class", change(`"class": "bounds_checks"`, `"class": "traps"`), `"traps" is not a class`},
		{"entries out of order", change(`{"class": "allocations", "function": "p.grow", "text": "v.push(x)"},
        {"class": "bounds_checks", "function": "p.sum_checked", "text": "xs[idx[i]]"}`, `{"class": "bounds_checks", "function": "p.sum_checked", "text": "xs[idx[i]]"},
        {"class": "allocations", "function": "p.grow", "text": "v.push(x)"}`), `roots[0].entries is not sorted`},
		{"counts against entries", change(`"copies": 0`, `"copies": 1`), `roots[0]: counts disagree with entries`},
		// a count as large as an int holds is compared, not counted up to
		{"a huge count", change(`"copies": 0`, `"copies": 9223372036854775807`), `roots[0]: counts disagree with entries`},
		{"a count too large for an int", change(`"copies": 0`, `"copies": 92233720368547758070`), `"copies" is not a count`},
		{"label against entries", change(`"label": "proven"`, `"label": "unknown"`), `roots[0]: label is "unknown"`},
	}
	for _, c := range cases {
		if _, fault := analysis.ParseBaseline([]byte(c.text)); !strings.Contains(fault, c.want) {
			t.Errorf("%s: fault %q, want one holding %q", c.name, fault, c.want)
		}
	}
	two := `{"gate_version": 1, "opt": "debug", "roots": [
  {"name": "b", "label": "proven", "counts": {"allocations": 0, "bounds_checks": 0, "copies": 0, "unsafe_ops": 0, "foreign_calls": 0, "indirect_calls": 0}, "entries": []},
  {"name": "a", "label": "proven", "counts": {"allocations": 0, "bounds_checks": 0, "copies": 0, "unsafe_ops": 0, "foreign_calls": 0, "indirect_calls": 0}, "entries": []}]}`
	if _, fault := analysis.ParseBaseline([]byte(two)); !strings.Contains(fault, "roots is not sorted by name") {
		t.Errorf("roots out of order: %q", fault)
	}
	if _, fault := analysis.ParseBaseline([]byte(strings.Replace(two, `"name": "b"`, `"name": "a"`, 1))); !strings.Contains(fault, `roots holds "a" twice`) {
		t.Errorf("a root twice: %q", fault)
	}
	// of two kinds, the earlier in R6's list, wherever each stands: a
	// missing key near the start and a repeated one near the end
	both := strings.Replace(change(`"opt": "release",`, ``), `"text": "xs[idx[i]]"}`, `"text": "xs[idx[i]]", "text": "y"}`, 1)
	if _, fault := analysis.ParseBaseline([]byte(both)); !strings.Contains(fault, "twice") {
		t.Errorf("a missing key and a repeated key: %q, want the repeated key", fault)
	}
	// of two of one kind, the earlier in the file
	twoExtra := strings.Replace(change(`"label": "proven",`, `"label": "proven", "late": 1,`), `"gate_version": 1,`, `"gate_version": 1, "early": 1,`, 1)
	if _, fault := analysis.ParseBaseline([]byte(twoExtra)); !strings.Contains(fault, `"early"`) {
		t.Errorf("two extra keys: %q, want the earlier", fault)
	}
	// an object missing two keys: the earlier in §3's order
	twoMissing := strings.Replace(change(`"name": "p.hot_checked",`, ``), `"label": "proven",`, ``, 1)
	if _, fault := analysis.ParseBaseline([]byte(twoMissing)); !strings.Contains(fault, `lacks the key "name"`) {
		t.Errorf("two missing keys: %q, want name", fault)
	}
}

func entry(class, fn, text string, at int) diag.ReachEntry {
	return diag.ReachEntry{Class: class, Loc: diag.Loc{File: "m.kern", Span: diag.Span{Start: at, End: at + len(text)}}, Function: fn, Text: text}
}

// TestCompareRoot is R5's pairing.
func TestCompareRoot(t *testing.T) {
	base := analysis.BaselineRootOf("m.hot", []diag.ReachEntry{
		entry(diag.ClassAllocations, "m.hot", "v.push(x)", 10),
		entry(diag.ClassAllocations, "m.hot", "v.push(x)", 30),
		entry(diag.ClassBoundsChecks, "m.help", "xs[i]", 50),
	})
	// the same, moved in the file: nothing
	same := []diag.ReachEntry{
		entry(diag.ClassAllocations, "m.hot", "v.push(x)", 110),
		entry(diag.ClassAllocations, "m.hot", "v.push(x)", 130),
		entry(diag.ClassBoundsChecks, "m.help", "xs[i]", 150),
	}
	if rs := analysis.CompareRoot(base, same); len(rs) != 0 {
		t.Errorf("unchanged entries: %+v", rs)
	}
	// fewer: nothing
	if rs := analysis.CompareRoot(base, same[:1]); len(rs) != 0 {
		t.Errorf("fewer entries: %+v", rs)
	}
	// a third equal one: the last of the three is the new one
	third := append(append([]diag.ReachEntry{}, same[:2]...), entry(diag.ClassAllocations, "m.hot", "v.push(x)", 140), same[2])
	rs := analysis.CompareRoot(base, third)
	if len(rs) != 1 || rs[0].Class != diag.ClassAllocations || rs[0].Count != 3 || rs[0].Baseline != 2 || len(rs[0].New) != 1 || rs[0].New[0].Loc.Span.Start != 140 {
		t.Errorf("a third equal entry: %+v", rs)
	}
	// one moved to another function and one added with its text: both
	// are listed, the count rose by one
	moved := []diag.ReachEntry{
		entry(diag.ClassAllocations, "m.hot", "v.push(x)", 110),
		entry(diag.ClassAllocations, "m.other", "v.push(x)", 200),
		entry(diag.ClassAllocations, "m.other", "v.push(x)", 220),
		entry(diag.ClassBoundsChecks, "m.help", "xs[i]", 150),
	}
	rs = analysis.CompareRoot(base, moved)
	if len(rs) != 1 || rs[0].Count != 3 || len(rs[0].New) != 2 || rs[0].New[0].Function != "m.other" {
		t.Errorf("a moved and an added entry: %+v", rs)
	}
	// two classes rise: in the classes' order; and the label
	more := append(append([]diag.ReachEntry{}, same...), entry(diag.ClassForeignCalls, "m.hot", "malloc(n)", 300), entry(diag.ClassCopies, "m.hot", "p", 310))
	rs = analysis.CompareRoot(base, more)
	if len(rs) != 2 || rs[0].Class != diag.ClassCopies || rs[1].Class != diag.ClassForeignCalls || rs[1].Was != diag.LabelProven || rs[1].Now != diag.LabelAssumedUnsafe {
		t.Errorf("two classes: %+v", rs)
	}
}
