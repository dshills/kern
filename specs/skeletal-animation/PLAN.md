# Implementing skeletal animation in Kern

**In progress · 2027-01-01** · [Requirements and conventions](SPEC.md)

The portable libraries and examples are implemented. Wildlife qualification
is in progress. The direct GPU prototype remains opt-in. See the
[verification report](../../docs/reports/skeletal-animation.md) for measured
results and outstanding platform checks. Keep implementation outside RC2.
The first useful release ends at P5. P6–P7 are a separate performance
decision. Each phase ends with tested, independently revertible commits.
Record compiler revisions, commands, fixture hashes and actual results
in the verification report as work lands.

## Delivery map

| Phase | Depends on | Deliverable | Requirements |
| --- | --- | --- | --- |
| P0 | — | Reference data and test harness | R1, R7 |
| P1 | P0 | Joint transforms and pose mixing | R1–R2 |
| P2 | P1 | Interactive CPU-skinned elbow | R2–R3, R6 |
| P3 | P1 | Clips, fades and actor movement | R4 |
| P4 | P1 | Leg solver and contact fixtures | R5 |
| P5 | P2–P4 | Wildlife scene and portable baseline | R1–R7 |
| P6 | P5 measurements | Optional GPU palette transport | R3, R6 |
| P7 | P6 | GPU drawing, picking and qualification | R6–R7 |

After P1, run skinning, playback and IK in parallel. A fourth contributor
can build the deer rig and motion data against the frozen P0 conventions.
Use one integration owner for shared manifests, the bootstrap pin, hosted
inventory and scene protocol. Keep renderer changes out of the first
three library workstreams.

## P0 · Establish an independent reference

- [x] Check existing module names and target restrictions. Compile a
  minimal native and wasm32 consumer with both drivers. Confirm
  `geometry.Transform.compose`, `linalg.Quat.slerp` and scene conversion
  conventions with an asymmetric rotation and translation.
- [x] Create `tests/skeletal-animation/` with a tiny hand-calculated
  elbow, a branching rig, two differently timed clips, a leg and
  invalid inputs. Write a small independent scalar reference using
  explicit matrices. Never generate expected values with the evaluator.
- [x] Make one runner compare native output and Wasm memory against the
  same expected arrays. Check offsets, quaternion sign equivalence and
  sentinel destinations on failures. Capture exact fixture units.

**Gate.** Deliberately reverse multiplication order, omit the inverse
bind and transpose the translation in separate negative controls.
The harness must detect all three.

## P1 · Evaluate a skeleton

- [x] Add `std/skeleton.kern` and `std/pose.kern` with the R2 operations,
  capacity checks, errors and usage examples. Compute inverse binds once.
  Store full-size buffers in caller memory. Avoid passing them by value.
- [x] Test one joint, a 256-joint chain, siblings, a rotated parent,
  non-origin bind roots and a prop socket. Include bad parents, cycles,
  invalid rotations, undersized buffers and incompatible pose lengths.
- [x] Test blend endpoints, partial masks, opposing quaternion signs and
  near-identical rotations. Check the original bind data after each run.

**Gate.** Bind palettes are identity within R7 tolerance. A rigid pointer
attached to the elbow follows the expected arc on both targets.

## P2 · Make deformation visible

- [x] Implement `std/skin.kern` and tests for influence preparation,
  weighted points, normals and tangents. Check all four slots, padding,
  invalid sums, seam duplicates, twist collapse and degenerate directions.
- [x] Build `examples/web-graphics/articulation/` from the
  [box starter](../../examples/web-graphics/box/). Generate a continuous
  tapered sleeve with rings around the elbow. Show joint axes, switch
  between bind and bent poses, pause, orbit and pick the forearm. Include
  a single-joint rigid cylinder as a comparison.
- [x] Replace geometry through v1 and verify stable IDs, unchanged
  topology, command sizes, lighting, shadow and pick locations. Compare
  the shared and direct hosts. Add a paused no-op assertion.

**Gate.** Inspect front, side and grazing views at 0°, 45°, 90° and 135°.
Require the R2 pivot values, no cracks at seams and a pick on the bent
forearm that misses in the bind pose. Save the twist limitation as a
baseline for later experiments.

## P3 · Play reusable motion

- [x] Add `std/motion.kern`. Implement validated flat tracks, binary
  search, sampling, looping, masks, fades and XZ extraction. Keep time
  ownership in the calling program.
- [x] Build a small offline converter for the authored fixture data.
  Emit joint order, rig identifier, bind data, weights and clips with
  deterministic ordering. Record provenance and discarded weights.
  Fail clearly on unsupported channels. Avoid a general asset importer.
- [x] Test uneven key spacing, one key, missing tracks, step boundaries,
  invalid times, reverse playback, pause, seek and multi-loop movement.
  Run two actors with different clocks against one immutable clip.

**Gate.** A 2 m walk cycle traverses 5 m in 2.5 cycles and returns to
its start when reversed. A seek causes no movement. Compare sampling at
common times across 24, 48 and 60 fps and irregular steps.

## P4 · Plant feet on terrain

- [x] Add `std/ik.kern` with the R5 two-link solver. Keep previous bend
  state explicit. Test unreachable and coincident targets, full extension,
  folded limbs, invalid lengths, moving parents and mirrored poles.
- [x] Add a terrain and contact test driver with a flat surface, a ramp,
  a step and a deliberately unreachable target. Track toe position, bend
  direction, link length and residual distance over complete strides.
- [x] Compare against the [Des Moines walk](../../examples/web-graphics/des-moines/README.md)
  as a behavioral reference. Leave the existing film and its timing
  intact. Keep contact scheduling in the demo until a second use proves
  the shared API.

The [solver results](../../docs/reports/skeletal-animation.md#p4--two-link-contacts)
cover synthetic terrain. The [film comparison](../../tests/skeletal-animation/walk-comparison/README.md)
checks straight walking on level ground at 120 Hz. Both demos can share
the two-link solver while keeping their own contact schedules.

**Gate.** Meet R7 contact bounds, detect a deliberately sliding foot,
and show continuous knees through a pole singularity. Unreachable
targets must produce finite poses and measurable residuals.

## P5 · Wildlife and release qualification

- [x] Build `examples/web-graphics/wildlife/` with one original rigged
  deer, neutral lighting, slope and reference grid. Expose fixed poses,
  single stepping, contact markers, skeleton overlay and weight inspection.
  Reuse the same binding for body and independently drawn details.
- [x] Combine walk, stop and idle clips with a masked head turn and ear
  motion. Add hock offsets and world-space hoof locks. Verify transitions
  in close-up before adding foliage, moving cameras or atmospheric effects.
- [ ] Test wasm32 auto, explicit WebGPU and WebGL 2 on both hosts.
  Record actual backend, browser, OS, GPU, viewport and reduced-motion
  behavior. Include Safari on available hardware. Mark untested paths
  explicitly. Verify recovery, pause, picking and the 10,000-step run.
- [x] Publish module guides, asset preparation steps, a runnable example,
  supported limits, performance data and known visual limitations.
- [x] Run the existing graphics qualification suite (CI profile) as well as new tests.

The [inspector](../../examples/web-graphics/wildlife/README.md#inspect-a-pose)
shares the live rig. The [asset guide](../../docs/guides/skeletal-animation.md),
[hoof tests](../../tests/skeletal-animation/hoof/hoof.test.mjs) and
[cycle capture tool](../../tests/skeletal-animation/cycle/README.md) cover setup,
stance limits and timestamped visual inspection.

The [carriage clips](../../examples/web-graphics/wildlife/carriage/README.md)
animate the neck, head, ears and tail through walk, stop and idle. The
[gait solver](../../examples/web-graphics/wildlife/gait/README.md) retains
the root and legs so the hooves stay planted. The masked listening gesture
runs after the clips. The [close-up review](../../docs/reports/skeletal-animation.md#walk-stop-and-idle-clips)
covered a full stride, the final landing and the return to walking.

Chrome exercised both hosts. The graphics suite passed `--fast` and `--ci`. The
[Safari run](../../docs/reports/skeletal-animation.md#foreleg-revision) stopped before
rendering because remote automation was disabled. Desktop qualification
remains open. Physical iOS is untested.

**Gate.** Meet R7 on the controlled fixtures and the reachable deer
stances. Save a full gait cycle, a stop and a restart with timestamps.
Inspect shoulders, knees, hocks, hooves and silhouette. Ship the portable
path independently if it passes.

### Measurement protocol

Use a 64-joint, 20,000-vertex, four-influence mesh at 1280×720. Measure
one actor first, then four independent poses if the memory budget allows.
Report a budget refusal rather than silently reducing the workload.
Warm up 120 frames, sample 1,000 frames per run and alternate baseline
and candidate over five paired runs with identical clocks and cameras.
Report median and p95 CPU evaluation, deformation, submission, upload
bytes, retained memory and total frame time. Measure GPU time separately
where supported. Distinguish simulated steps from displayed frames.

The initial desktop goal is p95 at or below 16.7 ms for one actor.
Record hardware and refresh rate. This is a target, not a measured claim.
Proceed to P6 if deformation or vertex transfer accounts for a material
portion of frame time or prevents the multi-actor workload from fitting.
If shading dominates, address that first.

## P6 · Design the optional GPU path

The [PAL1 appendix and fixtures](palette/README.md) define the
reviewed wire format. The [writer](../../tests/skeletal-animation/palette-writer/writer.test.mjs)
emits a 3,108-byte pose frame including 36 bytes of framing. The
[registry tests](../../tests/web-graphics/palette-registry.test.mjs) check
atomic rejection. The [selector](../../examples/web-graphics/direct/wildlife-selection.mjs)
chooses the CPU fallback before Wasm starts.

- [x] Write a protocol appendix and golden bytes before changing
  `std/scene`. Specify version negotiation, exact records, count limits,
  binding ownership, multiple actors sharing geometry, teardown, retained
  accounting and behavior on a rejected frame.
- [x] Implement the writer and registry validator against the same
  fixtures. Test truncated records, bad lengths, invalid joint indices,
  referenced resource removal, duplicate updates and recovery. Verify
  stock v1 and MET1 fixtures remain unchanged.
- [x] Keep CPU and GPU builds selectable with the same animation data.
  Choose a supported variant before instantiation. Document fallback.

**Gate.** A pose-only update for 64 joints transfers 3,072 palette bytes
plus documented framing, with no vertex or index stream. A malformed
update leaves the committed scene untouched.

## P7 · Qualify GPU skinning

- [x] Prototype WebGPU storage buffers and WebGL 2 floating-point texture
  fetches in the direct renderer. Check actual device limits. Share layout
  fixtures across shaders. Keep the stock host on the CPU path until
  separately qualified.
- [x] Test transformed vertices through compute or transform feedback
  where available, otherwise a dedicated readback pass. Compare against
  CPU positions and lighting vectors. Include shadows, conservative
  bounds, precise picking, device loss and restoration.
- [x] Repeat P5 measurements and compare identical frames. Record GPU
  overhead and small-mesh regressions. Keep acceleration opt-in until
  visual parity and a repeatable workload benefit are demonstrated.

The [WebGPU](../../tests/skeletal-animation/palette-webgpu/README.md) and
[WebGL 2](../../tests/skeletal-animation/palette-webgl/README.md) probes
check vertex math. [Paired Wildlife replay](../../tests/skeletal-animation/wildlife-render/README.md)
checks pixels, shadows and picks. The [verification report](../../docs/reports/skeletal-animation.md)
records recovery tests separately.

**Optional performance work.** The [five-run comparison](../../bench/skeletal-animation/palette/browser/README.md#five-run-qualification-on-apple-m4-pro)
covers one and four actors on both backends. The [smaller Wildlife run](../../bench/skeletal-animation/wildlife-webgpu/README.md)
records slower WebGL 2 pairs. Both measure through queue completion.
The [offline viewer cadence trials](../../bench/skeletal-animation/wildlife-cadence/README.md)
measure callbacks and frame submissions, with no observed rate gain for PAL1.
The [GPU pass timings](../../bench/skeletal-animation/gpu-timing/README.md)
separate shadow and color draws from host work on both backends.
Physical presentation remains unverified.

**Gate.** R7 passes for both backends. No camera or shadow pass renders
the bind pose during motion. Picking works without per-frame GPU readback.

## Later experiments

Use measured failure cases to prioritize dual-quaternion skinning,
longer IK chains, retargeting and offline automatic rigging. Evaluate
text-generated clips only after ordinary clips pass the same validation
and contact tests. Treat model availability, dataset rights and training
cost as separate decisions.
