package resolve

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/lexer"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/target"
	"github.com/dshills/kern/std"
)

type cachedStdLex struct {
	file  *source.File
	toks  []lexer.Token
	diags []diag.Diagnostic
}

var (
	preludeDebugOnce  sync.Once
	preludeDebugCache cachedStdLex
	preludeRelOnce    sync.Once
	preludeRelCache   cachedStdLex
	stdLexCache       sync.Map // string -> *cachedStdLex
)

func cachedPrelude(release bool) *cachedStdLex {
	build := func(rel bool) cachedStdLex {
		b, err := std.Read("core")
		if err != nil {
			panic("prelude missing: " + err.Error())
		}
		drop := []byte("//@release")
		if rel {
			drop = []byte("//@debug")
		}
		lines := bytes.SplitAfter(b, []byte("\n"))
		for _, ln := range lines {
			if bytes.HasSuffix(bytes.TrimRight(ln, "\r\n"), drop) {
				for i := range bytes.TrimRight(ln, "\r\n") {
					ln[i] = ' '
				}
			}
		}
		joined := bytes.Join(lines, nil)
		toks, lerrs := lexer.Lex(joined)
		if len(lerrs) > 0 {
			panic("prelude does not lex: " + lerrs[0].Msg)
		}
		return cachedStdLex{
			file: &source.File{Name: "std/core.kern", Bytes: joined},
			toks: toks,
		}
	}
	if release {
		preludeRelOnce.Do(func() { preludeRelCache = build(true) })
		return &preludeRelCache
	}
	preludeDebugOnce.Do(func() { preludeDebugCache = build(false) })
	return &preludeDebugCache
}

func cachedStd(name string) (*cachedStdLex, bool) {
	if v, ok := stdLexCache.Load(name); ok {
		return v.(*cachedStdLex), true
	}
	b, ok := StdSource(name)
	if !ok {
		return nil, false
	}
	actual, _ := stdLexCache.LoadOrStore(name, lexStd(name, b))
	return actual.(*cachedStdLex), true
}

func lexStd(name string, b []byte) *cachedStdLex {
	f := &source.File{Name: "std/" + name + ".kern", Bytes: b}
	toks, errs := lexer.Lex(b)
	entry := &cachedStdLex{file: f, toks: toks}
	for _, e := range errs {
		entry.diags = append(entry.diags, diag.New("SYNTAX", f.Name, diag.Span{Start: e.Start, End: e.End}, "%s", e.Msg))
	}
	return entry
}

// StdModules are the embedded standard-library modules beyond the prelude,
// loaded when a file imports "std/<name>" (spec/types.md §1).
var StdModules = func() []string {
	var names []string
	for _, name := range std.Names() {
		if name != "core" {
			names = append(names, name)
		}
	}
	return names
}()

// StdSource returns the text of an embedded std module (std/<name>.kern).
func StdSource(name string) ([]byte, bool) {
	b, err := std.Read(name)
	return b, err == nil
}

// loadStd parses and collects an embedded std module and the std modules
// it imports, in dependency order; bodies are resolved by the caller once
// every module's declarations are known.
func (r *resolver) loadStd(name string, stack map[string]bool) *Module {
	if m, ok := r.prog.Modules[name]; ok {
		return m
	}
	// countTypeNames has already parsed every reachable standard module.
	af := r.stdFiles[name]
	if af == nil || stack[name] {
		return nil
	}
	stack[name] = true
	for _, imp := range af.Imports {
		if strings.HasPrefix(imp.Path, "std/") {
			r.loadStd(imp.Path[4:], stack)
			if len(r.prog.Diags) > 0 {
				return nil
			}
		}
	}
	m := newModule(name)
	m.Std = true
	m.Files = []*ast.File{af}
	r.prog.Modules[name] = m
	r.collect(m)
	if len(r.prog.Diags) > 0 {
		return nil
	}
	r.stdLoaded = append(r.stdLoaded, m)
	return m
}

// Resolve parses the prelude and resolves the given files as one module,
// for a debug build.
func Resolve(files []*source.File) *Program { return ResolveFor(files, false) }

// ResolveFor is Resolve for a debug or a release build: the two differ only
// in the prelude's mode lines (Prelude).
func ResolveFor(files []*source.File, release bool) *Program {
	return ResolveForTarget(files, release, "")
}

// ResolveForTarget applies the selected target's integer and layout rules
// before resolving any declaration, including the implicit prelude.
func ResolveForTarget(files []*source.File, release bool, triple string) *Program {
	return ResolveWithTokensForTarget(files, release, nil, triple)
}

// ResolveWithTokens reuses discovery's lexical work while keeping the
// AST and resolution state local to this invocation.
func ResolveWithTokens(files []*source.File, release bool, tokens parser.TokenCache) *Program {
	return ResolveWithTokensForTarget(files, release, tokens, "")
}

// ResolveWithTokensForTarget shares only target-independent lexing work.
func ResolveWithTokensForTarget(files []*source.File, release bool, tokens parser.TokenCache, triple string) *Program {
	return resolveFiles(files, release, tokens, nil, triple)
}

// ResolveBody refreshes declarations and resolves only the top-level function
// whose braces still match span. The caller must establish that everything
// outside those braces is unchanged from a clean check. A nil function means
// the caller must fall back. This partial program cannot be lowered.
func ResolveBody(files []*source.File, tokens parser.TokenCache, file string, span ast.Pos) (*Program, *ast.FuncDecl) {
	return ResolveBodyForTarget(files, tokens, file, span, "")
}

// ResolveBodyForTarget performs the same focused check under the given target.
func ResolveBodyForTarget(files []*source.File, tokens parser.TokenCache, file string, span ast.Pos, triple string) (*Program, *ast.FuncDecl) {
	focus := &bodyRequest{file: file, span: span}
	prog := resolveFiles(files, false, tokens, focus, triple)
	return prog, focus.fn
}

type bodyRequest struct {
	file string
	span ast.Pos
	fn   *ast.FuncDecl
}

func resolveFiles(files []*source.File, release bool, tokens parser.TokenCache, focus *bodyRequest, triple string) *Program {
	sizes := files
	if focus != nil {
		sizes = nil // do not reserve expression tables for the whole project
	}
	prog := &Program{Target: target.Canonical(triple), Modules: map[string]*Module{}, Info: newInfo(sizes), Sources: files}
	r := &resolver{prog: prog}
	core := r.loadPrelude(release)
	prog.Core = core
	prog.Modules["core"] = core
	// Files are grouped by module (spec/types.md §1: one directory is one
	// module; a request may carry several directories). Files in one
	// directory must agree on the module name (MODULE_MISMATCH).
	type modFiles struct{ mod *Module }
	byName := map[string]*modFiles{}
	var order []string
	byDir := map[string]string{}
	for _, f := range files {
		af, ds := tokens.Parse(f)
		prog.Diags = append(prog.Diags, ds...)
		if af == nil {
			continue
		}
		dir := filepath.Dir(f.Name)
		if prev, ok := byDir[dir]; ok && prev != af.Module {
			prog.Diags = append(prog.Diags, diag.New("MODULE_MISMATCH", f.Name, diag.Span{Start: af.Start, End: af.Start + 6}, "file declares module %q, expected %q", af.Module, prev))
			continue
		}
		byDir[dir] = af.Module
		mf, ok := byName[af.Module]
		if !ok {
			mf = &modFiles{mod: newModule(af.Module)}
			byName[af.Module] = mf
			order = append(order, af.Module)
		}
		mf.mod.Files = append(mf.mod.Files, af)
	}
	if len(prog.Diags) > 0 || len(order) == 0 {
		return prog
	}
	// dependency order: a module is resolved after the modules it imports
	resolved := map[string]bool{"core": true}
	var sorted []string
	var visit func(name string, stack map[string]bool)
	visit = func(name string, stack map[string]bool) {
		if resolved[name] || stack[name] {
			return
		}
		stack[name] = true
		for _, f := range byName[name].mod.Files {
			for _, imp := range f.Imports {
				alias := imp.Path[strings.LastIndex(imp.Path, "/")+1:]
				if _, ok := byName[alias]; ok {
					visit(alias, stack)
				}
			}
		}
		resolved[name] = true
		sorted = append(sorted, name)
	}
	for _, name := range order {
		visit(name, map[string]bool{})
	}
	// the main module: the one that declares main, else the last one given
	mainName := order[len(order)-1]
	for _, name := range order {
		for _, f := range byName[name].mod.Files {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Name == "main" {
					mainName = name
				}
			}
		}
	}
	// which type names more than one module declares, before any is made
	own := map[string][]*ast.File{}
	for name, mf := range byName {
		own[name] = mf.mod.Files
	}
	r.countTypeNames(own)
	if len(prog.Diags) > 0 {
		diag.Sort(prog.Diags)
		return prog
	}
	// embedded std modules the program imports, declarations first
	for _, name := range sorted {
		for _, f := range byName[name].mod.Files {
			for _, imp := range f.Imports {
				if strings.HasPrefix(imp.Path, "std/") && imp.Path != "std/core" {
					if _, user := byName[imp.Path[4:]]; !user {
						r.loadStd(imp.Path[4:], map[string]bool{})
						if len(prog.Diags) > 0 {
							return prog
						}
					}
				}
			}
		}
	}
	for _, m := range r.stdLoaded {
		r.checkBodies(m)
		if len(prog.Diags) > 0 {
			diag.Sort(prog.Diags)
			return prog
		}
	}
	for _, name := range sorted {
		m := byName[name].mod
		prog.Modules[name] = m
		r.collect(m)
		if len(prog.Diags) > 0 {
			return prog
		}
		if len(m.Globals) != 0 && prog.Info.FuncValues == nil {
			prog.Info.FuncValues = make(map[string][]ast.Expr)
		}
	}
	prog.Main = byName[mainName].mod
	if focus != nil {
		for _, name := range sorted {
			m := byName[name].mod
			for _, f := range m.Files {
				if f.Name != focus.file {
					continue
				}
				for _, d := range f.Decls {
					fn, ok := d.(*ast.FuncDecl)
					if ok && fn.Body != nil && fn.Body.Pos == focus.span && prog.Info.Funcs[fn] != nil {
						r.checkFunc(m, f.Name, prog.Info.Funcs[fn], nil)
						if !prog.Info.usesAccessConstant() {
							focus.fn = fn
						}
						diag.Sort(prog.Diags)
						return prog
					}
				}
			}
		}
		return prog
	}
	for _, name := range sorted {
		r.checkBodies(byName[name].mod)
	}
	diag.Sort(prog.Diags)
	return prog
}

type resolver struct {
	spawnTarget      ast.Expr // named function the worker runs, if any
	globalSyms       map[*GlobalDecl]*Symbol
	prog             *Program
	core             *Module
	stdLoaded        []*Module // embedded std modules collected so far, bodies pending
	deferConstraints bool
	pending          []pendingConstraint
	pendingFFI       []pendingFFI
	pendingPacked    []pendingPacked
	// names counts, for each type name, the modules of the program that
	// declare it (countTypeNames); stdFiles holds the library modules
	// parsed while counting, which loadStd then uses.
	names    typeNames
	stdFiles map[string]*ast.File
	// unsafeSeen guards Program.UnsafeUses against a body checked twice
	unsafeSeen map[UnsafeUse]bool
}

// unsafeUse records an unsafe operation of the program's own source,
// one a place and kind: a body checked twice, or two reasons for one
// expression to be unsafe, are one use.
func (c *fnCtx) unsafeUse(pos ast.Pos, foreign bool) {
	if c.m == nil || c.m.Std {
		return
	}
	u := UnsafeUse{File: c.file, Pos: pos, Foreign: foreign}
	if c.r.unsafeSeen == nil {
		c.r.unsafeSeen = map[UnsafeUse]bool{}
	}
	if c.r.unsafeSeen[u] {
		return
	}
	c.r.unsafeSeen[u] = true
	c.r.prog.UnsafeUses = append(c.r.prog.UnsafeUses, u)
}

// typeNames says which type names more than one module of a program
// declares: in the prelude, in how many library modules, in how many of
// the program's own.
type typeNames struct {
	core      map[string]bool
	std, user map[string]int
}

// qualified reports whether module m's declaration of the type `name`
// prints with its module. The prelude's never does, so every name a
// program without a clash sees is the bare one, as before. A library
// module's does when the prelude or another library module of the program
// declares the name; one of the program's own does when any other module
// declares it.
func (n *typeNames) qualified(m *Module, core *Module, name string) bool {
	switch {
	case m == core:
		return false
	case m.Std:
		return n.core[name] || n.std[name] > 1
	}
	others := n.std[name] + n.user[name] - 1
	if n.core[name] {
		others++
	}
	return others > 0
}

// typeDeclNames lists the struct and union names a file declares.
func typeDeclNames(f *ast.File) []string {
	var out []string
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.StructDecl:
			out = append(out, d.Name)
		case *ast.UnionDecl:
			out = append(out, d.Name)
		}
	}
	return out
}

// countTypeNames fills r.names for a program whose own modules are
// `user`: the prelude's names, those of every library module the program
// will load (the modules loadStd reaches from the same imports, parsed
// here once and kept for it), and the program's own. It runs before any
// of them is collected, so that a declaration knows from the start
// whether its name is its own.
func (r *resolver) countTypeNames(user map[string][]*ast.File) {
	r.names = typeNames{core: map[string]bool{}, std: map[string]int{}, user: map[string]int{}}
	r.stdFiles = map[string]*ast.File{}
	for _, f := range r.core.Files {
		for _, n := range typeDeclNames(f) {
			r.names.core[n] = true
		}
	}
	var std func(name string)
	std = func(name string) {
		if _, done := r.stdFiles[name]; done {
			return
		}
		entry, ok := cachedStd(name)
		if !ok {
			return
		}
		// Remember failures too, so a shared dependency is diagnosed once.
		r.stdFiles[name] = nil
		if len(entry.diags) != 0 {
			r.prog.Diags = append(r.prog.Diags, entry.diags...)
			return
		}
		af, ds := parser.ParseTokens(entry.file, entry.toks, parser.Options{AllowBodyless: true})
		if len(ds) > 0 {
			r.prog.Diags = append(r.prog.Diags, ds...)
			return
		}
		r.stdFiles[name] = af
		seen := map[string]bool{}
		for _, n := range typeDeclNames(af) {
			if !seen[n] {
				seen[n] = true
				r.names.std[n]++
			}
		}
		for _, imp := range af.Imports {
			if strings.HasPrefix(imp.Path, "std/") && imp.Path != "std/core" {
				std(imp.Path[4:])
			}
		}
	}
	for _, files := range user {
		seen := map[string]bool{}
		for _, f := range files {
			for _, n := range typeDeclNames(f) {
				if !seen[n] {
					seen[n] = true
					r.names.user[n]++
				}
			}
			for _, imp := range f.Imports {
				// as ResolveFor loads them: a module of the program's own
				// under a library module's name stands in for it
				if strings.HasPrefix(imp.Path, "std/") && imp.Path != "std/core" {
					if _, own := user[imp.Path[4:]]; !own {
						std(imp.Path[4:])
					}
				}
			}
		}
	}
}

// pendingPacked is an instantiation of a packed generic struct whose fields
// are checked for an inline Atomic once every declaration is resolved.
type pendingPacked struct {
	file string
	pos  ast.Pos
	n    *Named
}

type pendingFFI struct {
	file string
	fd   *FuncDecl
}

type pendingConstraint struct {
	file     string
	pos      ast.Pos
	t        Type
	tp       *TypeParamType
	bindings map[string]Type
}

func (r *resolver) errorf(code diag.Code, file string, pos ast.Pos, format string, args ...any) {
	r.prog.Diags = append(r.prog.Diags, diag.New(code, file, diag.Span{Start: pos.Start, End: pos.End}, format, args...))
}

// fix attaches a machine-applicable edit to the diagnostic just reported.
func (r *resolver) fix(ops ...diag.StructuredEditOp) {
	if n := len(r.prog.Diags); n > 0 {
		r.prog.Diags[n-1].Fix = &diag.StructuredEdit{Ops: ops}
	}
}

// PreludeSource returns the text of the embedded prelude (std/core.kern)
// for a debug build.
func PreludeSource() []byte { return Prelude(false) }

// Prelude returns the prelude text for a debug or a release build. A line
// ending in //@debug is kept in debug builds only and one ending in
// //@release in release builds only (handles carry identity tags in debug
// builds alone, spec §5.6); the other mode's lines become spaces, so every
// offset, and with it every span, is the same in both texts.
func Prelude(release bool) []byte {
	return bytes.Clone(cachedPrelude(release).file.Bytes)
}

func (r *resolver) loadPrelude(release bool) *Module {
	p := cachedPrelude(release)
	af, ds := parser.ParseTokens(p.file, p.toks, parser.Options{AllowBodyless: true})
	if len(ds) > 0 {
		panic("prelude does not parse: " + ds[0].Message)
	}
	core := newModule("core")
	core.Std = true
	core.Files = []*ast.File{af}
	r.core = core
	r.collect(core)
	if len(r.prog.Diags) > 0 {
		panic("prelude does not resolve: " + r.prog.Diags[0].Message)
	}
	// the library containers have bodies (kern code over the raw-pointer core)
	r.checkBodies(core)
	if len(r.prog.Diags) > 0 {
		d := r.prog.Diags[0]
		panic(fmt.Sprintf("prelude does not resolve: %s (%s at %d-%d)", d.Message, d.Code, d.Span.Start, d.Span.End))
	}
	return core
}

// collect gathers declarations of a module in two passes: names, then
// signatures and fields (which may refer to any name).
func (r *resolver) collect(m *Module) {
	// These entries participate in unqualified lookup only. A qualified
	// lookup must also check the declaring module to avoid re-exporting
	// the prelude through every import.
	if m != r.core {
		for name, t := range r.core.Types {
			m.Types[name] = t
		}
		for name, i := range r.core.Ifaces {
			m.Ifaces[name] = i
		}
		for name, c := range r.core.Caps {
			m.Caps[name] = c
		}
		for name, f := range r.core.Funcs {
			m.Funcs[name] = f
		}
	}
	type pending struct {
		file string
		decl ast.Decl
	}
	var caps, impls, funcs, consts, asserts []pending
	var globals []pending
	for _, f := range m.Files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.StructDecl:
				if r.dup(m, f.Name, d.Name, d.Pos) {
					continue
				}
				m.Types[d.Name] = &TypeDecl{Kind: KindStruct, Name: d.Name, Module: m.Name, Std: m.Std, Qualified: r.names.qualified(m, r.core, d.Name), Pos: d.Pos, NoCopy: d.NoCopy, Packed: d.Packed, View: d.View, Methods: map[string]*FuncDecl{}, Impls: map[*InterfaceDecl]bool{}, AST: d}
			case *ast.UnionDecl:
				if r.dup(m, f.Name, d.Name, d.Pos) {
					continue
				}
				m.Types[d.Name] = &TypeDecl{Kind: KindUnion, Name: d.Name, Module: m.Name, Std: m.Std, Qualified: r.names.qualified(m, r.core, d.Name), Pos: d.Pos, Methods: map[string]*FuncDecl{}, Impls: map[*InterfaceDecl]bool{}, AST: d}
			case *ast.InterfaceDecl:
				if r.dup(m, f.Name, d.Name, d.Pos) {
					continue
				}
				m.Ifaces[d.Name] = &InterfaceDecl{AST: d, Name: d.Name, Module: m.Name, Pos: d.Pos, Methods: map[string]*FuncDecl{}}
			case *ast.CapDecl:
				caps = append(caps, pending{f.Name, d})
			case *ast.ImplDecl:
				impls = append(impls, pending{f.Name, d})
			case *ast.FuncDecl:
				funcs = append(funcs, pending{f.Name, d})
			case *ast.ConstDecl:
				consts = append(consts, pending{f.Name, d})
			case *ast.GlobalDecl:
				globals = append(globals, pending{f.Name, d})
			case *ast.AssertDecl:
				asserts = append(asserts, pending{f.Name, d})
			}
		}
	}
	// imports
	for _, f := range m.Files {
		for _, imp := range f.Imports {
			alias := imp.Path[strings.LastIndex(imp.Path, "/")+1:]
			mod := r.prog.Modules[alias]
			if mod == nil && m.Std && strings.HasPrefix(imp.Path, "std/") {
				mod = r.loadStd(alias, map[string]bool{})
			}
			if mod != nil {
				m.Imports[alias] = mod
			} else if alias != "core" {
				r.errorf("NAME_UNRESOLVED", f.Name, imp.Pos, "module %q is not available", imp.Path)
			}
		}
	}
	// second pass: type parameters of every declaration, so that fields may
	// refer to generic types declared later
	for _, f := range m.Files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.StructDecl:
				if td := m.Types[d.Name]; td != nil && td.AST == d {
					td.TypeParams = newTypeParams(d.TypeParams, d.Name)
				}
			case *ast.UnionDecl:
				if td := m.Types[d.Name]; td != nil && td.AST == d {
					td.TypeParams = newTypeParams(d.TypeParams, d.Name)
				}
			case *ast.InterfaceDecl:
				if id := m.Ifaces[d.Name]; id != nil && id.AST == d {
					id.TypeParams = newTypeParams(d.TypeParams, d.Name)
				}
			}
		}
	}
	// third pass: fields, variants and interface methods; constraint checks
	// on instantiations are deferred until implementations and marker
	// assertions have been collected
	r.deferConstraints = true
	for _, f := range m.Files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.StructDecl:
				td := m.Types[d.Name]
				if td == nil || td.AST != d {
					continue
				}
				sc := r.typeScope(m, td.TypeParams)
				r.bindConstraints(m, f.Name, sc, d.TypeParams, td.TypeParams)
				for _, fl := range d.Fields {
					td.Fields = append(td.Fields, &FieldDecl{Name: fl.Name, Type: r.noClosure(f.Name, fl.Pos, r.resolveType(m, f.Name, sc, fl.Type), "field "+fl.Name+" stores a closure"), Pos: fl.Pos})
				}
			case *ast.UnionDecl:
				td := m.Types[d.Name]
				if td == nil || td.AST != d {
					continue
				}
				sc := r.typeScope(m, td.TypeParams)
				r.bindConstraints(m, f.Name, sc, d.TypeParams, td.TypeParams)
				if len(d.Variants) > 65536 {
					r.errorf("TYPE_TOO_MANY_VARIANTS", f.Name, d.Pos, "union %s has %d variants", d.Name, len(d.Variants))
				}
				for i, v := range d.Variants {
					vd := &VariantDecl{Name: v.Name, Index: i, Pos: v.Pos}
					for _, fl := range v.Fields {
						vd.Fields = append(vd.Fields, &FieldDecl{Name: fl.Name, Type: r.noClosure(f.Name, fl.Pos, r.resolveType(m, f.Name, sc, fl.Type), "variant "+v.Name+" stores a closure"), Pos: fl.Pos})
					}
					td.Variants = append(td.Variants, vd)
				}
			case *ast.InterfaceDecl:
				id := m.Ifaces[d.Name]
				if id == nil || id.AST != d {
					continue
				}
				sc := r.typeScope(m, id.TypeParams)
				r.bindConstraints(m, f.Name, sc, d.TypeParams, id.TypeParams)
				selfT := &TypeParamType{Name: "Self", Owner: d.Name}
				sc.vars["Self"] = &Symbol{Kind: SymTypeParam, Name: "Self", TParam: selfT}
				for _, fn := range d.Methods {
					fd := r.funcSig(m, f.Name, sc, fn, nil, selfT, id.TypeParams)
					fd.Iface = id
					fd.RecvIface = id
					if _, dup := id.Methods[fn.Name]; dup {
						r.errorf("NAME_DUPLICATE", f.Name, fn.Pos, "method %s declared twice", fn.Name)
					}
					id.Methods[fn.Name] = fd
					id.Order = append(id.Order, fn.Name)
				}
			}
		}
	}
	for _, p := range caps {
		d := p.decl.(*ast.CapDecl)
		if r.dup(m, p.file, d.Name, d.Pos) {
			continue
		}
		id := r.lookupIface(m, p.file, d.Iface)
		if id == nil {
			continue
		}
		args := r.interfaceArgs(m, p.file, r.typeScope(m, nil), d.Iface, id)
		m.Caps[d.Name] = &CapDecl{Name: d.Name, Module: m.Name, Edit: d.Edit, Iface: id, Args: args, Pos: d.Pos, File: p.file, AST: d}
	}
	for _, p := range funcs {
		d := p.decl.(*ast.FuncDecl)
		if r.dup(m, p.file, d.Name, d.Pos) {
			continue
		}
		sc := r.typeScope(m, nil)
		fd := r.funcSig(m, p.file, sc, d, nil, nil, nil)
		m.Funcs[d.Name] = fd
		r.prog.Info.Funcs[d] = fd
	}
	for _, p := range globals {
		d := p.decl.(*ast.GlobalDecl)
		if r.dup(m, p.file, d.Name, d.Pos) {
			continue
		}
		g := &GlobalDecl{Name: d.Name, Module: m.Name, Type: r.resolveType(m, p.file, r.typeScope(m, nil), d.Type), Pos: d.Pos}
		init, ok := globalInit(g.Type, d.Value, r.prog.Target)
		if !IsCopy(g.Type) || !ok {
			r.errorf("TLS_INVALID_DECL", p.file, d.Pos, "thread_local %s requires a Copy type and a literal or zero() initializer", d.Name)
			continue
		}
		g.Init = init
		m.Globals[d.Name] = g
	}
	for _, p := range consts {
		d := p.decl.(*ast.ConstDecl)
		if r.dup(m, p.file, d.Name, d.Pos) {
			continue
		}
		m.Consts[d.Name] = &ConstDecl{Name: d.Name, Module: m.Name, Type: r.resolveType(m, p.file, r.typeScope(m, nil), d.Type), Value: d.Value, Pos: d.Pos}
	}
	for _, p := range impls {
		r.collectImpl(m, p.file, p.decl.(*ast.ImplDecl))
	}
	for _, p := range asserts {
		d := p.decl.(*ast.AssertDecl)
		td := m.Types[d.Type.Name]
		if td == nil || td.Module != m.Name {
			r.errorf("NAME_UNRESOLVED", p.file, d.Type.Pos, "assert must name a type declared in this module")
			continue
		}
		conds, ok := r.assertConds(p.file, td, d)
		if !ok {
			continue
		}
		switch d.Marker {
		case "Send":
			td.AssertSend, td.AssertSendIf = true, conds
		case "Share":
			td.AssertShare, td.AssertShareIf = true, conds
		case "Interior":
			if len(conds) > 0 {
				r.errorf("NAME_UNRESOLVED", p.file, d.Where[0].Pos, "an Interior assertion takes no where clause: a type either has interior mutability or has not")
				continue
			}
			td.AssertInterior = true
		default:
			r.errorf("NAME_UNRESOLVED", p.file, d.Pos, "unknown marker %s", d.Marker)
		}
	}
	r.deferConstraints = false
	for _, pc := range r.pending {
		r.checkConstraints(pc.file, pc.pos, pc.t, pc.tp, pc.bindings)
	}
	r.pending = nil
	// a packed struct lays its fields out without padding, so an Atomic held
	// inline would lose the natural alignment its instructions need (§4.1)
	for _, f := range m.Files {
		for _, d := range f.Decls {
			sd, ok := d.(*ast.StructDecl)
			if !ok || !sd.Packed {
				continue
			}
			td := m.Types[sd.Name]
			if td == nil || td.AST != sd {
				continue
			}
			for _, fl := range td.Fields {
				if containsAtomic(fl.Type, map[string]bool{}) {
					r.errorf("TYPE_PACKED_ATOMIC", f.Name, fl.Pos, "field %s of packed struct %s holds an Atomic, which must keep its natural alignment", fl.Name, sd.Name)
				}
			}
		}
	}
	for _, pp := range r.pendingPacked {
		r.checkPacked(pp.file, pp.pos, pp.n)
	}
	r.pendingPacked = nil
	for _, pf := range r.pendingFFI {
		r.checkFFI(pf.file, pf.fd)
	}
	r.pendingFFI = nil
}

// globalInit validates a thread_local initializer: an integer, float or bool
// literal of the declared type, or zero().
func globalInit(t Type, e ast.Expr, triple string) (any, bool) {
	switch x := e.(type) {
	case *ast.IntLit:
		if IsFloat(t) && (x.Suffix == "" || x.Suffix == t.(*Prim).Name) {
			return IntegerFloat(x, t), true
		}
		if p, ok := t.(*Prim); ok && IsInteger(t) && (x.Suffix == "" || x.Suffix == p.Name) {
			if !fits(x, p.Name, triple) {
				return nil, false // out of the declared type's range
			}
			if x.Neg {
				return -int64(x.Value), true
			}
			return int64(x.Value), true // fits: at most the signed maximum, or an unsigned value whose bits are kept
		}
	case *ast.FloatLit:
		if p, ok := t.(*Prim); ok && IsFloat(t) && (x.Suffix == "" || x.Suffix == p.Name) {
			return x.Value, true
		}
	case *ast.Unary:
		if x.Op == "-" {
			if fl, ok := x.X.(*ast.FloatLit); ok {
				if p, ok := t.(*Prim); ok && IsFloat(t) && (fl.Suffix == "" || fl.Suffix == p.Name) {
					return -fl.Value, true
				}
			}
		}
	case *ast.BoolLit:
		if IsBool(t) {
			return x.Value, true
		}
	case *ast.CallExpr:
		if id, ok := x.Fn.(*ast.Ident); ok && id.Name == "zero" && len(x.Args) == 0 && IsZeroable(t) {
			return nil, true
		}
	}
	return nil, false
}

func (r *resolver) dup(m *Module, file, name string, pos ast.Pos) bool {
	if t, ok := m.Types[name]; ok && t.Module == m.Name {
		r.errorf("NAME_DUPLICATE", file, pos, "%s is already declared", name)
		return true
	}
	if i, ok := m.Ifaces[name]; ok && i.Module == m.Name {
		r.errorf("NAME_DUPLICATE", file, pos, "%s is already declared", name)
		return true
	}
	if c, ok := m.Caps[name]; ok && c.Module == m.Name {
		r.errorf("NAME_DUPLICATE", file, pos, "%s is already declared", name)
		return true
	}
	if f, ok := m.Funcs[name]; ok && f.Module == m.Name {
		r.errorf("NAME_DUPLICATE", file, pos, "%s is already declared", name)
		return true
	}
	if _, ok := m.Consts[name]; ok {
		r.errorf("NAME_DUPLICATE", file, pos, "%s is already declared", name)
		return true
	}
	if _, ok := m.Globals[name]; ok {
		r.errorf("NAME_DUPLICATE", file, pos, "%s is already declared", name)
		return true
	}
	return false
}

// lookupIface resolves an interface named as a constraint or in an impl:
// one of this module's, or an exported one of an imported module through
// its alias (`impl lib.Shape for Rect`, `T: lib.Shape`). It reports an
// unknown module, interface or private name and returns nil.
func (r *resolver) lookupIface(m *Module, file string, t *ast.TypeName) *InterfaceDecl {
	mod := m
	if t.Pkg != "" {
		im, ok := m.Imports[t.Pkg]
		if !ok {
			r.errorf("NAME_UNRESOLVED", file, t.Pos, "unknown module %s", t.Pkg)
			return nil
		}
		mod = im
	}
	id, ok := mod.Ifaces[t.Name]
	if !ok || (t.Pkg != "" && id.Module != mod.Name) {
		if t.Pkg != "" {
			r.errorf("NAME_UNRESOLVED", file, t.Pos, "unknown interface %s.%s", t.Pkg, t.Name)
		} else {
			r.errorf("NAME_UNRESOLVED", file, t.Pos, "unknown interface %s", t.Name)
		}
		return nil
	}
	if mod != m && !isExported(t.Name) && !mod.Std {
		r.errorf("NAME_PRIVATE", file, t.Pos, "%s.%s is private to module %s", t.Pkg, t.Name, mod.Name)
		return nil
	}
	r.prog.Info.IfaceNames[t] = id
	return id
}

// lookupCap resolves a capability reference (`clock` or `time.clock`),
// checking module visibility.
func (r *resolver) lookupCap(m *Module, file string, ref *ast.CapRef) *CapDecl {
	mod := m
	if ref.Pkg != "" {
		im, ok := m.Imports[ref.Pkg]
		if !ok {
			r.errorf("NAME_UNRESOLVED", file, ref.Pos, "unknown module %s", ref.Pkg)
			return nil
		}
		mod = im
	}
	cd, ok := mod.Caps[ref.Name]
	if !ok || (ref.Pkg != "" && cd.Module != mod.Name) {
		if ref.Pkg != "" {
			r.errorf("NAME_UNRESOLVED", file, ref.Pos, "unknown capability %s.%s", ref.Pkg, ref.Name)
		} else {
			r.errorf("NAME_UNRESOLVED", file, ref.Pos, "unknown capability %s", ref.Name)
		}
		return nil
	}
	if mod != m && !isExported(ref.Name) && !mod.Std {
		r.errorf("NAME_PRIVATE", file, ref.Pos, "%s.%s is private to module %s", ref.Pkg, ref.Name, mod.Name)
		return nil
	}
	return cd
}

// Declare the parameters before binding their constraints: a bound can
// mention a later parameter of the same declaration or an owner parameter.
func newTypeParams(tps []*ast.TypeParam, owner string) []*TypeParamType {
	var out []*TypeParamType
	for _, tp := range tps {
		out = append(out, &TypeParamType{Name: tp.Name, Owner: owner})
	}
	return out
}

func (r *resolver) bindConstraints(m *Module, file string, sc *scope, tps []*ast.TypeParam, params []*TypeParamType) {
	for i, tp := range tps {
		t := params[i]
		for _, c := range tp.Constraints {
			if c.Pkg == "" && (c.Name == "Copy" || c.Name == "Send" || c.Name == "Share") {
				if len(c.Args) != 0 {
					r.errorf("TYPE_ARITY", file, c.Pos, "%s takes no type arguments", c.Name)
				}
				t.Constraints = append(t.Constraints, &Constraint{Marker: c.Name})
			} else if id := r.lookupIface(m, file, c); id != nil {
				args := r.interfaceArgs(m, file, sc, c, id)
				if len(c.Args) == len(id.TypeParams) {
					t.Constraints = append(t.Constraints, &Constraint{Iface: id, Args: args})
				}
			}
		}
	}
}

// Interface names are not value types. Resolve the arguments in the
// caller's scope and check each one with all sibling arguments available.
func (r *resolver) interfaceArgs(m *Module, file string, sc *scope, name *ast.TypeName, id *InterfaceDecl) []Type {
	if len(name.Args) != len(id.TypeParams) {
		r.errorf("TYPE_ARITY", file, name.Pos, "%s expects %d type arguments, got %d", id.Name, len(id.TypeParams), len(name.Args))
		return nil
	}
	var args []Type
	for _, a := range name.Args {
		args = append(args, r.noClosure(file, a.Span(), r.resolveElement(m, file, sc, a), "a closure type cannot be a type argument"))
	}
	r.checkTypeArgs(file, name.Args, id.TypeParams, args)
	return args
}
