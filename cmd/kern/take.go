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

// A body-only edit can change the concrete default required by an
// unchanged generic function. Validate the instantiated program even
// on module cache hits, keeping ordinary checks on the frontend path.
func requestHasGenericTake(srcs []*source.File) bool {
	containsTake := func(node any) bool {
		_, ok := node.(*ast.Take)
		return ok
	}
	for _, src := range srcs {
		if !bytes.Contains(src.Bytes, []byte("take")) {
			continue
		}
		f, ds := parser.Parse(src)
		if len(ds) != 0 || f == nil {
			continue
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if (len(d.TypeParams) > 0 || len(d.Needs) > 0) && ast.Walk(d.Body, containsTake) {
					return true
				}
			case *ast.ImplDecl:
				if len(d.TypeParams) > 0 && ast.Walk(d.Destructor, containsTake) {
					return true
				}
				for _, method := range d.Funcs {
					if (len(d.TypeParams) > 0 || len(method.TypeParams) > 0 || len(method.Needs) > 0) && ast.Walk(method.Body, containsTake) {
						return true
					}
				}
			}
		}
	}
	return false
}

func checkTakeDefaults(srcs []*source.File, cfg incremental.Config) []diag.Diagnostic {
	prog := resolve.ResolveForTarget(srcs, cfg.Opt == "release", cfg.Target)
	_, ds := frontend.Lower(prog, nil, lower.Options{})
	return ds
}
