package main

import (
	"errors"
	"fmt"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/source"
)

// capsDiags evaluates a manifest's "caps" policy over the program's non-test
// files (Rule 6.9). When m is nil or has no "caps" policy, it does no work.
// entryCount is project.Result.Entry (how many leading files in srcs are entry
// files). Lowering runs at debug so library functions are not inlined away.
func capsDiags(srcs []*source.File, entryCount int, m *project.Manifest) (ds []diag.Diagnostic, err error) {
	if m == nil || m.Caps == nil {
		return nil, nil
	}
	defer func() {
		if r := recover(); r != nil {
			ds, err = nil, &InternalError{Err: fmt.Errorf("capability evaluation: %v", r)}
		}
	}()
	entryFiles := make(map[string]bool, entryCount)
	for i := 0; i < entryCount && i < len(srcs); i++ {
		if !project.TestFile(srcs[i].Name) {
			entryFiles[srcs[i].Name] = true
		}
	}
	var program []*source.File
	for _, s := range srcs {
		if !project.TestFile(s.Name) {
			program = append(program, s)
		}
	}
	if len(program) == 0 {
		return nil, nil
	}
	prog, mod, lds, lerr := buildProg(program, "debug", opt.OptionsFor("debug"))
	switch {
	case lerr != nil:
		return nil, &InternalError{Err: fmt.Errorf("capability evaluation: lowering: %w", lerr)}
	case len(lds) > 0:
		return lds, nil
	case prog == nil || mod == nil:
		return nil, &InternalError{Err: errors.New("capability evaluation: lowering returned no module")}
	}
	return analysis.CheckCapabilities(prog, mod, entryFiles, m), nil
}
