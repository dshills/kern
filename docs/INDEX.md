# Kern documentation

Kern is a human-readable systems language designed for fast iteration
with AI coding agents. Start with a running program, then ask the
compiler for the evidence you need to review a change.

| I want to… | Start here | Next step |
| --- | --- | --- |
| Explore projects | [Graphics, physics and systems tools](showcase.md) | [Compare builds and runtime](benchmarks.md) |
| Choose a compiler | [Install a native kit or build from source](getting-started.md) | [Check what was tested on each host](reports/selfhost-correctness.md#native-release-candidate-assessment) |
| Write my first program | [Create a project, write a test and follow a destructor](getting-started.md) | [Example catalog](../examples/README.md) |
| Give an agent useful feedback | [Run a failing edit and repair it](ai-coding.md) | [Request schema](../tools/agent-api/schema.md) and [JSON Schema](../tools/agent-api/schema.json) |
| Iterate on a project | [Test on save or over stdin](dev.md) | [Editor setup](editors.md) |
| Review a performance change | [Catch a new allocation site](../examples/gate/README.md) | [Cost gates](cost-gate.md) and [bounds proofs](bounds-checks.md) |
| Simulate forces and fracture | [Springs, fracture and pieces](physics.md) | [Numerical control](../specs/kern-physics/probe/README.md) |
| Put Kern in a browser | [Build an interactive sculpture](../examples/web-graphics/README.md) | [Call a Wasm library from JavaScript](../examples/wasm64/README.md) |
| Work on the compiler | [Build Kern with Kern](self-hosting.md) | [Implementation status and verification](../selfhost/PLAN.md) |

## Writing and testing Kern

- **Values and access.** [Ownership](ownership.md) covers moves, temporary access,
  destruction and initialization. [Capabilities](capabilities.md) covers
  `needs`, `provide` and per-module restrictions in `kern.mod`.
- **Libraries.** Browse the [prelude and modules](stdlib.md), the
  [regular expression reference](regex.md), [HTTP](http.md), [TLS streams](tls.md),
  [SQLite](sqlite.md), [compression](compress.md), [ZIP archives](zip.md),
  [arbitrary-precision integers](bigint.md), [Unicode normalization and case folding](unicode.md)
  or the [library source](../std/).
- **Testing.** Start with [unit and trap tests](../examples/testing/stack/stack_test.kern).
  Add [properties](dev.md#property-tests), [custom generators](generators.md)
  or [stateful models](stateful-testing.md). Try [coverage guidance](dev.md#coverage-guided-testing)
  and [replay a saved failure](dev.md#keeping-a-regression).
- **Automation.** Read the [agent guide](ai-coding.md), the
  [development session protocol](dev.md#editor-and-agent-requests) and
  the [one-shot API](../tools/agent-api/schema.md). Use `kern version` for schema discovery.

## Targets and tools

| Environment | Implementation and contract | Evidence |
| --- | --- | --- |
| Interpreter | [Go interpreter](../compiler/interp/) and [development driver](dev.md) | [Edit and test latency](reports/dev.md) |
| Linux and macOS | [Runtime and ABI](runtime.md), [LLVM backend](../compiler/backend/llvm/) | [Code generation and linking](reports/llvm-codegen.md) |
| Bare metal | [Board porting guide](freestanding-porting.md) | [Available library calls](reports/freestanding-availability.md) |
| WebAssembly | [Library ABI](../specs/wasm64/SPEC.md) and [browser targets](../specs/web-graphics/SPEC.md#2-webassembly-library-targets) | [Memory64 qualification](reports/wasm64.md) |
| Interactive graphics | [Mesh normals and tangents](mesh.md), [mesh measurements](mass.md), [plane sections](section.md), [contours](contour.md), [mesh subdivision](refine.md), [geodesic spheres](icosphere.md), [sphere detail](lod.md), [surfaces of revolution](revolve.md), [signed distance fields](sdf.md), [isosurface extraction](isosurface.md), [ambient occlusion](occlusion.md), [scene writer](../std/scene.kern) and [wire protocol](../specs/web-graphics/PROTOCOL.md) | [Run the matrix](../scripts/test-web-graphics.sh) and [review device coverage](reports/web-graphics.md) |
| Kern Render | [Current web rendering modules](../examples/web-graphics/render/README.md) | [Portable renderer proposal](../specs/kern-render/SPEC.md) and [implementation plan](../specs/kern-render/PLAN.md) |
| Skeletal animation | [Skeletons](skeleton.md), [motion](motion.md), [inverse kinematics](ik.md), [skinning](skin.md) and [Wildlife](../examples/web-graphics/wildlife/README.md) | [Qualification and measurements](reports/skeletal-animation.md) |

For work at a trusted boundary, read the [unsafe audit](unsafe-audit.md)
and [security review](security-review.md). For distribution, see the
[release checklist](releasing.md), [native development kit](../selfhost/PACKAGE.md)
and [changelog](../CHANGELOG.md).

## Experiments and measurements

- [How fast is Kern compiling Kern?](reports/selfhost-benchmarks.md) compares
  a fresh check with a live edit, times both compilers on the same 20,304
  lines and tests five self-hosted builds against installed command-line tools.
- [What helped coding agents?](reports/agent-four-arms.md) compares semantic
  queries, text diagnostics and written proof rules. The [original task results](../bench/agent/REPORT.md)
  use the [revised scoring rule](reports/agent-metric-revision.md).
- [How quickly does an edit get a result?](reports/dev.md) separates checks,
  interpreter tests, native object reuse and linking.
- [How fast are the compiled programs?](reports/m1-pro-2026-12-29/README.md)
  covers the Go-built reference compiler on the M1 Pro and follow-ups. See also the
  [M4 Pro study](reports/quiet-host-2026-10-31.md), [execution report](../bench/REPORT.md)
  and [compile stress report](../bench/COMPILE_SPEED.md).
- To reproduce a benchmark, start with the [workloads](workloads/),
  [protocol](../bench/PROTOCOL.md) and [toolchain versions](../bench/toolchain.lock).
  [Rattle](../bench/rattle/README.md) has additional platform requirements.
- Browse the [design research](research-report.md), [references](references.md),
  [engineering reports](reports/) and [feature plans](../specs/).
  Reports record the revisions and machines tested. Plans include work in progress.

## Authoritative specification and language reference

The specifications, [ownership reference](ownership.md) and architecture
decisions define Kern's rules. An implementation disagreement is a bug.
The language specification takes precedence over the ownership restatement.

- [Language design and semantics](../specs/initial/AI_Native_Systems_Language_SPEC.md)
- [Grammar](../spec/grammar.ebnf), [types and layout](../spec/types.md),
  [memory model](../spec/memory-model.md) and [canonical formatting](../spec/format.md)
- [Diagnostic catalog](../spec/rules.md) and [frozen code-to-rule mapping](../spec/rules.lock)

## Architecture decision records

| ADR | Decision |
|---|---|
| [ADR-001](decisions/ADR-001-second-class-access.md) | Second-class access instead of first-class references |
| [ADR-002](decisions/ADR-002-arenas-and-handles.md) | Arenas, pools and handles as library types; no regions in the type system |
| [ADR-003](decisions/ADR-003-static-moves.md) | Static moves, no partial moves, no drop flags |
| [ADR-004](decisions/ADR-004-elision-and-multi-access.md) | Single-source elision, permission rule, release-escape rule, and unsafe multi-access returns |
| [ADR-005](decisions/ADR-005-out-convention.md) | The `out` convention with static per-field cleanup on error |
| [ADR-006](decisions/ADR-006-panic-is-a-trap.md) | Panic is a trap; no unwinding, no destructor cleanup, single trap-handler hook |
| [ADR-007](decisions/ADR-007-send-share-scoped-spawn.md) | Derived `Send`/`Share`/`Interior` markers; scoped spawn; thread results must be `Send` |
| [ADR-008](decisions/ADR-008-checks-on-by-default.md) | Bounds and generation checks on by default, with provenance of eliminated checks |
| [ADR-009](decisions/ADR-009-monomorphized-generics.md) | Generics monomorphized with nominal interface constraints; no dynamic dispatch in the core |
| [ADR-010](decisions/ADR-010-function-pointers-and-closures.md) | Function pointers and non-escaping closures; no escaping closures |
| [ADR-011](decisions/ADR-011-freestanding-runtime-facilities.md) | Mandatory freestanding runtime facilities |
| [ADR-012](decisions/ADR-012-trap-handler-obligation.md) | Trap handler as a documented trusted-boundary obligation |
| [ADR-013](decisions/ADR-013-self-hosting.md) | [Self-hosting](self-hosting.md) and the role of the Go reference compiler |
| [ADR-014](decisions/ADR-014-release-handle-width.md) | Release handles keep their generation (`PoolId` is 8 bytes) |
| [ADR-015](decisions/ADR-015-freestanding-trap-containment.md) | Containing a trap to one task in freestanding mode |
| [ADR-016](decisions/ADR-016-two-phase-edit-arguments.md) | Two-phase `edit` arguments |
| [ADR-017](decisions/ADR-017-runtime-architecture.md) | Runtime architecture |
| [ADR-018](decisions/ADR-018-wasm64.md) | WebAssembly libraries and trap termination |
