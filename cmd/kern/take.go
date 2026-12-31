package main

import (
	"bytes"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/frontend"
	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// A body-only edit can change whether an unchanged generic function
// can default or copy a value. Validate the instantiated program even
// on module cache hits, keeping ordinary checks on the frontend path.
func needsSpecializationCheck(srcs []*source.File) bool {
	dependsOnType := func(node any) bool {
		switch x := node.(type) {
		case *ast.Take, *ast.Copy:
			return true
		case *ast.CallExpr:
			fn := x.Fn
			if inst, ok := fn.(*ast.IndexExpr); ok {
				fn = inst.X
			}
			if field, ok := fn.(*ast.FieldExpr); ok {
				return field.Name == "clone" || field.Name == "resize"
			}
			id, ok := fn.(*ast.Ident)
			return ok && id.Name == "zero"
		}
		return false
	}
	for _, src := range srcs {
		if !bytes.Contains(src.Bytes, []byte("take")) && !bytes.Contains(src.Bytes, []byte("zero")) &&
			!bytes.Contains(src.Bytes, []byte("copy")) && !bytes.Contains(src.Bytes, []byte("clone")) && !bytes.Contains(src.Bytes, []byte("resize")) {
			continue
		}
		f, ds := parser.Parse(src)
		if len(ds) != 0 || f == nil {
			continue
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if (len(d.TypeParams) > 0 || len(d.Needs) > 0) && ast.Walk(d.Body, dependsOnType) {
					return true
				}
			case *ast.ImplDecl:
				if len(d.TypeParams) > 0 && ast.Walk(d.Destructor, dependsOnType) {
					return true
				}
				for _, method := range d.Funcs {
					if (len(d.TypeParams) > 0 || len(method.TypeParams) > 0 || len(method.Needs) > 0) && ast.Walk(method.Body, dependsOnType) {
						return true
					}
				}
			}
		}
	}
	return false
}

func checkSpecializations(srcs []*source.File, cfg incremental.Config) []diag.Diagnostic {
	prog := resolve.ResolveForTarget(srcs, cfg.Opt == "release", cfg.Target)
	_, ds := frontend.Lower(prog, nil, lower.Options{})
	return ds
}
