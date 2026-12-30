//go:build js && wasm

// The playground checks one in-memory source file. Only diagnostics cross
// the worker boundary. The program itself is never executed.
package main

import (
	"encoding/json"
	"syscall/js"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func main() {
	file := &source.File{Name: "main.kern", Bytes: []byte(js.Global().Get("kernSource").String())}
	program := resolve.Resolve([]*source.File{file})
	diagnostics := program.Diags
	if len(diagnostics) == 0 {
		diagnostics = check.Check(program)
	}
	if len(diagnostics) == 0 {
		diagnostics = check.Entry(program)
	}
	messages := make([]map[string]any, 0, len(diagnostics))
	for _, d := range diagnostics {
		messages = append(messages, map[string]any{"line": file.Line(d.Span.Start), "code": d.Code, "message": d.Message})
	}
	data, err := json.Marshal(messages)
	if err != nil {
		panic(err)
	}
	js.Global().Call("sendDiagnostics", string(data))
}
