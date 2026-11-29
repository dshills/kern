package analysis

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/dshills/kern/compiler/diag"
)

// Baseline is the cost gate's record (specs/cost-gate/SPEC.md §3): the
// level the counts were taken at and, for each root, its entries, from
// which its counts and label follow.
type Baseline struct {
	Opt   string
	Roots []BaselineRoot
}

// BaselineRoot is one root of a baseline.
type BaselineRoot struct {
	Name    string
	Label   diag.Label
	Counts  diag.ReachCounts
	Entries []BaselineEntry
}

// BaselineEntry is one entry of a root as a baseline holds it: with the
// declaration it lies in and its text, and no offset, so that an edit
// elsewhere in the file leaves the baseline as it is.
type BaselineEntry struct {
	Class    string
	Function string
	Text     string
}

// classRank is a class's place in §2.4's table.
func classRank(class string) int {
	for i, c := range diag.ReachClasses {
		if c == class {
			return i
		}
	}
	return len(diag.ReachClasses)
}

// baselineLess orders entries as a baseline holds them: by class, then
// function, then text, the last two by byte value.
func baselineLess(a, b BaselineEntry) bool {
	if a.Class != b.Class {
		return classRank(a.Class) < classRank(b.Class)
	}
	if a.Function != b.Function {
		return a.Function < b.Function
	}
	return a.Text < b.Text
}

// BaselineRootOf is the baseline's record of a root with the given
// entries.
func BaselineRootOf(name string, entries []diag.ReachEntry) BaselineRoot {
	r := BaselineRoot{Name: name, Counts: ReachCounts(entries), Entries: []BaselineEntry{}}
	r.Label = ReachLabel(r.Counts)
	for _, e := range entries {
		r.Entries = append(r.Entries, BaselineEntry{Class: e.Class, Function: e.Function, Text: e.Text})
	}
	sort.SliceStable(r.Entries, func(i, j int) bool { return baselineLess(r.Entries[i], r.Entries[j]) })
	return r
}

// jsonString encodes a string as JSON, without escaping HTML.
func jsonString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return strings.TrimSuffix(b.String(), "\n")
}

// Marshal writes a baseline in §3's bytes: two-space indentation, the
// keys in §3's order, a root's counts on one line, one entry a line and a
// final newline. Roots are written sorted by name.
func (b *Baseline) Marshal() []byte {
	roots := append([]BaselineRoot(nil), b.Roots...)
	sort.SliceStable(roots, func(i, j int) bool { return roots[i].Name < roots[j].Name })
	var sb strings.Builder
	sb.WriteString("{\n  \"gate_version\": 1,\n  \"opt\": " + jsonString(b.Opt) + ",\n  \"roots\": [")
	for i, r := range roots {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString("\n    {\n      \"name\": " + jsonString(r.Name) + ",\n      \"label\": " + jsonString(string(r.Label)) + ",\n      \"counts\": {")
		for j, c := range diag.ReachClasses {
			if j > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(jsonString(c) + ": " + strconv.Itoa(r.Counts.Count(c)))
		}
		sb.WriteString("},\n      \"entries\": [")
		for j, e := range r.Entries {
			if j > 0 {
				sb.WriteString(",")
			}
			sb.WriteString("\n        {\"class\": " + jsonString(e.Class) + ", \"function\": " + jsonString(e.Function) + ", \"text\": " + jsonString(e.Text) + "}")
		}
		if len(r.Entries) > 0 {
			sb.WriteString("\n      ")
		}
		sb.WriteString("]\n    }")
	}
	if len(roots) > 0 {
		sb.WriteString("\n  ")
	}
	sb.WriteString("]\n}\n")
	return []byte(sb.String())
}

// jnode is a JSON value read with every object's keys in the order
// written, a repeated key included.
type jnode struct {
	kind  byte // 'o' object, 'a' array, 's' string, 'n' number, 'b' bool, 'z' null
	keys  []string
	vals  []*jnode
	elems []*jnode
	str   string
	num   json.Number
}

func (n *jnode) get(key string) *jnode {
	for i, k := range n.keys {
		if k == key {
			return n.vals[i]
		}
	}
	return nil
}

func readJSON(dec *json.Decoder) (*jnode, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			n := &jnode{kind: 'o'}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, ok := kt.(string)
				if !ok {
					return nil, fmt.Errorf("an object's key is not a string")
				}
				v, err := readJSON(dec)
				if err != nil {
					return nil, err
				}
				n.keys = append(n.keys, k)
				n.vals = append(n.vals, v)
			}
			_, err := dec.Token()
			return n, err
		case '[':
			n := &jnode{kind: 'a'}
			for dec.More() {
				v, err := readJSON(dec)
				if err != nil {
					return nil, err
				}
				n.elems = append(n.elems, v)
			}
			_, err := dec.Token()
			return n, err
		}
		return nil, fmt.Errorf("unexpected %v", t)
	case string:
		return &jnode{kind: 's', str: t}, nil
	case json.Number:
		return &jnode{kind: 'n', num: t}, nil
	case bool:
		return &jnode{kind: 'b'}, nil
	case nil:
		return &jnode{kind: 'z'}, nil
	}
	return nil, fmt.Errorf("unexpected token")
}

// The keys of §3's objects, in §3's order.
var (
	baselineTopKeys   = []string{"gate_version", "opt", "roots"}
	baselineRootKeys  = []string{"name", "label", "counts", "entries"}
	baselineEntryKeys = []string{"class", "function", "text"}
)

// bobject is one object of a baseline with where it stands and the keys
// §3 gives it.
type bobject struct {
	n    *jnode
	path string
	keys []string
}

// baselineObjects lists the objects §3 describes that the document
// holds, in the order they stand, each before what it contains.
func baselineObjects(top *jnode) []bobject {
	out := []bobject{{top, "the file", baselineTopKeys}}
	roots := top.get("roots")
	if roots == nil || roots.kind != 'a' {
		return out
	}
	for i, r := range roots.elems {
		if r.kind != 'o' {
			continue
		}
		rp := fmt.Sprintf("roots[%d]", i)
		out = append(out, bobject{r, rp, baselineRootKeys})
		// counts and entries in the order the root wrote them
		for k, key := range r.keys {
			v := r.vals[k]
			switch {
			case key == "counts" && v.kind == 'o':
				out = append(out, bobject{v, rp + ".counts", diag.ReachClasses})
			case key == "entries" && v.kind == 'a':
				for j, e := range v.elems {
					if e.kind == 'o' {
						out = append(out, bobject{e, fmt.Sprintf("%s.entries[%d]", rp, j), baselineEntryKeys})
					}
				}
			}
		}
	}
	return out
}

// repeatedKey finds the first object, of any kind and anywhere, that
// holds a key twice.
func repeatedKey(n *jnode, path string) string {
	switch n.kind {
	case 'o':
		seen := map[string]bool{}
		for _, k := range n.keys {
			if seen[k] {
				return fmt.Sprintf("%s holds the key %q twice", path, k)
			}
			seen[k] = true
		}
		for i, v := range n.vals {
			p := n.keys[i]
			if path != "the file" {
				p = path + "." + n.keys[i]
			}
			if f := repeatedKey(v, p); f != "" {
				return f
			}
		}
	case 'a':
		for i, v := range n.elems {
			if f := repeatedKey(v, fmt.Sprintf("%s[%d]", path, i)); f != "" {
				return f
			}
		}
	}
	return ""
}

// isCount reports whether a JSON number is a non-negative integer that
// fits an int.
func isCount(n json.Number) (int, bool) {
	v, err := strconv.Atoi(n.String())
	return v, err == nil && v >= 0
}

// ParseBaseline reads a baseline. The second result is empty, or names
// the one fault R6 reports: the first kind of R6's list that the file
// has, and of that kind the first met when the objects are visited in the
// order they stand, each before what it contains, an object's required
// keys being looked for in §3's order.
func ParseBaseline(data []byte) (*Baseline, string) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	top, err := readJSON(dec)
	if err != nil {
		return nil, "it is not one JSON object: " + err.Error()
	}
	if top.kind != 'o' {
		return nil, "it is not one JSON object"
	}
	if _, err := dec.Token(); err != io.EOF {
		if err != nil {
			return nil, "it is not one JSON object: " + err.Error()
		}
		return nil, "it is not one JSON object: something follows the object"
	}
	// a key twice
	if f := repeatedKey(top, "the file"); f != "" {
		return nil, f
	}
	objs := baselineObjects(top)
	// a key missing
	for _, o := range objs {
		for _, k := range o.keys {
			if o.n.get(k) == nil {
				return nil, fmt.Sprintf("%s lacks the key %q", o.path, k)
			}
		}
	}
	// a key that is not §3's
	for _, o := range objs {
		for _, k := range o.n.keys {
			known := false
			for _, want := range o.keys {
				known = known || k == want
			}
			if !known {
				return nil, fmt.Sprintf("%s holds the key %q, which a baseline does not have", o.path, k)
			}
		}
	}
	// a value of the wrong JSON type
	wrong := func(path, key, want string) string {
		return fmt.Sprintf("%s: %q is not %s", path, key, want)
	}
	for _, o := range objs {
		switch {
		case o.path == "the file":
			if v := o.n.get("gate_version"); v.kind != 'n' {
				return nil, wrong(o.path, "gate_version", "a number")
			}
			if v := o.n.get("opt"); v.kind != 's' {
				return nil, wrong(o.path, "opt", "a string")
			}
			roots := o.n.get("roots")
			if roots.kind != 'a' {
				return nil, wrong(o.path, "roots", "an array")
			}
			for i, r := range roots.elems {
				if r.kind != 'o' {
					return nil, fmt.Sprintf("roots[%d] is not an object", i)
				}
			}
		case strings.HasSuffix(o.path, ".counts"):
			for _, c := range diag.ReachClasses {
				v := o.n.get(c)
				if v.kind != 'n' {
					return nil, wrong(o.path, c, "a number")
				}
				if _, ok := isCount(v.num); !ok {
					return nil, wrong(o.path, c, "a count")
				}
			}
		case strings.Contains(o.path, ".entries["):
			for _, k := range baselineEntryKeys {
				if o.n.get(k).kind != 's' {
					return nil, wrong(o.path, k, "a string")
				}
			}
		default: // a root
			if o.n.get("name").kind != 's' {
				return nil, wrong(o.path, "name", "a string")
			}
			if o.n.get("label").kind != 's' {
				return nil, wrong(o.path, "label", "a string")
			}
			if o.n.get("counts").kind != 'o' {
				return nil, wrong(o.path, "counts", "an object")
			}
			entries := o.n.get("entries")
			if entries.kind != 'a' {
				return nil, wrong(o.path, "entries", "an array")
			}
			for j, e := range entries.elems {
				if e.kind != 'o' {
					return nil, fmt.Sprintf("%s.entries[%d] is not an object", o.path, j)
				}
			}
		}
	}
	// the structure is §3's from here on
	if v := top.get("gate_version").num.String(); v != "1" {
		return nil, fmt.Sprintf("gate_version is %s, and this compiler reads 1", v)
	}
	b := &Baseline{Opt: top.get("opt").str}
	if b.Opt != "debug" && b.Opt != "release" {
		return nil, fmt.Sprintf("opt is %q, not \"debug\" or \"release\"", b.Opt)
	}
	for i, rn := range top.get("roots").elems {
		r := BaselineRoot{Name: rn.get("name").str, Label: diag.Label(rn.get("label").str), Entries: []BaselineEntry{}}
		for _, c := range diag.ReachClasses {
			n, _ := isCount(rn.get("counts").get(c).num)
			r.Counts.Set(c, n)
		}
		for j, en := range rn.get("entries").elems {
			e := BaselineEntry{Class: en.get("class").str, Function: en.get("function").str, Text: en.get("text").str}
			if classRank(e.Class) == len(diag.ReachClasses) {
				return nil, fmt.Sprintf("roots[%d].entries[%d]: %q is not a class", i, j, e.Class)
			}
			r.Entries = append(r.Entries, e)
		}
		b.Roots = append(b.Roots, r)
	}
	for i := 1; i < len(b.Roots); i++ {
		switch {
		case b.Roots[i-1].Name == b.Roots[i].Name:
			return nil, fmt.Sprintf("roots holds %q twice", b.Roots[i].Name)
		case b.Roots[i-1].Name > b.Roots[i].Name:
			return nil, fmt.Sprintf("roots is not sorted by name: %q comes after %q", b.Roots[i].Name, b.Roots[i-1].Name)
		}
	}
	for i, r := range b.Roots {
		for j := 1; j < len(r.Entries); j++ {
			if baselineLess(r.Entries[j], r.Entries[j-1]) {
				return nil, fmt.Sprintf("roots[%d].entries is not sorted by class, function and text: entry %d comes after entry %d", i, j, j-1)
			}
		}
	}
	for i, r := range b.Roots {
		var counts diag.ReachCounts
		for _, e := range r.Entries {
			counts.Add(e.Class)
		}
		if counts != r.Counts {
			return nil, fmt.Sprintf("roots[%d]: counts disagree with entries", i)
		}
		if r.Label != ReachLabel(counts) {
			return nil, fmt.Sprintf("roots[%d]: label is %q, and its entries make it %q", i, r.Label, ReachLabel(counts))
		}
	}
	return b, ""
}

// Regression is one class of one root whose count is above its
// baseline's, with the entries that are new (R5).
type Regression struct {
	Root            string
	Class           string
	Count, Baseline int
	New             []diag.ReachEntry
	// Was and Now are the root's labels in the baseline and now
	Was, Now diag.Label
}

// CompareRoot compares a root's current entries, in R1's order, with its
// baseline: one Regression for each class whose count rose, in the
// classes' order. The new entries of a class are found by pairing: each
// current entry takes one baseline entry of its class, function and text
// that no earlier one took, and those left without are the new ones.
func CompareRoot(base BaselineRoot, cur []diag.ReachEntry) []Regression {
	left := map[BaselineEntry]int{}
	for _, e := range base.Entries {
		left[e]++
	}
	fresh := map[string][]diag.ReachEntry{}
	for _, e := range cur {
		key := BaselineEntry{Class: e.Class, Function: e.Function, Text: e.Text}
		if left[key] > 0 {
			left[key]--
			continue
		}
		fresh[e.Class] = append(fresh[e.Class], e)
	}
	counts := ReachCounts(cur)
	var out []Regression
	for _, c := range diag.ReachClasses {
		if counts.Count(c) > base.Counts.Count(c) {
			out = append(out, Regression{Root: base.Name, Class: c, Count: counts.Count(c), Baseline: base.Counts.Count(c), New: fresh[c], Was: base.Label, Now: ReachLabel(counts)})
		}
	}
	return out
}

// gateNoun is a class's entries in a message, one and several, and the
// label of a new one as a related location.
var gateNouns = map[string][3]string{
	diag.ClassAllocations:   {"allocation site", "allocation sites", "new allocation site"},
	diag.ClassBoundsChecks:  {"runtime-checked bounds check", "runtime-checked bounds checks", "new runtime-checked bounds check"},
	diag.ClassCopies:        {"copy", "copies", "new copy"},
	diag.ClassUnsafeOps:     {"unsafe operation", "unsafe operations", "new unsafe operation"},
	diag.ClassForeignCalls:  {"foreign call", "foreign calls", "new foreign call"},
	diag.ClassIndirectCalls: {"call through a function value", "calls through a function value", "new call through a function value"},
}

// gateListed is how many new entries a GATE_REGRESSION message lists
// before "and N more".
const gateListed = 10

// Diagnostic is the GATE_REGRESSION of a regression (R5): located at the
// first new entry, with the other new entries of that file as related
// locations (a related location names no file) and all of them, up to
// ten, in the message. text supplies the source of each file, for a
// line and a column.
func (r Regression) Diagnostic(text map[string][]byte) diag.Diagnostic {
	nouns := gateNouns[r.Class]
	noun := nouns[1]
	if r.Count == 1 {
		noun = nouns[0]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "root `%s` has %d %s, baseline %d: ", r.Root, r.Count, noun, r.Baseline)
	for i, e := range r.New {
		if i == gateListed {
			fmt.Fprintf(&b, ", and %d more", len(r.New)-gateListed)
			break
		}
		if i > 0 {
			b.WriteString(", ")
		}
		line, col := lineCol(text[e.Loc.File], e.Loc.Span.Start)
		fmt.Fprintf(&b, "%s %d:%d `%s`", e.Function, line, col, e.Text)
	}
	if r.Was == diag.LabelProven && r.Now != diag.LabelProven {
		fmt.Fprintf(&b, "; its counts were proven and are now %s", r.Now)
	}
	var file string
	var span diag.Span
	if len(r.New) > 0 {
		file, span = r.New[0].Loc.File, r.New[0].Loc.Span
	}
	d := diag.New("GATE_REGRESSION", file, span, "%s", b.String())
	for i, e := range r.New {
		if i > 0 && e.Loc.File == file {
			d.Related = append(d.Related, diag.Related{Label: nouns[2], Start: e.Loc.Span.Start, End: e.Loc.Span.End})
		}
	}
	return d
}
