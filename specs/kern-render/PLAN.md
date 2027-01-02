# Implementing Kern Render

**Opt-in implementation · 2027-01-01** · [Specification](SPEC.md)

See the [implementation](../../render/README.md) and [measured results](../../docs/reports/kern-render.md) for delivered features and open gates. The checklist below preserves the full qualification targets.

Build one complete path from an unchanged Kern scene to a browser canvas.
Start with the box, then light Sun Pavilion with its own HDR environment.
Keep the Three.js host and current direct renderer available as independent
references. The first opt-in release ends at P5. No release or default
change is implied by this proposal.

## Delivery map

| Phase | Depends on | Exit evidence | Spec |
| --- | --- | --- | --- |
| P0 | — | Frozen scene corpus, baselines and packet fixtures | R1, R4, R6 |
| P1 | P0 | Portable Kern scene registry and replay | R2–R3 |
| P2 | P1 | Kern frame planner, orbit and picks | R2–R5 |
| P3 | P0, then P2 for integration | Box drawn by two thin browser adapters | R1–R4 |
| P4 | P2, P3 | Photographic lighting, HDR and shadows | R5 |
| P5 | P4 | Two unchanged scenes, packaging and qualification | R1–R6 |
| P6 | P5 | Additional scene profiles and asset parity | R1, R3, R6 |
| P7 | P5, then relevant P6 features | City features extracted and consumers migrated | R5–R6 |
| P8 | P2 for replay, P5 for visual comparison | Native Metal and Vulkan qualification | R4, R7 |
| P9 | Per-scene evidence | Default selection and retirement review | R6–R7 |

Each phase ends in tested, independently revertible commits. Record actual
commands, fixture hashes, device names, timings, regressions and skips in
a new `docs/reports/kern-render.md` as work lands. Keep large captures in
ignored build output. Only retain approved small fixtures with provenance.

## P0 · Measure and freeze the boundary

- [ ] Build the current box, Sun Pavilion, Flange, Wildlife and city scenes.
  Record actual opcodes, profiles, required assets and observed limits.
  Capture setup, steady, pick, removal, resize, cut and recovery sequences.
  Exclude wall-clock noise and record inputs needed for deterministic replay.
- [ ] Separate the reference jobs. Use the direct path for supported frame
  math and the photographic Three.js stage for HDR images. Keep a small
  hand-derived scene for transforms, depth, linear color and ray hits.
- [ ] Write `specs/kern-render/PACKET.md` with offsets, alignment, resource
  formats, command preconditions, capacity negotiation, serial rollover,
  errors and lifetime diagrams. Include a byte-exact triangle and a second
  frame changing only its transform. Check both with an independent reader.
- [ ] Baseline compressed and raw bytes by dependency, first presentation,
  frame distribution and transferred bytes. Reproduce the intermittent
  Des Moines 960 × 540 shadow comparison at 56 s separately. Compare
  repeated identical draws with caster culling on and off. Preserve the
  existing tolerance and record any unresolved variation.
- [ ] Decide the first-release memory ceilings from measured peak live data.
  Include the separate application and renderer memories, staging and GPU
  allocations. Reject a design that requires copying the retained city
  every frame.

Run these baseline checks from the repository root after installing the
web dependencies and making a compatible compiler available.

```sh
npm --prefix examples/web-graphics run scenes
npm --prefix examples/web-graphics run pavilion
node examples/web-graphics/test/pavilion.browser.mjs
node --test tests/web-graphics/direct*.test.mjs
node tests/web-graphics/direct.browser.mjs
node tests/web-graphics/direct-material.browser.mjs
node tests/web-graphics/direct-shadow.browser.mjs
npm --prefix examples/web-graphics run des-moines
node tests/web-graphics/kern-render.browser.mjs --backends webgpu,webgl2 --baseline all --variants none --times 31.5,41,43,56 --viewport 960x540
```

## P1 · Retained scene in Kern

- [ ] Create a native replay harness and wasm32 library under `render/`.
  Keep application memory private. Give the renderer explicit storage for
  current records, pending changes, upload data and frame scratch. Measure
  copied bytes even for a rejected update.
- [ ] Port the supported subset of [the registry](../../examples/web-graphics/scene-protocol.mjs).
  Stage changes in a journal, validate references and limits, then commit.
  Store resource revisions, removal tombstones and dirty ranges.
- [ ] Replay [protocol vectors](../../tests/web-graphics/protocol-vectors.json)
  and generated valid and invalid sequences. Compare accepted state,
  rejection class, record offset and ID. Verify that a malformed final
  record leaves all preceding state unchanged. Test op 17 before shading it.

**Exit** — identical registry snapshots on native and wasm32, no heap
growth during steady replay and no JavaScript scene traversal in the new path.

## P2 · Frame planning and controls

- [ ] Port projection, orbit constraints, visibility, light collection,
  deterministic batching and picking from [direct](../../examples/web-graphics/direct/README.md).
  Keep view-dependent data out of immutable geometry. Test a nonuniform
  hierarchy and an instanced object whose visible index changes after culling.
- [ ] Emit packets into caller-owned storage. Add a headless executor that
  checks resource generations, bounds, pass ordering and attachment use.
  Differentiate pending uploads from acknowledged residency.
- [ ] Add camera cuts, normalized touch and mouse input, explicit tap versus
  drag, frozen time and a nearest-hit tie test. Keep simulation updates
  independent of GPU retries.

**Exit** — box color pick and a moving instanced fixture match the reference.
A camera-only frame uploads zero mesh bytes. Capacity failures expose no
partial packet. The replay test runs without a browser or GPU.

## P3 · Execute the same plan on the web

- [ ] Put device discovery, loss handling, command decoding and submission
  behind a common adapter interface. Start WebGPU and WebGL 2 against
  P0 fixtures in parallel. Reuse the existing direct shader pairs.
- [ ] Add a separate engine build entry and bundle audit. Record every
  imported module and fail the Kern build on Three.js, TSL or scene-specific
  JS. The generic host may supply a canvas, status, controls and errors.
- [ ] Validate device limits before allocation. Test WebGPU initialization
  failure, forced API failure, resize, context loss, stale callbacks and
  recovery on a fresh canvas. Do not step the application twice.
- [ ] Run the box unchanged with both engines. Verify actual rendered pixels,
  picking, drag and touch, material updates, disposal and stable residency.

**Exit** — both forced backends draw and interact offline. Auto selection
reports its effective backend and reason. Browser traces show a bounded
number of Wasm calls independent of node count.

## P4 · Photographic rendering

- [ ] Connect `std/render` to actual viewport and hardware limits. Compare
  exposure against the CPU reference for camera pitch, sun alignment,
  cut and seek. Apply it to the main camera only.
- [ ] Implement op 17 indirect light first. Sun Pavilion's 64 × 32 sky is
  required. Test a synthetic bright lobe, poles, seam, roughness sweep,
  changing environment and removal. Confirm values above one survive.
- [ ] Match diffuse and GGX reference probes. Specify the common output
  transform and check chromatic highlights, middle gray, alpha and sRGB
  encoding. Keep a no-effects mode for diagnosing changes.
- [ ] Move shadow selection, fitting and filtering policy into Kern. Fit
  receivers and off-camera casters, stabilize texel placement and update
  moved casters. Exercise low sun, no sun and a moving screen.

**Exit** — the unchanged pavilion passes fixed views, both picks, orbit and
recovery on both APIs. No custom renderer branch may name a scene, object,
material ID or geographic coordinate.

## P5 · Opt-in release gate

- [ ] Run an independent second scene through the same preset. Require
  instancing, a different scale and light direction, movement and a pick.
  Have a developer build it using only public documentation. Any necessary
  special case becomes a library requirement or a documented limitation.
- [ ] Add the engine matrix to [the graphics runner](../../scripts/test-web-graphics.sh).
  Exercise the Go seed and self-hosted driver, Chrome WebGPU and WebGL 2,
  Firefox and Safari WebGL 2, then physical iOS before claiming support.
  Record unavailable devices as untested. Validate both build paths from
  a clean checkout and verify the stage0 pin and hosted inventory.
- [ ] Publish a capability table, build example, migration guide and
  measurements. Keep an explicit switch back to the reference host.

### Proposed gates to freeze at P0

| Area | Required evidence |
| --- | --- |
| Semantics | Exact IDs, picks, command fixtures and update counts. No unreported dropped features. |
| Visual | Unlit interior pixel probes within one 8-bit code per channel. Record independent tolerances for filtered edges, light and shadow regions before reviewing candidate images. |
| Residency | Zero static mesh uploads after warmup during camera motion. No live resources after disposal. No monotonic growth over 20 resize and recovery cycles. |
| Portability | No Three.js or TSL in the Kern bundle. No callbacks per object. Same application Wasm hash across engine choices. |
| Timing | Five paired alternating runs per backend, each with 120 warmup and 600 measured moving frames. Investigate p95 regressions above 10% against the equivalent reference path before promotion. |
| Quality | Compare equal physical resolutions and feature sets. Record startup and steady cost separately. No lower-resolution substitution for passing a timing gate. |

These are proposed acceptance criteria, not measured results. A timing
exception needs a recorded cause, affected workload and explicit approval
before changing a default. Never claim a speedup from a different feature set.

## P6–P9 · Expansion and migration

**P6 — Assets and animation.** Add normal textures and tangent-space tests,
offline model preparation and placement, then Sculpture and Flange. Preserve
asset provenance and ID mapping. Qualify CPU deformation before optional
[PAL1 skinning](../skeletal-animation/PLAN.md). Compare posed bounds, joint
palettes, shadows and picks on Wildlife. Keep unsupported profiles explicit.

**P7 — City and flight.** Start with Metropolis visibility and Orbital
camera projection. Preserve MET1 and ORB1 simulation checkpoints. Migrate
one reusable capability at a time from Des Moines, beginning with surface
roles, weathering and pier wakes, followed by cascades, reflection views,
local illumination, atmosphere and temporal reconstruction. Prove each
feature in a small unrelated fixture first. Compare the flight at 4, 16.5,
31.5, 41, 43 and 56 seconds plus adjacent frames. Check for unstable detail,
waterline errors, ghosting, exposure pumping and missing shadow casters.
Qualify each scene independently before switching its build.

**P8 — Native execution.** Reuse headless packets on macOS and Linux.
Prototype offscreen Metal and Vulkan executors before adding windows.
Start with the P0 triangle, then the P3 box and P4 pavilion. Specify shader
translation or native variants and compare layouts, depth conventions,
readback, resize and loss. Require physical hardware evidence per backend.
Keep platform SDK calls outside the standard library.

**P9 — Default review.** Inventory remaining Three.js dependencies across
examples, tools and tests. Switch only qualified applications. Keep reference
captures and a rollback release. Remove a dependency only when no supported
consumer requires it. Evaluate shader generation separately using measured
duplication, compile latency and diagnostic quality.

## Parallel work and integration

After P0, four contributors can own the Kern registry, frame math and
picking, WebGPU executor, and WebGL 2 executor. Use the same frozen fixtures
until the registry is ready. An integration owner controls packet revisions,
the build entry, shared test matrix, bootstrap pin and inventory. After P3
split lighting, environment filtering, shadows and qualification. A change
to packet semantics must update both readers and golden vectors together.
