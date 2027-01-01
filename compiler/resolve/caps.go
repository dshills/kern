package resolve

import (
	"fmt"

	"github.com/dshills/kern/compiler/ast"
)

func unwrapParen(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.Paren)
		if !ok {
			return e
		}
		e = p.X
	}
}

// Resolve all initializers in the outer scope, then execute them in
// source order. Each projected place opens a borrow around the remaining
// initializers and body so even an unused index is evaluated exactly once.
func (c *fnCtx) provideStmt(sc *scope, s *ast.Provide) {
	child := sc.child()
	lowered := &ast.Block{Pos: s.Pos}
	body := lowered
	seen := map[*CapDecl]bool{}
	for _, b := range s.Binds {
		cd := c.r.lookupCap(c.m, c.file, b.Cap)
		vt := c.expr(sc, b.Value, nil)
		if cd == nil {
			continue
		}
		if seen[cd] {
			c.errorf("NAME_DUPLICATE", b.Cap.Pos, "capability %s is provided twice in the same provide block", cd.Name)
		}
		seen[cd] = true
		elemT := valueOf(vt)
		if _, bad := elemT.(*Bad); !bad && cd.Iface != nil {
			c.r.checkConstraints(c.file, b.Value.Span(), elemT, &TypeParamType{
				Name:        cd.Name,
				Constraints: []*Constraint{{Iface: cd.Iface, Args: cd.Args}},
			}, nil)
		}
		// Simple identifier bound to a local/param/access/global: reference
		// the symbol directly without moving it.
		if id, ok := unwrapParen(b.Value).(*ast.Ident); ok {
			if sym := c.r.prog.Info.Idents[id]; sym != nil && (sym.Kind == SymLocal || sym.Kind == SymParam || sym.Kind == SymAccess || sym.Kind == SymGlobal) {
				if cd.Edit && !c.placeIsMutable(sc, b.Value) {
					c.errorf("ACC_PERMISSION_ESCALATION", b.Value.Span(), "capability %s requires edit access, but %s is read-only", cd.Name, id.Name)
				}
				child.bindCap(cd, &capBinding{cap: cd, sym: sym})
				continue
			}
		}
		// Qualified module capability (`provide { clock = time.clock }`).
		if fe, ok := unwrapParen(b.Value).(*ast.FieldExpr); ok {
			if sym := c.r.prog.Info.CapFields[fe]; sym != nil {
				if cd.Edit && !c.placeIsMutable(sc, b.Value) {
					c.errorf("ACC_PERMISSION_ESCALATION", b.Value.Span(), "capability %s requires edit access, but provided capability is read-only", cd.Name)
				}
				child.bindCap(cd, &capBinding{cap: cd, sym: sym})
				continue
			}
		}
		// Nested place expression (e.g. self.clock or arr[0]): keep place
		// semantics without moving move-only values.
		if c.isPlace(sc, b.Value) {
			mutable := c.placeIsMutable(sc, b.Value)
			if cd.Edit && !mutable {
				c.errorf("ACC_PERMISSION_ESCALATION", b.Value.Span(), "capability %s requires edit access, but provided place is read-only", cd.Name)
			}
			name := fmt.Sprintf("$prov_%s_%d", cd.Name, c.newID())
			w := &ast.With{Pos: b.Pos, Names: []string{name}, NamePos: []ast.Pos{b.Cap.NamePos}, Subject: b.Value, Body: &ast.Block{Pos: s.Body.Pos}, BorrowPlace: true}
			conv := ast.ConvView
			if mutable {
				conv = ast.ConvEdit
			}
			sym := c.declare(child, w, name, SymAccess, elemT, conv, b.Cap.NamePos)
			if root := c.placeRoot(sc, b.Value); root != nil && root.copyBound() {
				sym.Derived = root
			}
			child.bindCap(cd, &capBinding{cap: cd, sym: sym})
			body.Stmts = append(body.Stmts, w)
			body = w.Body
			continue
		}
		// Rvalue provider (e.g. time.SystemClock.new()): bind once into a
		// synthetic local that lives for the duration of the provide block.
		tmpName := fmt.Sprintf("$prov_%s_%d", cd.Name, c.newID())
		sd := &ast.ShortDecl{Pos: b.Pos, Name: tmpName, NamePos: b.Cap.NamePos, Value: b.Value}
		sym := &Symbol{Kind: SymLocal, Name: tmpName, Type: elemT, Conv: ast.ConvValue, Pos: b.Pos, NamePos: b.Cap.NamePos, ID: c.newID(), File: c.file}
		child.vars[tmpName] = sym
		c.r.prog.Info.Decls[sd] = sym
		body.Stmts = append(body.Stmts, sd)
		child.bindCap(cd, &capBinding{cap: cd, sym: sym})
	}
	c.block(child, s.Body)
	body.Stmts = append(body.Stmts, s.Body)
	s.SetLowered(lowered)
}

func (c *fnCtx) capBindingMutable(b *capBinding) bool {
	return (b.sym.Kind != SymParam && b.sym.Kind != SymAccess) || b.sym.Conv != ast.ConvView
}

func (c *fnCtx) capArgExpr(b *capBinding, callPos ast.Pos) (ast.Expr, Type) {
	id := &ast.Ident{Pos: callPos, Name: b.sym.Name}
	c.r.prog.Info.Idents[id] = b.sym
	c.r.prog.Info.Types[id] = b.sym.Type
	return id, b.sym.Type
}
