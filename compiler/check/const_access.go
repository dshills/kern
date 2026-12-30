package check

import (
	"slices"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/resolve"
)

// A constant is evaluated anew at each use. Only an access to existing
// storage can alias another use. Follow the resolved source without
// replaying the initializer's expressions or borrowing at their spans.
func (f *fn) constantPlace(e ast.Expr, t *resolve.Access) (*place, bool) {
	info := f.c.info
	seen := make(map[*resolve.ConstDecl]bool)
	var path []pathElem
	var release bool
	for e != nil {
		var k *resolve.ConstDecl
		switch x := unparen(e).(type) {
		case *ast.Ident:
			sym := info.Idents[x]
			if sym == nil {
				return nil, false
			}
			if sym.Kind == resolve.SymGlobal {
				perm := ast.ConvView
				if t.Edit {
					perm = ast.ConvEdit
				}
				slices.Reverse(path)
				return &place{root: sym, path: path, perm: perm}, release
			}
			k = sym.Const
		case *ast.FieldExpr:
			k = info.ImportedConsts[x]
			if k == nil {
				path = append(path, pathElem{kind: peField, name: x.Name})
				e = x.X
				continue
			}
		case *ast.IndexExpr:
			if len(x.Args) != 1 {
				return nil, false
			}
			path = append(path, f.indexStep(x.Args[0]))
			e = x.X
			continue
		case *ast.SliceExpr:
			path = append(path, f.sliceStep(x))
			e = x.X
			continue
		case *ast.CallExpr:
			call := info.Calls[x]
			if _, ok := info.Types[x].(*resolve.Access); !ok || call == nil {
				return nil, false // an owned result has fresh storage
			}
			// A projection may change the origin of a slice. Only its
			// source path is known at this call site (Rule 5.3.4).
			path = path[:0]
			release = release || call.Release
			e = projectionSource(x, call)
			continue
		default:
			return nil, false
		}
		if k == nil || seen[k] {
			return nil, false
		}
		if _, ok := k.Type.(*resolve.Access); !ok {
			return nil, false // a constant array is a new copy
		}
		seen[k] = true
		e = k.Value
	}
	return nil, false
}

func projectionSource(x *ast.CallExpr, call *resolve.CallInfo) ast.Expr {
	for i, p := range call.Params {
		if p.Conv != ast.ConvView && p.Conv != ast.ConvEdit {
			continue
		}
		if call.Method {
			if i == 0 {
				return x.Selector().X
			}
			i--
		}
		if i < len(x.Args) {
			return x.Args[i].X
		}
	}
	return nil
}
