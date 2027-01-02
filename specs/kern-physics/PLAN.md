# Kern Physics implementation plan

[Design contract](SPEC.md) · [Reference experiment](probe/README.md)

**Status** — proposal with a reproduced numerical experiment. No production
physics modules have shipped as part of this proposal.

The first milestone is a headless fracture library used by two independent
models and one optional viewer. The next milestone is rigid collision and
response. Keep those deliverables separate so a convincing destruction
scene cannot mask a faulty contact solver.

## Delivery rules

Make a separate local commit after each phase passes its checks. Preserve
the independent reference until replacement evidence is reviewed. Record
source revision, compiler revision, host, target, flags, seeds, sizes,
tolerances, observed results and untested paths with each measurement.
Changes to tolerances require a written numerical reason.

Start with four parallel assignments after P0. One builds the scalar and
batch kernels, one builds graph connectivity with an independent oracle,
one authors the panel fixtures and load schedules, and one builds the
headless replay and cost harness. Share only the field conventions in the
[spec](SPEC.md). The integrator owns API reconciliation, standard library
promotion, pin updates and combined verification. Keep early work under
Physics Lab or the test harness. Do not put competing implementations in
`std` while evaluating them.

| Phase | Prerequisites | Exit artifact |
| --- | --- | --- |
| P0 | Existing probe | Reproducible controls and comparison harness |
| P1 | P0 | Point and bond kernels with numerical tests |
| P2 | P0 | Allocation-free component labeling and panel oracle |
| P3 | P1, P2 | Two headless models with identical driver semantics |
| P4 | P3 | Complete replay, cost report and public API decision |
| P5 | P4 | Standard modules, examples, guides and regression gates |
| P6 | P5 | Optional viewer consuming the same implementation |

### P0 · Establish the controls

1. Run the [probe commands](probe/README.md). Keep the scalar control
   independent of the new code. Record final masks as well as summaries.
2. Add a native runner and a wasm32 runner using the same model inputs.
   Export velocities and cumulative dissipation in the comparison harness
   without changing the original 194-double record. Keep trace capture out
   of timed runs. Compare full states inside each target.
3. Define explicit comparison policy. On well-scaled ring fixtures start
   with absolute tolerance 1e−10 plus 1e−9 times the larger magnitude for
   continuous samples in SI units. Compare discrete data exactly on stable
   fixtures. Report the first differing tick, field, ID and values. Never
   average away a missed break.

**Exit** — the 18-row reference run passes, an injected bad flag and a
changed velocity both fail comparison, and the intentionally sensitive case
appears in the report without becoming a universal fragment-count golden.

### P1 · Implement point motion and fracture

Implement pure scalar operations first. Add the checked link evaluator,
force and damage passes, then a candidate-bank step. Check output lengths,
overflow, invalid indices, identical endpoints, invalid masses, coincident
positions, NaN, infinity, underflowed lengths and overflowing products.
Poison scratch between runs. Exercise empty models, all fixed, zero links,
all broken, parallel links, non-unit masses and unequal endpoints.

Verify free flight, constant acceleration, equal and opposite internal
forces, one fixed-end oscillator and two free masses with frequency
√(k(1/m₁ + 1/m₂)). Use exactly representable threshold values, e.g. rest
1, limit 0.125 and length 1.125, then test values on either side. Check
compression, simultaneous breaks, no healing and no double energy charge.
Force a late numerical error after valid earlier links and retry from the
same committed state. Check sentinels beyond all output prefixes.

**Exit** — smooth trajectory errors fall by at least 3.8× per step halving
on a selected non-roundoff-limited interval. For the ring require peak
momentum below 1e−10 kg·m/s, peak relative energy discrepancy below 0.005
against 32 J, and pre-break x error below 3e−6 m. Verify the stable cases
and first-break ticks against the control at each step size.

### P2 · Implement connectivity and an independent panel oracle

Use a simple breadth-first traversal in tests to check the union-find
implementation. Enumerate every simple undirected graph through five
vertices. Include empty, disconnected, reversed, duplicate, self-edge,
malformed and short-buffer cases. Compare minimum-ID labels and counts.
Cut one ring link and require one chain. Cut two and verify both masses.

Build a 4 × 3 grid with ID = 4y + x, unit spacing, horizontal and vertical
links plus one lower-left to upper-right diagonal per cell. Use one kg
per node and pin the left column. There are 12 nodes and 23 links.
Removing the lower-left cell diagonal leaves one component. In a fresh
model remove all three horizontal and both diagonal links crossing the
middle seam between columns 1 and 2. Expect labels 0 and 2, six kg each,
and exactly six kg detached. Test each removal order. These are prescribed
cuts for the topology oracle, independent of the later force-driven run.

**Exit** — exhaustive and panel checks agree, no allocator is reached,
and the driver can reuse labels on ticks with unchanged damage.

### P3 · Build Physics Lab and exercise both models

Compose P1 and P2. Add fixed-step commands, optional event output, external
work, support reactions and component reductions. Run the ring unchanged.
Run the panel first at rest, then under an outward +X impulse distributed
over the right column. Start with 10,000 N/m links, 2% seam limits and 10%
elsewhere. Sweep impulse from 0.25 to 4 N·s per loaded node by doubling.
Record actual outcomes before selecting stable intact and failed fixtures.
Compare at h, h/2 and h/4 starting at 0.25 ms over 0.4 s. If no useful
transition occurs, document the adjustment. Keep the prescribed-cut tests.

**Exit** — both use identical kernels without model branches. Verify
balanced reactions and work for the supported case, all-break event
capacity, one-short capacity with no publication and exact retries.
Compare optional instrumentation on and off. Reject any change to state
or event timing caused by diagnostics. Publish the refinement table for
both scenarios including disagreements.

### P4 · Prove replay and measure the abstraction

Run a fixed command log headless, at 24 and 60 fps, with irregular frames,
pause, single-step and catch-up debt. Compare full committed state on every
common tick. Restart immediately before and after breaks and during a load
change. Check truncated checkpoints, wrong revision, exhausted counters
and mismatched command cursors. Restore into fresh storage. Compare every
remaining tick, event and accumulated total with uninterrupted execution.

Build release variants for a scalar-only user, force-only user, ordinary
step, instrumented step, and matched handwritten implementation. Match
layout, precision, expression order, validation, compiler settings and
safety checks. Compare checked to checked and prepared to prepared.

| Cost | Required evidence |
| --- | --- |
| Heap and ownership | Zero steady-state allocations across callees, zero implicit bulk state copies. Use allocation counters, `show-allocations`, `show-copies` and the [cost gate](../../docs/cost-gate.md) |
| Code and imports | Inspect native linked symbols and generated instructions, wasm imports and code section. No unused solver, recorder, renderer, allocation or indirect callback path. Explain byte deltas against the matched control |
| Storage | Report scratch bytes, peak stack, peak wasm pages and setup allocations separately. No stack growth proportional to node count or steady-state memory growth |
| Throughput | Measure time per point-step and live link evaluation, damage rebuild time and event output separately. Report setup and host transfer outside the kernel |

Benchmark the 64-point ring, a 4,096-point grid and a 65,536-point grid
with intact, sparse and simultaneous failure cases. Reset damage outside
timing. Consume a checked checksum after each batch. Warm up, alternate
AB/BA order for at least 20 paired samples on native and wasm32, and
publish median paired ratios, spread and raw samples. Investigate repeatable
slowdowns above 5% or unexplained extra work regardless of timing. A noisy
result is inconclusive. A fast result alone cannot establish zero overhead.

**Exit** — approve only shared operations demonstrated by both consumers.
Document any remaining overhead or limited target coverage explicitly.
Keep unproven helpers local. Start the cost gate with reviewed roots and
a baseline, never regenerate it just to silence a regression.

### P5 · Promote and verify

Move approved operations to their final modules, keeping Lab policy in
the example. Add API examples for a single spring, a caller-buffer step
and optional graph analysis. Document error semantics, scratch formulas,
units, precision, stability limits and the exact measured configurations.
Rerun P0–P4 after relocation to catch cross-module code generation changes.

Coordinate the seed pin with compiler work. Compute
`scripts/bootstrap.sh --input-hash` from the intended source set, update
`selfhost/stage0.sha256`, bootstrap and rebuild the self-hosted compiler.
Run `go test ./compiler/analysis -run '^TestHostedOnlyInventory$' -count=1`
and review inventory changes. Test debug and release with both compilers
on native macOS arm64 and Linux x86-64, release wasm32 and a wasm64 smoke
run. Build native binaries explicitly. The seed interpreter alone is
insufficient. Record unavailable combinations as open checks.

**Exit** — clean builds, public examples, numerical controls, checkpoint
tests, inventory and reviewed cost budgets all pass for release targets.

### P6 · Demonstrate reuse in the viewer

Use wasm32, persistent scene batches and a thin optional adapter. Draw
nodes, surviving links, support markers and component colors. Provide
pause, step, reset, strength, timeline and a picked impulse. Display
simulation tick, h, energy residual, first break and detached mass.
Keep all simulation and input mapping in Kern. Validate actual backend in
auto, WebGPU and WebGL 2 where available. Test the Kern Render subset
separately from the shared web graphics host. Verify picking, resize,
capacity errors and reset without stale fragments.

**Exit** — record a command log in the viewer, replay headless, and match
the same state at common ticks. Publish simulation, encoding, upload and
render timings separately. No browser dependencies in library-only builds.

## Subsequent milestones

1. **Queries.** Parallelize after P0 if capacity allows. Start with a
   brute-force swept sphere against static triangles. Cover face, edge,
   vertex, tangency, overlap, zero travel, equal-time ties and a high-speed
   thin wall. Compare a swept-AABB accelerated path to that oracle, including
   refits. Do not assume a nearest-ray API is sufficient.
2. **Rigid response.** After queries, verify analytic sphere and box inertia,
   free spin and off-centre impulses. Add broad-phase pair ordering, persistent
   contact IDs, bounded manifolds, friction and restitution. Gate on two-body
   momentum, rebound height, resting stacks, an incline and thin-wall tests.
   Treat contact capacity exhaustion as an explicit error. Require a second
   consumer before moving the solver out of examples.
3. **Fracture to debris.** Convert detached components at a tick boundary.
   Test mass, centre of mass, angular momentum, singular inertia and residual
   energy. Keep flexible motion for degenerate fragments until a policy exists.
   Use a breakable structure with falling debris as the combined showcase.
4. **Particles and grids.** Validate neighbor lists against all pairs before
   particle forces. Require still-water equilibrium, dam-break refinement,
   wet/dry positivity and mass balance before shallow-water promotion.
   Scope compressible flow separately. Consider GPU backends only after
   CPU profiling identifies a bottleneck and a reference comparison exists.
