package testrun

import (
	"math/bits"
	"slices"

	"github.com/dshills/kern/compiler/interp"
)

// GuideStats describes one property's search in one interpreter configuration.
type GuideStats struct {
	Edges     int `json:"edges"`
	Corpus    int `json:"corpus"`
	Mutations int `json:"mutations"`
}

// Retain at most 128 KiB of choices per search, even when seeded by a
// user-supplied replay tape. Coverage is local to this lowered module.
const (
	maxGuideSeeds = 64
	maxGuideWords = 256
)

type guide struct {
	seed, state uint64
	seen        map[interp.Edge]struct{}
	corpus      [][]uint64
	mutations   int
	probe       int // next small offset to try on the newest seed
}

func newGuide(seed uint64) *guide {
	return &guide{seed: seed, state: seed, seen: make(map[interp.Edge]struct{})}
}

func (g *guide) stats() *GuideStats {
	return &GuideStats{Edges: len(g.seen), Corpus: len(g.corpus), Mutations: g.mutations}
}

func (g *guide) observe(tape []uint64, c *interp.Coverage) {
	if !c.AddTo(g.seen) || len(tape) > maxGuideWords {
		return
	}
	if len(g.corpus) == maxGuideSeeds {
		g.corpus = slices.Delete(g.corpus, 0, 1)
	}
	g.corpus = append(g.corpus, slices.Clone(tape))
	g.probe = 0
}

func (g *guide) pick(n int) int {
	return int(splitmix64(&g.state) % uint64(n))
}

// Keep the boundary suite and one fresh input in every four subsequent
// trials. Mutate a single choice at a time: changing the entire input
// tends to lose the branch conditions that made it interesting.
func (g *guide) next(t Test, k uint64) []uint64 {
	if k < 7 || k%4 == 0 || len(g.corpus) == 0 {
		return t.trial(g.seed, k)
	}
	g.mutations++
	// Sweep small offsets on new paths while also exploring older paths.
	// Capping the sweep keeps long manual tapes from monopolizing trials.
	width := 8
	if len(t.inputs) != 0 {
		width = min(8, len(t.inputs))
	}
	probe := g.mutations%2 == 1 && g.probe < width*8
	idx := len(g.corpus) - 1
	if !probe && g.pick(2) == 0 {
		idx = g.pick(len(g.corpus))
	}
	parent := g.corpus[idx]
	var tape []uint64
	if len(t.inputs) != 0 {
		tape = t.arguments(parent)
	} else {
		// Manual generators usually consume a short prefix. A shrunk
		// regression omits trailing zeros, so restore those before mutation.
		tape = make([]uint64, max(128, len(parent)))
		copy(tape, parent)
	}
	var i int
	if probe {
		i = g.probe % width
		// Try +1, -1, +2, -2, ... in order across the first few words.
		step := g.probe / width
		delta := uint64(step/2 + 1)
		if step%2 == 1 {
			delta = -delta
		}
		g.probe++
		tape[i] += delta
	} else {
		i = g.mutate(t, tape)
	}
	if len(t.inputs) != 0 {
		tape[i] = t.inputs[i].bounded(tape[i], false)
	}
	return tape
}

func (g *guide) mutate(t Test, tape []uint64) int {
	n := len(tape)
	if len(t.inputs) == 0 && g.pick(4) != 0 {
		n = 4 << g.pick(3)
	}
	i := g.pick(n)
	mask := ^uint64(0)
	if len(t.inputs) != 0 {
		mask = t.inputs[i].mask
	}
	old := tape[i]
	switch g.pick(8) {
	case 0, 1:
		tape[i]++
	case 2, 3:
		tape[i]--
	case 4, 5:
		tape[i] ^= 1 << g.pick(bits.Len64(mask))
	case 6:
		tape[i] = uint64(g.pick(16))
	case 7:
		tape[i] = tape[g.pick(len(tape))]
	}
	tape[i] &= mask
	if tape[i] == old {
		tape[i] ^= 1
	}
	return i
}
