# Implementing browser 3D in Kern

**Desktop implementation · 2026-12-30** · [Requirements](SPEC.md) · [Wire format](PROTOCOL.md)

The [desktop report](../../docs/reports/web-graphics.md) records P6 timings
and P7 coverage. Run [the qualification script](../../scripts/test-web-graphics.sh)
with `--desktop` on a Mac to defer the physical iPhone. M4 remains open
until the mandatory device and CI rows pass.

## Delivery order

Start with a Three.js application that consumes a Kern mesh. This answers
the most useful integration question while the compiler gains wasm32.
Then move scene authoring into Kern. Use one host with two tested rendering
backends. Maintain the existing [raw WebGL experiment](../../tools/kern-wasm/webgl/README.md)
as an independent geometry and performance comparison.

| Milestone | Requires | What someone can use |
|---|---|---|
| M1 · Geometry preview | P0 | An existing Three.js application rendering the original Kern knot on a Memory64 engine. Experimental only. |
| M2 · Portable geometry | P1–P3 and M1 | The same source built for Safari using wasm32, plus a separately selectable wasm64 build. |
| M3 · Scene authoring | M2, P4–P5 | A stock host and typed Kern library with interaction, models and instancing. |
| M4 · Qualified browser release | M3, P6–P7 | Reproducible packages, Safari evidence and published support matrix. |

P0 and P1 can proceed independently. Prototype P4 against byte fixtures
during P2–P3. Integrate the real compiler before freezing the protocol.
Keep changes independently testable and commit after each gate. Record
the actual source revision, dirty files, tools and dependency lock at the
start of implementation. The [wasm64 plan](../wasm64/PLAN.md) is a proposal.
Share its work as it lands. Avoid parallel implementations of the library
driver, analyzer, binary validator or loader.

## P0 · Prove Three.js interoperability

**R1–R3, R7 · A3, A5.** Add an isolated package at
`examples/web-graphics`. Pin an exact Three.js release with a lockfile,
retain its license, and resolve the renderer, core and addons from that
same version. Keep Node and npm out of Go builds. Make the geometry adapter
importable without a global renderer, default canvas or second Three.js.

1. Run `node tools/kern-wasm/webgl/build.mjs` and retain the raw WebGL
   screenshot, numerical results and binary size. Feed the exact same
   trusted prototype bytes to a development-only adapter. Do not weaken
   the production ABI checks to accept the prototype.
2. Load the knot into an existing scene with a perspective camera, lighting,
   a standard material and [OrbitControls](https://threejs.org/docs/pages/OrbitControls.html).
   Use a six-float interleaved buffer, attributes at 0 and 3, and the
   73,728 static indices. Copy on shape change so the lifetime of the
   geometry is independent of the scratch buffer. Mark only dirty data for
   upload and recompute bounding volumes for ray picks and culling.
3. Exercise the legacy WebGLRenderer adapter, then use a common
   WebGPURenderer host with auto, forced WebGPU and forced WebGL 2 modes.
   Await initialization. Confirm the actual context with the pinned
   [renderer API](https://threejs.org/docs/pages/Renderer.html). Exercise
   failed initialization and a fresh canvas retry. Keep fallback policy
   in one place. Do not swallow errors from application code.
4. Count exports called, bytes copied, changed attributes and presented
   frames. Verify a 120-frame camera orbit makes zero new mesh calls or
   vertex/index uploads after warm-up. Test winding changes, radius limits,
   rejected inputs, two independent instances and disposal.

**Gate M1.** Reproduce the existing three windings, 12,288 vertices and
24,576 triangles on both backends with the same Wasm file. Require a
visible rendered frame and a correct pick, beyond a successful init.
Keep a browser test that mounts the adapter inside a caller-owned scene.
If the chosen Three.js revision fails a backend, fix or repin before
introducing permanent backend-specific application code.

## P1 · Make the target available before type checking

**R4–R5 · A1–A2.** Extend wasm64 plan phases 0–2 to include wasm32.

- Normalize aliases, environment, artifact kind, stack settings and data
  layout in a shared `compiler/target` value. Carry it from
  `compiler/project/manifest.go` and `cmd/kern` through resolution, IR,
  analysis, inspection, optimization and emission. Preserve the current
  native defaults. Test the full command and conflict table in wasm64 R2
  before enabling the new public target.
- In `compiler/resolve/exprs.go`, replace fixed isize/usize entries in
  `intLimits`. Follow `fits` through constant declarations, negation,
  generic instances and `constfold.go`. Inspect checks, literal coercions,
  array lengths and typed constants. Test 4294967295usize,
  4294967296usize, −2147483648isize and both adjacent out-of-range bounds.
- Audit the implicitly loaded [prelude](../../std/core.kern) first.
  Its allocation guards use 18446744073709551615usize and
  9223372036854775807usize. Derive the maximum with
  `wrapping_sub(0usize, 1usize)` and half of that value where the existing
  check protects doubling. Preserve overflow and OOM semantics. Audit
  `std/mem.kern`, `std/regex.kern` and all imported sources for typed
  sentinels. Use target-correct constant expressions where constants are
  required. Retain ordinary checks for unsupported hosted operations.
- Replace the unconditional `PtrSize` in
  [layout.go](../../compiler/layout/layout.go) with an explicit layout
  context. Include the target in both named and variant memo keys or
  give each layout its own caches. Audit every `layout.Of` and
  `VariantLayout` caller. Check saturation and final alignment rounding.
  Add target identity to module, prelude, specialization, interface,
  incremental and dev state that caches target-dependent facts.
- Audit `compiler/interp/values.go` and raw memory helpers. Keep the
  native interpreter as a fixed-width oracle only for portable cases.
  Use independent 32-bit expectations for width-sensitive arithmetic and
  layout. Do not claim a Wasm execution mode for `kern run` or `test`.

**Gate.** Check the actual knot and packet sources without external tools.
In one process alternate native, wasm32, wasm64 and wasm32 again, then run
the layout cases concurrently with the race detector. Require identical
diagnostics, layout and cost reports to isolated cold checks. Reject stale
64-bit results even for the same generic declaration pointer.

## P2 · Generate and inspect both library widths

**R4–R6 · A1–A2.** Extend wasm64 plan phases 0 and 2–4. Generate one
validated module per requested width. Test debug and release.

- Implement the shared export roots, capability and budget checks,
  conservative runtime closure and rejection diagnostics before optimization.
  Keep the trap import as the only external dependency. Inspect compiler
  helpers as well as user calls.
- Audit `compiler/backend/llvm/{types,instrs,calls,ssa,emit}.go`. The
  current sequence representation uses `{ ptr, i64 }` and `intBits`
  groups size types with i64. Distinguish addresses, lengths, pointer
  differences and genuine 64-bit fields such as trap spans. Review hidden
  returns, environment pointers, closure tables, aggregate alignment,
  drop glue, GEP indices, memcpy lengths and ptr/int casts. Verify Clang's
  target data layout against Kern, including indirect function calls.
- Review `compiler/lower` and `compiler/opt` for host-width constants,
  induction ranges, wraparound and eliminated checks. Keep native-only
  loop rewrites off these targets. Use dynamic tests near the 32-bit
  boundaries and compare optimized results with checked debug behavior.
- Compile and link with matching wasm32 or wasm64 triples and
  `wasm-ld -mwasm32` or `-mwasm64`. Probe both separately for stack
  instrumentation before every store, arithmetic helpers and allowed
  features. Force oversized frames after host memory growth, including
  alignment and subtraction wrap. Extend the binary inspector to check
  memory type, exact ABI byte, trap signature, exports and disallowed
  features. Reject a swapped byte, stale artifact or unexpected import.
- Adapt the [Slot fixture](../../tests/wasm64/slot.kern)
  to reserve its stated 16 bytes on either target. Compare the actual tag
  at offset 4 versus 8 and returned sizes 8 versus 16. Add packed, nested,
  union, array stride, generic, callback, slice-length, trap-file pointer
  and high-bit cases. Check raw bytes independently of compiler reports.

**Gate.** Both final binaries validate independently. Run the unchanged
parser with the wasm64 A5 expectations and the new layout and arithmetic
cases on both targets. No unchecked frame, signature mismatch or emitted
helper dependency can be deferred to the JavaScript host.

## P3 · Deliver the Safari geometry milestone

**R1, R3–R7 · A1–A3, A7.** Merge the production paths in wasm64 plan
phases 4–5. Build the same knot source twice with an installed CLI. Factor
a browser loader into the common Wasm support package. Compile the
selected bytes, inspect the version and memory type, check exports and
imports, and guard calls and scratch ranges by target. Do not expose raw
exports through the public wrapper. Test a retiring exception followed by
successful use of a fresh instance.

Replace BigInt-only assumptions in the experimental Node tests with
width-specific helpers. Use the original trig oracle on every vertex, guard
bytes and capacities one byte short. Include grow failure, detached views,
negative or fractional counts, upper-half unsigned results, exact end
boundaries and simulated ranges around 2³² without requiring a 4 GiB device.
Assert that a malformed wasm64 artifact cannot trigger a wasm32 retry.

**Gate M2.** Run the portable geometry adapter in real macOS Safari with
wasm32 on WebGPU and forced WebGL 2. Compare the same artifact in Chrome
and Firefox. On compatible engines also run the separately built wasm64
artifact. Save the actual backend and width per test. Publish the reusable
adapter and clean-project example independently of the scene library.

## P4 · Prove the scene contract in isolation

**R2, R6, R8–R9 · A4, A6.** Implement [protocol v1](PROTOCOL.md) with
a Kern writer and a JavaScript decoder. Keep a small independent fixture
generator and checked-in valid and rejected byte vectors in
`tests/web-graphics`. Verify header, step results, state initialization and
all twelve record types before involving Three.js.

- Implement `std/scene` with typed IDs, transforms, primitives, indexed
  geometry writers and bounded bulk matrix updates. Keep unsafe access in
  the adapter and minimal library helpers. Give application code a safe
  callback surface. Validate the actual source sketch with the compiler.
  Run writer math, bounds and error tests natively and as Wasm exports.
- Preflight every output reservation. Use explicit field encoding, no
  reinterpretation of pointer-bearing Kern structs. A partial write on a
  failed step never escapes. Verify equal bytes from both widths for
  identical inputs using exactly representable fixture values.
- Decode into a staged change set. Check count products before allocating.
  Validate references, ID lifetime, aggregate limits and camera state before
  mutation. Test truncated prefixes, trailing data, unsupported flags,
  infinities, stale resources, bad indices, duplicate IDs, malformed
  transforms, oversized batches and failure in the last record.
- Confirm a zero-change output is 16 bytes, one transform is 72 bytes
  including its frame header, and replacement of 1,024 matrices is
  65,572 bytes. Verify one update call per tick independent of scene size.

**Gate.** Run deterministic and randomized writer/reader agreement tests
without a GPU. Preserve failing seeds. A rejected update changes no live
object, leaks no resource and never replays an advanced application state.

## P5 · Build the retained Three.js host and starter

**R1–R3, R7–R9 · A3–A6.** Reuse P0's backend selection. Map the scene
registry to Three.js groups, meshes, standard materials, lights, cameras
and instance batches. Apply transforms in local space. Update world
matrices and bounds before raycasting. Keep shared-resource ownership
separate from the parent tree. Handle picks by node and instance ID.
Use one render loop and one listener set per mounted scene.

Build a small **kinetic sculpture** example. Place the Kern knot over a
textured base imported from an original GLB. Arrange 1,024 small adjustable
markers in one instanced mesh. Animate the parent, orbit the camera,
select a marker by click or tap and change its transform. Use a second
action to replace a shared finish, then remove and rebuild a group.
Show the selected ID, backend and target. Keep all scene-specific behavior
in Kern. Bundle a smaller starter with one lit box.

Validate asset IDs and the supported glTF subset during packaging. Include
file inventory, decoded texture sizes and licenses. Use one locked local
Three.js distribution and its matching addons. Test static HTTPS hosting,
loopback, an offline procedural bundle, a missing asset and a fresh project
outside the checkout. Document which modes require serving over HTTP(S).

**Gate M3.** Both examples run from the supported compiler. Changing a
material leaves geometry untouched. Moving the parent changes every child
without a geometry or instance upload. Updating the 1,024 transforms dirties
one batch. Compare the stock host with an independently authored Three.js
scene consuming the same geometry.

## P6 · Robustness, visual correctness and measurement

**R7–R10 · A4–A8.** Add a browser harness with fixed clock, seeded input,
fixed viewport, paused controls and counters outside timed runs.

1. Render a 256 × 256 diagnostic fixture with opaque unlit red and green
   overlapping triangles on black, single sampling and no tone mapping.
   Use a host test material for this fixture only. Check interior pixels at
   the overlap, exposed faces and clear background within 3/255 per channel.
   Check projected centers of three known markers within two CSS pixels
   and require exact picked IDs. Verify a material change affects its
   target region. Keep screenshots for the lit example. Avoid full-image
   byte equality across devices.
2. Test the missing-WebGPU path, both forced modes, no viable backend,
   DPR changes, touch, resize to zero, tab suspension, repeated mount and
   disposal, loss while loading and exceptions during update. Use
   `WEBGL_lose_context` where available and controlled WebGPU device
   destruction on a test-owned device. Require real loss and recovery on
   at least one implementation per backend plus deterministic injected
   failures on all. Verify exactly one loop and the same IDs after recovery.
3. Warm up for 120 frames and measure 600 frames at 1200 × 780, DPR 1,
   for the knot orbit, shape edits and marker animation. Record p50/p95
   CPU generation, validation, copy and submission times, frame intervals,
   bytes copied and uploaded, draw calls and resource counts. Repeat on a
   phone at its recorded viewport. Separate CPU timing from GPU timing
   and presentation. Compare against the raw demo on matched configurations.
   No speed claim follows from selecting WebGPU.
4. Run 25 teardown cycles. Require no live application resources, handlers
   or scheduled frames after disposal. Separate renderer caches from app
   counts. Reject duplicate submissions, stale callbacks or unbounded growth.
   Never require synchronous GPU readback in the normal render loop.

**Gate.** Ensure each renderer passes the correctness and transfer-count
checks. Publish timings with device context. Set future time budgets from
repeatable evidence. Keep the test instrumentation out of release bundles.

## P7 · Qualification and handoff

**R10 · A1–A8.** Add `scripts/test-web-graphics.sh` as the required
reproduction entry point. Run fast compiler, protocol and browser jobs in
CI and a release job on physical Apple hardware. CI uses a pinned Node,
Chrome, Firefox and independent Wasm validator. A WebKit automation build
is useful for early feedback. Drive actual Safari with
[Apple WebDriver](https://developer.apple.com/documentation/webkit/testing-with-webdriver-in-safari)
on the Mac and [a connected iPhone](https://webkit.org/blog/9395/webdriver-is-coming-to-safari-in-ios-13/).
Serve phone fixtures from a trusted HTTPS origin reachable by the device.
Use the exact same hashed artifacts as CI.

| Release environment | Mandatory tests |
|---|---|
| Current stable macOS Safari and physical iOS Safari | wasm32, auto, forced WebGL 2 and confirmed WebGPU on capable hardware on both platforms |
| Current stable Chrome and Firefox | wasm32, auto, forced WebGL 2, forced WebGPU where available, unavailable-path tests elsewhere |
| Memory64 engines in wasm64 R12 | Explicit wasm64 library suite, plus graphics on capable browsers |
| Native and board CI | Existing frontend, machine API, cache, layout, freestanding, bootstrap and race gates |

Qualify the versions actually recorded. Do not infer a minimum Safari
version from the WebGPU launch announcement. Require a real WebGPU-capable
device for each Apple row. Record any additional older-device compatibility
runs separately. A missing mandatory engine, device or check fails release
qualification even when a developer command permits named skips.

The full Apple job uses the following checks with the Linux CI artifact in `dist/`.

```sh
go build ./...
go test ./... -timeout 20m
go test -race -timeout 30m ./compiler/... ./cmd/kern/...
golangci-lint run ./...
scripts/bootstrap.sh
KERN_WASM_PLAYWRIGHT=1 scripts/test-wasm64.sh
scripts/test-web-graphics.sh --require-all --reuse
```

Keep the repository's native bootstrap and freestanding gates. Save the
matrix, browser and OS builds, hardware, versions, artifact hashes, flags,
counts, screenshots, timings, failures and exact rerun steps in
`docs/reports/web-graphics.md`. Update help, the documentation index,
language target rules, wasm64 proposal, ABI registry and starter instructions
together. Preserve the raw experiment until all comparisons are reproducible.

**Gate M4.** Sign off each acceptance row with evidence. Keep any unqualified
combination labeled experimental. Defer compute, custom materials and
additional scene commands until an application demonstrates the need.
