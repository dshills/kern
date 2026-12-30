package wasm

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/dshills/kern/compiler/target"
)

// Append after stripping. The custom section's payload is the encoded name
// followed by the single version byte.
func (a abi) withABI(b []byte) []byte {
	return append(append(b, "\x00\x0a\x08kern.abi"...), a.version)
}

// reader is confined to one section (or vector). A failed read is sticky.
// All lengths, including those in a Memory64 module, are u32 except the
// memory limits themselves. No allocation uses an unchecked count.
type reader struct {
	b   []byte
	bad bool
}

func (r *reader) take(n int) []byte {
	if r.bad || n < 0 || n > len(r.b) {
		r.bad = true
		return nil
	}
	b := r.b[:n]
	r.b = r.b[n:]
	return b
}

func (r *reader) octet() byte {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *reader) uint32() int {
	n, size := binary.Uvarint(r.b)
	if size <= 0 || size > 5 || n > math.MaxUint32 {
		r.bad = true
		return 0
	}
	r.b = r.b[size:]
	return int(n)
}

func (r *reader) vector() []byte {
	return r.take(r.uint32())
}

func (r *reader) name() string {
	b := r.vector()
	if !utf8.Valid(b) {
		r.bad = true
	}
	return string(b)
}

func (r *reader) done() bool { return !r.bad && len(r.b) == 0 }

func (r *reader) pages(flags byte) uint64 {
	if flags&4 == 0 {
		n := r.uint32()
		if n > 1<<16 {
			r.bad = true
		}
		return uint64(n)
	}
	n, size := binary.Uvarint(r.b)
	if size <= 0 || n > 1<<48 {
		r.bad = true
		return 0
	}
	r.b = r.b[size:]
	return n
}

type signature struct {
	params, results []byte
}

func (s signature) matches(params, results []byte) bool {
	return bytes.Equal(s.params, params) && bytes.Equal(s.results, results)
}

// inspect checks the contract between Kern and the linker, independently of
// symbol names in LLVM text or in nonessential custom sections. Validation
// of instruction streams belongs to the engine and the CI Wasm validator.
func (a abi) inspect(module []byte, exports []target.Export, stackTop uint64) error {
	r := reader{b: module}
	if string(r.take(8)) != "\x00asm\x01\x00\x00\x00" {
		return fmt.Errorf("invalid WebAssembly header")
	}
	var types []signature
	var funcs []int // type indices in function index order (imports first)
	var imported, bodies int
	var marker, memory, memoryExport bool
	want := make(map[string]target.Export)
	for _, e := range exports {
		want[e.Name] = e
	}
	if len(want) == 0 || len(want) != len(exports) {
		return fmt.Errorf("empty or duplicate expected export set")
	}
	// Standard sections occur once in this order. DataCount precedes Code.
	const order = "\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0c\x0a\x0b"
	last := -1
	for !r.done() {
		id := r.octet()
		s := reader{b: r.vector()}
		if r.bad {
			return fmt.Errorf("invalid section length for section %d", id)
		}
		if id == 0 {
			name := s.name()
			if s.bad {
				return fmt.Errorf("malformed custom section")
			}
			if name == "kern.abi" {
				if marker || len(s.b) != 1 || s.b[0] != a.version {
					return fmt.Errorf("duplicate or unsupported kern.abi")
				}
				marker = true
			}
			continue
		}
		rank := bytes.IndexByte([]byte(order), id)
		if rank <= last {
			return fmt.Errorf("unexpected, duplicate or out-of-order section %d", id)
		}
		last = rank
		if id == 8 {
			return fmt.Errorf("unexpected start section")
		}
		n := s.uint32()
		if s.bad || id != 12 && n > len(s.b) {
			return fmt.Errorf("invalid count in section %d", id)
		}
		switch id {
		case 1:
			for range n {
				if s.octet() != 0x60 {
					return fmt.Errorf("invalid function type")
				}
				sig := signature{s.vector(), s.vector()}
				if s.bad {
					return fmt.Errorf("truncated function type")
				}
				types = append(types, sig)
			}
		case 2:
			if n > 1 {
				return fmt.Errorf("unexpected import count %d", n)
			}
			imported = n
			if n == 1 {
				mod, name, kind, idx := s.name(), s.name(), s.octet(), s.uint32()
				if s.bad || mod != "env" || name != "kern_trap" || kind != 0 || idx >= len(types) ||
					!types[idx].matches([]byte{0x7f, 0x7e, 0x7e, a.addressType}, nil) {
					return fmt.Errorf("unexpected import or signature for %s.%s", mod, name)
				}
				funcs = append(funcs, idx)
			}
		case 3:
			for range n {
				idx := s.uint32()
				if s.bad || idx >= len(types) {
					return fmt.Errorf("invalid function type index")
				}
				funcs = append(funcs, idx)
			}
		case 5:
			flags := s.octet()
			if n != 1 || flags&^1 != a.memoryFlags {
				return fmt.Errorf("expected one unshared memory for %s", a.triple)
			}
			min := s.pages(flags)
			if min < (stackTop+65535)/65536 || flags&1 != 0 && s.pages(flags) < min {
				return fmt.Errorf("invalid memory limits for %s", a.triple)
			}
			memory = true
		case 7:
			for range n {
				name, kind, idx := s.name(), s.octet(), s.uint32()
				if s.bad {
					return fmt.Errorf("truncated export")
				}
				if name == "memory" {
					if memoryExport || kind != 2 || idx != 0 {
						return fmt.Errorf("invalid memory export")
					}
					memoryExport = true
					continue
				}
				e, ok := want[name]
				if !ok || kind != 0 || idx < imported || idx >= len(funcs) {
					return fmt.Errorf("unexpected export %q or invalid index", name)
				}
				if !types[funcs[idx]].matches(e.Params, e.Results) {
					return fmt.Errorf("incorrect signature for export %q", name)
				}
				delete(want, name)
			}
		case 10:
			bodies = n
			for range n {
				body := s.vector()
				if len(body) < 2 || body[len(body)-1] != 0x0b {
					return fmt.Errorf("malformed function body")
				}
			}
		case 12:
			// DataCount contains only its count.
		default:
			// Internal table, global, element and data sections have no
			// interface entries. Their outer bounds are checked above.
			continue
		}
		if !s.done() {
			return fmt.Errorf("malformed section %d", id)
		}
	}
	if !marker || !memory || !memoryExport || len(want) != 0 || len(funcs) != imported+bodies {
		return fmt.Errorf("incomplete Wasm module (ABI, memory, exports or function bodies)")
	}
	return nil
}
