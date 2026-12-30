package resolve

import "github.com/dshills/kern/compiler/ast"

// A statement can reach the next statement, break out of the nearest
// loop, both (on different paths), or neither. Continue never reaches
// either destination. Nested loops consume their own breaks.
type exits uint8

const (
	nextStmt exits = 1 << iota
	loopBreak
)

// Each function, method, destructor and closure starts with no loop.
// Check even uninstantiated generics and syntax after a terminating jump.
func (c *fnCtx) functionBody(sc *scope, body *ast.Block) {
	before := len(c.r.prog.Diags)
	c.block(sc, body)
	if len(c.r.prog.Diags) != before {
		return
	}
	end := c.exits(body, false)
	ret := c.fd.Ret
	returnsValue := len(ret) > 1 || (len(ret) == 1 && !isUnitType(ret[0]))
	if end&nextStmt != 0 && returnsValue && len(c.r.prog.Diags) == before {
		c.errorf("TYPE_MISMATCH", body.Pos, "value function can reach its end without returning a value")
	}
}

func (c *fnCtx) exits(stmt ast.Stmt, loop bool) exits {
	switch s := stmt.(type) {
	case *ast.Block:
		paths := nextStmt
		for _, child := range s.Stmts {
			branch := c.exits(child, loop)
			if paths&nextStmt != 0 {
				paths = paths&loopBreak | branch
			}
		}
		return paths
	case *ast.Break:
		if !loop {
			c.errorf("TYPE_MISMATCH", s.Pos, "break outside a loop")
		}
		return loopBreak
	case *ast.Continue:
		if !loop {
			c.errorf("TYPE_MISMATCH", s.Pos, "continue outside a loop")
		}
		return 0
	case *ast.Return:
		return 0
	case *ast.If:
		return c.exits(s.Then, loop) | c.exits(s.Else, loop)
	case *ast.Match:
		var paths exits
		for _, arm := range s.Arms {
			paths |= c.exits(arm.Body, loop)
		}
		return paths // exhaustiveness checked by match
	case *ast.While:
		body := c.exits(s.Body, true)
		if AlwaysTrue(s.Cond) && body&loopBreak == 0 {
			return 0
		}
	case *ast.For:
		c.exits(s.Body, true) // the collection can be empty
	case *ast.Provide:
		return c.exits(s.Body, loop)
	case *ast.Unsafe:
		return c.exits(s.Body, loop)
	case *ast.With:
		return c.exits(s.Body, loop)
	case *ast.ExprStmt:
		if c.r.prog.Info.Terminates(s.X) {
			return 0
		}
	}
	return nextStmt
}

// AlwaysTrue recognizes the literal loop condition, allowing parentheses.
func AlwaysTrue(e ast.Expr) bool {
	b, ok := unwrapParen(e).(*ast.BoolLit)
	return ok && b.Value
}

// Terminates reports a direct trap or a call to a non-returning prelude
// function. An identically named local or method can return normally.
func (info *Info) Terminates(e ast.Expr) bool {
	switch x := unwrapParen(e).(type) {
	case *ast.TrapExpr:
		return true
	case *ast.CallExpr:
		call := info.Calls[x]
		if call == nil || call.Fn == nil || call.Fn.Module != "core" || call.Fn.Receiver != nil {
			return false
		}
		return call.Fn.Name == "trap_kind" || call.Fn.Name == "exit"
	}
	return false
}
