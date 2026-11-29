package analysis

import (
	"sort"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// RootFault says why a name is not a valid root of the cost gate
// (specs/cost-gate/SPEC.md §2.1, R2), or RootOK. The values are in R2's
// order: the first condition that fails is the one reported.
type RootFault int

// The root faults, in the order they are tested.
const (
	RootOK        RootFault = iota
	RootNone                // no function has the name
	RootLibrary             // it is a function of the standard library
	RootAmbiguous           // more than one declaration has the name
	RootNoBody              // the declaration has no body
	RootInTest              // it is in a test file
	RootNotLive             // nothing the program runs reaches it
)

// Extent is the source a member of a reach is written in (§2.3): a
// closure's expression, or a function's or destructor's declaration.
// Function is the name of the declaration that holds it.
type Extent struct {
	File       string
	Start, End int
	Function   string
}

// Reach is what a root can reach (§2.2): the functions of the plain
// module that are members, the extents of the members written in the
// program's own source, and the names of the declarations those extents
// lie in, sorted, each once.
type Reach struct {
	Root      string
	Members   map[*ir.Func]bool
	Extents   []Extent
	Functions []string
}

// Function returns the name of the declaration a location belongs to
// when the location belongs to the reach (§2.3): its file is an extent's
// and its start lies within that extent.
func (r *Reach) Function(l diag.Loc) (string, bool) {
	for _, e := range r.Extents {
		if e.File == l.File && l.Span.Start >= e.Start && l.Span.Start < e.End {
			return e.Function, true
		}
	}
	return "", false
}

// reachDecl is one function or destructor declaration of the program,
// the standard library's included, as the source has it: found without
// the lowered module, so that a declaration nothing was lowered from (a
// generic no call instantiates, an imported foreign function) is known.
type reachDecl struct {
	name       string // §2.1's form
	file       string
	start, end int
	body       bool
	std        bool
	test       bool
	funcs      []*ir.Func // the functions lowered from it, closures apart
}

// reachEdges is what follows from one function with a body under rules
// (b), (c) and (d) of §2.2, and the types of the function values it calls
// through (rule (e)).
type reachEdges struct {
	to       []*ir.Func
	indirect []indirectCall
}

// indirectCall is the type of a function value a function calls through,
// with its bucket key, once per signature.
type indirectCall struct {
	t   *resolve.Func
	key string
}

// creation is a function whose value some instruction of the plain
// module creates, with the value's type.
type creation struct {
	fn *ir.Func
	t  *resolve.Func
}

// CallStructure is the plain module's call structure (§2.2) and the
// program's declarations: what Reach needs for any root. It is built
// once for a program.
type CallStructure struct {
	mod    *ir.Module
	decls  []*reachDecl
	byName map[string][]*reachDecl
	// declOf is the declaration each user function belongs to: a
	// closure's is the one its expression is written in
	declOf    map[*ir.Func]*reachDecl
	edges     map[*ir.Func]*reachEdges
	creations map[string][]creation // by the printed signature, a bucket only
	live      map[*ir.Func]bool
}

// NewCallStructure reads the call structure of plain, the program's
// module lowered at debug (no function is inlined or removed there), and
// the declarations of prog.
func NewCallStructure(prog *resolve.Program, plain *ir.Module) *CallStructure {
	cs := newCallStructure(plain)
	cs.indexDecls(prog)
	cs.attach()
	for _, f := range plain.Funcs {
		if len(f.Blocks) > 0 {
			cs.edges[f] = cs.edgesOf(f)
		}
	}
	var entries []*ir.Func
	if e := plain.Func(plain.Entry); e != nil {
		entries = append(entries, e)
	}
	for _, f := range plain.Funcs {
		if f.Extern != "" && len(f.Blocks) > 0 {
			entries = append(entries, f) // exported under the C ABI
		}
	}
	cs.live = cs.closure(entries)
	return cs
}

func newCallStructure(mod *ir.Module) *CallStructure {
	return &CallStructure{mod: mod, byName: map[string][]*reachDecl{}, declOf: map[*ir.Func]*reachDecl{}, edges: map[*ir.Func]*reachEdges{}, creations: map[string][]creation{}, live: map[*ir.Func]bool{}}
}

// addDecl enters a declaration in the index.
func (cs *CallStructure) addDecl(d *reachDecl) {
	cs.decls = append(cs.decls, d)
	cs.byName[d.name] = append(cs.byName[d.name], d)
}

// indexDecls lists every function and destructor declaration of prog
// with its name in §2.1's form: the module, a dot and the name for a
// function; the receiver type's printed name, a dot and the name for a
// method or a destructor.
func (cs *CallStructure) indexDecls(prog *resolve.Program) {
	var names []string
	for name := range prog.Modules {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, mn := range names {
		m := prog.Modules[mn]
		for _, f := range m.Files {
			test := strings.HasSuffix(f.Name, "_test.kern")
			add := func(name string, pos ast.Pos, body bool) {
				cs.addDecl(&reachDecl{name: name, file: f.Name, start: pos.Start, end: pos.End, body: body, std: m.Std, test: test})
			}
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					add(m.Name+"."+d.Name, d.Pos, d.Body != nil)
				case *ast.ImplDecl:
					owner := typeExprName(d.Target)
					if td := m.Types[owner]; td != nil {
						owner = td.QualName()
					}
					for _, fn := range d.Funcs {
						add(owner+"."+fn.Name, fn.Pos, fn.Body != nil)
					}
					if d.Destructor != nil {
						add(owner+".destructor", d.Destructor.Pos, true)
					}
				}
			}
		}
	}
}

// declAt returns the declaration of the program's own that holds a
// position of a file, or nil.
func (cs *CallStructure) declAt(file string, at int) *reachDecl {
	for _, d := range cs.decls {
		if !d.std && d.file == file && at >= d.start && at < d.end {
			return d
		}
	}
	return nil
}

// attach gives every user function of the plain module its declaration:
// by the file and position it was lowered from, and for a destructor by
// the type it destroys (the lowering gives a destructor its type's
// position, not its own).
func (cs *CallStructure) attach() {
	for _, f := range cs.mod.Funcs {
		if f.Library || f.Intrinsic {
			continue
		}
		var d *reachDecl
		if isDestructorName(f.Name) {
			if len(f.Params) == 1 {
				if n, ok := f.Params[0].Type.(*resolve.Named); ok && n.Decl.Destructor != nil && !n.Decl.Std {
					d = cs.declAt(n.Decl.DestructorFile, n.Decl.Destructor.Start)
				}
			}
		} else {
			d = cs.declAt(f.File, f.Pos.Start)
		}
		if d == nil {
			continue // made by the compiler: a destructor no source declares
		}
		cs.declOf[f] = d
		if !f.Closure {
			d.funcs = append(d.funcs, f)
		}
	}
}

func isDestructorName(name string) bool { return strings.HasSuffix(name, ".destructor") }

// edgesOf reads the edges of one function with a body.
func (cs *CallStructure) edgesOf(f *ir.Func) *reachEdges {
	e := &reachEdges{}
	seen := map[*ir.Func]bool{}
	add := func(name string) {
		if name == "" {
			return
		}
		if g := cs.mod.Func(name); g != nil && !seen[g] {
			seen[g] = true
			e.to = append(e.to, g)
		}
	}
	drops := func(t resolve.Type) {
		for _, g := range destructorsOf(cs.mod, t) {
			if !seen[g] {
				seen[g] = true
				e.to = append(e.to, g)
			}
		}
	}
	created := func(name string, dst *ir.Value) {
		add(name)
		g := cs.mod.Func(name)
		if g == nil || dst == nil {
			return
		}
		if ft, ok := dst.Type.(*resolve.Func); ok {
			key := signatureKey(ft)
			cs.creations[key] = append(cs.creations[key], creation{g, ft})
		}
	}
	for _, b := range f.Blocks {
		for _, in := range b.Instrs {
			switch i := in.(type) {
			case *ir.Call:
				if i.Fn != nil {
					if ft, ok := i.Fn.Type.(*resolve.Func); ok {
						key := signatureKey(ft)
						known := false
						for _, c := range e.indirect {
							known = known || (c.key == key && sameSignature(c.t, ft))
						}
						if !known {
							e.indirect = append(e.indirect, indirectCall{ft, key})
						}
					}
				} else {
					add(i.Callee)
				}
				// an accessor's release function runs when its access ends
				add(i.Release)
				// a runtime-provided generic operation destroys values of
				// its type arguments where it destroys any (a container's
				// elements): their destructors are taken as reached
				if i.Intrinsic != "" {
					for _, t := range i.TypeArgs {
						if t != nil {
							drops(t)
						}
					}
				}
			case *ir.AccessEnd:
				add(i.Release)
			case *ir.Drop:
				drops(i.Type)
			case *ir.FuncRef:
				created(i.Name, i.Dst)
			case *ir.MakeClosure:
				created(i.Name, i.Dst)
			}
		}
	}
	return e
}

// maxReachExpansion bounds the instantiations of one declaration along
// one path through a type's fields, as the lowering's destructor requests
// and the resolver's marker derivation bound them: an instantiation that
// grows without end (A[T] holding A[Option[T]]) is cut there, and a type
// nested deeply through different declarations is not cut at all.
const maxReachExpansion = 8

// destructorsOf lists the destructors that destroying a value of type t
// runs: its own, and those of what it holds inline (fields, variants'
// fields, array elements), as the lowering requests them.
func destructorsOf(mod *ir.Module, t resolve.Type) []*ir.Func {
	var out []*ir.Func
	path := map[string]bool{}
	onPath := map[*resolve.TypeDecl]int{}
	var walk func(t resolve.Type)
	walk = func(t resolve.Type) {
		switch x := t.(type) {
		case *resolve.Array:
			walk(x.Elem)
		case *resolve.Named:
			key := x.String()
			if path[key] || onPath[x.Decl] > maxReachExpansion {
				return // a cycle, or an instantiation that grows without end
			}
			path[key] = true
			onPath[x.Decl]++
			defer func() {
				delete(path, key)
				onPath[x.Decl]--
			}()
			if g := mod.Func(key + ".destructor"); g != nil {
				out = append(out, g)
			}
			args := map[string]resolve.Type{}
			for i, tp := range x.Decl.TypeParams {
				if i < len(x.Args) {
					args[tp.Name] = x.Args[i]
				}
			}
			for _, f := range x.Decl.Fields {
				walk(resolve.Subst(f.Type, args))
			}
			for _, v := range x.Decl.Variants {
				for _, f := range v.Fields {
					walk(resolve.Subst(f.Type, args))
				}
			}
		}
	}
	walk(t)
	return out
}

// signatureKey prints a function type's parameters and results. Two
// types of one name declared in two modules of a program print apart
// (resolve.TypeDecl.QualName), but the key is a bucket only: sameSignature
// decides.
func signatureKey(t *resolve.Func) string {
	var sb strings.Builder
	for _, p := range t.Params {
		sb.WriteString(convName(p.Conv))
		sb.WriteByte(' ')
		sb.WriteString(p.Type.String())
		sb.WriteByte(';')
	}
	sb.WriteString("->")
	for _, r := range t.Ret {
		sb.WriteString(r.String())
		sb.WriteByte(';')
	}
	return sb.String()
}

func convName(c ast.Conv) string {
	switch c {
	case ast.ConvView:
		return "view"
	case ast.ConvEdit:
		return "edit"
	case ast.ConvOwn:
		return "own"
	case ast.ConvOut:
		return "out"
	}
	return "val"
}

// sameSignature reports whether two function types have the same
// parameter conventions, parameter types and result types (§2.2 rule
// (e)); whether either is a closure type does not matter.
func sameSignature(a, b *resolve.Func) bool {
	if len(a.Params) != len(b.Params) || len(a.Ret) != len(b.Ret) {
		return false
	}
	for i := range a.Params {
		if a.Params[i].Conv != b.Params[i].Conv || !resolve.Identical(a.Params[i].Type, b.Params[i].Type) {
			return false
		}
	}
	for i := range a.Ret {
		if !resolve.Identical(a.Ret[i], b.Ret[i]) {
			return false
		}
	}
	return true
}

// closure is the least set that holds the given functions and is closed
// under §2.2's rules (b) to (e).
func (cs *CallStructure) closure(from []*ir.Func) map[*ir.Func]bool {
	members := map[*ir.Func]bool{}
	var work []*ir.Func
	push := func(f *ir.Func) {
		if f != nil && !members[f] {
			members[f] = true
			work = append(work, f)
		}
	}
	for _, f := range from {
		push(f)
	}
	for len(work) > 0 {
		f := work[len(work)-1]
		work = work[:len(work)-1]
		e := cs.edges[f]
		if e == nil {
			continue // no body: nothing follows
		}
		for _, g := range e.to {
			push(g)
		}
		for _, ic := range e.indirect {
			for _, c := range cs.creations[ic.key] {
				if sameSignature(ic.t, c.t) {
					push(c.fn)
				}
			}
		}
	}
	return members
}

// Reach computes the reach of the root named name (§2.1's form), or says
// why the name is not a valid root.
func (cs *CallStructure) Reach(name string) (*Reach, RootFault) {
	var own, lib []*reachDecl
	for _, d := range cs.byName[name] {
		if d.std {
			lib = append(lib, d)
		} else {
			own = append(own, d)
		}
	}
	switch {
	case len(own) == 0 && len(lib) == 0:
		return nil, RootNone
	case len(own) == 0:
		return nil, RootLibrary
	case len(own) > 1:
		return nil, RootAmbiguous
	}
	d := own[0]
	if !d.body {
		return nil, RootNoBody
	}
	if d.test {
		return nil, RootInTest
	}
	live := false
	for _, f := range d.funcs {
		live = live || cs.live[f]
	}
	if !live {
		return nil, RootNotLive
	}
	r := &Reach{Root: name, Members: cs.closure(d.funcs)}
	names := map[string]bool{}
	seen := map[Extent]bool{}
	for f := range r.Members {
		fd := cs.declOf[f]
		if fd == nil {
			continue // a library function, an intrinsic, or compiler-made
		}
		e := Extent{File: fd.file, Start: fd.start, End: fd.end, Function: fd.name}
		if f.Closure {
			e.Start, e.End = f.Pos.Start, f.Pos.End
		}
		if !seen[e] {
			seen[e] = true
			r.Extents = append(r.Extents, e)
		}
		names[fd.name] = true
	}
	// innermost first, so that Function finds a closure's own extent
	// before the declaration's that holds it; then by place
	sort.Slice(r.Extents, func(i, j int) bool {
		a, b := r.Extents[i], r.Extents[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.End-a.Start != b.End-b.Start {
			return a.End-a.Start < b.End-b.Start
		}
		return a.Start < b.Start
	})
	for n := range names {
		r.Functions = append(r.Functions, n)
	}
	sort.Strings(r.Functions)
	return r, RootOK
}
