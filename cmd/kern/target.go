package main

import (
	"fmt"

	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/target"
)

// Resolve before applyManifest so an implicit hosted default does not
// override a library target. Keep application-only flags out of libraries.
func (o BuildOptions) buildTarget(triple string, m *project.Manifest, args []string) (target.Config, error) {
	var env string
	if o.envSet {
		env = o.Env
	}
	var stack int
	if o.stackFlag {
		stack = o.StackBytes
	}
	c, err := target.Resolve(triple, env, stack, m)
	if err != nil || !c.Library() {
		return c, err
	}
	if o.boardFlag || o.scriptFlag || o.startupFlag || o.heapFlag || o.NoStackCheck || o.ElideChecks || o.Debug || o.Backtrace || o.TestHooks || len(args) > 0 {
		return c, fmt.Errorf("WebAssembly libraries reject board settings, unsafe switches, debug information, backtraces, test hooks and program arguments")
	}
	return c, nil
}
