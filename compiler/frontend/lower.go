// Package frontend shares the checked lowering path between compiler drivers.
package frontend

import (
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/resolve"
)

// Lower handles a resolved library or program before any optimizations.
// The caller supplies the entry policy, if any, separately from type checks.
func Lower(prog *resolve.Program, entry func(*resolve.Program) []diag.Diagnostic, options lower.Options) (*ir.Module, []diag.Diagnostic) {
	if len(prog.Diags) > 0 {
		return nil, prog.Diags
	}
	if ds := check.Check(prog); len(ds) > 0 {
		return nil, ds
	}
	if entry != nil {
		if ds := entry(prog); len(ds) > 0 {
			return nil, ds
		}
	}
	return lower.LowerWith(prog, options)
}
