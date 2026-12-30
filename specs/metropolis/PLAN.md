# Building Metropolis

**Implementation plan** · [Specification](SPEC.md) · [Existing graphics plan](../web-graphics/PLAN.md)

## Delivery strategy

Make the first useful build a small experiment someone can run in a
browser. Keep the bridge, one alternative path and the traffic counters
in focus. Prove that changing a road changes the simulation before
investing in the skyline. Preserve that tiny map as a regression fixture.

P0 through P6 have landed locally. See the [runnable example](../../examples/web-graphics/metropolis/README.md)
and [desktop report](../../docs/reports/metropolis.md) for commands, measurements
and the actual browser coverage. P7 remains open pending physical iPhone
testing. Deployment is separate. The phase descriptions below preserve
the original acceptance criteria.

| Milestone | Phases | Demonstration |
|---|---|---|
| First diversion | P0–P1 | Click a bridge in a playable wasm32 model. Cars already on the bridge finish crossing and new arrivals divert |
| Repeatable experiment | P2–P4 | Run the full seeded city, close and reopen Central, inspect the live data and compare two replays |
| Flagship demo | P5–P6 | Explore a finished river city at dusk, offline or over HTTPS, with measured desktop performance |
| Mobile qualification | P7 | Operate the same city on a physical iPhone and publish the device results |

## Source layout

| Area | Responsibility |
|---|---|
| `examples/web-graphics/metropolis/kern.mod`, `main.kern` | Start from [box](../../examples/web-graphics/box/). Declare the Wasm target and minimum capabilities. Keep the four exported functions in a thin adapter |
| `metropolis/traffic/` under that project | Pure Kern map, bounded storage, movement, junctions, route tables, counters and canonical digest. No browser or hosted dependencies |
| `metropolis/skyline/`, `vehicles.kern`, `display.kern` | Procedural scene, stable node and instance assignments, lights, interaction and pose interpolation |
| `metropolis/replay/` | Native CLI importing the same traffic module. Own file I/O, scenario loading, trace reporting and control comparisons here |
| `metropolis/build.mjs`, `page.html`, `app.mjs` | Bundle, DOM controls and accessible results. Reuse the shared renderer and session stack |
| `tests/web-graphics/metropolis/` | Small maps, expected traces, protocol vectors, browser tests and performance harness |
| `docs/reports/metropolis.md` | Record evidence by revision, limitations, screenshots, comparison results and reproduction steps |

Keep source-only library directories importable by both targets. Verify
project roots, discovery and the inventory generator on the small example
before adding more files. An example's native replay driver must never
enter the Wasm reachability closure.

## P0 · Establish a runnable scene and test harness

**Covers R1, R2 and R6.**

- Copy the box manifest and adapter. Rename the entry module and its
  capability key together. Verify both release builds with the stock
  bundler. Start with protocol v1 and no new renderer features.
- Draw a river, two crossings and two loops using a handful of boxes.
  Give both spans a stable pick ID. Show a directional marker, a car
  and a distinct barrier. Emit the camera once during setup.
- Import the same tiny graph from a native runner and a scene. Establish
  the fixed tick, lane orientation, integer units and storage layout.
  Measure `size_of` and linear stack use. Test that setup succeeds in a
  fresh zeroed session.
- Add a deterministic test clock, an independent check of node-to-road
  mapping and a clean-build test with no pre-existing `dist` assets.

From the repository root, for the retained v1 fixture, use the current
[scene bundler](../../examples/web-graphics/build-scenes.mjs) for this phase.

```sh
npm --prefix examples/web-graphics ci
project="$PWD/examples/web-graphics/metropolis/prototype"
npm --prefix examples/web-graphics run scenes -- --project "$project"
npm --prefix examples/web-graphics run dev -- --project "$project"
```

**Exit.** The loopback page shows the expected geometry and actual
backend. Pick each crossing in auto and forced WebGL 2, then forced
WebGPU when available. Verify a drag cannot trigger a pick. Native and
Wasm agree on the tiny map IDs. Keep box and sculpture unchanged.

## P1 · Close a bridge and watch cars divert

**Covers R3–R5 with a small fixture.**

- Start with 32 cars and two destinations. Implement ordered lanes,
  front-to-back following, fixed-step motion and one reservation per
  junction. Store incoming, admitted and departing cars explicitly.
- Build reverse shortest-path tables with integer costs. Give the two
  crossings different distances. Add a closure bit and change route
  eligibility at the next tick boundary. Preserve existing reservations.
- In this prototype only, tapping a bridge toggles it. Change the deck
  finish and barrier using stable IDs. Keep cars in one fixed batch,
  following the [sculpture example](../../examples/web-graphics/sculpture/main.kern).
- Test a car midway across, a car already granted entry, a blocked exit,
  a tie, an impossible detour and a reopened road. Assert the exact
  entry order at the junction and the lane contents after each event.

**Exit.** Run a no-closure trace and an intervention trace. The native
runner proves that the old span drains and a new car takes the longer
route. A browser test picks the same span and checks visible vehicle
positions against that trace. Record a short capture. No dashboard or
protocol changes are required to reach this milestone.

## P2 · Scale the deterministic traffic core

**Covers R2, R4 and R5.** Can run in parallel with P3 after P1.

1. Generate `river-v1` in row-major order. Validate connectivity, symmetric
   directed lanes, valid hub and road IDs, slot limits and spacing at
   spawn. Generate 2,048 nonoverlapping initial positions with a bounded
   placement algorithm. Keep the signal offsets and PRNG stream constants
   in the fixture definition.
2. Implement fixed-capacity lane, vehicle, crossing and demand tables.
   Store vehicle IDs in queues. Write explicit invariants for conservation,
   stop lines, leader gaps, transfer ownership and reservations. Use
   widened intermediates and checked narrowing for distance and cost math.
3. Add staggered signal phases, deterministic conflict arbitration and
   outlet reservations. Cover transitions to amber, all-red, invalid turns,
   blocked crossings, queued vehicles at a closure and competing demands.
4. Use one reverse search per destination, shared across cars. Start with
   a fixed-capacity indexed heap, one entry per junction. Keep old and new
   costs separate until every table is ready. Measure full rebuild spikes
   during bridge closures before considering incremental searches.
5. Instrument queue time, crossing completions and trip completions.
   Start with one-second rolling buckets plus tick-level expiry where
   needed for exact 600-tick windows. Specify baseline and closure traces
   independently of the renderer. Fix the demand mix and reroute rules
   before signing off on the replay.
6. Encode the digest field order, widths, byte order, random stream
   constants and version in the fixture. Include known answers for tiny
   maps. A test-only Wasm adapter can export the pure core's checkpoints
   for comparison without changing production scene exports.

**Exit.** A native build, wasm32 and a supported wasm64 engine agree on
every R5 checkpoint for both runs. Compare debug and release. Run multiple
seeds with invariant checks each tick. Verify actual bridge counts,
conservation and continued throughput for the canonical run. Investigate
any stall before optimizing. Commit the fixture and observed counts.

## P3 · Add a bounded control and statistics channel

**Covers R3 and R6.** Can run in parallel with P2 using a fake city summary.

- Write the proposed R6 envelope as a reviewed, versioned appendix to
  [the protocol](../web-graphics/PROTOCOL.md). Decide the shared API and
  freeze byte offsets with independent good and bad vectors first. Gate
  the profile explicitly. Keep the stock v1 path and all reserved words
  intact. Do not expose the Wasm state buffer to page code.
- Factor reusable bounds checks and writer setup in
  [std/scene](../../std/scene.kern). Keep the transport generic. The
  Metropolis adapter owns the command vocabulary and statistics mapping.
  Validate capacity before subtracting prefix sizes. Keep typed, aligned
  subranges and exact lengths for both pointer widths.
- Extend [session staging](../../examples/web-graphics/scene-session.mjs)
  and [host input](../../examples/web-graphics/scene-host.mjs) with an
  explicit profile option. Route the nested scene through the existing
  [registry](../../examples/web-graphics/scene-protocol.mjs). Validate
  summary ranges and acknowledgments before applying the scene. Publish
  data only after commit. Wake a paused host for queued controls.
- Test wrong profile or version, truncated frames, nonzero reserved fields,
  malformed inner records, impossible counts, duplicate sequences, missing
  acknowledgments, invalid IDs, queue overflow, trap handling and recovery.
  A broken frame must leave the previous displayed metrics intact.
- Run existing v1 writer, decoder, desktop and Wasm ABI regressions. If
  shared compiler or standard library inputs change, review the bootstrap
  digest and run both bootstrap scripts in the same phase.

**Exit.** A real Kern module receives a command while paused, acknowledges
it exactly once and publishes the expected statistics. An older host
rejects v2 clearly. Box, sculpture and Nightline still run as v1. Do not
make v2 the default or merge profile-specific fields into the v1 inputs.

## P4 · Integrate the full city and dashboard

**Requires P2 and P3. Covers R1–R6.**

- Replace the prototype with the three-crossing city. Use instanced roads
  and buildings, a static road-ID map, fixed vehicle groups and a bounded
  number of signal and queue batches. Reserve ID ranges and test every
  boundary. Draw the same 2,048 simulation IDs throughout a run.
- Add the accessible controls, camera reset, bridge shortcuts, road
  inspector, text status and diagnostics. Use the two-action closure
  interaction from R3. Pause must allow both selection and stepping.
- Build the dedicated page using the [Nightline bundler](../../examples/web-graphics/nightline/build.mjs)
  as a packaging reference. Keep Wasm loading, Three.js selection, input,
  recovery and disposal shared. Generate separate public and test bundles.
  Exclude synthetic clocks and debug endpoints from public HTML.
- Use input logs for repeatable browser tests. Include changes of speed,
  hidden tabs, picking through different camera poses, resize, bad IDs,
  recovery during a closure and a reset with pending inputs.

**Exit.** A keyboard-only user and a touch user can complete the first
minute of the spec. Browser telemetry and native counters agree at the
scripted checkpoints. Replaying both runs from reset reproduces the
published diversion result. Open the standalone page with networking off.

## P5 · Give the city its identity and measure it

**Covers R2, R3, R6 and R7.** Environment art can start after P1 on
a separate fixture. Integrate against the final road IDs after P4.

- Compose the opening view around Central with North and South visible.
  Use distinct silhouettes, quays, street markings and the clock tower to
  orient the camera. Review the scene at noon, dusk and night, in the
  traffic overlay and at phone width. Maintain lane and signal contrast.
- Profile simulation, routing, geometry generation, record validation,
  renderer submission and actual frame intervals separately. Count scene
  bytes, GPU uploads, draw calls and retained resources. Include a slow
  frame trace from the intervention and a reference desktop description.
- Keep road and building data resident. Fit moving streams under R7.
  Three full 2,048-instance matrix batches consume 384 KiB before headers.
  Prefer shared meshes and material changes before adding another batch.
  Avoid unbounded per-frame staging arrays. Reuse per-session scratch.
- Test 600, 1,200 and 2,048 vehicles as diagnostic loads and rerun the
  canonical scenario after each optimization. Only the full load qualifies.
  If a target misses a budget, report the measured shortfall explicitly.

**Exit.** Deliver the reference performance table, a short silent
closure/reopening capture, accessible stills and the desktop stability
results. Confirm no static uploads on camera-only changes and no fleet
changes under load. Review the actual images for clipping and legibility.

## P6 · Reproduce and publish the desktop demo

**Covers R1 and R7.**

- Add a documented `metropolis` npm build script and a loopback dev script.
  Emit `dist/web-graphics/metropolis/index.html` and a separate wasm64
  variant, with a manifest listing revision, seed, target, artifact digests,
  dependencies and licenses. Keep the local bundle free of network requests.
- Update [graphics qualification](../../scripts/test-web-graphics.sh),
  the [artifact inventory](../../examples/web-graphics/test/artifacts.py)
  and CI upload paths for nested outputs. Verify the release artifacts
  again before desktop reuse. Run one short fixed-clock intervention in
  Linux CI and keep hardware timing gates in the device run.
- Check a fresh checkout with no generated assets. Run the Node suites,
  Kern tests, Go tests, lint and both existing graphics and Wasm qualification
  scripts. Regenerate the hosted-only report if needed, then run its test
  without update mode. Check old demos after any shared host change.
- Add the example, reproduction guide, evidence links and known limits to
  the examples index. Keep website deployment separate from building an
  offline package.

**Exit.** The documented commands work from a clean clone. The shipped
page passes the browser matrix, both replay comparisons and the desktop
gates. Record exact versions, backend and any omitted device rows.

## P7 · Verify on a phone

Run the same artifacts over HTTPS on a physical iPhone. Test the first
minute by touch, including orbit versus tap, orientation, pause/resume,
foreground recovery and reduced motion. Record backend, hardware, viewport,
frame-time distribution and memory. Resolve failures and rerun desktop
checks after any shared change. Keep the report marked desktop-only until
this evidence exists.

## Working in parallel

| Owner | Work | Shared boundary |
|---|---|---|
| Simulation | P1 fixture, P2 traffic and native replay | Publish road IDs, fixture version, tick semantics and counters before P4 |
| Graphics | P0 adapter, P1 visual proof, P4 scene and P5 art | Consume poses and road IDs. Own the app-specific Kern scene files |
| Host | P3 protocol and P4 controls | One owner for shared writer, registry, session and browser host changes |
| Verification | Independent replay fixtures, P5 measurements, P6–P7 browser tests | Own artifact scripts, CI changes and evidence. Reuse the same binaries across devices |

## Checks at each phase boundary

Use the repository's [pre-push check](../../.githooks/pre-push) when
configured. Check changes to the example corpus before committing.
Regenerate only after reviewing the affected program list.

```sh
go test -count=1 ./compiler/analysis -run '^TestHostedOnlyInventory$'
# If stale, regenerate, review and commit the report with the examples.
go test ./compiler/analysis -run '^TestHostedOnlyInventory$' -update-hosted-inventory
git diff -- docs/reports/freestanding-availability.md
go test -count=1 ./compiler/analysis -run '^TestHostedOnlyInventory$'
```

For changes to the bootstrap inputs, compare `scripts/bootstrap.sh --input-hash`
with `selfhost/stage0.sha256`, review and reconcile any differences, then
run `scripts/bootstrap.sh` and `scripts/selfhost-rebuild.sh`. The final
desktop check also includes `go test ./... -timeout 20m`,
`golangci-lint run ./...`, `scripts/test-wasm64.sh` and
`scripts/test-web-graphics.sh --ci` with their documented dependencies.
