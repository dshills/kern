// Package ast is the canonical abstract syntax tree produced by compiler/parser
// (spec/grammar.ebnf). Every node carries a byte-offset span.
package ast

// Pos is a half-open byte span.
type Pos struct{ Start, End int }

// Span returns the node's span.
func (p Pos) Span() Pos { return p }

// Node is any syntax node.
type Node interface{ Span() Pos }

// File is one parsed source file.
type File struct {
	Pos
	Name    string
	Module  string
	Imports []*Import
	Decls   []Decl
}

// Import is `import "path"`.
type Import struct {
	Pos
	Path string
}

// Decl is a top-level declaration.
type Decl interface{ Node }

// TypeParam is `T: C1 + C2`.
type TypeParam struct {
	Pos
	Name        string
	Constraints []*TypeName
}

// Field is `name: type` in a struct or named union variant.
type Field struct {
	Pos
	Name    string
	NamePos Pos
	Type    TypeExpr
}

// StructDecl is a struct declaration. View marks the reserved `view struct`.
type StructDecl struct {
	Pos
	Name       string
	NamePos    Pos
	TypeParams []*TypeParam
	Fields     []*Field
	View       bool
	NoCopy     bool
	Packed     bool // no padding; field access is an unsafe operation
}

// Variant is one union variant; Fields may be unnamed (Name == "").
type Variant struct {
	Pos
	Name    string
	NamePos Pos
	Fields  []*Field
}

// UnionDecl is a tagged union declaration.
type UnionDecl struct {
	Pos
	Name       string
	NamePos    Pos
	TypeParams []*TypeParam
	Variants   []*Variant
}

// InterfaceDecl declares a nominal interface.
type InterfaceDecl struct {
	Pos
	Name       string
	NamePos    Pos
	TypeParams []*TypeParam
	Methods    []*FuncDecl // bodies nil
}

// CapDecl is `capability name: [edit] Iface`.
type CapDecl struct {
	Pos
	Name    string
	NamePos Pos
	Edit    bool
	Iface   *TypeName
}

// CapRef names a capability, unqualified (`clock`) or qualified (`time.clock`).
type CapRef struct {
	Pos
	Pkg     string // "" when unqualified
	Name    string
	NamePos Pos
}

// ImplDecl is `impl [TP] Iface for T { }` or `impl [TP] T { }` (inherent).
type ImplDecl struct {
	Pos
	TypeParams []*TypeParam
	Iface      *TypeName // nil for inherent impl
	Target     TypeExpr
	Funcs      []*FuncDecl
	Destructor *Destructor
}

// Destructor is `destructor(edit self) { }`.
type Destructor struct {
	Pos
	NamePos Pos // span of the `destructor` keyword
	SelfPos Pos // span of `self`
	Body    *Block
}

// Conv is a parameter convention.
type Conv int

// Parameter conventions. ConvValue is a plain by-value parameter.
const (
	ConvValue Conv = iota
	ConvView
	ConvEdit
	ConvOwn
	ConvOut
)

// Param is one function parameter. For a receiver, Name is "self" and Type nil.
type Param struct {
	Pos
	Name    string
	NamePos Pos
	Conv    Conv
	Type    TypeExpr // nil for receiver
	Self    bool
}

// Contract is a contract block (spec §6).
type Contract struct {
	Pos
	Invariant []string
	Requires  []string
	Ensures   []string
}

// Budget is a budget block (spec §7.6): the counts `kern check` holds a
// function to.
type Budget struct {
	Pos
	Items []*BudgetItem
}

// BudgetItem is one `name value` line of a budget block. Value is the
// integer literal's text, suffix included; the resolver judges it.
type BudgetItem struct {
	Pos
	Name    string
	NamePos Pos
	Value   string
}

// FuncDecl declares a function, method, interface method or extern function.
type FuncDecl struct {
	Pos
	Contract   *Contract
	Budget     *Budget // nil when the declaration has no budget block
	Name       string
	NamePos    Pos
	TypeParams []*TypeParam
	Params     []*Param
	Ret        []TypeExpr   // 0 = unit, 1 = type, >1 = tuple of accesses
	Needs      []*CapRef    // `needs { c1, c2 }`, nil if none
	Where      []*TypeParam // `where T: Copy, ...`: constraints on the owner's or the function's type parameters
	Release    string       // release function name, "" if none
	Body       *Block       // nil for interface methods and extern
	Extern     string       // ABI name, e.g. "C", for extern decls
}

// HeaderStart is the offset just past the function's contract and budget
// blocks, where its `func` keyword follows: a search for the function's
// name must start here, since the blocks precede it within its span and
// may hold the same word (`budget { copies 0 }` before `func copies`).
func (d *FuncDecl) HeaderStart() int {
	switch {
	case d.Budget != nil:
		return d.Budget.End
	case d.Contract != nil:
		return d.Contract.End
	}
	return d.Start
}

// ConstDecl is `const name: T = expr`.
type ConstDecl struct {
	Pos
	Name    string
	NamePos Pos
	Type    TypeExpr
	Value   Expr
}

// GlobalDecl is a module-level `thread_local name: T = init` declaration
// (spec §6 TLS): one instance per thread, a Copy type, a literal or zero()
// initializer.
type GlobalDecl struct {
	Pos
	Name    string
	NamePos Pos
	Type    TypeExpr
	Value   Expr
}

// AssertDecl is `unsafe assert Marker for T`, or with a condition on the
// type's parameters `unsafe assert Marker for T where P: Send, ...`: the
// type then has the marker only for arguments that satisfy it
// (docs/ownership.md rule 5.5.1).
type AssertDecl struct {
	Pos
	Marker string
	Type   *TypeName
	Where  []*TypeParam
}

// TypeExpr is a syntactic type.
type TypeExpr interface{ Node }

// PrimType is a primitive type name (i8..usize, f32, f64, bool).
type PrimType struct {
	Pos
	Name string
}

// TypeName is a possibly qualified, possibly generic nominal type reference.
type TypeName struct {
	Pos
	Pkg     string
	Name    string
	NamePos Pos
	Args    []TypeExpr
}

// ArrayType is `[N]T`.
type ArrayType struct {
	Pos
	Len  int
	Elem TypeExpr
}

// SliceType is `[]T`.
type SliceType struct {
	Pos
	Elem TypeExpr
}

// AccessType is `view[T]`, `edit[T]`, `view[]T` or `edit[]T`.
type AccessType struct {
	Pos
	Edit bool
	Seq  bool
	Elem TypeExpr
}

// RawPtrType is `RawPtr[T]`.
type RawPtrType struct {
	Pos
	Elem TypeExpr
}

// FuncType is `func(P...) -> R`.
type FuncType struct {
	Pos
	Params  []*Param // Name empty
	Ret     []TypeExpr
	Closure bool // `closure(P...) -> R`: a second-class callable that may capture (spec §4)
}

// UnitType is `()`.
type UnitType struct{ Pos }

// Stmt is a statement.
type Stmt interface{ Node }

// Block is `{ stmts }`.
type Block struct {
	Pos
	Stmts []Stmt
}

// VarDecl is `var x: T [= expr]`.
type VarDecl struct {
	Pos
	Name    string
	NamePos Pos
	Type    TypeExpr
	Init    Expr
}

// ShortDecl is `x := expr`.
type ShortDecl struct {
	Pos
	Name    string
	NamePos Pos
	Value   Expr
}

// Assign is `place = expr`.
type Assign struct {
	Pos
	Target Expr
	Value  Expr
}

// With is `with a, b := subject { }`.
type With struct {
	Pos
	BorrowPlace bool // synthetic provide binding of a field or element
	Names       []string
	NamePos     []Pos
	Subject     Expr
	Body        *Block
}

// Arm is one match arm.
type Arm struct {
	Pos
	Wild    bool
	Qual    *TypeName // optional qualifier before the variant name
	Variant string
	Binds   []string
	BindPos []Pos
	Body    *Block
}

// Match is a match statement. Move marks `match move x`.
type Match struct {
	Pos
	Subject Expr
	Move    bool
	Arms    []*Arm
}

// For is `for x in iter { }`, or `for k, v in iter { }` over a type with
// the cursor protocol (spec/types.md §7).
type For struct {
	Pos
	Var     string
	VarPos  Pos
	Var2    string // the second name, or ""
	Var2Pos Pos
	Iter    Expr
	Body    *Block
	// cursor is the loop the resolver desugared a cursor-protocol for
	// into, which the checker and the lowering run instead; unexported so
	// that tree walks see only the source's nodes.
	cursor *Block
}

// Cursor is the desugared loop of a cursor-protocol for, or nil.
func (f *For) Cursor() *Block { return f.cursor }

// SetCursor records the desugared loop of a cursor-protocol for.
func (f *For) SetCursor(b *Block) { f.cursor = b }

// IndexKey is the key the index of `for i, x in xs` is declared under in
// the resolver's Decls (the element is declared under the For itself).
func (f *For) IndexKey() any { return &f.VarPos }

// While is `while cond { }`.
type While struct {
	Pos
	Cond Expr
	Body *Block
}

// If is `if cond { } else ...`.
type If struct {
	Pos
	Cond Expr
	Then *Block
	Else Stmt // *If or *Block or nil
}

// Return is `return [expr]`.
type Return struct {
	Pos
	Value Expr
}

// Break is `break`.
type Break struct{ Pos }

// Continue is `continue`.
type Continue struct{ Pos }

// Unsafe is `unsafe { }`.
type Unsafe struct {
	Pos
	Body *Block
}

// ProvideBind is one `cap = expr` binding in `provide { ... } { ... }`.
type ProvideBind struct {
	Pos
	Cap   *CapRef
	Value Expr
}

// Provide is `provide { cap = expr, ... } { body }`.
type Provide struct {
	Pos
	Binds []*ProvideBind
	Body  *Block
	// lowered holds the desugared block (temporary locals and scoped
	// borrows surrounding Body) that check and lower execute.
	lowered *Block
}

// Lowered returns the desugared block of a provide statement, or nil.
func (p *Provide) Lowered() *Block { return p.lowered }

// SetLowered records the desugared block of a provide statement.
func (p *Provide) SetLowered(b *Block) { p.lowered = b }

// ExprStmt is an expression used as a statement.
type ExprStmt struct {
	Pos
	X Expr
}

// Expr is an expression.
type Expr interface{ Node }

// IntLit is an integer literal; Suffix is the type suffix or "". Text is the
// literal's source text without any sign (digits, separators and suffix); it
// is empty for nodes not produced by the parser.
type IntLit struct {
	Pos
	Value  uint64
	Suffix string
	Neg    bool
	Text   string
}

// FloatLit is a float literal. Text is the literal's source text, as for IntLit.
type FloatLit struct {
	Pos
	Value  float64
	Suffix string
	Text   string
}

// StringLit is a string literal.
type StringLit struct {
	Pos
	Value string
}

// BoolLit is true/false.
type BoolLit struct {
	Pos
	Value bool
}

// Ident is a name reference.
type Ident struct {
	Pos
	Name string
}

// Qualified is `pkg.name` where pkg is an imported module.
type Qualified struct {
	Pos
	Pkg  string
	Name string
}

// FieldExpr is `x.name` (field access or method reference).
type FieldExpr struct {
	Pos
	X       Expr
	Name    string
	NamePos Pos
}

// IndexExpr is `x[a, b, ...]`: indexing with one expression, or a generic
// instantiation with type-like expressions (resolved later).
type IndexExpr struct {
	Pos
	X    Expr
	Args []Expr
}

// TypeArgExpr wraps a type that appeared in a generic argument list in
// expression position (for example `Box[[]u8]`), where it cannot be an
// ordinary expression.
type TypeArgExpr struct {
	Pos
	Type TypeExpr
}

// SliceExpr is `x[lo:hi]`; Lo/Hi may be nil.
type SliceExpr struct {
	Pos
	X      Expr
	Lo, Hi Expr
}

// Arg is a call argument; Out marks `out x`.
type Arg struct {
	Pos
	Out bool
	X   Expr
}

// CallExpr is `fn(args)`; Fn may be a FieldExpr for method calls.
type CallExpr struct {
	Pos
	Fn   Expr
	Args []*Arg
}

// Selector returns the field in x.f(...) or x.f[T](...). Resolution
// determines whether this names a method, a module function, or a field
// containing a callback. Fn retains the full span including any brackets.
func (c *CallExpr) Selector() *FieldExpr {
	fn := c.Fn
	if index, ok := fn.(*IndexExpr); ok {
		fn = index.X
	}
	field, _ := fn.(*FieldExpr)
	return field
}

// Binary is a binary operation.
type Binary struct {
	Pos
	Op   string
	L, R Expr
}

// Unary is `-x` or `!x`.
type Unary struct {
	Pos
	Op string
	X  Expr
}

// Try is `x?`.
type Try struct {
	Pos
	X Expr
}

// Move is `move x`.
type Move struct {
	Pos
	Name string
}

// ClosureExpr is `|params| expr` or `|params| { ... }`: a non-escaping
// closure, typed by the closure parameter it is passed to. Expr is the
// expression form as written (kept for formatting); the resolver gives both
// forms a Body (a return of Expr, or Expr as a statement when the closure
// returns nothing).
type ClosureExpr struct {
	Pos
	Params []*Param // Type may be nil (taken from the parameter type)
	Expr   Expr
	Body   *Block
}

// Copy is `copy(x)`.
type Copy struct {
	Pos
	X Expr
}

// Take is `take(place)`.
type Take struct {
	Pos
	Place Expr
}

// Replace is `replace(place, v)`.
type Replace struct {
	Pos
	Place Expr
	Value Expr
}

// Drop is `drop(x)`.
type Drop struct {
	Pos
	Name string
}

// TrapExpr is `trap()`.
type TrapExpr struct{ Pos }

// ConvExpr is `u64(x)` (checked conversion) or `truncate[u8](x)`.
type ConvExpr struct {
	Pos
	To       string
	X        Expr
	Truncate bool
}

// FieldInit is `name: expr` in a struct literal.
type FieldInit struct {
	Pos
	Name    string
	NamePos Pos
	Value   Expr
}

// StructLit is `T { f: v }`.
type StructLit struct {
	Pos
	Type   *TypeName
	Fields []*FieldInit
}

// ArrayLit is `[e1, e2, ...]`: a fixed array of its elements' common type.
type ArrayLit struct {
	Pos
	Elems []Expr
}

// RangeExpr is `lo..hi`.
type RangeExpr struct {
	Pos
	Lo, Hi Expr
}

// UnitLit is `()`.
type UnitLit struct{ Pos }

// Paren is `(x)`.
type Paren struct {
	Pos
	X Expr
}
