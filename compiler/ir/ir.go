// Package ir is kern's typed, ownership-aware semantic IR (spec §7). It is
// monomorphic: generic functions are specialized before lowering. Every
// instruction that the spec requires to be explicit (move, drop,
// access_begin/access_end, check_*, unsafe_begin/unsafe_end) is a distinct
// instruction, and every check carries a provenance tag.
package ir

import (
	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/resolve"
)

// Module is a lowered program.
type Module struct {
	Target  string // canonical target used for layout and word-sized operations
	Name    string
	Globals []*Global // live initializers in increasing slot order
	Funcs   []*Func
	Entry   string // name of the entry function ("main") or ""
	// Tests are the test functions `kern test` runs, each as an entry of
	// its own (specs/test-command/SPEC.md R7): lowered as roots, never
	// marked Inlined, and selected by index in a native build. Empty for
	// every other command.
	Tests []string
	// TestSetup and TestTeardown are, by index of Tests, the setup and
	// teardown functions of each test's file, or "" (specs/test-runs R2):
	// roots like the tests, run before the test and after it returns.
	TestSetup    []string
	TestTeardown []string
	// Files are the program's own source files, by name: where each line
	// starts, from which a trap's line and column are computed (specs/runtime
	// RE1). Library files are not listed: a trap names the user-level call.
	Files  []SourceFile
	byName map[string]*Func
}

// SourceFile is one source file's line table: the byte offset of each
// line's first byte (the first is 0; a file that ends in a newline has a
// last, empty line starting at Size) and the file's length in bytes.
type SourceFile struct {
	Name       string
	LineStarts []int32
	Size       int
}

// LineStartsOf computes a file's line table.
func LineStartsOf(src []byte) []int32 {
	starts := []int32{0}
	for i, c := range src {
		if c == '\n' {
			starts = append(starts, int32(i+1))
		}
	}
	return starts
}

// LineCol is the 1-based line and byte column of offset start in the named
// file: 0, 0 when the module has no table for the file, when start is past
// the file's end, or for the empty span 0-0 that stands for "no location".
// The three runtimes compute the same (specs/runtime RE1).
func (m *Module) LineCol(file string, start, end int) (line, col int) {
	if start == 0 && end == 0 {
		return 0, 0
	}
	for i := range m.Files {
		f := &m.Files[i]
		if f.Name != file {
			continue
		}
		if start < 0 || start > f.Size {
			return 0, 0
		}
		lo, hi := 0, len(f.LineStarts) // the last line start at or before start
		for hi-lo > 1 {
			mid := (lo + hi) / 2
			if int(f.LineStarts[mid]) <= start {
				lo = mid
			} else {
				hi = mid
			}
		}
		return lo + 1, start - int(f.LineStarts[lo]) + 1
	}
	return 0, 0
}

// Func looks up a function by name.
func (m *Module) Func(name string) *Func {
	if m.byName == nil {
		m.byName = map[string]*Func{}
		for _, f := range m.Funcs {
			m.byName[f.Name] = f
		}
	}
	return m.byName[name]
}

// Add appends a function.
func (m *Module) Add(f *Func) {
	m.Funcs = append(m.Funcs, f)
	if m.byName != nil {
		m.byName[f.Name] = f
	}
}

// Instance records how a debug session obtained a function. Dependencies
// include implicit requests (drops, releases and closures). A root was
// requested directly by the driver and survives even without a caller.
type Instance struct {
	Values       map[string]bool   // declarations read, including inputs to folded constants
	Globals      []*Global         // storage referenced by this instance and its closures
	Decl         *resolve.FuncDecl // identity in the original checked program, nil for generated functions
	Subst        map[string]resolve.Type
	Dependencies []string
	Root         bool
}

// Func is one lowered (specialized) function.
type Func struct {
	Instance  *Instance `json:"-"` // only in incremental debug modules
	Name      string
	Params    []*Local // in order; access parameters have Conv view/edit
	Rets      []resolve.Type
	Locals    []*Local // all slots, params first
	Blocks    []*Block
	Release   string // release function name for accessor functions
	Intrinsic bool   // provided by the runtime (std prelude without body)
	// Library marks a std/core function with a body: a trap inside it is
	// attributed to the call that entered the library (the span its
	// callers pass along), as the runtime's C containers reported it.
	Library bool
	// Inlined marks a function every call of which was inlined (opt.Inline)
	// and that nothing references any more: not emitted, run or reported.
	Inlined bool
	// Cold marks a private user growth/reallocation slow path that every
	// caller enters only conditionally while every path through it allocates
	// on the heap (opt.Inline). Emitted `noinline cold` so LLVM keeps it out
	// of its hot caller's stack frame and register budget.
	Cold bool
	// Closure marks the function a closure expression lowered to: its
	// first Captures parameters are the captured accesses, supplied from
	// the closure value's environment at every call through it (spec §4).
	Closure   bool
	Captures  int
	Extern    string // C ABI symbol when an extern declaration
	Contract  *ast.Contract
	Pos       ast.Pos
	File      string // declaring file (machine-API locations)
	Entry     *Block
	NumValues int
}

// Local is an owned slot (parameter, local variable, or compiler temporary)
// or an access parameter slot.
type Local struct {
	ID   int
	Name string
	Type resolve.Type
	Conv ast.Conv // ConvValue (owned), ConvOwn, ConvView, ConvEdit, ConvOut
	Temp bool
	// DeclID identifies the source symbol within its declaring function
	// before inlining. Temporaries and captured slots have no declaration.
	DeclID int `json:"-"`
}

// Value is an SSA temporary identified by index.
type Value struct {
	ID   int
	Type resolve.Type
}

// Block is a basic block ending in a terminator.
type Block struct {
	ID     int
	Name   string
	Instrs []Instr
	Term   Term
	// File is the file the block's positions are offsets in, when it is
	// not the function's declaring file: set only by the inliner, on a
	// block copied from a callee declared in another file
	// (specs/cross-file-inlining/SPEC.md §2). Empty on every block the
	// lowering creates. FileIn gives the effective file.
	File string
}

// FileIn is the effective file of the block's positions in f: its own
// File when set, else f's declaring file. Every consumer that pairs an
// instruction's position with a file (trap records, debug locations, the
// machine-API reports) reads it here.
func (b *Block) FileIn(f *Func) string {
	if b.File != "" {
		return b.File
	}
	return f.File
}

// Provenance tags a check (spec §7 invariant 3).
type Provenance struct {
	Label    string // "runtime-checked" or "proven"
	ProvenBy string // "loop_bound" | "dominated_by_check" | "constant" | ""
}

// RuntimeChecked is the provenance of every check emitted by the lowering.
var RuntimeChecked = Provenance{Label: "runtime-checked"}

// Place projects a path from exactly one local, access value or global.
type Place struct {
	Local  *Local  // root local, or nil when Access or Global is set
	Access *Value  // root access value (a projection), or nil
	Global *Global // root thread_local or aggregate constant, or nil
	Path   []PathElem
}

// Global is a module variable of a Copy type with a constant initializer:
// a thread_local (spec §6 TLS), one instance per thread, or with ReadOnly
// an aggregate constant (an array or a struct const whose initializer
// folds), one instance shared by every thread and never written. Init is
// an integer, a float, a bool, nil for zero, or for an aggregate a []any
// of its elements or fields in declaration order (resolve.FoldConst).
type Global struct {
	ID       int // interpreter slot, possibly sparse after incremental edits
	Name     string
	Type     resolve.Type
	Init     any
	ReadOnly bool
}

// PathKind classifies a path element.
type PathKind int

// Path element kinds.
const (
	PathField   PathKind = iota // struct field by index
	PathIndex                   // array/sequence element by value
	PathVariant                 // union payload field (Tag, Field)
	PathSlice                   // sub-slice [Lo, Hi) by values (nil = open)
)

// PathElem is one step of a place path.
type PathElem struct {
	Kind  PathKind
	Field int    // field index (PathField) or payload index (PathVariant)
	Name  string // field name, for printing
	Tag   int    // variant tag (PathVariant)
	Index *Value // PathIndex
	Lo    *Value // PathSlice
	Hi    *Value // PathSlice
}

// Instr is one IR instruction.
type Instr interface{ instr() }

// Const materializes a constant.
type Const struct {
	Dst   *Value
	Int   uint64
	Neg   bool
	Float float64
	Bool  bool
	Bytes []byte // string literal (view[]u8)
	Unit  bool
}

// Load reads a Copy value from a place.
type Load struct {
	Dst   *Value
	Place Place
	Pos   ast.Pos // the source expression, for show-copies
}

// Store writes a value into a place; the previous contents are not destroyed
// (an explicit Drop precedes a replacing store).
type Store struct {
	Place Place
	Src   *Value
}

// Move moves the value out of a place into a temporary. For a whole local
// the local becomes moved (spec §5.1); for a sub-place (take/replace, match
// on an owned subject) the lowering immediately refills or destroys it.
type Move struct {
	Pos ast.Pos `json:"-"` // source order for ownership inspection before optimization
	Dst *Value
	Src Place
}

// Drop destroys the value at a place (spec §5.7); static (no drop flags).
// Type is the type of the destroyed value, which directs destruction.
type Drop struct {
	Place Place
	Type  resolve.Type
	Pos   ast.Pos
}

// AccessBegin opens an access of the given kind on a place (spec §5.4).
type AccessBegin struct {
	Dst   *Value
	Edit  bool
	Place Place
	Pos   ast.Pos
}

// AccessEnd closes an access opened by AccessBegin or returned by a call.
type AccessEnd struct {
	Access *Value
	// Release names a release function to call with the receiver before the
	// access ends (accessor release, spec §5.3), or "".
	Release string
	Recv    *Value
}

// Call invokes a function by name or through a function value.
type Call struct {
	Dsts      []*Value
	Callee    string // function name when Fn == nil
	Fn        *Value // function value for indirect calls
	Args      []*Value
	Intrinsic string // intrinsic name when the callee is runtime-provided
	Pos       ast.Pos
	// Release marks a call to an accessor with a release function; the
	// returned access's AccessEnd must call it.
	Release string
	// TypeArgs are the callee's type arguments (owner parameters first,
	// then the function's own), for runtime-provided generic intrinsics.
	TypeArgs []resolve.Type
}

// Binary is an arithmetic, bitwise or comparison operation with wrapping
// integer semantics; a preceding CheckOverflow traps where §4.1 requires.
type Binary struct {
	Dst  *Value
	Op   string
	L, R *Value
	// Mode is "" (checked by a preceding CheckOverflow), "wrapping",
	// "saturating" or "checked" (yields Option).
	Mode string
}

// Unary is negation or logical not.
type Unary struct {
	Dst *Value
	Op  string
	X   *Value
}

// Conv converts between primitive types (spec §4.1); Truncate selects the
// non-trapping form.
type Conv struct {
	Dst      *Value
	To       string
	X        *Value
	Truncate bool
	Saturate bool
}

// CheckOverflow traps with kind overflow/div_zero/shift when the operation
// would overflow (spec §4.1).
type CheckOverflow struct {
	Op   string
	L, R *Value
	Type string
	Prov Provenance
	Pos  ast.Pos
}

// CheckBounds traps with kind bounds unless Index < Len (or Lo <= Hi <= Len).
// HighProven is set by the proof pass's marking round on a slice check:
// true when Hi <= Len is proven, whatever Lo (specs/unproven-reasons R2);
// it is meaningless on an index check and before the proof pass.
// HighNegative is set by the same round when Hi was read as a value minus
// a literal, which no rule proves in range (specs/prove-nonstrict §1);
// the reason classification reads it.
type CheckBounds struct {
	Index        *Value
	Lo, Hi       *Value
	Len          *Value
	Prov         Provenance
	Pos          ast.Pos
	HighProven   bool
	HighNegative bool
}

// CheckConv traps with kind conversion unless X fits the target type.
type CheckConv struct {
	X    *Value
	To   string
	Prov Provenance
	Pos  ast.Pos
}

// Len yields the length of an array place or sequence access.
type Len struct {
	Dst   *Value
	Place Place
}

// MakeStruct builds a struct value from field values in declaration order.
type MakeStruct struct {
	Dst    *Value
	Fields []*Value
}

// MakeUnion builds a union value.
type MakeUnion struct {
	Dst    *Value
	Tag    int
	Fields []*Value
}

// MakeArray builds an array from element values.
type MakeArray struct {
	Dst   *Value
	Elems []*Value
}

// Zero materializes the all-zero value of a zeroable type.
type Zero struct{ Dst *Value }

// Tag reads a union's discriminant.
type Tag struct {
	Dst   *Value
	Place Place
}

// FuncRef materializes a function value.
type FuncRef struct {
	Dst  *Value
	Name string
	// Pos is the referring expression's span, for diagnostics that
	// attribute a use of the function to the source
	// (specs/freestanding-availability F1).
	Pos ast.Pos
}

// MakeClosure materializes a closure value: the closure function Name
// over the open accesses Captures, which stay open while the value is
// live (it is passed as an argument and dies with the call). The value is
// second-class: never stored, returned or copied.
type MakeClosure struct {
	Dst      *Value
	Name     string
	Captures []*Value
	Pos      ast.Pos
}

// Trap terminates with the given kind (spec §6).
type Trap struct {
	Kind string
	Pos  ast.Pos
}

// UnsafeBegin opens an unsafe region.
type UnsafeBegin struct{}

// UnsafeEnd closes an unsafe region.
type UnsafeEnd struct{}

// Copy duplicates a value (bitwise for Copy types).
type Copy struct {
	Dst *Value
	Src *Value
}

// Init marks an out-storage local or field as initialized by a store (no
// runtime effect; consumed by the validator).
type Init struct{ Place Place }

func (*Const) instr()         {}
func (*Load) instr()          {}
func (*Store) instr()         {}
func (*Move) instr()          {}
func (*Drop) instr()          {}
func (*AccessBegin) instr()   {}
func (*AccessEnd) instr()     {}
func (*Call) instr()          {}
func (*Binary) instr()        {}
func (*Unary) instr()         {}
func (*Conv) instr()          {}
func (*CheckOverflow) instr() {}
func (*CheckBounds) instr()   {}
func (*CheckConv) instr()     {}
func (*Len) instr()           {}
func (*MakeStruct) instr()    {}
func (*MakeUnion) instr()     {}
func (*MakeArray) instr()     {}
func (*Zero) instr()          {}
func (*Tag) instr()           {}
func (*FuncRef) instr()       {}
func (*MakeClosure) instr()   {}
func (*Trap) instr()          {}
func (*UnsafeBegin) instr()   {}
func (*UnsafeEnd) instr()     {}
func (*Copy) instr()          {}
func (*Init) instr()          {}

// Term is a block terminator.
type Term interface{ term() }

// Br jumps unconditionally.
type Br struct{ Target *Block }

// CondBr branches on a bool value.
type CondBr struct {
	Cond       *Value
	Then, Else *Block
}

// Switch branches on a union tag.
type Switch struct {
	Tag     *Value
	Cases   map[int]*Block
	Default *Block
}

// Ret returns values.
type Ret struct{ Vals []*Value }

// Unreachable marks a point that control cannot reach (after a trap).
type Unreachable struct{}

func (*Br) term()          {}
func (*CondBr) term()      {}
func (*Switch) term()      {}
func (*Ret) term()         {}
func (*Unreachable) term() {}

// ColdLibrary names the prelude container growth paths (std/core.kern):
// they run once per doubling, so the backend emits them noinline cold,
// which keeps the hot operations around them (push, alloc) small enough
// to inline into their callers, and the library inliner leaves them calls.
// Note: core.heap_* helpers are intentionally omitted here (they are small
// wrappers around SystemAllocator and marking them cold alters codegen on
// every allocation caller; see docs/reports/perf-review.md §4.7).
var ColdLibrary = map[string]bool{
	"core.ptr_vec_reserve": true, "Pool.grow": true, "Arena.grow": true,
}
