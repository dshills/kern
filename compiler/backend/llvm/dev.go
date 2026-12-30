package llvm

import (
	"hash/fnv"
	"reflect"
	"runtime"
	"slices"

	"github.com/dshills/kern/compiler/ir"
)

// DevUnits retains one immutable debug snapshot for a sequential dev session.
// A hit avoids LLVM emission. The native object cache still verifies the
// emitted bytes against the current Clang job, including on a hit here.
type DevUnits struct {
	mod  *ir.Module
	opts Options
	text []string
	hits int
}

func (d *DevUnits) Hits() int { return d.hits }

// Small programs cost more to split than to compile. Above that floor use
// coarse size bands so one new specialization rarely resizes every bucket.
func DevCGUs(m *ir.Module) int {
	n := 0
	for _, f := range m.Funcs {
		if !f.Intrinsic && !f.Inlined && len(f.Blocks) > 0 {
			n++
		}
	}
	k := RecommendedCGUs(m, false)
	switch {
	case n >= 1024:
		k = 16
	case n >= 256:
		k = 8
	case n >= 48:
		k = max(k, 4)
	}
	return min(k, runtime.NumCPU())
}

// Keep main and the line tables together. A change to a function's size
// must not move unrelated definitions to other compilation units.
func devBucket(name string, n int) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return 1 + int(h.Sum32()%uint32(n-1))
}

// Reuse only within the same declaration universe. An incremental edit
// retains exact pointers for unchanged functions. Same-name replacements
// keep their ABI and index when they share an original declaration. A new
// specialization, changed closure layout or reordered function list needs
// fresh emission (the object cache can still hit).
func (d *DevUnits) reusable(m *ir.Module, opts Options, buckets [][]*ir.Func) []string {
	prev := d.mod
	if prev == nil || len(buckets) != len(d.text) || !reflect.DeepEqual(opts, d.opts) ||
		prev.Entry != m.Entry || prev.Name != m.Name || len(prev.Globals) != len(m.Globals) ||
		len(prev.Funcs) != len(m.Funcs) {
		return nil
	}
	dirty := make(map[*ir.Func]bool)
	// Only unit zero defines initializers. Other units declare the
	// symbol and can reuse their text while its name and ABI match.
	refreshEntry := false
	for i, g := range m.Globals {
		old := prev.Globals[i]
		if g == old {
			continue
		}
		if g.Name != old.Name || g.Type != old.Type || g.ReadOnly != old.ReadOnly {
			return nil
		}
		refreshEntry = true
	}
	for i, f := range m.Funcs {
		old := prev.Funcs[i]
		if f == old {
			continue
		}
		if f.Name != old.Name || f.Instance == nil || old.Instance == nil ||
			f.Instance.Decl == nil || f.Instance.Decl != old.Instance.Decl {
			return nil
		}
		dirty[f] = true
		refreshEntry = refreshEntry || f.Pos != old.Pos || f.File != old.File
	}
	text := slices.Clone(d.text)
	if refreshEntry || !reflect.DeepEqual(prev.Files, m.Files) {
		text[0] = ""
	}
	for i, owned := range buckets {
		for _, f := range owned {
			if dirty[f] {
				text[i] = ""
				break
			}
		}
	}
	return text
}

// EmitEach is restricted to hosted debug applications. Publish only whole
// successful generations. No previous snapshot is modified during emission.
func (d *DevUnits) EmitEach(m *ir.Module, opts Options, n int, fn func(int, int, string) error) []error {
	d.hits = 0
	if opts.Release || opts.Record || opts.Sources != nil || opts.Freestanding || m.Entry == "" || len(m.Tests) != 0 {
		return EmitUnitsEach(m, opts, n, fn)
	}
	if n <= 1 && m == d.mod && len(d.text) == 1 && reflect.DeepEqual(opts, d.opts) {
		if err := fn(0, 1, d.text[0]); err != nil {
			return []error{err}
		}
		d.hits = 1
		return nil
	}
	next := DevUnits{mod: m, opts: opts, text: make([]string, max(n, 1))}
	save := func(idx, total int, text string) error {
		next.text[idx] = text
		return fn(idx, total, text)
	}
	errs := emitUnitsEach(m, opts, n, save, d)
	if len(errs) == 0 {
		next.hits = d.hits
		*d = next
	}
	return errs
}
