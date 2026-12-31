# Wasm64 ABI v1 qualification

The Go reference compiler at `af75b4d` built the same 437-byte release
packet parser on macOS and Linux. Both outputs have the same SHA-256.
The original experiment at `f1ca14d` was 358 bytes. The 79-byte increase
buys the checked library contract, including a version marker. Other
programs can differ between LLVM versions, as the suite below shows.

## Installed Kern compiler with portable trap paths

With the compiler changes in `cf0fdd3`, the installed Mac kit passed
`scripts/test-wasm64.sh --selfhost` with Go blocked. The run covered
32 checks of the eight Wasm fixtures, a manifest project outside the
checkout, interpreter and native oracles, and both optimization levels.
All six modules passed Node 26.15.1, Wasmtime 51.0.0 and Chrome
159.0.8154.113. The Go reference invocation also passed on the Mac.

The Linux kit built the same fixtures and ran the oracles, Node and
Wasmtime locally. Chrome for Testing could not start its sandbox on this
Linux host. We transferred the six modules and their layout and copy
reports, checked the module digests and ran `tests/wasm64/verify.sh` on
macOS. The six Linux outputs passed all three engines there. The twelve
module digests match the table below. This leaves local Linux Chrome
unverified.

The [graphics regression](web-graphics.md#self-hosted-builds) exposed a
path dependency outside the original fixtures. Moving a manifest project
or its compiler kit used to change the Wasm bytes. The driver now records
working-directory-relative project paths for relative entries and stable
`std/NAME.kern` paths for library sources. The
[relocation test](../../tests/selfhost_wasm_library_test.go) reproduces
the failure on both pointer widths with the previous compiler and compares
the entire output after moving both directories.

## Self-hosted compiler at `fcc7b91`

The Kern-built compiler produced the same 950-byte release packet parser
and 420-byte release slot module on macOS arm64 (Clang and LLD 23.1.8)
and Linux x86-64 (Clang and LLD 18.1.3). The release suite differed by
16 bytes. Both versions passed the same tests. The reference compiler's
release packet parser was smaller at 437 bytes on macOS.

The [fixture builder](../../tests/wasm64/build.sh) now selects
`run --engine=interp` for the self-hosted driver. Its default `run`
uses native execution, so an earlier run exercised the native backend
twice. The script also passes `--trim-paths` to the self-hosted Wasm
build. Absolute paths in trap records had changed the binary when
the checkout moved. Both modes now reproduce all three modules byte
for byte across two macOS checkout locations.

On both hosts, the reference and self-hosted drivers ran the interpreter
and a separately compiled native executable in debug and release.
Node 26.15.1 and Wasmtime 51.0.0 ran each host's modules locally.
Chrome 159.0.8154.113 on macOS executed both sets of modules. The
pinned Linux Chrome for Testing 159.0.8154.112 could not start its
sandbox. The Linux Chrome gate remains open. The full
[`scripts/test-wasm64.sh`](../../scripts/test-wasm64.sh) reference
check passed on macOS.

To reproduce the self-hosted run, build the [native compiler](../self-hosting.md),
set up the three engines as described below and run from the checkout root.

```sh
out=$(mktemp -d)
tests/wasm64/build.sh "$PWD/dist/bootstrap/kern-self" "$out"
tests/wasm64/verify.sh "$out"
```

| Build host | Mode | Module | Bytes | SHA-256 |
| --- | --- | --- | ---: | --- |
| macOS | debug | packet | 3909 | `b9e9883cd28484aa541dd84ac9be50cbd55c8bfcd8b2fca2e5543d83eee26633` |
| macOS | debug | slot | 587 | `71a4ffb64e0a6312629f7f19f38ffe51169ddbf4c93c3cb5e5167be245ff3beb` |
| macOS | debug | suite | 6570 | `7e46445e0a32884bd399910cacd112e6a119847329a4f5d2a6d56d497435a908` |
| macOS | release | packet | 950 | `02e293b7ac756c6ee37fd6d820fbd0faebd0b1c27a60c8ab7aa6fb14d4b538ad` |
| macOS | release | slot | 420 | `8fde6a6b5ac7b28ca82f385138df484291f85cc0f1574d16cf3488b9173cfc74` |
| macOS | release | suite | 4031 | `4a887de167571a4f0cfbfe385683df9e1c46cacc9f7783d6af9952cb8a04450d` |
| Linux | debug | packet | 5577 | `ce37905d40447de47cec1191975f3553ed07bce7bd12b452cd96f5eb93190966` |
| Linux | debug | slot | 861 | `24bafbcd9db9686e8d6861683fda4e0ca6ce74034076692e29a15e84cd53c129` |
| Linux | debug | suite | 9531 | `b5393780a30f66efe4fa488fd1e3b0cea1224987b3be196b18aabb45e6b30e0d` |
| Linux | release | packet | 950 | `02e293b7ac756c6ee37fd6d820fbd0faebd0b1c27a60c8ab7aa6fb14d4b538ad` |
| Linux | release | slot | 420 | `8fde6a6b5ac7b28ca82f385138df484291f85cc0f1574d16cf3488b9173cfc74` |
| Linux | release | suite | 4047 | `4d33bbd3a3145c97c193c610093871be842ea0a078ac18176a2652ffc64ff8cd` |

## Scope and reproduction

Local run on 2026-12-30 with Go 1.27.5 and the fixtures in this revision.
The final integration includes Kern Development through `a3788b0`.
The compiler source hash can be checked with `scripts/bootstrap.sh --input-hash`
against [the pinned seed](../../selfhost/stage0.sha256).

| Build host | Clang and LLD | Comparison | Execution of the resulting modules |
|---|---|---|---|
| macOS arm64 | Homebrew 23.1.8 | Kern interpreter and native executable | Node 26.15.1, Chrome 159.0.8154.113 and Wasmtime 51.0.0 on macOS arm64 |
| Ubuntu 24.04 arm64 container | Ubuntu 20.1.2 | Kern interpreter and native executable in Linux | Same three engines on macOS arm64 |

Both optimization levels passed for each toolchain. The Linux compiler
was cross-built with `CGO_ENABLED=0 GOOS=linux GOARCH=arm64`. Its
[build script](../../tests/wasm64/build.sh) ran in a network-disabled
container. The [verification script](../../tests/wasm64/verify.sh) then
read the output directory on macOS. This tests Linux code generation
and binary portability. The [Linux x86-64 CI job](../../.github/workflows/ci.yml)
runs the whole sequence on one host and pins a separate Chrome for
Testing build. Its hosted run remains unverified locally.

Put matching `clang`, `llvm-nm` and `wasm-ld` on PATH. Install a
Memory64-capable Node and Chrome. From the repository root run

```bash
python3 -m venv dist/wasmtime
dist/wasmtime/bin/python -m pip install wasmtime==51.0.0
PYTHON="$PWD/dist/wasmtime/bin/python" scripts/test-wasm64.sh
```

Use `CHROME_BIN` to select a different Chrome executable. The script
requires all three engines. It prints tool versions, the source revision,
probe commands, test names and hashes. To retain build artifacts, run
`go build -o dist/kern ./cmd/kern`, then
`tests/wasm64/build.sh "$PWD/dist/kern" "$PWD/dist/wasm-check"`
and run `tests/wasm64/verify.sh dist/wasm-check` with the same Python.

## What passed

- **A1–A2**. The focused run passed 28 top-level Go tests and fuzz seed
  groups with no skips. These include eight paired fixture cases,
  CLI and manifest selection, wire versions, cache changes, dev cycles,
  capabilities, budgets, reachability and diagnostics with an empty PATH.
  A fresh binary built a library outside the checkout. Calling
  `twice(21)` returned 42.
- **A3**. The compiler inspected the actual section structure, names,
  signatures, Memory64 and ABI version. Wasmtime independently validated
  the instruction streams with optional features restricted. Clang
  reassembled the CLI assembly at both levels.
- **A4–A5**. For each of 12 artifacts, Node and Wasmtime read the same
  file. Chrome ran the Node test functions on those exact bytes embedded
  as base64. The offline demo also returned 42. Each engine exercised
  every packet prefix, trailing bytes, an empty payload and 65,535 bytes
  of 255. Results included −1, −2, 0 and 16,711,425. The 16-byte Slot
  stored its tag at byte 8, matching the inspection command.
- **A6**. Tests covered integer high bits and overflow, both floating
  remainder widths, unaligned packed fields, closures, overlapping moves,
  cleanup on both return paths and repeated calls. The JavaScript suite
  counted 16,384 drops. The arithmetic probe checked 288 signed and
  unsigned multiplication cases and 392 remainder cases per build.
  The LLVM execution test also used 4,096 binary64 pairs with seed 1234.
  A 128 KiB frame and recursion both delivered a stack trap with the
  expected file and byte span. The 16-byte guard and host scratch
  remained unchanged. A returning trap import led to `unreachable`.
  The reference host refused to reuse a failed instance.
- **A7**. Negative tests injected tool failures, corrupt modules,
  invalid signatures, aliased paths and publication failures. A failed
  final rename preserved the previous module.

## Binary evidence

`kern build --target=wasm64 --stack-bytes=65536` used `--opt=debug`
or `--opt=release` with the relative input paths in the build script.
Clang used `-O0` or `-O2` for the program and `-O2` for stackless
support. The [driver](../../compiler/backend/wasm/build.go) selects
`-mcpu=mvp` and explicitly enables bulk memory, mutable globals,
sign extension, nontrapping float conversions, reference types and
multivalue. The linker places the stack first with a top of 65,552,
exports memory and the named functions and allows only `kern_trap`.

| LLVM | Level | Module | Bytes | SHA-256 |
|---|---|---|---:|---|
| 20 | debug | packet.wasm | 4150 | `2cb72bfbb6c7518932a40f257d6e2a0f9ab2a88090e34f0c10a23e175481a98d` |
| 20 | debug | slot.wasm | 542 | `9ac13d102ed479b49b60b3b6aa8a27e2bedb210e8e176aec32db0cdff08b695d` |
| 20 | debug | suite.wasm | 6968 | `af7f02b3d1a69a457b814fb57469ad49545f4cd3afe7a7e37210e79e5fb1349d` |
| 20 | release | packet.wasm | 437 | `da78b59f786bd626da58ccfe73fc6573cafc6ce1cb025820dca6ab147e8d6e6d` |
| 20 | release | slot.wasm | 289 | `872ce2a7810a95bbecd72847f8e39dcb6397d2db33afb3fd665bb21b9892c78b` |
| 20 | release | suite.wasm | 3266 | `33e29c268f183d1830fa106204102095a9d6fd5fdde6cf2d041fb74c337cb938` |
| 23 | debug | packet.wasm | 3005 | `ca8d7706c29f5b1dee0c1cbeacd2a61b9a388d5cdcb62372fa102a4fab3a692a` |
| 23 | debug | slot.wasm | 379 | `9f4e534248ca3f271fccc244143c17831782cced0fce150773649b66d1e551df` |
| 23 | debug | suite.wasm | 4870 | `728630e5e00fd78a132ff158c7235b58bbd854296ff42dc45b49b5b0c1377739` |
| 23 | release | packet.wasm | 437 | `da78b59f786bd626da58ccfe73fc6573cafc6ce1cb025820dca6ab147e8d6e6d` |
| 23 | release | slot.wasm | 289 | `872ce2a7810a95bbecd72847f8e39dcb6397d2db33afb3fd665bb21b9892c78b` |
| 23 | release | suite.wasm | 3215 | `892fd717d2499da426b877c308dfa6321667ce96e9030f8113a5a5417c0dbd7e` |

## Repository regression checks

The integration included the self-hosted compiler's generated diagnostic
table and input pin. Its backend remains native. For the full test run,
the native test driver came from `scripts/bootstrap.sh` followed by
`scripts/selfhost-rebuild.sh`. Stages 2 and 3 compared byte for byte
(SHA-256 `3726bacca8e2e361cc86e988085d4049742b5f6aa7ef421738c81db132cfcd71`).
All three stages emitted the same LLVM. The compiler's 65 tests passed
with no live allocations.

**A8**. The final repository check passed on macOS arm64 with QEMU
11.2.0. The Go suite reported 778 passing top-level tests and fuzz targets,
including 708 fixture subtests (18 freestanding). Five unrelated tests
skipped. `TestDevLinkRetry`, `TestDevSingleLinkerFallback` and
`TestMainStackUnavailable` require Linux. `TestFixturesSanitized` and
`TestSanitizerDetects` require the separate opt-in sanitizer job.
No Wasm test skipped.

The suite ran in four complementary groups. All 123 top-level names
listed by `go test ./tests -list '^(Test|Fuzz)'` ran exactly once.
The default native dev tests also passed independently without a
`KERN_FRONT` override. The compiler and CLI race tests, lint, shellcheck,
actionlint and generated documentation checks passed. Reproduce the
repository run with

```bash
go build ./...
scripts/bootstrap.sh
scripts/selfhost-rebuild.sh
export KERN_REQUIRE_QEMU=1 KERN_REQUIRE_WASM64=1
go test ./... -skip '^TestSelfhost' -timeout 25m
export KERN_FRONT="$PWD/dist/bootstrap/kern-self"
go test ./tests -run '^TestSelfhostIR$' -timeout 25m
go test ./tests -run '^TestSelfhost(JSON.*|QuickFix.*|Dev.*)$' -timeout 25m
go test ./tests -run '^TestSelfhost' -skip '^TestSelfhost(IR|JSON.*|QuickFix.*|Dev.*)$' -timeout 25m
go test -race ./compiler/analysis/... ./compiler/backend/... ./cmd/kern/...
golangci-lint run ./...
```

## Failures encountered and resolved

- The optimizer initially turned the high half of a wide product back into
  a call to `__multi3`. A separate non-inlined helper avoids that cycle.
  Each build checks the generated support assembly for recursion and use
  of the linear stack before assembling it.
- The first regression run found a stale rule table and hosted-function
  inventory. The new adapter needs its parser in the same compilation
  unit. The refreshed inventory lowered all 401 programs, with the same
  hosted requirements as before.
- The native parity tests originally expected library-only errors on a
  hosted target. The hosted suites now check these inputs for acceptance,
  while the Wasm fixtures still require the exact target errors. The
  default native dev test also needs the debug runtime to emit its
  allocation report at EOF. Its leak assertion remains in place.
- During concurrent full-suite runs Chrome hit its teardown
  watchdog after rendering a successful result. Those runs did not
  qualify. The sequential rerun exited cleanly for all eight browser
  invocations. The script checks the process status and rendered result.

The [standalone example](../../examples/wasm64/README.md) specifies a
64 KiB usable stack to reproduce the measurements. With the default
1 MiB stack, the same release command produced 441 bytes under LLVM 23.
Neither file size includes the linear memory that an instance reserves.
