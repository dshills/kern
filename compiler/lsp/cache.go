package lsp

import (
	"crypto/sha256"
	"encoding/binary"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// resolveCacheSize bounds how many distinct (target, file set, content) snapshots
// the server keeps resolved in memory. Keeping a handful of entries lets
// consecutive hover, navigation, completion, outline and rename requests
// reuse resolution (and derived nav/lower state) without unbounded growth
// from transient placeholder edits.
const resolveCacheSize = 8

type resolvedEntry struct {
	key       [32]byte
	target    string
	prog      *resolve.Program
	nav       *navIndex
	lowerOnce bool
	mod       *ir.Module
}

// filesDigest hashes the ordered file names and contents of files so any
// change to the file set or any file's bytes yields a distinct key.
func filesDigest(files []*source.File) [32]byte {
	h := sha256.New()
	var lenBuf [8]byte
	binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(files)))
	h.Write(lenBuf[:])
	for _, f := range files {
		binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(f.Name)))
		h.Write(lenBuf[:])
		h.Write([]byte(f.Name))
		binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(f.Bytes)))
		h.Write(lenBuf[:])
		h.Write(f.Bytes)
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

// resolved returns the cached entry for pg, resolving once on a miss.
// Returns nil when the resolver returns nil (which is not cached).
func (s *Server) resolved(pg program) *resolvedEntry {
	key := filesDigest(pg.files)
	for i, e := range s.rcache {
		if e.target == pg.config.Target && e.key == key {
			// promote to most recently used
			if i > 0 {
				copy(s.rcache[1:i+1], s.rcache[:i])
				s.rcache[0] = e
			}
			return e
		}
	}
	var prog *resolve.Program
	if s.opts.Resolve != nil {
		prog = s.opts.Resolve(pg.files)
	} else {
		prog = resolve.ResolveForTarget(pg.files, false, pg.config.Target)
	}
	if prog == nil {
		return nil
	}
	e := &resolvedEntry{key: key, target: pg.config.Target, prog: prog}
	if len(s.rcache) >= resolveCacheSize {
		copy(s.rcache[1:], s.rcache[:resolveCacheSize-1])
		s.rcache[0] = e
	} else {
		s.rcache = append([]*resolvedEntry{e}, s.rcache...)
	}
	return e
}

// resolveProgram returns the cached *resolve.Program for pg.
func (s *Server) resolveProgram(pg program) *resolve.Program {
	if e := s.resolved(pg); e != nil {
		return e.prog
	}
	return nil
}

// navFor returns the cached navIndex for pg, building it on first use.
func (s *Server) navFor(pg program, text map[string][]byte) *navIndex {
	e := s.resolved(pg)
	if e == nil {
		return &navIndex{decls: map[string]nameRef{}}
	}
	if e.nav == nil {
		e.nav = buildNav(e.prog, text)
	}
	return e.nav
}

// loweredFor returns the cached validated IR module for e when its program
// checks cleanly and lowers without error; nil otherwise.
func (e *resolvedEntry) lowered() *ir.Module {
	if e.lowerOnce {
		return e.mod
	}
	e.lowerOnce = true
	if len(e.prog.Diags) > 0 || len(check.Check(e.prog)) > 0 {
		return nil
	}
	mod, lds := lower.Lower(e.prog)
	if len(lds) > 0 || len(ir.Validate(mod)) > 0 {
		return nil
	}
	e.mod = mod
	return e.mod
}
