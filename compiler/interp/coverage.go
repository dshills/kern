package interp

import (
	"sync"

	"github.com/dshills/kern/compiler/ir"
)

// Edge identifies a transition within one lowered module. Block pointers
// distinguish functions with the same local block IDs. Entry has no source.
type Edge struct{ from, to *ir.Block }

// Coverage collects distinct user-code edges for one execution, including
// spawned threads. The zero value is ready to use.
type Coverage struct {
	mu    sync.Mutex
	edges map[Edge]struct{}
}

// SetCoverage enables edge collection before starting the interpreter.
// Leave it nil for normal execution.
func (it *Interp) SetCoverage(c *Coverage) { it.coverage = c }

func (c *Coverage) hit(from, to *ir.Block) {
	c.mu.Lock()
	if c.edges == nil {
		c.edges = make(map[Edge]struct{})
	}
	c.edges[Edge{from, to}] = struct{}{}
	c.mu.Unlock()
}

// AddTo merges this run into the caller's set and reports whether the
// execution reached any new edges. A timed-out thread may still be exiting.
func (c *Coverage) AddTo(seen map[Edge]struct{}) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	before := len(seen)
	for e := range c.edges {
		seen[e] = struct{}{}
	}
	return len(seen) != before
}
