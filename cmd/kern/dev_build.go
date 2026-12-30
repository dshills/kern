package main

import (
	"slices"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/testrun"
)

// Keep production sources separate from the test program. Publish a new
// snapshot after a successful link or an interpreted application run.
type devBuild struct {
	bodies incremental.Bodies
	info   *resolve.Info
	mod    *ir.Module
}

func (prev devBuild) prepare(srcs []*source.File, opts native.Options, r *devResult) (devBuild, []diag.Diagnostic, error) {
	cfg := incremental.Config{Opt: opts.Opt, Target: opts.Triple, Env: "hosted"}
	if edit, ok := prev.bodies.Recheck(srcs, cfg, opts.Tokens); ok {
		mod, hits := edit.Lower(prev.mod, prev.info)
		if mod != nil {
			r.reportChecks(edit.Stats)
			r.IR = &testrun.Reuse{Hits: hits, Functions: len(mod.Funcs)}
			return devBuild{edit.Next, prev.info, mod}, nil, nil
		}
	}
	prog, mod, ds, err := native.Prepare(srcs, opts)
	if err != nil || len(ds) > 0 {
		return devBuild{}, ds, err
	}
	if opts.Opt != "debug" {
		return devBuild{mod: mod}, nil, nil
	}
	for name, m := range prog.Modules {
		if !m.Std {
			r.Rechecked = append(r.Rechecked, name)
		}
	}
	slices.Sort(r.Rechecked)
	r.Modules = len(r.Rechecked)
	r.IR = &testrun.Reuse{Functions: len(mod.Funcs)}
	next := devBuild{incremental.NewBodies(prog, cfg, r.Modules), prog.Info, mod}
	return next, nil, nil
}
