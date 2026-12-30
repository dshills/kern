package diag

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
)

// SchemaVersion is the machine-API schema version this compiler speaks (spec §16).
const SchemaVersion = "0.6"

// Accepted lists the request schema versions the compiler answers: the
// newest (SchemaVersion), which adds the show-reach command and the
// request's roots (specs/cost-gate) and changes no other shape; 0.5,
// whose show-bounds-checks entries carry reason and hint
// (specs/unproven-reasons); 0.4, answered without them, whose
// show-effects entries carry trap_kinds (specs/effect-trap-kinds); 0.3,
// answered also without trap_kinds; and 0.2, answered also without the
// diagnostics' messages (specs/diag-message/SPEC.md F4).
var Accepted = []string{"0.2", "0.3", "0.4", "0.5", SchemaVersion}

// Before04 and Before05 report whether a wire version is older than the
// one that added a show-effects entry's trap_kinds, and a
// show-bounds-checks entry's reason and hint. They name the versions, so
// that a newer version does not change what an older one is answered.
func Before04(version string) bool { return version == "0.2" || version == "0.3" }

// Before05 is Before04 for schema_version 0.5.
func Before05(version string) bool { return Before04(version) || version == "0.4" }

// Before06 reports whether a wire version is older than the one that
// added the show-reach command.
func Before06(version string) bool { return Before05(version) || version == "0.5" }

// Supported reports whether a request's schema_version is answered.
func Supported(v string) bool {
	for _, a := range Accepted {
		if a == v {
			return true
		}
	}
	return false
}

// Span is a half-open byte range [Start, End) within a file.
type Span struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Related is a labelled secondary location in the same file as the diagnostic.
type Related struct {
	Label string `json:"label"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

// Diagnostic is one §16 diagnostic. Message is the compiler's sentence
// for it, the text the human rendering prints; it is on the wire from
// schema_version 0.3 and left out of a 0.2 response (WriteAt).
type Diagnostic struct {
	Code     Code            `json:"code"`
	Severity string          `json:"severity"`
	Rule     string          `json:"rule"`
	File     string          `json:"file"`
	Span     Span            `json:"span"`
	Related  []Related       `json:"related"`
	Fix      *StructuredEdit `json:"fix"`
	OpIndex  *int            `json:"op_index"`
	Message  string          `json:"message,omitempty"`
}

// Replace is a replace_span fix operation on file.
func Replace(file string, span Span, text string) StructuredEditOp {
	return StructuredEditOp{Op: OpReplaceSpan, File: file, Span: &span, Text: text}
}

// InsertAt is an insert fix operation at byte offset at of file.
func InsertAt(file string, at int, text string) StructuredEditOp {
	return StructuredEditOp{Op: OpInsert, File: file, At: &at, Text: text}
}

// Response is the §7 machine-API response envelope.
type Response struct {
	SchemaVersion string       `json:"schema_version"`
	OK            bool         `json:"ok"`
	Result        any          `json:"result"`
	Diagnostics   []Diagnostic `json:"diagnostics"`
}

// New builds a diagnostic for a registered code. It panics on an unregistered
// code, which is a programming error caught by tests.
func New(code Code, file string, span Span, format string, args ...any) Diagnostic {
	info, ok := Registry[code]
	if !ok {
		panic(fmt.Sprintf("diag: unregistered code %q", code))
	}
	return Diagnostic{
		Code:     code,
		Severity: "error",
		Rule:     info.Rule,
		File:     file,
		Span:     span,
		Related:  []Related{},
		Message:  fmt.Sprintf(format, args...),
	}
}

// Sort orders diagnostics by file, start offset and code. Break ties by
// message when several bindings fail at one join in map iteration order.
func Sort(ds []Diagnostic) {
	sort.SliceStable(ds, func(i, j int) bool {
		a, b := ds[i], ds[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Span.Start != b.Span.Start {
			return a.Span.Start < b.Span.Start
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		return a.Message < b.Message
	})
}

// Write encodes a response as one JSON document followed by a newline, at
// the newest schema version.
func Write(w io.Writer, r Response) error { return WriteAt(w, SchemaVersion, r) }

// WriteAt encodes a response at a wire version: the response says that
// version, at 0.2 its diagnostics carry no message, below 0.4 a
// show-effects result carries no trap_kinds, and below 0.5 a
// show-bounds-checks result carries no reason or hint, so that a consumer
// sees exactly its version's shape. The caller's response, its diagnostics
// and its result are left as they are: what changes is copied.
func WriteAt(w io.Writer, version string, r Response) error {
	r.SchemaVersion = version
	if Before04(version) {
		r.Result = effectsBefore04(r.Result)
	}
	if Before05(version) {
		r.Result = boundsBefore05(r.Result)
	}
	ds := make([]Diagnostic, len(r.Diagnostics))
	copy(ds, r.Diagnostics)
	for i := range ds {
		if ds[i].Related == nil {
			ds[i].Related = []Related{}
		}
		if version == "0.2" {
			ds[i].Message = ""
		}
	}
	r.Diagnostics = ds
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}

// Render returns a human-readable one-line form used by `kern check --human`.
func Render(d Diagnostic) string {
	return fmt.Sprintf("%s:%d-%d: %s [%s rule %s]: %s", d.File, d.Span.Start, d.Span.End, d.Severity, d.Code, d.Rule, d.Message)
}

// functionEffects03 and showEffects03 are the show-effects shape before
// schema_version 0.4: FunctionEffects without trap_kinds.
type functionEffects03 struct {
	Name      string `json:"name"`
	Allocates bool   `json:"allocates"`
	Traps     bool   `json:"traps"`
	Spawns    bool   `json:"spawns"`
	Unsafe    bool   `json:"unsafe"`
	Label     Label  `json:"label"`
}

type showEffects03 struct {
	Target    string              `json:"target"`
	Functions []functionEffects03 `json:"functions"`
}

// effectsBefore04 returns a show-effects result in the 0.2/0.3 shape, and
// any other result unchanged.
func effectsBefore04(result any) any {
	var r ShowEffectsResult
	switch x := result.(type) {
	case ShowEffectsResult:
		r = x
	case *ShowEffectsResult:
		if x == nil {
			return result
		}
		r = *x
	default:
		return result
	}
	out := showEffects03{Target: r.Target, Functions: make([]functionEffects03, len(r.Functions))}
	for i, f := range r.Functions {
		out.Functions[i] = functionEffects03{Name: f.Name, Allocates: f.Allocates, Traps: f.Traps, Spawns: f.Spawns, Unsafe: f.Unsafe, Label: f.Label}
	}
	return out
}

// boundsCheck04 and showBoundsChecks04 are the show-bounds-checks shape
// before schema_version 0.5: BoundsCheck without reason and hint.
type boundsCheck04 struct {
	Loc      Loc     `json:"loc"`
	Kind     string  `json:"kind"`
	Label    Label   `json:"label"`
	ProvenBy *string `json:"proven_by"`
}

type showBoundsChecks04 struct {
	Checks []boundsCheck04 `json:"checks"`
}

// boundsBefore05 returns a show-bounds-checks result in the 0.2 to 0.4
// shape, and any other result unchanged.
func boundsBefore05(result any) any {
	var r ShowBoundsChecksResult
	switch x := result.(type) {
	case ShowBoundsChecksResult:
		r = x
	case *ShowBoundsChecksResult:
		if x == nil {
			return result
		}
		r = *x
	default:
		return result
	}
	out := showBoundsChecks04{Checks: make([]boundsCheck04, len(r.Checks))}
	for i, c := range r.Checks {
		out.Checks[i] = boundsCheck04{Loc: c.Loc, Kind: c.Kind, Label: c.Label, ProvenBy: c.ProvenBy}
	}
	return out
}
