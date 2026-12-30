package check

import (
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/resolve"
)

// Entry checks the function called by the executable's no-argument
// startup code. Libraries, inspection commands and test roots do not
// need an application entry point.
func Entry(prog *resolve.Program) []diag.Diagnostic {
	main := prog.Main.Funcs["main"]
	if main == nil || main.Module != prog.Main.Name {
		return []diag.Diagnostic{diag.New("CLI_INVALID_FLAGS", "", diag.Span{}, "program has no main function")}
	}
	validResult := len(main.Ret) == 0
	if len(main.Ret) == 1 {
		_, unit := main.Ret[0].(*resolve.Unit)
		validResult = unit || resolve.IsInteger(main.Ret[0])
	}
	// Capability requirements add implicit parameters and type variables.
	if main.AST == nil || main.AST.Body == nil || len(main.TypeParams) != 0 || len(main.Params) != 0 || !validResult {
		return []diag.Diagnostic{diag.New("TYPE_MISMATCH", main.File, diag.Span{Start: main.Pos.Start, End: main.Pos.End},
			"main must have a body, take no parameters or capabilities, be non-generic and return an integer or unit")}
	}
	return nil
}
