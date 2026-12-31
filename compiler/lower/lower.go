// Package lower translates the resolved, checked AST into the semantic IR
// (spec §7), specializing generic functions per instantiation (monomorphic
// IR, PLAN.md 1.1) and inserting the static destruction and access-end
// points recorded by the checker.
package lower

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/layout"
	"github.com/dshills/kern/compiler/resolve"
)

// preludeFile is the file name the resolver gives the prelude.
const preludeFile = "std/core.kern"

var _ = preludeFile

// Lower lowers a resolved program. Generic functions are lowered once per
// instantiation reachable from the main module's non-generic functions.
func Lower(prog *resolve.Program) (mod *ir.Module, diags []diag.Diagnostic) {
	return LowerWith(prog, Options{})
}

// Options are the lowering's extra inputs.
type Options struct {
	Incremental bool // retain typed instantiations and lowering dependencies for dev
	// Tests are the test functions of `kern test`, lowered as roots in
	// whatever module declares them and listed, in this order, as the
	// module's Tests (specs/test-command/SPEC.md R7).
	Tests []*ast.FuncDecl
	// Setup and Teardown are, by index of Tests, the setup and teardown
	// functions of each test's file or nil, lowered as roots and listed as
	// the module's TestSetup and TestTeardown (specs/test-runs R2).
	Setup, Teardown []*ast.FuncDecl
}

// LowerWith is Lower with extra roots.
func LowerWith(prog *resolve.Program, o Options) (mod *ir.Module, diags []diag.Diagnostic) {
	l := &lowerer{incremental: o.Incremental, prog: prog, info: prog.Info, mod: &ir.Module{Target: prog.Target, Name: prog.Main.Name, Files: sourceFiles(prog)}, done: map[string]*ir.Func{}, parent: map[string]string{}, dtorType: map[string]*resolve.Named{}}
	defer func() {
		if r := recover(); r != nil {
			if le, ok := r.(lowerError); ok {
				if le.code == "" {
					le.code, le.msg = "INTERNAL", "lowering: "+le.msg
				}
				l.diags = append(l.diags, diag.New(le.code, le.file, diag.Span{Start: le.pos.Start, End: le.pos.End}, "%s", le.msg))
				mod, diags = l.mod, l.diags
				return
			}
			panic(r)
		}
	}()
	// Roots: every non-generic function and method of the main module and
	// every destructor of a non-generic type.
	for _, f := range prog.Main.Files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				fd := l.info.Funcs[d]
				if fd != nil && len(fd.TypeParams) == 0 {
					l.request(fd, nil, f.Name)
				}
			case *ast.ImplDecl:
				for _, fn := range d.Funcs {
					fd := l.info.Funcs[fn]
					if fd != nil && len(fd.TypeParams) == 0 && len(fd.OwnerParams) == 0 {
						l.request(fd, nil, f.Name)
					}
				}
				if d.Destructor != nil {
					if self := l.info.Decls[d.Destructor]; self != nil {
						if n, ok := self.Type.(*resolve.Named); ok && len(n.Decl.TypeParams) == 0 {
							l.requestDestructor(n, f.Name)
						}
					}
				}
			}
		}
	}
	var tests, setups, teardowns []string
	root := func(d *ast.FuncDecl) string {
		if d == nil {
			return ""
		}
		fd := l.info.Funcs[d]
		if fd == nil {
			panic(lowerError{msg: "test function " + d.Name + " was not resolved", pos: d.Pos})
		}
		return l.request(fd, nil, "")
	}
	for i, d := range o.Tests {
		tests = append(tests, root(d))
		var su, td *ast.FuncDecl
		if i < len(o.Setup) {
			su = o.Setup[i]
		}
		if i < len(o.Teardown) {
			td = o.Teardown[i]
		}
		setups, teardowns = append(setups, root(su)), append(teardowns, root(td))
	}
	l.drain()
	l.mod.Tests = tests
	if len(o.Setup)+len(o.Teardown) > 0 {
		l.mod.TestSetup, l.mod.TestTeardown = setups, teardowns
	}
	if main := l.mod.Func(prog.Main.Name + ".main"); main != nil {
		l.mod.Entry = main.Name
	}
	return l.mod, l.diags
}

type lowerError struct {
	code diag.Code
	file string
	pos  ast.Pos
	msg  string
}

type lowerer struct {
	incremental bool
	versions    Versions
	original    *resolve.Info
	retained    map[string]*ir.Global
	evaluating  map[*resolve.ConstDecl]bool
	globals     map[*resolve.GlobalDecl]*ir.Global
	consts      map[*resolve.ConstDecl]*ir.Global // nil for a constant lowered as an expression
	folder      *resolve.ConstFolder
	prog        *resolve.Program
	info        *resolve.Info
	mod         *ir.Module
	done        map[string]*ir.Func
	queue       []*pending
	diags       []diag.Diagnostic
	// cur is the function being lowered; parent records which function
	// first requested each instantiation and dtorType the type whose
	// destructor an instantiation is, for the expanding-recursion check.
	cur      string
	parent   map[string]string
	dtorType map[string]*resolve.Named
	closures int // closure functions lowered so far (their names)
}

type pending struct {
	fd    *resolve.FuncDecl
	subst map[string]resolve.Type
	name  string
	file  string
	dtor  *resolve.Named
}

// mangle builds the IR name of a function instantiation.
func (l *lowerer) mangle(fd *resolve.FuncDecl, subst map[string]resolve.Type) string {
	var sb strings.Builder
	if fd.Module != "" && fd.Receiver == nil {
		sb.WriteString(fd.Module + ".")
	}
	if fd.Receiver != nil {
		sb.WriteString(fd.Receiver.QualName() + ".")
	}
	sb.WriteString(fd.Name)
	var params []*resolve.TypeParamType
	params = append(params, fd.OwnerParams...)
	params = append(params, fd.TypeParams...)
	if len(params) > 0 {
		var parts []string
		for _, tp := range params {
			if t, ok := subst[tp.Name]; ok {
				parts = append(parts, tp.Name+"="+t.String())
			}
		}
		if len(parts) > 0 {
			sb.WriteString("[" + strings.Join(parts, ",") + "]")
		}
	}
	return sb.String()
}

// global returns the IR global of a thread_local declaration, creating it once.
func (l *lowerer) global(g *resolve.GlobalDecl) *ir.Global {
	if l.globals == nil {
		l.globals = map[*resolve.GlobalDecl]*ir.Global{}
	}
	if x, ok := l.globals[g]; ok {
		return x
	}
	name := g.Module + "." + g.Name
	init := g.Init
	if v, ok := l.versions.values[name]; ok {
		init = v.Init
	}
	x := l.storage(name, g.Type, init, false)
	l.globals[g] = x
	return x
}

// constGlobal returns the read-only global that holds an aggregate
// constant, creating it once, or nil when the constant stays an expression
// lowered at each use: a scalar (a literal in the IR), a non-Copy type (a
// fresh value is moved at each use) or an initializer that does not fold.
// Through a global an array constant is built once, and `len(K)` and
// `K[i]` name one place, so the proof pass relates them.
func (l *lowerer) constGlobal(k *resolve.ConstDecl) *ir.Global {
	if l.consts == nil {
		l.consts = map[*resolve.ConstDecl]*ir.Global{}
		l.folder = resolve.NewConstFolderForTarget(l.prog.Target)
		if l.incremental {
			l.folder.Overrides = l.versions.values
			l.folder.References = make(map[*resolve.ConstDecl][]*resolve.ConstDecl)
		}
	}
	if x, ok := l.consts[k]; ok {
		return x
	}
	var g *ir.Global
	if aggregate(k.Type) && resolve.IsCopy(k.Type) {
		if m := l.prog.Modules[k.Module]; m != nil {
			if init, ok := l.folder.Fold(m, k); ok {
				g = l.storage(k.Module+"."+k.Name, k.Type, init, true)
			}
		}
	}
	l.consts[k] = g
	return g
}

// aggregate reports whether t is an array or a struct.
func aggregate(t resolve.Type) bool {
	switch x := t.(type) {
	case *resolve.Array:
		return true
	case *resolve.Named:
		return x.Decl.Kind == resolve.KindStruct
	}
	return false
}

// request schedules an instantiation and returns its IR name.
func (l *lowerer) request(fd *resolve.FuncDecl, subst map[string]resolve.Type, file string) string {
	name := l.mangle(fd, subst)
	l.dependency(name)
	if _, ok := l.done[name]; ok {
		return name
	}
	// the body is lowered against its own file: a library's embedded
	// source, or the user file that declares it (a caller in another file
	// or module names the callee by its file so that traps and the inliner's
	// same-file rule see the declaration's file, not the call's)
	library := l.prog.IsStd(fd.Module) && !fd.Intrinsic
	switch {
	case library:
		file = "std/" + fd.Module + ".kern"
	case fd.File != "":
		file = fd.File
	}
	f := &ir.Func{Name: name, Release: fd.Release, Contract: fd.Contract, Pos: fd.Pos, File: file, Extern: fd.Extern, Intrinsic: fd.Intrinsic, Library: library}
	if l.incremental {
		f.Instance = &ir.Instance{Decl: fd, Subst: subst, Root: l.cur == ""}
		if v, ok := l.versions.funcs[fd]; ok {
			f.Pos, f.Contract = v.Decl.Pos, v.Decl.Contract
		}
	}
	l.done[name] = f
	l.parent[name] = l.cur
	l.mod.Add(f)
	for _, p := range fd.Params {
		f.Params = append(f.Params, &ir.Local{Name: p.Name, Type: resolve.Subst(p.Type, subst), Conv: p.Conv})
	}
	for _, r := range fd.Ret {
		f.Rets = append(f.Rets, resolve.Subst(r, subst))
	}
	// every function with a body is lowered: the main module's, an imported
	// user module's and a library's (regression: an imported user module's
	// functions were declared with no body, so a call to one crashed the
	// interpreter and the backend)
	if fd.AST != nil && fd.AST.Body != nil {
		l.queue = append(l.queue, &pending{fd: fd, subst: subst, name: name, file: file})
	}
	return name
}

func (l *lowerer) requestDestructor(n *resolve.Named, file string) string {
	name := n.String() + ".destructor"
	l.dependency(name)
	if _, ok := l.done[name]; ok {
		return name
	}
	subst := map[string]resolve.Type{}
	for i, tp := range n.Decl.TypeParams {
		subst[tp.Name] = n.Args[i]
	}
	f := &ir.Func{Name: name, Pos: n.Decl.Pos}
	if l.incremental {
		f.Instance = &ir.Instance{Root: l.cur == ""}
	}
	f.Params = []*ir.Local{{Name: "self", Type: n, Conv: ast.ConvEdit}}
	l.done[name] = f
	l.parent[name] = l.cur
	l.dtorType[name] = n
	l.mod.Add(f)
	if !hasKernDestructor(n, l.prog.Main.Name) {
		f.Intrinsic = true
		return name
	}
	// The impl can live in a different file from the type. Keep the
	// declaration span and source file together, including at the cutoff.
	f.Pos = n.Decl.Destructor.Pos
	switch {
	case n.Decl.Std:
		file = "std/" + n.Decl.Module + ".kern"
		f.Library = true
	case n.Decl.DestructorFile != "":
		file = n.Decl.DestructorFile
	}
	f.File = file
	if l.expanding(n) {
		// an expanding recursive instantiation (A[T] whose destructor
		// reaches A[Option[T]], and so on): the chain is cut after
		// maxExpansion growing steps, as marker derivation cuts it. The
		// instantiation beyond the bound is not compiled: destroying a value
		// nested that deeply traps `unreachable` rather than leaking silently
		// This cutoff depends on the request chain. A different root
		// may need a real body here, so this module cannot be replayed.
		f.Instance = nil
		f.Entry = &ir.Block{Name: "entry", Instrs: []ir.Instr{&ir.Trap{Kind: "unreachable", Pos: f.Pos}}, Term: &ir.Unreachable{}}
		f.Blocks = []*ir.Block{f.Entry}
		f.Locals = []*ir.Local{f.Params[0]}
	} else {
		l.queue = append(l.queue, &pending{name: name, subst: subst, file: file, dtor: n})
	}
	return name
}

func (l *lowerer) drain() {
	for len(l.queue) > 0 {
		p := l.queue[0]
		l.queue = l.queue[1:]
		f := l.done[p.name]
		l.cur = p.name
		if p.dtor != nil {
			l.lowerDestructor(f, p)
			continue
		}
		if v, ok := l.versions.funcs[p.fd]; ok {
			prev := l.info
			l.info, p.fd = v.Info, v.Decl
			l.lowerFunc(f, p)
			l.info = prev
		} else {
			l.lowerFunc(f, p)
		}
	}
	l.cur = ""
}

// ---- per-function lowering context ----

type fnLower struct {
	outputs     map[*ir.Block][]outputPoint
	l           *lowerer
	f           *ir.Func
	file        string
	subst       map[string]resolve.Type
	cur         *ir.Block
	locals      map[*resolve.Symbol]*ir.Local
	accs        map[*resolve.Symbol]*ir.Value
	relOf       map[*ir.Value]releaseInfo // release obligations of access values
	loops       []*loopCtx
	unsafeDepth int
	fd          *resolve.FuncDecl
	frames      []*frame
	// closureAccs are the capture accesses opened by closure arguments of
	// the call being lowered; the call ends them with its other arguments
	closureAccs []*ir.Value
	// pendingAccs are the accesses that calls whose arguments are still
	// being evaluated have opened for their earlier arguments, oldest
	// first: the error path of a `?` in a later argument ends them
	pendingAccs []*ir.Value
	// held are the owned values that expressions in progress have
	// produced and nothing has consumed yet: the operands of a call or a
	// literal that were evaluated before a later operand. The error path
	// of a `?` in that later operand destroys them, newest first.
	held []heldValue
	// tied holds, for an access a call returned, the temporaries the
	// access is derived from: a temporary receiver (`make().as_view()`)
	// must outlive the access and is destroyed when it ends (spec §5.7:
	// every owned value is destroyed exactly once)
	tied map[*ir.Value][]*ir.Local
	// after holds, for an access a call returned, the argument accesses
	// with a release function that the call was given: the returned
	// access may be derived from them (`first(m.lock())`), so they end,
	// and their release functions run, when it does (Rule 5.3.5)
	after map[*ir.Value][]*ir.Value
}

// frame mirrors one checker scope: the symbols bound in it (whose exits the
// checker lists) and the IR-level temporaries the lowering created for it
// (subject accesses, owned subject temporaries, sequence accesses), which
// must be closed on every exit path after the symbols.
type frame struct {
	syms   map[*resolve.Symbol]bool
	accs   []*ir.Value
	temps  []*ir.Local
	late   []*ir.Value // accesses ended after the temporaries (scoped-spawn arguments, valid until the scope joins)
	isLoop bool
}

// frameOf returns the index of the frame that bound sym, or -1.
func (fl *fnLower) frameOf(sym *resolve.Symbol) int {
	for i := len(fl.frames) - 1; i >= 0; i-- {
		if fl.frames[i].syms[sym] {
			return i
		}
	}
	return -1
}

func (fl *fnLower) pushFrame() *frame {
	fr := &frame{syms: map[*resolve.Symbol]bool{}}
	fl.frames = append(fl.frames, fr)
	return fr
}

func (fl *fnLower) popFrame() { fl.frames = fl.frames[:len(fl.frames)-1] }

func (fl *fnLower) top() *frame { return fl.frames[len(fl.frames)-1] }

// bindSym records that sym belongs to the current frame.
func (fl *fnLower) bindSym(sym *resolve.Symbol) {
	if len(fl.frames) > 0 {
		fl.top().syms[sym] = true
	}
}

// exit emits, for the frames from the innermost down to index upto, the
// checker-listed symbol exits belonging to each frame followed by the
// frame's own temporaries. Symbols the lowering never saw are emitted last.
func (fl *fnLower) exit(list []*resolve.Symbol, upto int) {
	seen := map[*resolve.Symbol]bool{}
	for i := len(fl.frames) - 1; i >= upto && i >= 0; i-- {
		fr := fl.frames[i]
		for _, sym := range list {
			if fr.syms[sym] && !seen[sym] {
				seen[sym] = true
				fl.dropSym(sym, sym.Pos)
			}
		}
		for j := len(fr.accs) - 1; j >= 0; j-- {
			fl.endAccess(fr.accs[j])
		}
		for j := len(fr.temps) - 1; j >= 0; j-- {
			fl.emitDrop(ir.Place{Local: fr.temps[j]}, fr.temps[j].Type, ast.Pos{})
		}
		for j := len(fr.late) - 1; j >= 0; j-- {
			fl.endAccess(fr.late[j])
		}
	}
	for _, sym := range list {
		if !seen[sym] {
			fl.dropSym(sym, sym.Pos)
		}
	}
}

// loopFrame returns the index of the innermost loop frame.
func (fl *fnLower) loopFrame() int {
	for i := len(fl.frames) - 1; i >= 0; i-- {
		if fl.frames[i].isLoop {
			return i
		}
	}
	return 0
}

type releaseInfo struct {
	fn   string
	recv *ir.Value
}

type loopCtx struct {
	breakBlk, continueBlk *ir.Block
	unsafeDepth           int
}

func (fl *fnLower) fail(pos ast.Pos, format string, args ...any) {
	panic(lowerError{file: fl.file, pos: pos, msg: fmt.Sprintf(format, args...)})
}

func (fl *fnLower) ty(t resolve.Type) resolve.Type { return resolve.Subst(t, fl.subst) }

func (fl *fnLower) typeOf(e ast.Expr) resolve.Type {
	t := fl.l.info.Types[e]
	if t == nil {
		return &resolve.Unit{}
	}
	return fl.ty(t)
}

func (fl *fnLower) newBlock(name string) *ir.Block {
	b := &ir.Block{ID: len(fl.f.Blocks), Name: name}
	fl.f.Blocks = append(fl.f.Blocks, b)
	return b
}

func (fl *fnLower) newValue(t resolve.Type) *ir.Value {
	v := &ir.Value{ID: fl.f.NumValues, Type: t}
	fl.f.NumValues++
	return v
}

func (fl *fnLower) newTemp(t resolve.Type) *ir.Local {
	loc := &ir.Local{ID: len(fl.f.Locals), Name: fmt.Sprintf("t%d", len(fl.f.Locals)), Type: t, Temp: true}
	fl.f.Locals = append(fl.f.Locals, loc)
	return loc
}

func (fl *fnLower) emit(in ir.Instr) {
	if fl.cur == nil {
		fl.cur = fl.newBlock("dead")
	}
	fl.cur.Instrs = append(fl.cur.Instrs, in)
}

func (fl *fnLower) terminate(t ir.Term) {
	if fl.cur != nil && fl.cur.Term == nil {
		fl.cur.Term = t
	}
	fl.cur = nil
}

func (fl *fnLower) local(sym *resolve.Symbol) *ir.Local {
	if loc, ok := fl.locals[sym]; ok {
		return loc
	}
	loc := &ir.Local{ID: len(fl.f.Locals), Name: sym.Name, Type: fl.ty(sym.Type), Conv: sym.Conv, DeclID: sym.ID}
	if sym.Kind == resolve.SymLocal {
		loc.Conv = ast.ConvValue
	}
	fl.f.Locals = append(fl.f.Locals, loc)
	fl.locals[sym] = loc
	return loc
}

func (l *lowerer) lowerFunc(f *ir.Func, p *pending) {
	fl := &fnLower{l: l, f: f, file: p.file, subst: p.subst, locals: map[*resolve.Symbol]*ir.Local{}, accs: map[*resolve.Symbol]*ir.Value{}, relOf: map[*ir.Value]releaseInfo{}, fd: p.fd}
	entry := fl.newBlock("entry")
	f.Entry = entry
	fl.cur = entry
	fl.pushFrame()
	// parameters are the first locals, bound to their symbols
	for i, pd := range p.fd.Params {
		sym := l.info.Decls[pd]
		loc := f.Params[i]
		loc.ID = len(f.Locals)
		f.Locals = append(f.Locals, loc)
		if sym != nil {
			loc.DeclID = sym.ID
			fl.locals[sym] = loc
			fl.bindSym(sym)
			if pd.Conv == ast.ConvView || pd.Conv == ast.ConvEdit {
				// The receiver declaration stores the bare owner type. Its
				// open access must carry the same permission as other access
				// parameters so slices of its fields retain edit permission.
				ty := fl.ty(pd.Type)
				if pd.Self {
					ty = &resolve.Access{Edit: pd.Conv == ast.ConvEdit, Elem: ty}
				}
				v := fl.newValue(ty)
				fl.emit(&ir.AccessBegin{Dst: v, Edit: pd.Conv == ast.ConvEdit, Place: ir.Place{Local: loc}, Pos: pd.Pos})
				fl.accs[sym] = v
			}
		}
	}
	fl.block(p.fd.AST.Body)
	if fl.cur != nil {
		// fallthrough end: parameter drops recorded by the checker
		fl.exit(l.info.Drops[p.fd.AST], 0)
		if len(f.Rets) == 0 {
			fl.terminate(&ir.Ret{})
		} else {
			fl.terminate(&ir.Unreachable{})
		}
	}
	fl.lowerOutputs()
	sortBlocks(f)
}

func (l *lowerer) lowerDestructor(f *ir.Func, p *pending) {
	n := p.dtor
	d := n.Decl.Destructor
	fl := &fnLower{l: l, f: f, file: p.file, subst: p.subst, locals: map[*resolve.Symbol]*ir.Local{}, accs: map[*resolve.Symbol]*ir.Value{}, relOf: map[*ir.Value]releaseInfo{}, fd: &resolve.FuncDecl{Name: "destructor"}}
	entry := fl.newBlock("entry")
	f.Entry = entry
	fl.cur = entry
	loc := f.Params[0]
	loc.ID = 0
	f.Locals = append(f.Locals, loc)
	fl.pushFrame()
	if self := l.info.Decls[d]; self != nil {
		loc.DeclID = self.ID
		fl.locals[self] = loc
		fl.bindSym(self)
		v := fl.newValue(&resolve.Access{Edit: true, Elem: n})
		fl.emit(&ir.AccessBegin{Dst: v, Edit: true, Place: ir.Place{Local: loc}, Pos: d.Pos})
		fl.accs[self] = v
	}
	fl.block(d.Body)
	if fl.cur != nil {
		fl.terminate(&ir.Ret{})
	}
	sortBlocks(f)
}

func sortBlocks(f *ir.Func) {
	sort.SliceStable(f.Blocks, func(i, j int) bool { return f.Blocks[i].ID < f.Blocks[j].ID })
}

// dropSym emits the access end (with release) or drop for one symbol.
func (fl *fnLower) dropSym(sym *resolve.Symbol, pos ast.Pos) {
	if sym.Kind == resolve.SymAccess {
		if v, ok := fl.accs[sym]; ok {
			fl.endAccess(v)
		}
		return
	}
	if t := fl.ty(sym.Type); resolve.IsCopy(t) || isClosure(t) {
		return // nothing to destroy: a closure parameter is its function and environment
	}
	loc := fl.local(sym)
	fl.emitDrop(ir.Place{Local: loc}, loc.Type, pos)
}

// isClosure reports a closure type (spec §4): second-class, never owned.
func isClosure(t resolve.Type) bool {
	ft, ok := t.(*resolve.Func)
	return ok && ft.Closure
}

// emitDrop emits a Drop and schedules the destructor of every main-module
// type it may run.
func (fl *fnLower) emitDrop(p ir.Place, t resolve.Type, pos ast.Pos) {
	fl.requestDestructors(t, map[string]bool{})
	fl.emit(&ir.Drop{Place: p, Type: t, Pos: pos})
}

func (fl *fnLower) requestDestructors(t resolve.Type, path map[string]bool) {
	switch x := t.(type) {
	case *resolve.Array:
		fl.requestDestructors(x.Elem, path)
	case *resolve.Named:
		key := x.String()
		if path[key] || expansionDepth(path, x.Decl) > 8 {
			// a cycle, or an expanding recursive instantiation (A[T]
			// containing A[Option[T]]): bounded as in marker derivation
			return
		}
		path[key] = true
		defer delete(path, key)
		if x.Decl.Destructor != nil && hasKernDestructor(x, fl.l.prog.Main.Name) {
			fl.l.requestDestructor(x, fl.file)
		}
		args := typeArgs(x)
		for _, f := range x.Decl.Fields {
			fl.requestDestructors(resolve.Subst(f.Type, args), path)
		}
		for _, v := range x.Decl.Variants {
			for _, f := range v.Fields {
				fl.requestDestructors(resolve.Subst(f.Type, args), path)
			}
		}
	}
}

func typeArgs(n *resolve.Named) map[string]resolve.Type {
	m := map[string]resolve.Type{}
	for i, tp := range n.Decl.TypeParams {
		if i < len(n.Args) {
			m[tp.Name] = n.Args[i]
		}
	}
	return m
}

// endAccess closes an access value, calling its release function first when
// it has one.
func (fl *fnLower) endAccess(v *ir.Value) {
	if v == nil {
		return
	}
	if rel, ok := fl.relOf[v]; ok {
		// the obligation is the same on every exit path, so it is kept
		fl.emit(&ir.AccessEnd{Access: v, Release: rel.fn, Recv: rel.recv})
	} else {
		fl.emit(&ir.AccessEnd{Access: v})
	}
	// the accesses v was derived from, newest first: release functions
	// run in the reverse of the order their accesses were made in
	for i := len(fl.after[v]) - 1; i >= 0; i-- {
		fl.endAccess(fl.after[v][i])
	}
	fl.dropTied(v)
}

// endAfter makes the accesses end when the access v does.
func (fl *fnLower) endAfter(v *ir.Value, accs []*ir.Value) {
	if len(accs) == 0 {
		return
	}
	if fl.after == nil {
		fl.after = map[*ir.Value][]*ir.Value{}
	}
	fl.after[v] = append(fl.after[v], accs...)
}

// heldValue is an owned value in flight: an SSA value, or a temporary
// that already holds one.
type heldValue struct {
	val *ir.Value
	tmp *ir.Local
}

// hold records an operand's value until the expression that evaluated it
// consumes it (release). A value that needs no destruction is not held.
func (fl *fnLower) hold(v *ir.Value) {
	if v == nil || resolve.IsCopy(v.Type) || isClosure(v.Type) {
		return
	}
	switch v.Type.(type) {
	case *resolve.Named, *resolve.Array:
		fl.held = append(fl.held, heldValue{val: v})
	}
}

// holdTemp is hold for a temporary that holds an owned value.
func (fl *fnLower) holdTemp(tmp *ir.Local) { fl.held = append(fl.held, heldValue{tmp: tmp}) }

// release forgets the values held since mark: their expression has them.
func (fl *fnLower) release(mark int) { fl.held = fl.held[:mark] }

// dropHeld destroys every held value, newest first, on a path that
// leaves the function. The table is kept: the other path goes on.
func (fl *fnLower) dropHeld() {
	for i := len(fl.held) - 1; i >= 0; i-- {
		h := fl.held[i]
		tmp := h.tmp
		if tmp == nil {
			tmp = fl.newTemp(h.val.Type)
			fl.emit(&ir.Store{Place: ir.Place{Local: tmp}, Src: h.val})
			fl.emit(&ir.Init{Place: ir.Place{Local: tmp}})
		}
		fl.emitDrop(ir.Place{Local: tmp}, tmp.Type, ast.Pos{})
	}
}

// dropTied destroys the temporaries that live as long as the access v,
// which has just ended. An access can end on several exit paths; each
// emits its own drops, so the table is kept.
func (fl *fnLower) dropTied(v *ir.Value) {
	ts := fl.tied[v]
	for i := len(ts) - 1; i >= 0; i-- {
		fl.emitDrop(ir.Place{Local: ts[i]}, ts[i].Type, ast.Pos{})
	}
}

// tie makes the temporaries live as long as the access v.
func (fl *fnLower) tie(v *ir.Value, temps []*ir.Local) {
	if len(temps) == 0 {
		return
	}
	if fl.tied == nil {
		fl.tied = map[*ir.Value][]*ir.Local{}
	}
	fl.tied[v] = append(fl.tied[v], temps...)
}

func fieldIndex(n *resolve.Named, name string) int {
	for i, f := range n.Decl.Fields {
		if f.Name == name {
			return i
		}
	}
	return -1
}

var _ = fmt.Sprintf

// expansionDepth counts the instantiations of decl on the current path.
func expansionDepth(path map[string]bool, decl *resolve.TypeDecl) int {
	n := 0
	prefix := decl.Name + "["
	for k := range path {
		if k == decl.Name || strings.HasPrefix(k, prefix) {
			n++
		}
	}
	return n
}

// hasKernDestructor reports whether n's destructor is kern code to lower: a
// destructor of the main module, or of a non-opaque prelude type (the
// containers); the runtime destroys the opaque library objects.
func hasKernDestructor(n *resolve.Named, main string) bool {
	if n.Decl.Destructor == nil {
		return false
	}
	if n.Decl.Module == main || !n.Decl.Std {
		return true // declared in kern by the program's own modules
	}
	return !layout.Opaque(n) // a library type, unless the runtime provides it
}

// maxExpansion bounds the growing instantiations of one declaration along
// a destructor request chain (the bound marker derivation uses).
const maxExpansion = 8

// expanding reports whether requesting n's destructor from the function
// being lowered continues an expanding recursion: along the chain of
// functions that requested one another, more than maxExpansion destructors
// of the same declaration with a strictly smaller type (A[T] before
// A[Option[T]]). Finite nesting (Box[Box[u64]] destroying Box[u64]) shrinks
// along the chain and is never cut.
func (l *lowerer) expanding(n *resolve.Named) bool {
	depth := nestingDepth(n)
	grown := 0
	seen := map[string]bool{}
	for cur := l.cur; cur != "" && !seen[cur]; cur = l.parent[cur] {
		seen[cur] = true
		if t := l.dtorType[cur]; t != nil && t.Decl == n.Decl && nestingDepth(t) < depth {
			grown++
			if grown > maxExpansion {
				return true
			}
		}
	}
	return false
}

// nestingDepth is the maximum bracket depth of a type's name.
func nestingDepth(t resolve.Type) int {
	depth, max := 0, 0
	for _, c := range t.String() {
		switch c {
		case '[':
			depth++
			if depth > max {
				max = depth
			}
		case ']':
			depth--
		}
	}
	return max
}

const closureMarker = "$closure"

// closure lowers a closure expression (spec §4): its body becomes a
// function of its own whose first parameters are the captured accesses
// (view or edit, as the resolver classified them) and whose remaining
// parameters are the closure's; the value is a MakeClosure over accesses
// opened here on the captured places, which the enclosing call ends.
func (fl *fnLower) closure(x *ast.ClosureExpr) operand {
	info := fl.l.info.Closures[x]
	if info == nil {
		fl.fail(x.Pos, "unresolved closure")
	}
	ft := fl.ty(info.Type).(*resolve.Func)
	fl.l.closures++
	name := fmt.Sprintf("%s"+closureMarker+"%d", fl.f.Name, fl.l.closures)
	cf := &ir.Func{Name: name, Pos: x.Pos, File: fl.file, Closure: true, Captures: len(info.Captures), Rets: append([]resolve.Type(nil), ft.Ret...)}
	var caps []*ir.Value
	for _, cp := range info.Captures {
		at := fl.captureType(cp)
		loc := &ir.Local{Name: cp.Sym.Name, Type: at, Conv: ast.ConvView}
		if cp.Edit {
			loc.Conv = ast.ConvEdit
		}
		cf.Params = append(cf.Params, loc)
		v := fl.newValue(at)
		fl.emit(&ir.AccessBegin{Dst: v, Edit: cp.Edit, Place: fl.symPlace(cp.Sym), Pos: cp.Ident.Pos})
		caps = append(caps, v)
	}
	for i, sym := range info.Params {
		fp := ft.Params[i]
		cf.Params = append(cf.Params, &ir.Local{Name: sym.Name, Type: fp.Type, Conv: fp.Conv})
	}
	fl2 := &fnLower{l: fl.l, f: cf, file: fl.file, subst: fl.subst, locals: map[*resolve.Symbol]*ir.Local{}, accs: map[*resolve.Symbol]*ir.Value{}, relOf: map[*ir.Value]releaseInfo{}, fd: fl.fd}
	entry := fl2.newBlock("entry")
	cf.Entry = entry
	fl2.cur = entry
	fl2.pushFrame()
	for i, cp := range info.Captures {
		loc := cf.Params[i]
		loc.ID = len(cf.Locals)
		cf.Locals = append(cf.Locals, loc)
		fl2.locals[cp.Sym] = loc
		v := fl2.newValue(loc.Type)
		fl2.emit(&ir.AccessBegin{Dst: v, Edit: cp.Edit, Place: ir.Place{Local: loc}, Pos: x.Pos})
		fl2.accs[cp.Sym] = v
	}
	for j, sym := range info.Params {
		loc := cf.Params[len(info.Captures)+j]
		loc.DeclID = sym.ID
		loc.ID = len(cf.Locals)
		cf.Locals = append(cf.Locals, loc)
		fl2.locals[sym] = loc
		fl2.bindSym(sym)
		if loc.Conv == ast.ConvView || loc.Conv == ast.ConvEdit {
			v := fl2.newValue(loc.Type)
			fl2.emit(&ir.AccessBegin{Dst: v, Edit: loc.Conv == ast.ConvEdit, Place: ir.Place{Local: loc}, Pos: sym.Pos})
			fl2.accs[sym] = v
		}
	}
	fl2.block(x.Body)
	if fl2.cur != nil {
		fl2.exit(fl.l.info.Drops[x], 0)
		if len(cf.Rets) == 0 {
			fl2.terminate(&ir.Ret{})
		} else {
			fl2.terminate(&ir.Unreachable{})
		}
	}
	sortBlocks(cf)
	if fl.l.incremental {
		cf.Instance = &ir.Instance{}
		fl.l.dependency(name)
	}
	fl.l.done[name] = cf
	fl.l.parent[name] = fl.l.cur
	fl.l.mod.Add(cf)
	v := fl.newValue(ft)
	fl.emit(&ir.MakeClosure{Dst: v, Name: name, Captures: caps, Pos: x.Pos})
	fl.closureAccs = append(fl.closureAccs, caps...)
	return operand{val: v}
}

// captureType is the access type a captured symbol is passed as: an
// access to its value, a sequence access when the symbol is itself a
// sequence view or edit.
func (fl *fnLower) captureType(cp *resolve.Capture) *resolve.Access {
	t := fl.ty(cp.Sym.Type)
	a := &resolve.Access{Elem: t, Edit: cp.Edit}
	if sl, ok := t.(*resolve.Slice); ok {
		a.Seq = true
		a.Elem = sl.Elem
	}
	return a
}

// symPlace is the place a symbol denotes in this function: the access it
// holds (a binding or an access parameter) or its own slot.
func (fl *fnLower) symPlace(sym *resolve.Symbol) ir.Place {
	if acc, ok := fl.accs[sym]; ok {
		return ir.Place{Access: acc}
	}
	return ir.Place{Local: fl.local(sym)}
}

// sourceFiles is the module's line tables: one per source file of the
// program, in the order given.
func sourceFiles(prog *resolve.Program) []ir.SourceFile {
	out := make([]ir.SourceFile, 0, len(prog.Sources))
	for _, f := range prog.Sources {
		out = append(out, ir.SourceFile{Name: f.Name, LineStarts: ir.LineStartsOf(f.Bytes), Size: len(f.Bytes)})
	}
	return out
}
