# Making wasm64 a first-class Kern target

**Plan for [SPEC.md v0.1](SPEC.md) · Implemented · 2026-12-30**

[Qualification results and reproduction instructions](../../docs/reports/wasm64.md)

This plan records the original Memory64 implementation. The
[web graphics plan](../web-graphics/PLAN.md) extends the compiler to
wasm32. The [ABI registry](SPEC.md#r5-wasm-application-binary-interface-abi-registry)
assigns separate interface versions to the two widths.

Ship a library target through the Go reference compiler. Use the existing
LLVM backend and a separate Wasm linker path. Keep the prototype available
as a reproducible comparison until the normal CLI passes the same tests.
The first public milestone is a checked, callable library. A runnable
WASI program would require a separate startup and system-service contract.

## Starting evidence

The working checkout at planning time included uncommitted compiler
changes on top of `3af0019`. Record the actual implementation baseline
before changing code. Pin the compiler source, flags and tools used for
each comparison. The following observations describe the local experiment
with LLVM and LLD 23.1.8 on macOS arm64.

| Observation | Consequence |
|---|---|
| The prototype driver (commit `f1ca14d`) built the [packet parser](../../examples/packet_parser/parser.kern) and an adapter into 358 bytes. Node and Chrome returned 42. | Keep the original parser as an acceptance fixture. Record size changes from stack checks and ABI metadata. Use the measured 358 bytes as a baseline. |
| Hosted function prefixes produced assembler errors. Freestanding emission bypassed them. | Give Wasm its own emitter settings. Neither the hosted fault handler nor bare-metal startup belongs in a module. |
| A pointer-bearing struct had tag offset 4 on wasm32 and 8 on wasm64. | Require direct inspection of memory as well as layout reports. |
| Dynamic checked `i64` and `u64` products requested `__multi3`. Dynamic `f64` remainder requested `fmod`. Both failed to link. | Qualify generated helpers before treating general numeric code as supported. |
| A small LLVM probe with `noredzone` and `llvm.stacksave` exposed the adjusted stack pointer before the first store at `-O0` and `-O2`. | A promising implementation for R8. It still needs proof across emitted frame shapes, helpers and supported toolchains. |

## Delivery sequence

Phase 0 tests the riskiest backend assumptions. Phase 1 establishes shared
types. Phases 2 and 3 consume those types independently. Phase 4 needs
both. Phase 5 integrates the commands. Phase 6 qualifies the release.
Keep each phase independently testable and commit it after its gate passes.
A partial backend stays behind internal APIs until Phase 5. Do not let
a selected Wasm target fall through to a native build during development.

### Phase 0 — Prove the stack and arithmetic strategy

**Covers R7–R10.** Add reproducible probes under `tests/wasm64`, including
the dynamic products, floating remainder and a non-elidable 256-byte frame.
Run them on the LLVM 20 toolchain used in Linux CI and the local LLVM 23
pair. Record the target flags, imports, assembly and engine behavior for
both optimization levels. A version qualifies only after all gates pass.

- Inspect the Wasm stack pointer after fixed allocas. Try `noredzone`,
  a stack-first link and an unsigned two-sided check before any stores.
  Check leaf frames below 128 bytes, alignment, hidden aggregate returns,
  large arrays, helpers, spills, tail calls and recursion. Force live
  memory traffic so the optimizer cannot erase the case. Verify the stack
  symbol starts where the linker contract says it does.
- Inventory unresolved symbols with `llvm-nm` on objects and compare the
  final import table. Include both float widths, arithmetic intrinsics,
  conversions, bulk copies and comparisons. Prefer inline checked multiply
  with guard cases for zero and signed minimum, or a small internal
  implementation using narrower products. Compare results to a wider
  integer oracle. Confirm LLVM does not regenerate the missing helper.
- Evaluate a self-contained, license-compatible floating remainder
  implementation for exact rounding and exceptional inputs. Include
  subnormals, infinities, signed zero, NaNs and extreme exponent gaps.
  Exclude fast math. Test memory helpers with overlapping moves.

**Gate.** Produce a working strategy for every observed implicit dependency
and demonstrate a controlled linear-stack trap before the first invalid
store. If LLVM moves a write ahead of the check, change the lowering or
use verified frame instrumentation. Do not ship unchecked code or make
arithmetic depend on host imports. Distinguish an engine recursion limit
from a deliberately forced linear-stack failure.

### Phase 1 — One resolved target and artifact kind

**Covers R1–R3, R11.** Introduce a shared target description, for example
`compiler/target`, carrying the canonical triple, environment, artifact
kind and validated stack configuration. Keep the description independent
of CLI parsing and LLVM packages.

- Normalize flags, request and manifest at one boundary. Track explicit
  settings separately from defaults. Extend `compiler/project/manifest.go`
  to parse the environment value. Defer combination checks until after
  precedence is known. Test the opt-in environment and target separately.
- Include canonical target and environment in incremental and dev session
  identities. Test edits between native and Wasm manifests, aliases, and
  cached results after changing capabilities. Keep native object caches
  out of the Wasm path.
- Keep `check.Entry` for application builds. Extract common preparation
  from `cmd/kern/run.go` and `compiler/backend/native/build.go` without
  adding Wasm exceptions to every native entry check. Separate shared
  checking and lowering from artifact-specific validation and optimization.
  Preserve test roots, incremental tokens and native code generation units.

**Gate.** Table tests cover both target spellings, conflicting requests,
manifest-relative paths, explicit environment overrides, malformed
settings and forbidden flag combinations. Existing native and board
selection and entry diagnostics remain unchanged.

### Phase 2 — Export roots, eligibility and source diagnostics

**Covers R3–R6, R11.** Build an export description from resolved declarations
and IR identities. Carry symbol, Wasm type, file, span and corresponding
function through emission and validation. Never infer exports by scraping
LLVM text. Validate ordinary FFI first and apply the narrower public ABI
to roots only.

- Factor the explicit-root traversal from `compiler/analysis/reach.go`.
  Its current `NewCallStructure` seeds every C definition. Seed only the
  entry definitions for Wasm. Preserve the cost gate's existing behavior.
  Retain indirect edges, closures, releases, callbacks, generated drops
  and recursive components. Use a fresh filtered module so private indexes
  and globals remain consistent. Revalidate it before optimization.
- Reuse the [freestanding attribution rules](../freestanding-availability/SPEC.md)
  implemented in `compiler/analysis/hosted.go`. Extend LLVM
  recording to distinguish runtime, foreign, intrinsic and compiler helper
  dependencies. The current `kern_` prefix filter in `llvm/types.go`
  misses `println` and other unprefixed entries. Check direct instructions
  for atomics, assembly, thread-local state and SIMD. Never use the board
  runtime's provided set for Wasm. Test recording against emitted symbols.
- Add Rule 6.11 language codes to `compiler/diag/codes.go`, update
  [ownership rules](../../docs/ownership.md), regenerate the rule table
  with `go generate ./compiler/diag` and review `spec/rules.lock`.
  Extend `tests/harness_test.go` with target-aware rejection and accepting
  twins. Preserve `TestRegistryCoverage` and the existing wire versions.

**Gate.** A missing export, duplicate, reserved name, invalid type, direct
and transitive foreign reference, implicit destructor, unused hosted
helper, dead branch, test-only root and indirect callback each have an
expected result. Compare diagnostic codes, spans and count at both levels.
Run source tests with no external tools on PATH.

### Phase 3 — Wasm code generation and checked execution

**Covers R5–R10.** Add an explicit Wasm mode to `compiler/backend/llvm`.
Emit one LLVM module using the selected prelude and execution passes.
Omit native function markers, stack probes specific to native platforms,
frame-chain attributes, startup, ABI sentinel, thread-local declarations
and hosted-only release optimizations. Keep Kern's checked operations,
trap locations and normal cleanup.

- Implement Phase 0's stack checks in all frame-producing paths including
  generated glue. Guard the actual adjusted pointer before any memory
  access. Emit a stackless trap path. Verify restoration on every normal
  exit and after repeated calls. Audit optimizer changes at both levels.
- Add the selected Wasm-only arithmetic and memory helpers. Keep private
  definitions in the emitted module or versioned, embedded support
  sources. Include licenses and provenance for any reused implementation.
  Verify these helpers obey the same stack and import rules.
- Compare generated signatures with the export description and inspect
  target assembly. Exercise internal closures, packed storage, union
  payload alignment, slices, pointer arrays, unsigned high bits, float
  boundaries and early-return destruction. Test absence of every native
  marker without changing the native assertions.

**Gate.** All probe objects assemble. No accidental platform symbol remains.
Assembly and execution tests prove checked overflow and stack traps, with
the correct file and span, in both modes. Existing LLVM tests pass.

### Phase 4 — Link, inspect and host the artifact

**Covers R7–R11.** Put the driver in `compiler/backend/wasm`. Probe Clang
and `wasm-ld` capabilities with a tiny compile and link, independently of
source checks. Record tested feature flags. Use argument vectors and a
private temporary directory.

1. Compile the emitted input for `wasm64-unknown-unknown`. Apply the
   feature profile and agreed optimization level. Use `wasm-ld -mwasm64`
   with `--no-entry`, `--stack-first`, `-z stack-size=N`,
   `--export-memory`, named function exports, `--fatal-warnings` and
   `--allow-undefined-file` containing only `kern_trap`.
2. Add the ABI section after stripping. Read the binary with a bounded
   section reader. Resolve function and import type indices, exported
   memory flags, memory count, version and start section. Compare against
   the export description. Test truncated, malformed and duplicate
   sections and wrong signatures. Use an independent validator in CI.
3. Add `WASM_TOOLCHAIN` and `WASM_OUTPUT` with CLI tests. Stage both
   outputs in their destination directories. Exercise input aliases,
   failed writes, failed renames, stale outputs and temporary cleanup.
4. Provide a small browser-compatible JavaScript reference loader under
   `examples/wasm64`. Verify version, feature support and imports. Expose
   checked calls and scratch buffers. Bound file-name reads, preserve
   the original exception and permanently retire a failed instance.
   Exercise a returning trap handler with a separate low-level test.

**Gate.** A valid module passes R7 inspection. Corrupt modules and
unexpected imports fail before publication. Tests demonstrate memory
growth, view renewal, isolated instances, failure retirement and safe
reuse of the compiled module with a new instance.

### Phase 5 — Ship through the ordinary CLI

**Covers R1–R11.** Connect the validated path to `cmd/kern/build.go`,
`main.go`, `commands.go` and `dev.go`. Keep native and freestanding
builds on their existing paths. Integrate the eligibility checks into
`checkExtras` and build using one ordered policy implementation. Ensure
that `check` and `dev --check-only` use the same non-test program even
on a cache hit. Avoid an extra full lowering when earlier stages already
have a suitable validated module.

- Route `emit-asm` through Wasm emission before Clang. Preserve the
  JSON result shape. Verify `--emit-llvm` matches the actual build input.
  Replace the unconditional host target in `cmd/kern/gate.go` for Wasm.
- Guard `run`, `test`, `debug` and executable dev actions, including
  manifest-only selection. The current debugger loads named sources
  directly, so test it explicitly. Check command help and error hints.
- Move the packet adapter, tests and browser demo to the supported
  example. Build from an installed CLI in an otherwise empty directory.
  Retain an offline demo rebuild command. Remove the duplicate experimental
  driver only after migrating every test and updating links to its evidence.

**Gate.** Run A1–A7 end to end through a freshly built CLI. Compare the
CLI packet results to the original parser. No example needs to build a
custom Go driver. Test the installed compiler without a checkout.

### Phase 6 — Qualification and documentation

**Covers R12 and sign-off for R1–R11.** Add a required Linux Wasm job
beside the native jobs in `.github/workflows/ci.yml`. Install pinned
matching Clang and LLD, ensuring `wasm-ld` is on PATH independently of
`ld.lld`. Pin a Memory64-capable Node, headless Chrome and a non-V8
engine such as Wasmtime with a small host harness. Qualify macOS arm64
before release. Validate the exact same binary hashes across engines.
Execute both optimization levels.

Provide a proposed `scripts/test-wasm64.sh` as the single reproduction
command. Local Go integration tests name missing dependencies when they
skip. The script sets `KERN_REQUIRE_WASM64=1` and fails on a missing tool,
engine, validator, required case or skipped suite. Save tool versions,
source revision, flags, binary hashes, sizes, suite counts, results and
any failures in `docs/reports/wasm64.md`. Retain deterministic seeds and
inputs for differential failures.

Update CLI help, README, `docs/INDEX.md`, the runtime and packaging guides,
the language specification §§6–7 and 16, and a target decision record.
Explain ABI v1, trap termination, engine resource failures, supported
operations, memory ownership, why wasm32 is deferred and the limits of
the self-hosted compiler. Verify wire schema compatibility.

**Gate.** Require all eight acceptance rows plus the repository checks.

```sh
go build ./...
go test ./... -timeout 20m
go test -race ./compiler/analysis/... ./compiler/backend/... ./cmd/kern/...
golangci-lint run ./...
scripts/test-wasm64.sh
```

Run the repository's native bootstrap and freestanding CI gates on their
supported hosts, including `scripts/bootstrap.sh` and a fixture run with
`KERN_REQUIRE_QEMU=1`. Publish the support claim only after recording results.
If a compiler version fails the stack or helper gate, leave that version
unqualified and report why.

## Requirements and evidence

| Specification | Implementation phases | Required acceptance rows |
|---|---|---|
| R1–R3, selection and policies | 1, 2, 5 | A1, A2, A8 |
| R4–R6, public ABI and reach | 2, 3, 5 | A2, A3, A4 |
| R7, binary contract | 0, 3, 4 | A3, A7 |
| R8–R9, memory and termination | 0, 3, 4 | A4, A5, A6 |
| R10–R11, correctness and failures | 0–5 | A2, A6, A7 |
| R12, qualification | 5, 6 | A1–A8 |

## After v1

Prioritize a bounded allocator over host-provided pages and a Wasm-native
test runner. Specify how allocation and host scratch space coexist before
enabling containers. Evaluate explicit host imports with capability
policies separately from WASI command startup. Keep wasm32 behind a
target-aware layout design and its own differential tests.
