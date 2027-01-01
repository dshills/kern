// Package check implements kern's ownership, initialization and access checker
// (spec §5, rules 5.1–5.5) over the resolved program.
package check

import (
	"math"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/resolve"
)

// initState is the ownership state of an owned variable at a program point.
type initState int

const (
	stUninit  initState = iota // declared, not initialized (or out storage not yet set)
	stInit                     // owned, initialized
	stMoved                    // moved out; no owner
	stPartial                  // out storage with some fields initialized
)

// varState is the flow state of one owned variable.
type varState struct {
	st      initState
	fields  map[string]bool // initialized fields while stPartial (out storage)
	movedAt ast.Pos
	outputs *outputPaths // possible output cleanup at a join, immutable
	invalid bool         // a failed operation already diagnosed this binding on this path
}

// flow tracks both owned variables and workers that may still be running
// on a path to this program point.
type flow struct {
	vars    map[*resolve.Symbol]*varState
	workers []workerLoan
	handles handleFlow // results an open scope may have to destroy
	dead    bool       // unreachable (after return/break/continue)
}

func newFlow() *flow { return &flow{vars: map[*resolve.Symbol]*varState{}} }

func (f *flow) clone() *flow {
	n := &flow{vars: make(map[*resolve.Symbol]*varState, len(f.vars)), dead: f.dead}
	n.workers = append(n.workers, f.workers...)
	n.handles = f.handles.clone()
	for k, v := range f.vars {
		vs := *v
		if v.fields != nil {
			vs.fields = map[string]bool{}
			for fk, fv := range v.fields {
				vs.fields[fk] = fv
			}
		}
		n.vars[k] = &vs
	}
	return n
}

func (f *flow) get(s *resolve.Symbol) *varState {
	if v, ok := f.vars[s]; ok {
		return v
	}
	v := &varState{st: stInit}
	f.vars[s] = v
	return v
}

// pathElemKind classifies a place path element.
type pathElemKind int

const (
	peField pathElemKind = iota
	peIndex
	peSlice
)

// pathElem is one step of a place path.
type pathElem struct {
	kind           pathElemKind
	name           string
	isConst        bool
	idx            int64 // constant index
	lo, hi         int64 // constant slice bounds; hi == -1 means open
	loOpen, hiOpen bool
}

// place is a root symbol plus a path. perm is the strongest access the place
// permits (edit for owned locals and edit bindings, view for view bindings).
type place struct {
	root *resolve.Symbol
	path []pathElem
	perm ast.Conv // ConvEdit or ConvView
}

// accKind is an access class (spec §5.4).
type accKind int

const (
	accView accKind = iota
	accEdit
	accConsume
	accInit
	accFreeze // an enclosing binding's underlying place: no access permitted
)

func (k accKind) String() string {
	switch k {
	case accView:
		return "view"
	case accEdit:
		return "edit"
	case accConsume:
		return "consume"
	case accInit:
		return "init"
	}
	return "binding"
}

// access is one live access interval within a statement (or an enclosing
// binding, with an unbounded interval).
type access struct {
	pl      place
	kind    accKind
	start   int
	end     int
	pos     ast.Pos
	release bool // carries a pending release function
	// workerView is the type a scoped worker views until it joins, or nil.
	workerView resolve.Type
	// guard is the lock whose guard this access is or derives from, or nil
	// (resolve.Escalates).
	guard resolve.Type
	// note, on the freeze of a match arm, is the related span the conflict
	// it causes is reported with (specs/match-bindings M7)
	note *diag.Related
	// cursor marks an access made by a desugared cursor-protocol call, and
	// cursorView the freeze of a cursor loop's view binding: a view cursor
	// access does not conflict with a view freeze, so loops over one place
	// nest as loops over one sequence do (specs/nested-cursor-loops)
	cursor, cursorView bool
	// sequenceView marks a read-only loop's implicit traversal and freeze.
	// Explicit reads in its body still conflict with the freeze.
	sequenceView bool
	// reserved marks a two-phase edit argument (Rule 5.4.3,
	// specs/two-phase-edit): its access is active only from tick active,
	// when every argument of call has been evaluated; arg is its index
	// there, a method's receiver being 0
	reserved bool
	active   int
	call     *ast.CallExpr
	arg      int
	// closure is the closure argument whose body makes this access to a
	// thread_local, or nil. Accesses of one closure never conflict here.
	closure *ast.ClosureExpr
	// callee is the function whose call makes this access to a
	// thread_local by name, or "" (call_globals.go)
	callee string
	// readOnly marks the freeze of a binding that is only a view
	readOnly bool
	// ended are the scopes that have joined when a drop makes this access
	// on the way out of them
	ended []*resolve.Symbol
}

const forever = math.MaxInt32

func overlaps(a, b *access) bool {
	if a.pl.root != b.pl.root {
		return false
	}
	if a.end < b.start || b.end < a.start {
		return false
	}
	return pathsOverlap(a.pl.path, b.pl.path)
}

// pathsOverlap implements the spec §5.4 overlap definition: prefix relation,
// with the constant-index and constant-slice disjointness exceptions.
func pathsOverlap(a, b []pathElem) bool {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		x, y := a[i], b[i]
		switch {
		case x.kind == peField && y.kind == peField:
			if x.name != y.name {
				return false
			}
		case x.kind == peIndex && y.kind == peIndex:
			if x.isConst && y.isConst && x.idx != y.idx {
				return false
			}
			if !x.isConst || !y.isConst {
				return true
			}
		case x.kind == peSlice || y.kind == peSlice:
			if rangesDisjoint(x, y) {
				return false
			}
			return true
		default:
			return true
		}
	}
	return true
}

// rangesDisjoint reports whether two constant index/slice elements denote
// provably disjoint ranges.
func rangesDisjoint(x, y pathElem) bool {
	lo1, hi1, ok1 := bounds(x)
	lo2, hi2, ok2 := bounds(y)
	if !ok1 || !ok2 {
		return false
	}
	return hi1 <= lo2 || hi2 <= lo1
}

func bounds(e pathElem) (int64, int64, bool) {
	switch e.kind {
	case peIndex:
		if !e.isConst {
			return 0, 0, false
		}
		return e.idx, e.idx + 1, true
	case peSlice:
		if e.loOpen || e.hiOpen || !e.isConst {
			return 0, 0, false
		}
		return e.lo, e.hi, true
	}
	return 0, 0, false
}

// twoPhaseExcused returns the reserved access of a conflicting pair when
// the other is a view that ended before the reserved access became active
// (Rule 5.4.3), and nil otherwise. A binding's freeze is not a view.
func twoPhaseExcused(a, b *access) *access {
	for _, p := range [2][2]*access{{a, b}, {b, a}} {
		r, o := p[0], p[1]
		if r.reserved && o.kind == accView && o.end < r.active {
			return r
		}
	}
	return nil
}

func workerSharesLock(worker, guarded *access) bool {
	return worker.workerView != nil && guarded.guard != nil && resolve.Contains(worker.workerView, guarded.guard)
}

func conflicts(a, b *access) bool {
	if !overlaps(a, b) {
		return false
	}
	if a.kind == accFreeze || b.kind == accFreeze {
		return true
	}
	// A worker that views the lock reaches the guarded value only through
	// the lock. Keep the local freeze, any exclusive worker borrow, and a
	// worker's view of something inside the lock.
	if workerSharesLock(a, b) || workerSharesLock(b, a) {
		return false
	}
	return a.kind != accView || b.kind != accView
}
