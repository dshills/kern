package testrun

import (
	"slices"

	"github.com/dshills/kern/compiler/diag"
)

// Regression stores inputs only. The current property, including its
// expectation and hooks, is the oracle on every run.
type Regression struct {
	Test      string     `json:"test"`
	Replay    string     `json:"replay"`
	Arguments []Argument `json:"arguments,omitempty"`
	File      string     `json:"-"`
}

type savedCase struct {
	file, replay string
	tape         []uint64
}

func replayString(tape []uint64) string {
	if len(tape) == 0 {
		return "-"
	}
	return FormatTape(tape)
}

// Validate the entire selection before running any test. The named values
// double as a signature guard against silently reinterpreting an old tape.
func (o Options) savedCases(tests []Test) (map[string][]savedCase, []diag.Diagnostic) {
	if o.Replay != "" || len(o.Regressions) == 0 {
		return nil, nil
	}
	byName := make(map[string]Test, len(tests))
	for _, t := range tests {
		byName[t.Name] = t
	}
	saved := make(map[string][]savedCase)
	var ds []diag.Diagnostic
	for _, r := range o.Regressions {
		if o.Filter != nil && !o.Filter.MatchString(r.Test) {
			continue
		}
		t, ok := byName[r.Test]
		if !ok && o.Partial {
			continue
		}
		tape, err := ParseTape(r.Replay)
		switch {
		case !ok || t.Prop == nil:
			ds = append(ds, diag.New("TEST_REGRESSION", r.File, diag.Span{}, "missing property %q, update or remove its saved case", r.Test))
		case err != nil || replayString(tape) != r.Replay:
			ds = append(ds, diag.New("TEST_REGRESSION", r.File, diag.Span{}, "invalid regression tape for %s", r.Test))
		case t.outsideRange(tape) != "":
			ds = append(ds, diag.New("TEST_REGRESSION", r.File, diag.Span{}, "saved input for %s is outside range.%s, update or remove this case", r.Test, t.outsideRange(tape)))
		case !slices.Equal(r.Arguments, t.describe(tape)):
			ds = append(ds, diag.New("TEST_REGRESSION", r.File, diag.Span{}, "saved arguments do not match %s and its replay tape, update or remove this case", r.Test))
		default:
			saved[t.Name] = append(saved[t.Name], savedCase{r.File, r.Replay, tape})
		}
	}
	return saved, ds
}
