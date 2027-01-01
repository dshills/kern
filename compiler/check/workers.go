package check

import (
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/resolve"
)

// Each argument site contributes at most one borrow to a join. Different
// branches can carry the same worker through different numbers of blocks.
type workerLoan struct {
	scope *resolve.Symbol
	acc   *access
	site  *ast.CallExpr // the spawn
}

func mergeWorkers(dst, src []workerLoan) []workerLoan {
	for _, w := range src {
		if !slices.ContainsFunc(dst, func(v workerLoan) bool {
			return v.scope == w.scope && v.acc.pos == w.acc.pos && v.acc.pl.root == w.acc.pl.root
		}) {
			dst = append(dst, w)
		}
	}
	return dst
}

func (f *fn) binding(sym *resolve.Symbol) *result {
	for ctx := f; ctx != nil; ctx = ctx.parent {
		if r := ctx.bindRoots[sym]; r != nil {
			return r
		}
	}
	return nil
}

// Follow projections to the with that owns the Scope. Ending a shorter
// alias never joins workers started through it.
func (f *fn) workerScope(root *resolve.Symbol) *resolve.Symbol {
	for root != nil {
		for ctx := f; ctx != nil; ctx = ctx.parent {
			if ctx.scopeFor(root) != nil {
				return root
			}
		}
		r := f.binding(root)
		if r == nil || !r.isAccess || r.release || r.pl.root == root {
			break
		}
		root = r.pl.root
	}
	return nil
}

// Within a with-block, split bindings are distinct roots. When the
// binding goes away the worker still borrows the underlying storage.
// Accesses are shared between forks, so never rewrite one in place.
func (w workerLoan) rebase(r *result) workerLoan {
	a := *w.acc
	a.pl.root = r.pl.root
	a.pl.path = slices.Concat(r.pl.path, a.pl.path)
	w.acc = &a
	return w
}

func (st *flow) endWith(sc *bindScope, r *result) {
	keep := st.workers[:0]
	for _, w := range st.workers {
		if w.scope == sc.scopeSym {
			continue
		}
		if r != nil && r.isAccess && r.pl.root != nil && slices.Contains(sc.bindings, w.acc.pl.root) {
			w = w.rebase(r)
		}
		keep = append(keep, w)
	}
	st.workers = keep
}

// Record only loans and results whose scope outlives this invocation. A return or
// error propagation can bypass the normal exit of several with-blocks.
func (f *fn) callbackExit(st *flow) {
	if f.parent == nil {
		return
	}
	outside := func(w workerLoan) workerLoan {
		for {
			r := f.bindRoots[w.acc.pl.root]
			if r == nil || !r.isAccess || r.pl.root == nil || r.pl.root == w.acc.pl.root {
				return w
			}
			w = w.rebase(r)
		}
	}
	for _, w := range st.workers {
		if f.scopeFor(w.scope) == nil {
			f.returned = mergeWorkers(f.returned, []workerLoan{outside(w)})
		}
	}
	for _, r := range st.handles.results {
		if f.scopeFor(r.scope) == nil {
			later := r.later
			r.later = nil
			for _, w := range later {
				r.follow([]workerLoan{outside(w)})
			}
			f.leftResults.add(r)
		}
	}
}

func (f *fn) hasWorkerScope() bool {
	for ctx := f; ctx != nil; ctx = ctx.parent {
		for _, sc := range ctx.scopes {
			if sc.scopeSym != nil {
				return true
			}
		}
	}
	return false
}

// A worker newly live at the next iteration can overlap any use in the
// loop, including an earlier occurrence of the spawn itself. Check the
// recorded accesses instead of rerunning ownership and cleanup analysis.
func (f *fn) checkCarried(workers []workerLoan, uses []*access) {
	for _, w := range workers {
		prev := *w.acc
		prev.start = 0
		for _, a := range uses {
			if !slices.Contains(a.ended, w.scope) && conflicts(&prev, a) {
				f.errorf("ACC_CONFLICT", a.pos, "%s conflicts with a worker from an earlier iteration", describePlace(a.pl))
				break
			}
		}
	}
}
