# ADR-018 — WebAssembly Memory64 libraries

**Status** Accepted for the Go compiler, 2026-12-30. Release qualification
is tracked [separately](../reports/wasm64.md).

**Scope** [Language §§6, 7 and 16](../../specs/initial/AI_Native_Systems_Language_SPEC.md)
and [Wasm ABI registry](../../specs/wasm64/SPEC.md#r5-wasm-application-binary-interface-abi-registry). This decision extends
[ADR-006](ADR-006-panic-is-a-trap.md) to library instances.

## Context

A host can reuse a packet parser or other synchronous Kern computation
without adopting a process model. The compiler already reasons about
eight-byte pointers in layouts, raw accesses and copy budgets. An early
wasm32 experiment put a tag after a pointer at byte 4 while Kern reported
byte 8. A wasm32 port needs target-dependent layout throughout the
compiler. Silently changing the triple could corrupt a host buffer.

## Decision

The Go compiler accepts `wasm64` as an alias of
`wasm64-unknown-unknown`. It produces a core WebAssembly library with one
unshared Memory64, scalar exports and at most one trap import. An entry
module declares its interface with ordinary `extern "C"` definitions.
No new source syntax, `main`, system allocator or WASI startup is required.
The self-hosted compiler remains outside this decision.

Rejecting every module that mentions a hosted facility would exclude
reusable code with an unrelated logging helper. Relying on linker garbage
collection would make acceptance depend on optimization. Instead, check
the conservative closure of the exports on validated semantic IR before
optimization. Include indirect calls, implicit drops and dead branches.
Keep budgets and project capability checks independent of this pruning.

The host grows memory for buffers between calls. It validates byte ranges
and supplies any guarantees a raw-pointer contract requires. The module
keeps its stack below static data. Its stack checks have a fixed upper
bound even when the host increases memory capacity.

## Amendment for wasm32

The Go compiler also accepts `wasm32` and `wasm32-unknown-unknown`.
Selection precedes prelude loading, layout and optimization so the
checked offsets match emitted loads and stores. The new ABI uses byte
`0x02` and 32-bit offsets. The original Memory64 ABI keeps `0x01`.
Both have 64-bit source spans. The browser starter selects wasm32 so a
host can run it without Memory64. Renderer selection is independent of
address width. See [R4–R6](../../specs/web-graphics/SPEC.md#r4-relationship-to-the-wasm64-proposal).

## Failure and compatibility

A trap ends one instance. The module calls `env.kern_trap` once and
executes `unreachable` if it returns. No Kern cleanup or resumption is
possible. A host that catches an exception retires the instance. It can
instantiate the compiled module again. Engine exhaustion may precede the
linear-stack check and remains an external failure with the engine's
original error.

The one-byte `kern.abi` payload versions the exported interface and trap
contract independently of the compiler's JSON schema. Changing either
contract incompatibly requires a new ABI version. The host rejects unknown
versions. See the [runtime guide](../runtime.md#14-webassembly-libraries) for the
wire types and host obligations.
