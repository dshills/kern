# Compiling Kern libraries to WebAssembly

This experimental driver builds a core WebAssembly module with 64-bit
linear memory. It uses the Go reference compiler and LLVM without changing
`kern build`. Use it for small, allocation-free libraries with a trusted
host. It does not run a hosted Kern program or provide WASI.

## Try the existing packet parser

Run from the repository root. You need Go, Clang with `wasm64` in
`clang --print-targets`, and `wasm-ld` on PATH. The JavaScript host must
support [Memory64](https://webassembly.org/features/?categories=browsers).
I tested Clang and LLD 23.1.8, Node 26.15.1 and Chrome 159 on macOS arm64.

```sh
mkdir -p dist/wasm
go run ./tools/kern-wasm -o dist/wasm/packet.wasm \
  tools/kern-wasm/testdata/packet.kern examples/packet_parser/parser.kern
node tools/kern-wasm/packet.mjs dist/wasm/packet.wasm
go test -v ./tools/kern-wasm
```

To make a double-clickable offline demo, embed the same binary in the HTML
template and open `dist/wasm/packet.html` in Chrome.

```sh
node -e '
  const fs = require("node:fs");
  const html = fs.readFileSync("tools/kern-wasm/packet.html.in", "utf8");
  const wasm = fs.readFileSync("dist/wasm/packet.wasm").toString("base64");
  process.stdout.write(html.replace("WASM_BASE64", wasm));
' > dist/wasm/packet.html
```

The 358-byte test build contains the unmodified
[parser](../../examples/packet_parser/parser.kern) and a small
[adapter](testdata/packet.kern). JavaScript copies a packet into newly
grown module memory. Kern borrows those bytes as a slice, reads the big-endian
header, checks the length and sums the payload. The adapter returns -1 for
a short header and -2 for a truncated payload. The [Node example](packet.mjs)
checks both errors, trailing bytes, empty and maximum payloads, and a sum of 42.

## Interface

Define a library without `main`. Every `extern "C"` definition in the entry
module becomes an export. Ordinary helpers stay private. For example,

```kern
module demo
extern "C" func twice(x: i32) -> i32 { return x * 2i32 }
```

Use JavaScript numbers for i32 and floating point, and BigInt for i64 and
pointers. `memory` is exported. The host must supply valid, aligned ranges
and respect the lifetime and aliasing rules of raw pointers. Recreate
typed array views after growing memory.

Checked arithmetic and bounds checks can call the sole allowed import,
`env.kern_trap(kind, start, end, file)`. The arguments are an i32 trap kind,
two i64 byte offsets and an i64 file-name pointer. Throw from the handler
and discard a trapped instance. Other reachable dependencies such as
`println`, allocation and threading fail to link. This prototype has no
native stack-limit check or fault handler. It does not enforce the build
command's budget or manifest capability policies.

## Findings and recommendation

- The normal hosted emitter attaches native fault-location data before
  each function. The Wasm assembler rejects data directives in code.
  The existing freestanding emitter omits those markers. With no entry
  point we can also omit startup, the board port and both C runtimes.
  [LLD](https://lld.llvm.org/WebAssembly.html) links the object with
  `--no-entry`, named exports and an explicit import allowlist.
- [Kern layout](../../compiler/layout/layout.go) assumes eight-byte pointers.
  In a separate wasm32 probe, [Slot](testdata/slot.kern) still reported
  16 bytes, but LLVM stored the tag at offset 4. On wasm64 it landed at
  offset 8 as Kern expects. A scalar-only test passed on both targets and
  missed this discrepancy.
- For a supported target, start with a library mode in the regular build
  pipeline. Share its project and policy checks, use exported functions as
  reachability roots, diagnose unsupported runtime calls at source, and
  specify stack and trap behavior. Test layout and calls across engines.
  Before offering wasm32, make pointer size, alignment and layout caching
  target-aware and audit pointer arithmetic, access pairs and FFI lowering.
