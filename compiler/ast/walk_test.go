package ast_test

import (
	"slices"
	"testing"

	"github.com/dshills/kern/compiler/ast"
)

func TestWalkExportedFields(t *testing.T) {
	type branch struct{ Child *ast.Ident }
	type tree struct {
		ast.Pos
		branch
		hidden *ast.Ident
		First  any
		More   []*ast.Ident
		Cycle  *tree
		Last   *ast.Pos
	}
	a, b := &ast.Ident{Name: "a"}, &ast.Ident{Name: "b"}
	root := &tree{
		branch: branch{Child: &ast.Ident{Name: "private embedded"}},
		hidden: &ast.Ident{Name: "private"},
		First:  a, More: []*ast.Ident{nil, a, b}, Last: &ast.Pos{},
	}
	root.Cycle = root
	var seen []any
	stopped := ast.Walk(root, func(n any) bool { seen = append(seen, n); return false })
	if stopped || !slices.Equal(seen, []any{root, a, b, root.Last}) {
		t.Fatalf("unexpected traversal %v", seen)
	}
	seen = nil
	stopped = ast.Walk(root, func(n any) bool { seen = append(seen, n); return n == b })
	if !stopped || !slices.Equal(seen, []any{root, a, b}) {
		t.Fatalf("unexpected early stop %v", seen)
	}
}
