package resolve

import (
	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

// TypeKind distinguishes struct and union declarations.
type TypeKind int

// Type kinds.
const (
	KindStruct TypeKind = iota
	KindUnion
)

// FieldDecl is a struct field or a union variant field (Name may be "").
type FieldDecl struct {
	Name string
	Type Type // may mention the declaring type's TypeParamTypes
	Pos  ast.Pos
}

// BodyParams are the owner's parameters as the body sees them when a where
// clause adds bounds to them. Each is a copy of one in OwnerParams.
func (f *FuncDecl) BodyParams() []*TypeParamType { return f.bodyParams }

// VariantDecl is a union variant.
type VariantDecl struct {
	Name   string
	Fields []*FieldDecl
	Index  int
	Pos    ast.Pos
}

// TypeDecl is a resolved struct or union declaration.
type TypeDecl struct {
	Kind                                    TypeKind
	Name                                    string
	Module                                  string
	Std                                     bool // declared by a standard-library module (core or std/*)
	Pos                                     ast.Pos
	TypeParams                              []*TypeParamType
	Fields                                  []*FieldDecl   // struct
	Variants                                []*VariantDecl // union
	NoCopy                                  bool
	Packed                                  bool
	View                                    bool
	Destructor                              *ast.Destructor
	DestructorFile                          string                    // the source file of the impl that declares the destructor
	Methods                                 map[string]*FuncDecl      // inherent and interface methods by name
	Impls                                   map[*InterfaceDecl]bool   // interfaces implemented
	implArgs                                map[*InterfaceDecl][]Type // arguments expressed in the declaring type's parameters
	AssertSend, AssertShare, AssertInterior bool
	// Qualified marks a declaration whose name another module of the
	// program declares too: it prints with its module (QualName), so that
	// what is keyed on a type's printed name (a method's lowered name, a
	// destructor's, an instantiation's, the backend's type and glue names)
	// tells the two apart. Set when the declaration is made (typeNames).
	Qualified bool
	// AssertSendIf and AssertShareIf are the conditions of `unsafe assert
	// Send for T where P: M, ...`: the asserted marker holds for an
	// instantiation only when every listed parameter's argument has the
	// listed marker (rule 5.5.1). Empty: the assertion is unconditional.
	AssertSendIf, AssertShareIf []AssertCond
	AST                         ast.Decl
}

// AssertCond is one condition of a marker assertion: the type's parameter
// at index Param must have Marker ("Copy", "Send" or "Share").
type AssertCond struct {
	Param  int
	Marker string
}

// InterfaceDecl is a resolved interface.
type InterfaceDecl struct {
	AST        *ast.InterfaceDecl
	Name       string
	Module     string
	Pos        ast.Pos
	TypeParams []*TypeParamType
	Methods    map[string]*FuncDecl
	Order      []string
}

// CapDecl is a resolved `capability name: [edit] Iface` declaration.
type CapDecl struct {
	Name   string
	Module string
	Edit   bool
	Iface  *InterfaceDecl
	Args   []Type
	Pos    ast.Pos
	File   string
	AST    *ast.CapDecl
}

// FuncDecl is a resolved function, method or extern declaration.
type FuncDecl struct {
	Name               string
	Module             string
	Pos                ast.Pos
	TypeParams         []*TypeParamType // own type params (user-written followed by synthetic capability params)
	ExplicitTypeParams int              // count of user-written TypeParams before synthetic capability params
	OwnerParams        []*TypeParamType // enclosing impl/type params
	Params             []*ParamDecl
	Needs              []*CapDecl // declared capabilities needed by this function (matched by trailing Params)
	Ret                []Type
	Release            string
	Where              []*TypeParamType // where-clause bounds on the owner's type parameters, checked at each call
	bodyParams         []*TypeParamType // the owner's parameters as the body sees them: with the where-clause bounds
	Contract           *ast.Contract
	Extern             string
	Receiver           *TypeDecl // non-nil for methods
	RecvIface          *InterfaceDecl
	Iface              *InterfaceDecl // the interface this declaration is a method signature of: a call through a constraint dispatches to the implementing method
	Intrinsic          bool           // declared without body in the prelude
	AST                *ast.FuncDecl
	Type               *Func  // function type with receiver as first param when a method
	File               string // the source file of the declaration (its body is lowered against it)
}

// QualName is the name a type prints with: its own, or with its module
// when another module of the program declares a type of that name.
func (d *TypeDecl) QualName() string {
	if d.Qualified {
		return d.Module + "." + d.Name
	}
	return d.Name
}

// ParamDecl is one resolved parameter.
type ParamDecl struct {
	Name    string
	Conv    ast.Conv
	Type    Type // for receivers: the receiver type (Named or TypeParamType)
	Self    bool
	Pos     ast.Pos
	NamePos ast.Pos
}

// ConstDecl is a resolved constant.
type ConstDecl struct {
	Name   string
	Module string
	Type   Type
	Value  ast.Expr
	Pos    ast.Pos
}

// GlobalDecl is a resolved thread_local declaration. Init is the constant
// initializer: an integer, a float, a bool, or nil for zero().
type GlobalDecl struct {
	Name   string
	Module string
	Type   Type
	Init   any
	Pos    ast.Pos
}

// Module is a resolved module.
type Module struct {
	Name    string
	Types   map[string]*TypeDecl
	Ifaces  map[string]*InterfaceDecl
	Caps    map[string]*CapDecl
	Funcs   map[string]*FuncDecl
	Consts  map[string]*ConstDecl
	Globals map[string]*GlobalDecl
	Files   []*ast.File
	Imports map[string]*Module // alias -> module
	// Std marks a module of the standard library (the implicit prelude
	// `core`, and the embedded `std/*` modules loaded on import): every
	// declaration is exported, bodyless functions are runtime intrinsics,
	// and its bodies are library code (traps report the user-level call).
	Std bool
}

// IsStd reports whether the named module is part of the standard library.
func (p *Program) IsStd(name string) bool {
	m, ok := p.Modules[name]
	return ok && m.Std
}

func newModule(name string) *Module {
	return &Module{
		Name:    name,
		Types:   map[string]*TypeDecl{},
		Ifaces:  map[string]*InterfaceDecl{},
		Caps:    map[string]*CapDecl{},
		Funcs:   map[string]*FuncDecl{},
		Consts:  map[string]*ConstDecl{},
		Globals: map[string]*GlobalDecl{},
		Imports: map[string]*Module{},
	}
}

// Program is the result of resolving a set of files plus the prelude.
type Program struct {
	Target  string // canonical triple, empty for the default native target
	Core    *Module
	Main    *Module
	Modules map[string]*Module
	Diags   []diag.Diagnostic
	// Typing results for the checker.
	Info *Info
	// Sources are the program's own files as given, by name, for the line
	// tables a trap's line and column come from (specs/runtime RE1).
	Sources []*source.File
	// UnsafeUses are the unsafe operations of Rule 6.4 that the program's
	// own source holds, each once: the places where the checker reports
	// UNSAFE_OP_OUTSIDE_UNSAFE when they stand outside `unsafe`, recorded
	// wherever they stand (specs/cost-gate/SPEC.md §2.4).
	UnsafeUses []UnsafeUse
}

// UnsafeUse is one unsafe operation in the program's source: a call of
// an imported extern "C" function (Foreign), or any other operation of
// Rule 6.4 (a call of an enumerated unsafe operation, a field of a packed
// struct, an imported extern "C" function used as a value).
type UnsafeUse struct {
	File    string
	Pos     ast.Pos
	Foreign bool
}

// Info records per-node resolution results.
type Info struct {
	Types map[ast.Expr]Type // type of every typed expression
	// ImportedConsts records `mod.Name` field expressions that denote an
	// imported constant, for the lowering.
	ImportedConsts map[*ast.FieldExpr]*ConstDecl
	Idents         map[*ast.Ident]*Symbol // resolved identifiers
	Calls          map[*ast.CallExpr]*CallInfo
	Funcs          map[*ast.FuncDecl]*FuncDecl
	Decls          map[any]*Symbol   // declaring nodes (ShortDecl, VarDecl, *ParamDecl, *ast.Destructor, name positions) -> symbol
	Consts         map[ast.Expr]bool // expressions that are compile-time constants
	Fields         map[*ast.FieldExpr]*FieldDecl
	Variants       map[*ast.Arm]*VariantDecl
	Closures       map[*ast.ClosureExpr]*ClosureInfo
	// FuncInsts records, for a generic function used as a value with
	// explicit type arguments (`f[T]`), the argument bound to each of the
	// function's type parameters.
	FuncInsts map[*ast.IndexExpr]map[string]Type
	// StaticFuncs links a qualified callback to its declaration and
	// substitution. The key is the selector, including for lib.f[T]
	// and Type[Args].f[T] where the brackets form a separate AST node.
	StaticFuncs map[*ast.FieldExpr]*StaticFunc
	// FuncValues lists named functions used as values in each project file,
	// excluding direct calls and the function a spawn starts. Only collected
	// for the thread-local call graph.
	FuncValues map[string][]ast.Expr
	// Consumed maps a `move x` or `drop(x)` expression to the identifier
	// record the resolver made for its variable (an entry of Idents).
	Consumed map[ast.Expr]*ast.Ident
	// Drops records, per exit point, the symbols whose scope ends there in
	// destruction order: access bindings (AccessEnd, with release) and
	// owned locals/parameters that are initialized at that point (Drop).
	// Keys: *ast.Block (fallthrough end), *ast.Return, *ast.Try (error
	// path), *ast.Break, *ast.Continue, *ast.With (binding scope end),
	// *ast.FuncDecl / *ast.Destructor (parameter drops at the function's
	// fallthrough end), *ast.Assign (the previous value of a reassigned
	// whole variable).
	Drops map[any][]*Symbol
	// AssignDrop marks an assignment whose target is not a whole owned
	// variable (a field, an element, a place behind an edit access or a
	// returned projection) and holds an initialized value: the previous
	// value is destroyed before the store (Rule 5.1.9). Whole owned
	// variables are listed in Drops instead.
	AssignDrop map[*ast.Assign]bool
	// OwnedSubject marks with/match statements whose subject is an owned
	// value consumed by the statement (a temporary the lowering must own).
	OwnedSubject map[any]bool
	// TypeNames and IfaceNames record what each nominal type reference
	// denotes, for the editor's navigation (specs/editor-names).
	TypeNames  map[*ast.TypeName]*TypeDecl
	IfaceNames map[*ast.TypeName]*InterfaceDecl
	// CursorCalls are the cursor-method calls a cursor-protocol for was
	// desugared into, and CursorViews its getter bindings that bind views
	// (cursor_get, cursor_entry, not the _mut ones): the checker lets a
	// nested loop's cursor calls read a place a view binding has frozen
	// (specs/nested-cursor-loops).
	CursorCalls map[*ast.CallExpr]bool
	CursorViews map[*ast.With]bool
	// TwoPhase records the edit arguments of a call, by index with a
	// method's receiver as 0, whose reserved access the checker relied on
	// (Rule 5.4.3, specs/two-phase-edit): the lowering begins their access
	// after the other arguments are evaluated.
	TwoPhase map[TwoPhaseArg]bool
	// CapFields records qualified module-capability expressions (`time.clock`)
	// that resolve to a capability parameter or provided local symbol.
	CapFields map[*ast.FieldExpr]*Symbol
}

// TwoPhaseArg names one argument of a call.
type TwoPhaseArg struct {
	Call *ast.CallExpr
	Arg  int
}

func newInfo(files []*source.File) *Info {
	// Growing the expression tables repeatedly rehashes most of the AST.
	// Estimate one expression per ten bytes, capping the reservation so
	// long comments and string literals cannot force unbounded slack.
	n := 0
	for _, f := range files {
		n = min(n+len(f.Bytes)/10, 1<<17)
	}
	return &Info{
		Types:     make(map[ast.Expr]Type, n),
		Idents:    make(map[*ast.Ident]*Symbol, n/3),
		Calls:     make(map[*ast.CallExpr]*CallInfo, n/5),
		Consts:    make(map[ast.Expr]bool, n/4),
		FuncInsts: map[*ast.IndexExpr]map[string]Type{}, StaticFuncs: map[*ast.FieldExpr]*StaticFunc{},
		Funcs: map[*ast.FuncDecl]*FuncDecl{}, Decls: map[any]*Symbol{}, ImportedConsts: map[*ast.FieldExpr]*ConstDecl{},
		Fields: map[*ast.FieldExpr]*FieldDecl{}, Variants: map[*ast.Arm]*VariantDecl{}, Closures: map[*ast.ClosureExpr]*ClosureInfo{}, Consumed: map[ast.Expr]*ast.Ident{},
		Drops: map[any][]*Symbol{}, AssignDrop: map[*ast.Assign]bool{}, OwnedSubject: map[any]bool{},
		TypeNames: map[*ast.TypeName]*TypeDecl{}, IfaceNames: map[*ast.TypeName]*InterfaceDecl{},
		CursorCalls: map[*ast.CallExpr]bool{}, CursorViews: map[*ast.With]bool{}, TwoPhase: map[TwoPhaseArg]bool{},
		CapFields: map[*ast.FieldExpr]*Symbol{},
	}
}

// CallInfo describes a resolved call.
type CallInfo struct {
	Fn          *FuncDecl // nil for calls through function values and intrinsics
	Intrinsic   string    // "thread.spawn", "scope.spawn", "" otherwise
	TypeArgs    map[string]Type
	Method      bool        // receiver is Args' implicit first argument (the FieldExpr.X)
	Params      []FuncParam // instantiated parameter list (receiver first for methods)
	ExtraArgs   []*ast.Arg  // implicit capability arguments appended after source Args
	Ret         []Type
	Release     bool
	MultiAccess bool
}

// ClosureInfo describes a resolved closure expression (spec §4): its
// closure type, its parameter symbols, and the enclosing function's
// locals, parameters and bindings its body uses, each captured by view or,
// when the body writes, edits or moves through it, by edit.
type ClosureInfo struct {
	Type     *Func
	Params   []*Symbol
	Captures []*Capture
}

// Capture is one captured symbol; Ident is its first use in the body.
type Capture struct {
	Sym   *Symbol
	Edit  bool
	Ident *ast.Ident
}

// SymbolKind classifies a symbol.
type SymbolKind int

// Symbol kinds.
const (
	SymLocal  SymbolKind = iota // owned local variable (var/:=/arm-owned/match-move, and a match arm's or a for loop's Copy binding that is only read)
	SymParam                    // function parameter
	SymAccess                   // with/match/for binding holding an access
	SymFunc
	SymType
	SymConst
	SymGlobal
	SymModule
	SymTypeParam
)

// Symbol is a named entity.
type Symbol struct {
	Kind    SymbolKind
	Name    string
	Type    Type     // for locals/params/access bindings
	Conv    ast.Conv // for params and access bindings (view/edit/own/out)
	Pos     ast.Pos
	NamePos ast.Pos // exact token span of the declared identifier (locals, params, bindings)
	Func    *FuncDecl
	TDecl   *TypeDecl
	Iface   *InterfaceDecl
	Const   *ConstDecl
	Global  *GlobalDecl
	Module  *Module
	TParam  *TypeParamType
	ID      int
	File    string // declaring file (locals, parameters, bindings)
	// The four fields below serve a Copy binding: a match arm's binding of
	// a Copy payload field (specs/match-bindings) and a for loop's variable
	// of a Copy element (specs/for-bindings). Such a binding is a copy, a
	// SymLocal, until the arm or the loop body uses it as an edit; it is
	// then an access binding.
	//
	// CopyBound: a Copy binding with no edit use so far.
	// CopyEdit: the matched place, or the loop for this variable, is
	// editable.
	// Derived: the Copy binding this one is derived from (it is a nested
	// match's, a with's or a for's binding of a path of it), or nil.
	// EditUse: for a Copy binding that became an access binding, the span
	// of its edit use that starts first in the source; nil otherwise.
	CopyBound bool
	CopyEdit  bool
	Derived   *Symbol
	EditUse   *ast.Pos
	// ownedUses are the diagnostics a use of the binding as an owned local
	// (move, drop, an out argument) gets if the binding turns out to be an
	// access binding: reported when it is promoted.
	ownedUses []ownedUse
	// Access bindings: the root symbol and path they derive from (set by checker).
}

// ownedUse is a diagnostic held back until a Copy arm binding is known to
// be an access binding (Symbol.ownedUses).
type ownedUse struct {
	code diag.Code
	pos  ast.Pos
	msg  string
}
