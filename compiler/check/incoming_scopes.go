package check

import (
	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/resolve"
)

// For a direct procedure consuming a scope, union the result types of all
// its callers. One untracked call invalidates the entire summary.
func (g *callGraph) scopeInputs(out *handleEffects) {
	if len(out.spawned) == 0 || out.spawned[0] == anyHandle {
		return
	}
	info := g.c.info
	users := map[*resolve.FuncDecl][]*ast.CallExpr{}
	for x, ci := range info.Calls {
		// Workers and implicit release hooks bypass direct call sites.
		if (ci.Intrinsic == "scope.spawn" || ci.Intrinsic == "thread.spawn") && len(x.Args) > 0 {
			if fd, _ := g.named(x.Args[0].X); fd != nil {
				g.escaped[fd] = true
			}
		}
		fd := ci.Fn
		if fd != nil && fd.Release != "" {
			if m := g.c.prog.Modules[fd.Module]; m != nil {
				g.escaped[m.Funcs[fd.Release]] = true
			}
		}
		if fd == nil || fd.Receiver != nil || fd.Extern != "" || fd.AST == nil || fd.AST.Body == nil || len(fd.TypeParams) != 0 {
			continue
		}
		if len(fd.Ret) == 0 && len(fd.Params) == 1 && len(x.Args) == 1 {
			p := fd.Params[0]
			if (p.Conv == ast.ConvOwn || p.Conv == ast.ConvEdit) && coreType(valueType(p.Type), "Scope") != nil {
				users[fd] = append(users[fd], x)
			}
		}
	}
	if len(users) == 0 {
		return
	}
	// Only follow a fresh scope used exclusively for spawns and a single
	// handoff. Any extra use (capture, alias, reassignment, forwarding)
	// leaves the unrestricted fallback in force.
	sources := map[*resolve.Symbol]*scopeSource{}
	for node, sym := range info.Decls {
		var init ast.Expr
		switch d := node.(type) {
		case *ast.ShortDecl:
			init = d.Value
		case *ast.VarDecl:
			init = d.Init
		case *ast.With:
			init = d.Subject
		}
		if call, ok := init.(*ast.CallExpr); ok && sym != nil && sym.Kind != resolve.SymGlobal && isCoreMethod(info.Calls[call], "thread", "scope") {
			sources[sym] = &scopeSource{}
		}
	}
	for _, cl := range info.Closures {
		for _, cp := range cl.Captures {
			delete(sources, cp.Sym)
		}
	}
	for _, sym := range info.Idents {
		if src := sources[sym]; src != nil {
			src.uses++
		}
	}
	for x, ci := range info.Calls {
		if ci.Intrinsic != "scope.spawn" || x.Selector() == nil {
			continue
		}
		id, ok := unparen(x.Selector().X).(*ast.Ident)
		if !ok {
			continue
		}
		src := sources[info.Idents[id]]
		if src == nil {
			continue
		}
		res, ok := info.Types[x].(*resolve.Named)
		if !ok || len(res.Args) == 0 {
			continue
		}
		j := coreType(res.Args[0], "Join")
		if j == nil || len(j.Args) != 1 || open(j.Args[0]) {
			continue
		}
		// A nested scope can carry additional results from elsewhere.
		nested := false
		eachNamed(j.Args[0], func(n *resolve.Named) { nested = nested || coreType(n, "Scope") != nil })
		if nested {
			continue
		}
		src.uses--
		if resolve.NeedsDrop(j.Args[0]) {
			addType(&src.types, j.Args[0])
		}
	}
	for fd, calls := range users {
		if g.escaped[fd] || !onlyScopeInput(info, fd) {
			continue
		}
		var all []resolve.Type
		known := true
		for _, x := range calls {
			src := scopeArg(info, sources, x.Args[0].X)
			if src == nil || src.uses != 1 {
				known = false
				break
			}
			for _, t := range src.types {
				addType(&all, t)
			}
		}
		if known {
			// Use the graph's order, independent of map iteration.
			var ordered []resolve.Type
			for _, t := range out.spawned {
				if matchesAny(all, t) {
					ordered = append(ordered, t)
				}
			}
			if len(ordered) == len(all) && (len(all) == 0 || all[0] != anyHandle) {
				out.incoming[fd.AST.Body] = ordered
			}
		}
	}
}

type scopeSource struct {
	uses  int
	types []resolve.Type
}

// Never narrow a body that can get another scope by a call or a capture.
func onlyScopeInput(info *resolve.Info, fd *resolve.FuncDecl) bool {
	return !ast.Walk(fd.AST.Body, func(n any) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			return !isCoreMethod(info.Calls[x], "thread", "scope")
		case *ast.ClosureExpr:
			return true
		case *ast.Ident:
			return info.Idents[x] != nil && info.Idents[x].Kind == resolve.SymGlobal
		}
		return false
	})
}

// A direct producer may simply return the fresh local. Branching returns,
// constructors and input-dependent producers require the full fallback.
func scopeArg(info *resolve.Info, sources map[*resolve.Symbol]*scopeSource, arg ast.Expr) *scopeSource {
	if call, ok := unparen(arg).(*ast.CallExpr); ok {
		ci := info.Calls[call]
		if ci == nil || ci.Fn == nil || ci.Fn.Receiver != nil || ci.Fn.AST == nil || ci.Fn.AST.Body == nil || len(ci.Fn.Params) != 0 || len(ci.Fn.TypeParams) != 0 {
			return nil
		}
		var ret *ast.Return
		if ast.Walk(ci.Fn.AST.Body, func(n any) bool {
			switch x := n.(type) {
			case *ast.ClosureExpr:
				return true
			case *ast.Return:
				if ret != nil {
					return true
				}
				ret = x
			}
			return false
		}) || ret == nil || ret.Value == nil {
			return nil
		}
		arg = ret.Value
	}
	id, ok := unparen(arg).(*ast.Ident)
	if !ok {
		return nil
	}
	return sources[info.Idents[id]]
}
