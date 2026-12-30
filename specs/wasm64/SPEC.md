# WebAssembly Memory64 libraries in Kern

**Version 0.1 · Proposed · 2026-12-30**

**Implementation** [PLAN.md](PLAN.md) · **Evidence** [Experimental driver](../../tools/kern-wasm/README.md)

## 1. Goals

A Kern project distributes a single `.wasm` library that a browser or
another WebAssembly host loads and calls. The shipping Go compiler owns
target selection, checking, diagnostics, code generation and linking.
The host owns the application lifecycle and supplies data. Developers
test the same Kern logic on a native host and ship it as a Wasm library.

The first supported target is **`wasm64-unknown-unknown`**, abbreviated
`wasm64`. It produces a core WebAssembly module with one unshared 64-bit
linear memory (Memory64). V1 covers synchronous computation, including
Kern's existing packet parser. It adds no source syntax. The requirements
below define the proposed behavior of the shipping compiler. Today only
the standalone experiment exists.

```kern
module math
extern "C" func twice(x: i32) -> i32 { return x * 2i32 }
```

```sh
kern check --target=wasm64 math.kern
kern build --target=wasm64 --opt=release -o math.wasm math.kern
```

Or put this in `kern.mod` and run `kern check` and `kern build` from the
project directory.

```json
{
  "entry": "math.kern",
  "target": "wasm64-unknown-unknown",
  "opt": "release",
  "output": "math.wasm",
  "caps": { "math": ["ffi"] }
}
```

A minimal JavaScript host, given the module bytes in `bytes`, is

```js
const { instance } = await WebAssembly.instantiate(bytes, {
  env: { kern_trap(kind, start, end, file) {
    throw new Error(`Kern trap ${kind} at ${start}..${end}, file pointer ${file}`);
  } }
});
console.log(instance.exports.twice(21)); // 42
```

This minimal example assumes a known v1 artifact.
A failed invocation ends the instance's usable lifetime (§5). Production
hosts must enforce that rule even when an exception is caught outside Wasm.

### Terms

- WebAssembly (Wasm) denotes the core binary format. WebAssembly System
  Interface (WASI) defines system services outside this target.
- The compiler emits Low Level Virtual Machine (LLVM) intermediate
  representation and links modules with LLVM’s linker (LLD). The
  command-line interface (CLI) accepts the same target names as the
  project manifest.
- Single instruction, multiple data (SIMD) refers to vector operations.
  Continuous integration (CI) runs the release checks.
- An architecture decision record (ADR) documents a language decision.

### Non-goals

Executables with `main`, WASI, the component model, arbitrary
host imports, a built-in allocator, shared memory, threads, browser APIs,
native debugging, a Wasm test runner, the self-hosted compiler and wasm32
are separate work. There is no fallback to a different address width.
The experiment found that Kern reported 16 bytes for
[`Slot`](../../tools/kern-wasm/testdata/slot.kern) on both targets while
LLVM stored the tag at byte 4 on wasm32 and byte 8 on wasm64. A wasm32
port needs target-dependent layout throughout the compiler.

## 2. Requirements for targets and commands

### R1. Selection and compatibility

Normalize the two spellings before comparing targets, evaluating budgets,
forming cache keys or writing target fields. The canonical spelling is
always the full triple. A CLI target and a machine request target must
agree after normalization (`API_TARGET_CONFLICT`). Either overrides the
manifest. The existing host and bare-metal defaults remain unchanged.
Reject any other target with architecture component `wasm32` or `wasm64`,
including WASI triples, with `CLI_INVALID_FLAGS` naming the supported triple.
Do not infer a target from an output extension.

The triple selects a library automatically. With no explicit environment,
infer the Wasm library environment. Accept `--env=wasm` and manifest
`"env": "wasm"` only with this target. An explicit CLI environment
overrides the manifest environment independently of target selection.
An effective `hosted` or `freestanding` conflicts with wasm64. An
incompatible combination is `CLI_INVALID_FLAGS` after merging settings.
Keep manifest syntax and field type errors under `PROJECT_INVALID`.

### R2. Commands and options

| Surface | Required behavior for wasm64 |
|---|---|
| `check`, including JSON, `--human`, incremental checks and `dev --check-only` | Apply R3–R6 without invoking external tools, including on cache hits. |
| `build` | Apply the same library checks, then R7–R10. Accept `-o` or manifest `output`, CLI first. Keep the usual manifest-relative path resolution and mandatory output. |
| `emit-asm` | Apply library checks and emit Wasm target assembly for the requested level. Require Clang only. The result must assemble for the same triple. |
| `emit-ir`, `show-*`, `explain-ownership`, `gate` | Keep inspection usable for incomplete libraries. Use the selected target for target-dependent facts. `gate` accepts `--target=` and honors manifest target. Preserve existing root and baseline semantics. |
| `format`, structured edits, editor queries | Preserve existing source operations. No linker, engine or export requirement. |
| `run`, `test`, `debug`, `dev` build/run/test actions | Reject Wasm selection from flags or manifest before execution with `CLI_INVALID_FLAGS`. Explain that a host calls library exports. Never silently execute as native code. |

Both optimization levels are required. Default to `debug`. Use the
existing `--opt` and manifest precedence. Support `--stack-bytes` on
build, manifest `stack_bytes`, and build's `--emit-llvm=FILE`. The latter
writes the actual LLVM input to Clang. Use the canonical triple for
both the module and Clang. The `.wasm` extension is a convention.
`check --cache` retains its current meaning. Reject build `--cache` until the object
cache supports this artifact kind. Reject board, linker script, startup and heap settings
(including manifest fields), `--test-hooks`, `--debug` (DWARF),
`--backtrace`, both unsafe check-disabling flags and program arguments.
Use `CLI_INVALID_FLAGS`. Cross-target settings apply only to commands
that consume them. Preserve non-Wasm behavior outside the new selection rules.
The CLI spellings are `--target=NAME` and `--env=NAME`. For commands
without a target flag, apply the manifest guard and keep rejecting
unsupported flags. For `dev`, report errors through the existing cycle
result and exit conventions.

### R3. Project checks

Use normal module discovery, resolution, type, move, access and contract
checking. Keep test discovery, static test diagnostics and test budgets
in `check`. For the library rules, resolve the program **without** test
files, just as `build` does. A test cannot provide an export or bring a
host-only helper into the artifact. Reject explicit `_test.kern` build
and assembly inputs with `CLI_INVALID_FLAGS`. Given identical program inputs and
settings, the first failing stage wins in this order.

1. Request, project, configuration and file diagnostics.
2. Existing source checks and valid semantic intermediate representation (IR).
3. Declared budgets for the selected level and canonical target.
4. Manifest capability restrictions under Rule 6.9, including `ffi` for
   exports and `unsafe` for raw buffer adapters.
5. Library shape and names, then export signatures, then reachable
   operations (R4–R6).

Test-only errors independently fail `check`.
No budget or capability exemption is implied by dead-code elimination.
A successful check establishes source eligibility. It does not certify
an installed linker or a particular engine.

## 3. Public interface

### R4. Roots and symbols

The entry module must define at least one top-level `extern "C"` function
with a body and must not declare `main`. All such definitions in its
non-test entry files are roots. Each is exported exactly once under its
unmangled source name. Helpers, dependency definitions, specialized
functions, compiler glue, tables, stack globals and linker symbols are
private. A dependency's C definition reached by a root is internal.
A declaration without a body never creates an export.

Require boundary names to match `[A-Za-z_][A-Za-z0-9_]*` in full.
Reserve `memory`, `_start`, `_initialize`, names beginning with `__` or `kern_`, and the
compiler's runtime entry names. Reject conflicting live C symbols across
modules and collisions with compiler-generated symbols before emission.
Use the later declaration by file and byte offset for duplicates. Check
reserved names on live C declarations as well as public roots. A user
declaration cannot impersonate the trap import or a compiler helper.

### R5. Wasm application binary interface (ABI), version 1

After the ordinary Rule 7.2 checks, the public signature permits zero or
more by-value parameters and zero or one result from the following table.
A function with no result has no Wasm result.

| Kern | Wasm | JavaScript host representation |
|---|---|---|
| `i32`, `u32` | `i32` | Number, use `>>> 0` to read unsigned results |
| `i64`, `u64`, `isize`, `usize` | `i64` | BigInt, use `BigInt.asUintN(64, value)` for unsigned results |
| `RawPtr[T]` | `i64` | BigInt byte offset in this instance's memory, zero denotes null |
| `f32`, `f64` | `f32`, `f64` | Number, rounded to the declared precision |

Preserve integer bit patterns. The host must validate input ranges before
conversion. Exclude narrow integers, booleans and aggregate parameters
and results from the public ABI until their conversion and calling rules
are specified. Use explicit wrappers, e.g. `u32` for a byte. These limits
do not restrict internal Kern types. No hidden context, location, return
buffer or ownership argument crosses the boundary.

### R6. Supported operations

Compute a conservative closure from exactly R4's roots on the validated
module before inlining, dead-code removal or LLVM optimization, using
the selected prelude. Follow direct calls, function references, closures,
access releases, drops and nested destructors, generic specializations
and intrinsic callbacks. For indirect calls include matching creations
in the module using the signature rules of
[the cost gate §2.2](../cost-gate/SPEC.md). Traverse cycles to a fixed
point. Inspect all blocks of a reached function, including dead branches.
An otherwise unreferenced helper containing `println()` is allowed. A
reference inside a reached function counts even if never called. Exclude
unreached bodies and globals from target emission.

Support ordinary computation, checked operations, control flow, arrays,
structs, unions, slices, generics, ownership and destruction, internal
function values and closures, read-only constants and contracted raw
memory operations where their entire closure is supported. User-defined
storage over host-provided bytes is allowed. The deciding test is the
operations reached, independent of module or type spelling.

Reject reachable foreign declarations without bodies, inline assembly,
thread-local storage, atomic operations, thread and synchronization
primitives, trap handler installation and operations requiring an
unprovided runtime or platform service. This includes console output,
system allocation, files, clocks, process and network access. Detect
operations lowered directly to instructions as well as runtime calls.
Reject all explicit SIMD operations in v1. Compiler-generated
memory copies, arithmetic helpers and trap delivery belong to the
backend. They are never user-declared host dependencies.

## 4. Artifact and memory

### R7. Module shape and linking

Produce one valid core Wasm binary with a single defined, exported,
unshared Memory64 named `memory`. Include exactly the R4 function exports
and no other exports. No start section, entry thunk, imported memory,
exported table, native startup, board code, hosted runtime, WASI or
JavaScript glue is required. Internal tables are allowed. The only
permitted import is zero or one instance of

```text
env.kern_trap (i32, i64, i64, i64) -> ()
```

It is required if a remaining code path calls it. Reject stubs that
substitute for a missing dependency. Use explicit exports, strict signature checking
and an import allowlist. Inspect the final linked module's actual section
types and names before publishing. Include exactly one custom section
`kern.abi` with payload byte `0x01` after its name. A breaking change to
the interface or trap contract requires another version. The reference
loader rejects missing, duplicate or unknown versions before calling code.

Use baseline scalar WebAssembly plus Memory64, bulk memory, mutable
globals, sign extension, nontrapping float-to-int conversions, reference
types and multivalue. Disable optional features outside that
set, including SIMD, threads, tail calls and exceptions. Require successful
independent validation under the documented feature set in CI.

### R8. Layout, buffers and stack

Use little-endian storage. Data pointers, `usize` and `isize` occupy eight
bytes, aligned to eight outside packed storage. Follow Kern §4.1 for
fields, padding, arrays, unions and access representations. Confirm
`show-layout`, `show-copies`, size and alignment intrinsics and observed
loads and stores agree. A slice inside the module consists of a pointer
and 64-bit length. It never crosses the ABI by value.

The module owns its initial pages. Place the downward-growing linear
stack first, reserve the lowest 16 bytes, and place static data above the
stack. Usable stack bytes default to 1,048,576. Accept 65,536 through
1,073,741,824 inclusive, round up to 16 and add the reserved 16 for
the initial stack pointer. CLI overrides manifest. Ignore
`KERN_STACK_BYTES`. The module neither grows memory nor claims new pages.

A host reserves scratch space by growing memory between calls. Use the
old page count times 65,536 as the base offset and recreate views after
growth. On failure, do not call the export. Check offset, length, end,
alignment, exact conversion to host indices and buffer capacity before
constructing a view. The host supplies initialized input, exclusive
mutable output and any lifetimes required by the wrapper contract.
Do not retain borrowed ranges beyond the call, reenter the instance,
or mutate memory concurrently. Pass outputs in caller-provided buffers.
Raw offsets are trusted under Rules 6.4 and 6.6. The compiler cannot
validate a host-provided pointer's provenance.

Check every linear frame before its first memory access. The resulting
stack pointer must lie in the inclusive unsigned range from 16 through
the initial stack pointer. Detect wraparound and any realignment or
temporary area below the lower bound. Include generated helpers and
leaf frames. No unchecked red-zone stores. Restore the stack on every
normal return. A failed check delivers `stack` under R9 before writing
outside the frame. Stack placement alone does not meet this requirement.

For example, with a requested 65,537 bytes the usable stack is 65,552
bytes, the initial pointer is 65,568 and a subtraction past zero fails
the upper-bound check. With a 65,536-byte usable stack, a forced
131,072-byte frame must trap even when the host grew memory first.

## 5. Failure semantics

### R9. Traps and host termination

Preserve all ordinary checked-mode protections in debug and release.
For a Kern trap, call `env.kern_trap(kind, start, end, file)` once,
immediately followed by Wasm `unreachable` if the import returns. No
destructors, releases, continuation or Kern unwinding run on that path.
The host copies the record and throws. It must retire the instance after
any exceptional invocation, even a raw engine fault. The reference host
enforces this by hiding raw exports and rejecting subsequent calls.
A fresh instance of the compiled module is usable.

The kind is the following stable zero-based index in order.

```text
0 bounds       1 overflow     2 div_zero    3 shift       4 conversion
5 generation   6 vacant       7 identity    8 disjoint    9 oom
10 stack      11 explicit    12 unreachable
```

Start and end are unsigned half-open byte offsets. File is a pointer
to a zero-terminated UTF-8 source name in module memory, zero if unknown.
Zero offsets together denote no span. Preserve call-site attribution
through standard library calls and inlining. Thread ID is implicitly
zero. The host reports raw offsets even if source lines are unavailable.

**Proposed clarification to language §6 and ADR-006.** Kern checks its
linear stack. The engine also limits its own call stack and resources.
Engine exhaustion sometimes stops execution before a Kern instruction runs.
Classify that as an external execution failure, retire the instance and
keep the engine error. Never invent a Kern kind or source span. Document
this distinction in the normative references before declaring support.

### R10. Correctness and output

Preserve existing arithmetic, conversion, NaN, signed-zero, checked
overflow, shift, division and remainder semantics. In particular, checked
64-bit multiplication and floating remainder must work without imported
compiler builtins or libm. Support large copies and overlapping moves.
Keep normal ownership cleanup on all successful returns, including early
returns. Optimize only after validating the original program and its
target requirements.

Stage outputs beside their destinations. Reject aliased input and output
paths, including the optional LLVM output. Finish all compilation,
linking and inspection before any replacement. Publish each file by
atomic rename, LLVM first and the module last. A failed build preserves
the previous module or leaves it absent. Separate renames do not provide
a transaction across both files. Report a late module rename failure
even if LLVM was already published. Clean temporary files on all handled
exits. Keep successful build output silent and existing exit statuses.

## 6. Diagnostics

### R11. Stable failures

Register the following codes. New language diagnostics share proposed
Rule 6.11, the Wasm library environment. New driver diagnostics share
Rule P.6. Keep the current wire shape and version negotiation. User,
configuration and tool installation errors exit 2. Compiler invariant
failures exit 3 with `INTERNAL`.

| Code | Location and required content |
|---|---|
| `WASM_ENTRY` | Offending `main` declaration or first entry file at 0–0 for missing exports. Explain that the module needs an `extern "C"` definition and no `main`. |
| `WASM_SYMBOL` | Offending name and collision or reservation reason, including the earlier file and span for duplicates. |
| `WASM_ABI` | First offending parameter or result per export. Name the export, position, type and supported representation. |
| `WASM_UNAVAILABLE` | User operation or reference. Name the unsupported operation or symbol and the Wasm target. Attribute library-only paths to the user call, implicit work to the containing declaration if no span exists. |
| `WASM_TOOLCHAIN` | Missing or incompatible tool, failed feature probe or external tool failure. Include tool, stage, triple and actionable reason. |
| `WASM_OUTPUT` | Invalid destination, path alias or write failure. Identify the path and operation. |

For shape errors check `main` first, then missing exports, then symbols.
Within a stage sort by file, start and code, breaking ties by end and
message. Combine all causes at each user span into one diagnostic. Show the
lexicographically first distinct cause and the number of others. Driver
errors use empty file and 0–0. No automatic fixes. Keep the existing
Rule 7.2 diagnostic for types invalid on every target. A missing tool
cannot mask source errors. A compiler-produced unexpected import,
incorrect signature, missing built-in helper on a qualified toolchain,
or invalid module is an internal failure. Never publish it.

## 7. Acceptance criteria

### R12. Required evidence

All rows must pass on the shipping CLI, in debug and release where
applicable. The prototype is a comparison point. A skipped required
engine or tool is an incomplete qualification.

| ID | Evidence |
|---|---|
| A1 | CLI, manifest and JSON selection agree, conflicts and unsupported commands fail early, cache changes do not leak between targets. |
| A2 | Cold and warm checks, build and assembly agree on program errors, including capabilities, budgets, bad exports, transitive unsupported calls and an unused hosted helper that passes. |
| A3 | Inspect binary sections and independently validate. Compare actual imports, exports, signatures and ABI version against expected values. Assemble `emit-asm` output. |
| A4 | Run the same binaries on Node, headless Chrome and an independent non-V8 Memory64 engine. Exercise scalar boundaries, signed and unsigned results, layout, callbacks, memory growth, cleanup, traps and instance retirement. |
| A5 | Run the unchanged packet parser with only a boundary adapter. Require sum 42, short header −1, truncated data −2, empty payload 0, ignored trailing bytes and 65,535 bytes of 255 summing to 16,711,425. |
| A6 | Compare deterministic native or interpreter results with Wasm for supported programs. Include checked i64/u64 products, float remainder, large copies, intentional traps, recursion and a single oversized frame. Verify kind and span for Kern traps. |
| A7 | Inject missing tools, invalid linker output and write failures. Verify no fallback, leaked temporary files or damaged previous module. |
| A8 | Pass native, freestanding, machine-API, registry and bootstrap regression suites. Record compiler revision, tools, engine versions, actual skips, module sizes and reproduction commands. |

**References.** [Kern language specification](../initial/AI_Native_Systems_Language_SPEC.md),
[ownership and runtime rules](../../docs/ownership.md),
[WebAssembly tool conventions](https://github.com/WebAssembly/tool-conventions/blob/main/BasicCABI.md),
[WebAssembly linker](https://lld.llvm.org/WebAssembly.html),
[JavaScript API](https://webassembly.github.io/spec/js-api/index.html)
and [engine limits](https://webassembly.github.io/spec/core/appendix/implementation.html).
