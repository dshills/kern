# Documentation Index

Specification documents, [`ownership.md`](ownership.md), and the architecture
decision records (`decisions/ADR-*.md`) are the normative authority for kern.
Where code disagrees with them, the code is wrong.

## Authoritative specification and language reference

- [`specs/initial/AI_Native_Systems_Language_SPEC.md`](../specs/initial/AI_Native_Systems_Language_SPEC.md) — v1.0 candidate language specification
- [`spec/grammar.ebnf`](../spec/grammar.ebnf) — formal grammar
- [`spec/types.md`](../spec/types.md) — type system and layouts
- [`spec/memory-model.md`](../spec/memory-model.md) — concurrency and atomic memory model
- [`spec/format.md`](../spec/format.md) — canonical formatter specification
- [`spec/rules.md`](../spec/rules.md) & [`spec/rules.lock`](../spec/rules.lock) — rule catalog and frozen diagnostic-code lockfile
- [`ownership.md`](ownership.md) — normative restatement of ownership and access rules, one rule per diagnostic code
- [WebAssembly Memory64 libraries](../specs/wasm64/SPEC.md) — target selection, eligibility, ABI v1, stack checks, host obligations and diagnostics

### Architecture Decision Records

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
| [ADR-013](decisions/ADR-013-self-hosting.md) | [Self-hosting bootstrap](../selfhost/PLAN.md) underway, Go remains the reference compiler |
| [ADR-014](decisions/ADR-014-release-handle-width.md) | Release handles keep their generation (`PoolId` is 8 bytes) |
| [ADR-015](decisions/ADR-015-freestanding-trap-containment.md) | Containing a trap to one task in freestanding mode |
| [ADR-016](decisions/ADR-016-two-phase-edit-arguments.md) | Two-phase `edit` arguments |
| [ADR-017](decisions/ADR-017-runtime-architecture.md) | Runtime architecture |
| [ADR-018](decisions/ADR-018-wasm64.md) | WebAssembly Memory64 libraries and trap termination |

## Guides and technical references

- [`stdlib.md`](stdlib.md) — standard library overview (prelude and all 13 modules)
- [`capabilities.md`](capabilities.md) — compile-time capability injection (`needs`/`provide`) and `kern.mod` per-module capability restrictions (`caps`)
- [`regex.md`](regex.md) — `std/regex` syntax, semantics, and guarantees
- [`runtime.md`](runtime.md) — hosted and freestanding runtime reference, ABI entry tables and the [Wasm64 host contract](runtime.md#14-wasm64-libraries)
- [Wasm64 packet parser](../examples/wasm64/README.md) — build a library and call it from a JavaScript host
- [`freestanding-porting.md`](freestanding-porting.md) — porting the freestanding runtime to a target board
- [`bounds-checks.md`](bounds-checks.md) — bounds-check proof rules and how to write provably check-free indexing
- [`cost-gate.md`](cost-gate.md) — `show-reach` and `kern gate` cost budgets
- [`editors.md`](editors.md) — LSP setup for Neovim, Helix, and Emacs
- [`generators.md`](generators.md) — constrained vectors, optional values and Unicode records
- [`stateful-testing.md`](stateful-testing.md) — operation sequences and reference models
- [Coverage-guided testing](dev.md#coverage-guided-testing) — fuzzing, regression capture and replay
- [`dev.md`](dev.md) — incremental checks, testing on save, [property tests](dev.md#property-tests), native rebuilds and the agent protocol
- [`unsafe-audit.md`](unsafe-audit.md) — inventory and invariants of every `unsafe` block in the standard library
- [`security-review.md`](security-review.md) — compiler and runtime security review
- [`releasing.md`](releasing.md) — release checklist and packaging process
- [`tools/agent-api/schema.md`](../tools/agent-api/schema.md) — machine API JSON request/response contract
- [`examples/README.md`](../examples/README.md) — catalog of example programs

## Research, workloads, and benchmarks

- [`research-report.md`](research-report.md) — design research report
- [`references.md`](references.md) — bibliography checked by `tests/citations_test.go`
- [`workloads/`](workloads/) — specifications for the thirteen benchmark workloads
- [`bench/PROTOCOL.md`](../bench/PROTOCOL.md) & [`bench/REPORT.md`](../bench/REPORT.md) — execution benchmark methodology and latest 7-language run (C, C++20, Rust, Go, kern, Blood, Rattle)
- [`bench/COMPILE_SPEED.md`](../bench/COMPILE_SPEED.md) — synthetic compile-speed stress benchmark (`bench/compile_stress`) across check, debug, and release builds
- [`reports/dev.md`](reports/dev.md) — incremental checks, interpreter tests and native rebuilds after real edits
- [`bench/rattle/README.md`](../bench/rattle/README.md) — running the Rattle benchmark rows on `linux/amd64`

## Historical engineering records

- [Wasm64 qualification](reports/wasm64.md) — toolchains, engines, test coverage and limitations
- [`reports/`](reports/) — engineering reports per implementation phase and feature (including [`reports/freestanding-availability.md`](reports/freestanding-availability.md), [`reports/runtime-summary.md`](reports/runtime-summary.md), and [`reports/perf-review.md`](reports/perf-review.md))
- [`specs/`](../specs/) — per-feature design specifications and implementation plans
- [`CHANGELOG.md`](../CHANGELOG.md) — release notes and historical changes
