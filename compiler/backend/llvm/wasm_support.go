package llvm

import _ "embed"

// WasmSupportC provides the stackless helpers Clang emits for Wasm code.
//
//go:embed wasm/support.c
var WasmSupportC []byte
