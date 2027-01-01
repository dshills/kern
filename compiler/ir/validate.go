package ir

import (
	"fmt"
	"maps"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/dshills/kern/compiler/resolve"
)

// Validate checks the five §7 invariants on every function of a module and
// returns one error per violation. It must pass after lowering and after
// every later pass.
func Validate(m *Module) []error {
	// a block's File, when set, names a file some function of the module
	// was lowered against: the backends and the reports never see a file
	// the program did not load (specs/cross-file-inlining/SPEC.md R4)
	declared := map[string]bool{}
	var todo []*Func
	for _, f := range m.Funcs {
		if f.File != "" {
			declared[f.File] = true
		}
		if f.Intrinsic || f.Extern != "" || f.Entry == nil {
			continue
		}
		todo = append(todo, f)
	}
	validateFunc := func(f *Func) []error {
		var ferrs []error
		for _, b := range f.Blocks {
			if b.File != "" && !declared[b.File] {
				ferrs = append(ferrs, fmt.Errorf("%s: block %s: file %q is not declared by any function of the module", f.Name, blockName(b), b.File))
			}
		}
		v := &validator{f: f}
		return append(ferrs, v.run()...)
	}
	if len(todo) < 16 || runtime.NumCPU() < 2 {
		var errs []error
		for _, f := range todo {
			errs = append(errs, validateFunc(f)...)
		}
		return errs
	}
	perFunc := make([][]error, len(todo))
	// Schedule largest functions first (LPT) with atomic work-stealing so
	// large CFGs never pile onto one worker or start late in the tail.
	order := make([]int, len(todo))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool {
		return len(todo[order[a]].Blocks) > len(todo[order[b]].Blocks)
	})
	workers := runtime.NumCPU()
	if workers > len(todo) {
		workers = len(todo)
	}
	var nextIdx atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				k := int(nextIdx.Add(1) - 1)
				if k >= len(order) {
					break
				}
				i := order[k]
				perFunc[i] = validateFunc(todo[i])
			}
		}()
	}
	wg.Wait()
	var errs []error
	for _, fe := range perFunc {
		errs = append(errs, fe...)
	}
	return errs
}

type ownState uint8

const (
	// owAbsent is a local the state says nothing about: one the function
	// does not list and no instruction on the way here has stored to or
	// moved from. It reads as uninitialized, and a join leaves it alone.
	owAbsent ownState = iota
	owUninit
	owOwned
	owMoved
)

// vstate is the abstract state at a program point.
type vstate struct {
	own    []ownState            // by the validator's index of the local
	open   map[*Value]openAccess // open accesses by value
	shared bool                  // open is shared with another block until the first write
	unsafe int
}

type openAccess struct {
	edit   bool
	root   *Local
	path   []PathElem
	param  bool   // an access parameter, open for the whole function
	parent *Value // the access this one was reborrowed from, if any
	// group is the call whose tuple of accesses this one is part of, or
	// nil: the accesses of one call are disjoint from each other (spec
	// §5.4, multi-access bindings), not from anything else
	group *Call
	// worker marks an access lent to a scoped worker until it joins.
	worker bool
	// guard is the lock type when this access is a lock's guard, or nil
	// (resolve.Escalates).
	guard resolve.Type
}

func (s *vstate) clone() *vstate {
	// Open accesses often survive many blocks unchanged. Their path
	// slices are immutable; copy the table only before a mutation.
	n := &vstate{own: append([]ownState(nil), s.own...), unsafe: s.unsafe}
	if len(s.open) != 0 {
		s.shared, n.shared = true, true
		n.open = s.open
	}
	return n
}

func (s *vstate) writableOpen() map[*Value]openAccess {
	if s.open == nil {
		s.open = make(map[*Value]openAccess)
	} else if s.shared {
		s.open = maps.Clone(s.open)
		s.shared = false
	}
	return s.open
}

type validator struct {
	f      *Func
	errs   []error
	consts map[*Value]*Const
	idx    map[*Local]int // a local's index in every state's own
	locals []*Local       // by index
}

// index is l's index in a state's own, assigned on first use to a local
// the function does not list.
func (v *validator) index(l *Local) int {
	i, ok := v.idx[l]
	if !ok {
		i = len(v.locals)
		v.idx[l] = i
		v.locals = append(v.locals, l)
	}
	return i
}

func (v *validator) own(st *vstate, l *Local) ownState {
	if i := v.index(l); i < len(st.own) && st.own[i] != owAbsent {
		return st.own[i]
	}
	return owUninit
}

func (v *validator) setOwn(st *vstate, l *Local, s ownState) {
	i := v.index(l)
	for len(st.own) <= i {
		st.own = append(st.own, owAbsent)
	}
	st.own[i] = s
}

func (v *validator) errorf(format string, args ...any) {
	v.errs = append(v.errs, fmt.Errorf("%s: %s", v.f.Name, fmt.Sprintf(format, args...)))
}

// Only literal reborrows and comparisons between index projections
// need a constant table. Build it on first use, including definitions
// in blocks the worklist has not visited yet.
func (v *validator) constant(x *Value) *Const {
	if v.consts == nil {
		v.consts = make(map[*Value]*Const)
		for _, b := range v.f.Blocks {
			for _, in := range b.Instrs {
				if c, ok := in.(*Const); ok {
					v.consts[c.Dst] = c
				}
			}
		}
	}
	return v.consts[x]
}

// An instruction has at most one place operand. A missing root used to
// reach code generation as a nil access when projecting a match payload.
func placeOperand(in Instr) *Place {
	switch i := in.(type) {
	case *Load:
		return &i.Place
	case *Store:
		return &i.Place
	case *Move:
		return &i.Src
	case *Drop:
		return &i.Place
	case *AccessBegin:
		return &i.Place
	case *Len:
		return &i.Place
	case *Tag:
		return &i.Place
	case *Init:
		return &i.Place
	}
	return nil
}

func (p *Place) validRoot() bool {
	if p.Local != nil {
		return p.Access == nil && p.Global == nil
	}
	return (p.Access != nil) != (p.Global != nil)
}

func (v *validator) run() []error {
	for _, b := range v.f.Blocks {
		if b.Term == nil {
			v.errorf("%s has no terminator", blockName(b))
		}
		// Check structure once, including blocks unreachable by dataflow.
		for j, in := range b.Instrs {
			if p := placeOperand(in); p != nil && !p.validRoot() {
				v.errorf("%s: instruction %d (%T) requires exactly one place root", blockName(b), j, in)
			}
		}
	}
	if len(v.errs) != 0 {
		return v.errs
	}
	v.idx = make(map[*Local]int, len(v.f.Locals))
	entry := &vstate{own: make([]ownState, 0, len(v.f.Locals))}
	for _, l := range v.f.Locals {
		v.setOwn(entry, l, owUninit)
	}
	for _, p := range v.f.Params {
		if p.Conv == 3 || p.Conv == 0 { // own / by-value
			v.setOwn(entry, p, owOwned)
		}
	}
	nb := v.f.Entry.ID + 1
	for _, b := range v.f.Blocks {
		if b.ID+1 > nb {
			nb = b.ID + 1
		}
		for _, succ := range successors(b) {
			if succ.ID+1 > nb {
				nb = succ.ID + 1
			}
		}
	}
	inState := make([]*vstate, nb)
	inState[v.f.Entry.ID] = entry
	// worklist over the CFG. A block is visited again only when its
	// incoming state changed, and a correct function's state changes at
	// most once per local (owned becomes moved; a temporary or a trivial
	// local may disagree between paths without an error) on top of each
	// predecessor's first contribution. The bound below is that count with
	// a margin; only a function with an access open on one path and closed
	// on another, already reported, can exceed it by flipping forever.
	preds := make([]int, nb)
	for _, b := range v.f.Blocks {
		for _, succ := range successors(b) {
			preds[succ.ID]++
		}
	}
	work := make([]*Block, 1, nb)
	work[0] = v.f.Entry
	inQueue := make([]bool, nb)
	inQueue[v.f.Entry.ID] = true
	// A block on a single-predecessor path from entry cannot be
	// revisited. Transfer its incoming state in place. Joins and
	// loops still need a snapshot for the next incoming edge.
	once := make([]bool, nb)
	once[v.f.Entry.ID] = preds[v.f.Entry.ID] == 0
	visited := make([]int, nb)
	limitBase := 8 + len(v.f.Locals) + len(v.f.Params)
	for head := 0; head < len(work); head++ {
		b := work[head]
		inQueue[b.ID] = false
		visited[b.ID]++
		if visited[b.ID] > limitBase+preds[b.ID] {
			v.errorf("%s: ownership state does not converge", blockName(b))
			continue
		}
		out := inState[b.ID]
		if !once[b.ID] {
			out = out.clone()
		}
		out = v.transfer(b, out)
		succs := successors(b)
		for si, succ := range succs {
			if cur := inState[succ.ID]; cur == nil {
				once[succ.ID] = once[b.ID] && preds[succ.ID] == 1
				if si == len(succs)-1 {
					inState[succ.ID] = out
				} else {
					inState[succ.ID] = out.clone()
				}
				if !inQueue[succ.ID] {
					inQueue[succ.ID] = true
					work = append(work, succ)
				}
			} else if changed := v.join(succ, cur, out); changed {
				if !inQueue[succ.ID] {
					inQueue[succ.ID] = true
					work = append(work, succ)
				}
			}
		}
	}
	return v.errs
}

func successors(b *Block) []*Block {
	switch t := b.Term.(type) {
	case *Br:
		return []*Block{t.Target}
	case *CondBr:
		return []*Block{t.Then, t.Else}
	case *Switch:
		out := []*Block{}
		for _, c := range t.Cases {
			out = append(out, c)
		}
		if t.Default != nil {
			out = append(out, t.Default)
		}
		return out
	}
	return nil
}

// join merges an incoming state into a block's recorded state, reporting
// disagreement (invariant 1: static moves) and returning whether it changed.
func (v *validator) join(b *Block, cur, in *vstate) bool {
	changed := false
	for i, st := range in.own {
		if i >= len(cur.own) {
			break
		}
		cs := cur.own[i]
		if st == owAbsent || cs == owAbsent || cs == st {
			continue
		}
		l := v.locals[i]
		// uninitialized and moved both carry no obligation; only owned
		// versus not-owned is a static-move disagreement (invariant 1)
		if st != owOwned && cs != owOwned {
			continue
		}
		if !l.Temp && !trivial(l.Type) {
			v.errorf("%s: local %s is %s on one path and %s on another", blockName(b), localName(l), stName(st), stName(cs))
		}
		cur.own[i] = owMoved
		changed = true
	}
	for val, oa := range in.open {
		if _, ok := cur.open[val]; !ok {
			v.errorf("%s: access %s is open on one path and closed on another", blockName(b), v.vname(val))
			cur.writableOpen()[val] = oa
			changed = true
		}
	}
	for val := range cur.open {
		if _, ok := in.open[val]; !ok {
			v.errorf("%s: access %s is closed on one path and open on another", blockName(b), v.vname(val))
			delete(cur.writableOpen(), val)
			changed = true
		}
	}
	if cur.unsafe != in.unsafe {
		v.errorf("%s: unsafe depth %d on one path and %d on another", blockName(b), cur.unsafe, in.unsafe)
		if in.unsafe > cur.unsafe {
			cur.unsafe = in.unsafe
			changed = true
		}
	}
	return changed
}

func stName(s ownState) string {
	switch s {
	case owOwned:
		return "owned"
	case owMoved:
		return "moved"
	}
	return "uninitialized"
}

func (v *validator) vname(x *Value) string { return v2(x) }

func v2(x *Value) string { return fmt.Sprintf("%%v%d", x.ID) }

// rootOf resolves a place to its root local and full path through access
// values.
func (v *validator) rootOf(p Place, st *vstate) (*Local, []PathElem, bool) {
	if p.Local != nil {
		return p.Local, p.Path, true
	}
	if p.Global != nil {
		return nil, nil, false // a thread_local: Copy, always initialized, no ownership
	}
	oa, ok := st.open[p.Access]
	if !ok {
		return nil, nil, false
	}
	if oa.root == nil {
		return nil, nil, false // a runtime-provided projection (library object)
	}
	path := append(append([]PathElem{}, oa.path...), p.Path...)
	return oa.root, path, true
}

func (v *validator) transfer(b *Block, st *vstate) *vstate {
	for _, in := range b.Instrs {
		switch i := in.(type) {
		case *Store:
			if _, isAcc := i.Src.Type.(*resolve.Access); isAcc {
				v.errorf("%s: second-class value %s stored into a place", blockName(b), v2(i.Src))
			}
			if ft, isFn := i.Src.Type.(*resolve.Func); isFn && ft.Closure {
				v.errorf("%s: closure %s stored into a place", blockName(b), v2(i.Src))
			}
			if i.Place.Local != nil && len(i.Place.Path) == 0 {
				if v.own(st, i.Place.Local) == owOwned && !trivial(i.Place.Local.Type) {
					v.errorf("%s: store over owned local %s without a drop", blockName(b), localName(i.Place.Local))
				}
				v.setOwn(st, i.Place.Local, owOwned)
			}
		case *MakeClosure:
			for _, c := range i.Captures {
				if _, ok := st.open[c]; !ok {
					v.errorf("%s: closure %s captures %s which is not an open access", blockName(b), i.Name, v2(c))
				}
			}
		case *Init:
			if i.Place.Local != nil && len(i.Place.Path) == 0 {
				v.setOwn(st, i.Place.Local, owOwned)
			}
		case *Move:
			if i.Src.Local != nil && len(i.Src.Path) == 0 {
				if v.own(st, i.Src.Local) != owOwned {
					v.errorf("%s: move of %s which is %s", blockName(b), localName(i.Src.Local), stName(v.own(st, i.Src.Local)))
				}
				v.setOwn(st, i.Src.Local, owMoved)
			}
			v.checkNoConflict(b, st, i.Src, true, nil)
		case *Drop:
			if i.Place.Local != nil && len(i.Place.Path) == 0 {
				if v.own(st, i.Place.Local) != owOwned && !i.Place.Local.Temp {
					v.errorf("%s: drop of %s which is %s", blockName(b), localName(i.Place.Local), stName(v.own(st, i.Place.Local)))
				}
				v.setOwn(st, i.Place.Local, owMoved)
			}
			v.checkNoConflict(b, st, i.Place, true, nil)
		case *AccessBegin:
			root, path, _ := v.rootOf(i.Place, st)
			isParam := i.Place.Local != nil && len(i.Place.Path) == 0 && (i.Place.Local.Conv == 1 || i.Place.Local.Conv == 2) && b == v.f.Entry
			oa := openAccess{edit: i.Edit, root: root, path: path, param: isParam}
			if i.Place.Access != nil {
				parent, ok := st.open[i.Place.Access]
				switch {
				case !ok && v.constant(i.Place.Access) != nil:
					// a literal sequence (a string constant) is a read-only
					// access that is always open and never ends
					if i.Edit {
						v.errorf("%s: edit reborrow through a literal %s", blockName(b), v2(i.Place.Access))
					}
				case !ok:
					v.errorf("%s: reborrow through %s which is not open", blockName(b), v2(i.Place.Access))
				case i.Edit && !parent.edit:
					v.errorf("%s: edit reborrow through read-only access %s", blockName(b), v2(i.Place.Access))
				}
				oa.parent = i.Place.Access
			}
			if !isParam {
				v.checkNoConflict(b, st, i.Place, i.Edit, nil)
			}
			st.writableOpen()[i.Dst] = oa
		case *AccessEnd:
			ended, ok := st.open[i.Access]
			if !ok {
				v.errorf("%s: access_end of %s which is not open", blockName(b), v2(i.Access))
			}
			// accesses derived from the ended one (a call's returned
			// projection whose receiver access was a temporary) stay
			// derived from its ancestors
			for val, oa := range st.open {
				if oa.parent == i.Access {
					oa.parent = ended.parent
					st.writableOpen()[val] = oa
				}
			}
			delete(st.writableOpen(), i.Access)
		case *Call:
			if i.Intrinsic == "scope.spawn" {
				for _, a := range i.Args {
					if oa, ok := st.open[a]; ok {
						oa.worker = true
						st.writableOpen()[a] = oa
					}
				}
			}
			multi := 0
			for _, d := range i.Dsts {
				if _, isAcc := d.Type.(*resolve.Access); isAcc {
					multi++
				}
			}
			for _, d := range i.Dsts {
				if _, isAcc := d.Type.(*resolve.Access); isAcc {
					// a returned projection: rooted at the single access
					// argument, and derived from it (a reborrow of the result
					// while that argument stays open, as with a lock guard
					// taken through a with-bound view, is exempt from the
					// conflict check as any other reborrow of a derived
					// access is)
					var root *Local
					var path []PathElem
					var parent *Value
					for _, a := range i.Args {
						if oa, ok := st.open[a]; ok {
							root, path, parent = oa.root, oa.path, a
							break
						}
					}
					oa := openAccess{edit: d.Type.(*resolve.Access).Edit, root: root, path: path, parent: parent}
					if multi > 1 {
						oa.group = i // disjoint from its siblings only
					} else if parent != nil && !st.open[parent].edit {
						if lock := accessed(parent); resolve.Escalates(lock, d.Type, i.Release != "") {
							oa.guard = lock
						}
					}
					st.writableOpen()[d] = oa
				}
			}
			if fn := v.calleeExtern(i); fn && st.unsafe == 0 {
				v.errorf("%s: extern call %s outside unsafe", blockName(b), i.Callee)
			}
		case *CheckOverflow:
			if i.Prov.Label == "" {
				v.errorf("%s: check_overflow without provenance", blockName(b))
			}
		case *CheckBounds:
			if i.Prov.Label == "" {
				v.errorf("%s: check_bounds without provenance", blockName(b))
			}
			if i.Prov.Label == "proven" && i.Prov.ProvenBy == "" {
				v.errorf("%s: proven check without proven_by", blockName(b))
			}
		case *CheckConv:
			if i.Prov.Label == "" {
				v.errorf("%s: check_conv without provenance", blockName(b))
			}
		case *UnsafeBegin:
			st.unsafe++
		case *UnsafeEnd:
			st.unsafe--
			if st.unsafe < 0 {
				v.errorf("%s: unsafe_end without unsafe_begin", blockName(b))
				st.unsafe = 0
			}
		case *MakeStruct:
			for _, f := range i.Fields {
				if _, isAcc := f.Type.(*resolve.Access); isAcc {
					v.errorf("%s: second-class value %s stored into a struct", blockName(b), v2(f))
				}
			}
		}
	}
	switch t := b.Term.(type) {
	case *Ret:
		for i, s := range st.own {
			if s != owOwned {
				continue
			}
			if l := v.locals[i]; !trivial(l.Type) && !l.Temp && l.Conv != 4 {
				v.errorf("%s: local %s is still owned at return", blockName(b), localName(l))
			}
		}
		returned := map[*Value]bool{}
		for i, val := range t.Vals {
			if _, isAcc := val.Type.(*resolve.Access); isAcc {
				if i >= len(v.f.Rets) {
					continue
				}
				if _, retAcc := v.f.Rets[i].(*resolve.Access); !retAcc {
					v.errorf("%s: second-class value %s returned from a value-returning function", blockName(b), v2(val))
				}
				if _, open := st.open[val]; !open {
					v.errorf("%s: returned access %s is not open", blockName(b), v2(val))
				}
				returned[val] = true
			}
		}
		for val, oa := range st.open {
			if oa.param || returned[val] {
				continue
			}
			v.errorf("%s: access %s is still open at return", blockName(b), v2(val))
		}
	}
	return st
}

// calleeExtern reports whether a call targets an extern function.
func (v *validator) calleeExtern(c *Call) bool {
	if c.Callee == "" {
		return false
	}
	// extern functions are named module.name and flagged on the Func; the
	// module is not available here, so the lowering marks extern calls by
	// an "extern " intrinsic prefix.
	return len(c.Intrinsic) > 7 && c.Intrinsic[:7] == "extern "
}

// checkNoConflict reports an open access that overlaps a new access or drop
// of place p (invariant 2), using the §5.4 overlap rule.
func (v *validator) checkNoConflict(b *Block, st *vstate, p Place, edit bool, skip *Value) {
	root, path, ok := v.rootOf(p, st)
	if !ok || root == nil {
		return
	}
	for val, oa := range st.open {
		if val == skip || oa.param || oa.root != root {
			continue
		}
		if !edit && !oa.edit {
			continue
		}
		if v.overlap(path, oa.path) {
			// a reborrow through an open access value is derived from that
			// value and its ancestors; only those are exempt
			if p.Access != nil && v.isAncestor(st, val, p.Access) {
				continue
			}
			// nor is an access of the same tuple as one of its ancestors
			if p.Access != nil && v.siblingOf(st, val, p.Access) {
				continue
			}
			// a worker that views the lock reaches the guarded value only
			// through the lock
			if p.Access != nil && oa.worker && !oa.edit && v.guardedFrom(st, val, p.Access) {
				continue
			}
			v.errorf("%s: access to %s conflicts with open access %s", blockName(b), PlaceString(p), v2(val))
		}
	}
}

// accessed is the type an access value reaches. An argument's access has
// its parameter's type, which need not spell the access.
func accessed(x *Value) resolve.Type {
	if a, ok := x.Type.(*resolve.Access); ok {
		return a.Elem
	}
	return x.Type
}

// guardedFrom reports whether a is, or derives from, a live guard of a
// lock that worker, a view lent to a scoped worker, contains.
func (v *validator) guardedFrom(st *vstate, worker, a *Value) bool {
	for x, n := a, 0; x != nil && n < 64; n++ {
		oa, ok := st.open[x]
		if !ok {
			return false
		}
		if oa.guard != nil && resolve.Contains(accessed(worker), oa.guard) {
			return true
		}
		x = oa.parent
	}
	return false
}

// siblingOf reports whether val and a descend from two different
// accesses of one call's tuple (each, or an access it was reborrowed
// from, is a member), which are disjoint.
func (v *validator) siblingOf(st *vstate, val, a *Value) bool {
	members := map[*Call]*Value{} // val's chain: the member it descends from, per tuple
	for x, n := val, 0; x != nil && n < 64; n++ {
		oa, ok := st.open[x]
		if !ok {
			break
		}
		if oa.group != nil {
			if _, seen := members[oa.group]; !seen {
				members[oa.group] = x
			}
		}
		x = oa.parent
	}
	if len(members) == 0 {
		return false
	}
	for x, n := a, 0; x != nil && n < 64; n++ {
		oa, ok := st.open[x]
		if !ok {
			return false
		}
		if m, ok := members[oa.group]; ok && oa.group != nil && m != x {
			return true
		}
		x = oa.parent
	}
	return false
}

func (v *validator) overlap(a, b []PathElem) bool {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		x, y := a[i], b[i]
		switch {
		case x.Kind == PathField && y.Kind == PathField:
			if x.Field != y.Field {
				return false
			}
		case x.Kind == PathVariant && y.Kind == PathVariant:
			if x.Tag != y.Tag || x.Field != y.Field {
				return false
			}
		case x.Kind == PathIndex && y.Kind == PathIndex:
			a, b := v.constant(x.Index), v.constant(y.Index)
			if a == nil || b == nil || a.Neg || b.Neg {
				return true
			}
			if a.Int != b.Int {
				return false
			}
			// Equal literal indices may still select distinct fields.
		case x.Kind == PathSlice || y.Kind == PathSlice:
			lo, hi, left := v.literalRange(x)
			start, end, right := v.literalRange(y)
			return !left || !right || (hi > start && end > lo)
		default:
			return true
		}
	}
	return true
}

// Rule 5.4.4 uses half-open ranges. Never infer disjointness from
// dynamic bounds or an index whose exclusive end would wrap.
func (v *validator) literalRange(p PathElem) (uint64, uint64, bool) {
	switch p.Kind {
	case PathIndex:
		if i := v.constant(p.Index); i != nil && !i.Neg && i.Int != ^uint64(0) {
			return i.Int, i.Int + 1, true
		}
	case PathSlice:
		lo, hi := v.constant(p.Lo), v.constant(p.Hi)
		if lo != nil && hi != nil && !lo.Neg && !hi.Neg && lo.Int <= hi.Int {
			return lo.Int, hi.Int, true
		}
	}
	return 0, 0, false
}

// isAncestor reports whether anc is from or an ancestor of from in the
// reborrow chain.
func (v *validator) isAncestor(st *vstate, anc, from *Value) bool {
	for cur := from; cur != nil; {
		if cur == anc {
			return true
		}
		oa, ok := st.open[cur]
		if !ok {
			return false
		}
		cur = oa.parent
	}
	return false
}

// trivial reports a type whose locals need no destruction: a Copy type,
// or a closure (second-class: its function and environment, neither
// owned by the local).
func trivial(t resolve.Type) bool {
	if ft, ok := t.(*resolve.Func); ok && ft.Closure {
		return true
	}
	return resolve.IsCopy(t)
}
