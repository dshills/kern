package resolve

import (
	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/source"
)

// A partial resolution omits the initializer facts the ownership checker
// needs to trace an access constant to its source. Fall back to the full
// resolver for those references, including qualified imports.
func (i *Info) usesAccessConstant() bool {
	for e := range i.Consts {
		switch e.(type) {
		case *ast.Ident, *ast.FieldExpr:
			if _, ok := i.Types[e].(*Access); ok {
				return true
			}
		}
	}
	return false
}

// Body is a fresh, unmodified parse of a function or method whose
// declaration is known to match the checked program.
type Body struct {
	Original *FuncDecl
	Decl     *ast.FuncDecl
}

// Initializer is an edit to the value of a typed const or thread_local.
// The declaration and its type keep their original identity throughout
// the session. Only constants need expression facts during lowering.
type Initializer struct {
	File   string
	Const  *ConstDecl
	Global *GlobalDecl
	Value  ast.Expr
	Info   *Info
	Init   any
}

func (v Initializer) SourceName() string {
	if v.Const != nil {
		return v.Const.Module + "." + v.Const.Name
	}
	return v.Global.Module + "." + v.Global.Name
}

// SourceName identifies a declaration independently of the concrete type
// arguments and the lowerer's symbol naming conventions.
func (fd *FuncDecl) SourceName() string {
	if fd.Receiver != nil {
		if fd.Receiver.Module == fd.Module {
			return fd.Module + "." + fd.Receiver.Name + "." + fd.Name
		}
		return fd.Module + "." + fd.Receiver.QualName() + "." + fd.Name
	}
	return fd.Module + "." + fd.Name
}

// RecheckBodies shares the checked declarations and their type identities.
// Only the requested functions and initializers get fresh expression facts.
// Never publish this partial program as a complete resolution.
func RecheckBodies(base *Program, srcs []*source.File, bodies []Body, values []Initializer) *Program {
	prog := &Program{Target: base.Target, Core: base.Core, Main: base.Main, Modules: base.Modules, Info: newInfo(nil), Sources: srcs}
	r := resolver{prog: prog, core: prog.Core}
	for i := range values {
		v := &values[i]
		if k := v.Const; k != nil {
			// A different source or range can change conflicts in
			// unchanged functions, including callers in other modules.
			if _, ok := k.Type.(*Access); ok {
				// A string-to-string edit never borrows a named place.
				_, before := k.Value.(*ast.StringLit)
				_, after := v.Value.(*ast.StringLit)
				if !before || !after {
					return nil
				}
			}
			m := base.Modules[k.Module]
			c := &fnCtx{r: &r, m: m, file: v.File}
			c.exprExpect(r.typeScope(m, nil), v.Value, k.Type)
			if len(prog.Diags) != 0 {
				return nil
			}
			v.Info = prog.Info
		} else {
			init, ok := globalInit(v.Global.Type, v.Value, base.Target)
			if !ok {
				return nil
			}
			v.Init = init
		}
	}
	for _, body := range bodies {
		old, fn := body.Original, body.Decl
		m := base.Modules[old.Module]
		if m == nil || m.Std {
			return nil
		}
		if fn.Name != old.Name || old.AST == nil || old.AST.Body == nil || len(old.Params) != len(fn.Params)+len(fn.Needs) {
			return nil
		}
		fd := *old
		fd.AST, fd.Pos, fd.Contract = fn, fn.Pos, fn.Contract
		// An earlier edit in this file may have shifted the declaration.
		// Parameter locations are also used by drops and access instructions.
		if old.Pos.Start != fn.Start {
			fd.Params = make([]*ParamDecl, len(old.Params))
			for i, original := range old.Params {
				p := *original
				if i < len(fn.Params) {
					p.Pos, p.NamePos = fn.Params[i].Pos, fn.Params[i].NamePos
				} else {
					ref := fn.Needs[i-len(fn.Params)]
					p.Pos, p.NamePos = ref.Pos, ref.NamePos
				}
				fd.Params[i] = &p
			}
		}
		prog.Info.Funcs[fn] = &fd
		r.checkFunc(m, old.File, &fd, nil)
		if len(prog.Diags) != 0 {
			return nil
		}
	}
	if prog.Info.usesAccessConstant() {
		return nil
	}
	return prog
}
