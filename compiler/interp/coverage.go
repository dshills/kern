package interp

import (
	"sort"
	"sync"

	"github.com/dshills/kern/compiler/ir"
)

// Edge identifies a transition within one lowered module. Block pointers
// distinguish functions with the same local block IDs. Entry has no source.
type Edge struct{ from, to *ir.Block }

// Coverage collects distinct user-code edges for one execution, including
// spawned threads. The zero value is ready to use.
type Coverage struct {
	mu            sync.Mutex
	edges         map[Edge]struct{}
	calls, visits map[*ir.Block]uint64
}

// SetCoverage enables edge collection before starting the interpreter.
// Leave it nil for normal execution.
func (it *Interp) SetCoverage(c *Coverage) { it.coverage = c }

func (c *Coverage) hit(from, to *ir.Block) {
	c.mu.Lock()
	if c.visits != nil {
		c.visits[to]++
		if from == nil {
			c.calls[to]++
		}
	}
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

// NewProfile uses the same synchronized edge hook as the coverage runner.
// Ordinary coverage and uninstrumented execution keep their original costs.
func NewProfile() *Coverage {
	return &Coverage{calls: make(map[*ir.Block]uint64), visits: make(map[*ir.Block]uint64)}
}

type FunctionProfile struct {
	Name   string `json:"function"`
	Calls  uint64 `json:"calls"`
	Blocks uint64 `json:"block_visits"`
}

// Functions ranks user functions by dynamic basic block visits. Count calls
// from entry edges only, even if there is a back edge to the first block.
func (c *Coverage) Functions(mod *ir.Module) []FunctionProfile {
	c.mu.Lock()
	defer c.mu.Unlock()
	rows := []FunctionProfile{}
	for _, f := range mod.Funcs {
		if f.Entry == nil || f.Library {
			continue
		}
		row := FunctionProfile{Name: f.Name, Calls: c.calls[f.Entry]}
		for _, b := range f.Blocks {
			row.Blocks += c.visits[b]
		}
		if row.Blocks > 0 {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Blocks == rows[j].Blocks {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].Blocks > rows[j].Blocks
	})
	return rows
}
