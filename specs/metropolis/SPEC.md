# Metropolis · A city you can interrupt

**v0.1** · [Implementation plan](PLAN.md) · [Kern web graphics](../web-graphics/SPEC.md) · [Scene protocol v1](../web-graphics/PROTOCOL.md)

[Run Metropolis](../../examples/web-graphics/metropolis/README.md) · [Desktop evidence and remaining device checks](../../docs/reports/metropolis.md)

## The first minute

At dusk, 2,048 cars move through a river city linked by three bridges.
The camera opens above the central span. Every pair of headlights belongs
to a car with a destination.

Select **Central Bridge** and press **Close road**. The last cars clear
the span. A line forms at the approach, vehicles divert along the quays,
and the counters for the other bridges rise. Pause, orbit down to street
level, and step through a light change. Reopen the road and watch the queue
drain. Reset and try the same intervention at a different time.

The demo succeeds when someone can see a consequence, explain it using
the numbers on screen and repeat the experiment. The city is a stylized
simulation for learning and play. It makes no real traffic predictions.

## R1 · Deliverables and boundaries

- Put the application under `examples/web-graphics/metropolis/`. Start with
  the [box project](../../examples/web-graphics/box/), preserve its four
  scene functions and use [std/scene](../../std/scene.kern). Follow the
  [sculpture](../../examples/web-graphics/sculpture/main.kern) for picking
  and instancing and [Nightline](../../examples/web-graphics/nightline/)
  for procedural forms, lighting cues and standalone packaging.
- Default to wasm32 and `auto` on the shared Three.js host. Prefer WebGPU,
  fall back to WebGL 2, support both forced modes and identify the actual
  backend and Wasm width in the header. Offer a separate wasm64 build for
  qualified Memory64 engines. Use the same scenario and logic on both.
- Ship a self-contained HTML page for offline use, a loopback development
  server, a native headless replay tool, a scenario fixture and a short
  guide. No backend, accounts, CDN, API keys or runtime asset downloads.
- Kern owns the map, random streams, simulation, selection, commands,
  counters, procedural geometry, animation and scene updates. JavaScript
  handles the browser, accessible controls, camera gestures, picking,
  loading, rendering and presentation of validated results.
- Defer freehand road building, imported maps, pedestrians, economic models,
  multiplayer, real-world routing, GPU simulation and a general city editor.
  A single convincing intervention takes priority over a large control panel.

## R2 · An identifiable city

Use a river running north to south, a high commercial west bank, lower
east-bank housing and a waterfront warehouse district. Keep open sight
lines along the quays. Give each crossing a recognizable silhouette.
North is a truss, Central an arch and South a low viaduct. Use stepped
roofs, rooftop machinery, trees, loading yards, painted lanes and a
distinctive station clock to make scale and orientation legible.

| Canonical scenario | Contract |
|---|---|
| Identity | `river-v1`, unsigned seed 42, fixed topology, reproducible variations in buildings and trips |
| Streets | 16 columns × 12 rows of junctions, 120 m spacing, origin at map center, +Y up, north toward −Z |
| River | Between columns 7 and 8. Keep only east–west crossings on rows 2, 5 and 9, all indices zero-based |
| Capacity | 192 junctions, 347 two-way segments, 694 directed lanes, one lane per direction and 2,048 persistent cars |
| Addressing | Junction ID `1 + 16 × row + column`. Enumerate existing east then south links at each junction in ID order, starting at road 1. For road `r`, lane `2r − 1` travels east or south and lane `2r` returns. Zero means no selection |
| Trips | Twelve fixed destination hubs, six per bank. Publish their IDs, the initial vehicle placement, demand distribution and stream derivation as versioned generator rules |

Use the following landmarks to test the generator, picking and replay
independently. Road numbers belong to the model. Rendering IDs may differ.

| Crossing | Road | West junction | East junction |
|---|---:|---:|---:|
| North truss | 75 | 40 | 41 |
| Central arch | 166 | 88 | 89 |
| South viaduct | 287 | 152 | 153 |

A warm stone and terracotta city turns indigo over a four-minute simulated
day. Start at blue hour. Use geometry and shared material changes for
windows, headlights and tail lamps. Keep the road readable at night without
per-car light sources, bloom or custom shader dependencies. The selected
road gets a bright outline or raised border. A closure adds striped barriers
and a text label. Congestion mode adds directional queue bars of different
lengths. Color alone must never encode a closure or queue.

## R3 · The experiment

At desktop width keep the city dominant, with a compact time strip, one
selected-road card and a collapsible performance panel. On a phone use a
bottom sheet that leaves the crossing visible. Start with Central selected
and the instruction “Close Central Bridge to divert traffic”.

| Action | Observable result |
|---|---|
| Click or tap a road | Select the two-way segment and show its name or ID, queue, traffic over the last minute and open/closed state. A miss clears selection. Dragging or pinching never closes a road |
| Close or reopen | Apply to the named segment. Show barriers and acknowledge the action on the next committed frame, even while paused. Allow one closure at a time. Offer “Reopen current road” when another is selected |
| Pause, resume, single step | Preserve orbit, selection and inspection while paused. Step advances exactly one 100 ms simulation tick. Ignore elapsed time in a hidden tab |
| Speed and view | Offer 1×, 2× and 4×, a congestion overlay, home camera, and keyboard-accessible road selection with shortcuts for all three bridges |
| Reset | Recreate the same seeded starting state, clock, counters, camera and selection. Drop pending actions. A seed change starts a new session |
| Inspect | Show active and queued cars, completed trips per simulated minute, reroutes since reset, and separate recent counts for each bridge. Label a partial first minute. Show FPS, actual backend, Wasm linear memory size and scene bytes separately |

All actions have labeled keyboard controls, visible focus, touch targets at
least 44 CSS pixels and a textual result. With reduced motion start paused
and omit automatic camera flights. Keep statistics readable at 390 × 844
and 1440 × 900. Announce command results once, without narrating each frame.

## R4 · Traffic rules

Use a fixed-step, single-threaded Kern core shared by native and browser
builds. Borrow the seeded streams and explicit event ordering ideas from
[ksim](../../examples/ksim/ksim.kern). Its hosted I/O and allocator are
outside the browser core.

1. Represent time in ticks, distance in integer millimetres and speed in
   millimetres per tick. Use explicit wrapping only in the documented PRNG
   and digest. Seed independent traffic and decoration streams. Frame
   timing, lighting, camera and random building choices cannot affect trips.
2. Maintain ordered lane queues, finite storage, a speed limit and bounded
   acceleration and braking. Use a 4.5 m vehicle and at least 1.5 m of
   empty space at rest. Clamp travel to the leader or stop line, never
   reverse, pass through a leader or enter a full outgoing lane.
3. Advance signals with deterministic offsets. Start with alternating
   north–south and east–west greens of 12 s each, each followed by 2 s
   amber and 1 s all-red. Stop new entries on amber. Reserve the junction
   and outgoing space before crossing. A reservation finishes even if the
   light changes. Start with one car in the conflict area per junction.
   Resolve competing eligible heads by longest wait, then lane and car ID.
4. Plan from the same start-of-tick state, then commit moves once. A car
   is in exactly one lane or crossing. On arrival, count one trip and
   assign another distinct hub without teleporting or duplicating the car.
   Include a legal turn back when the only available exit is the reverse.
5. Use positive integer road costs and reverse shortest-path tables per
   destination. Break equal costs by lowest outgoing lane ID. Recompute on
   topology changes. Sample queues once per simulated second, using smoothed
   congestion penalties and a minimum saving before changing a viable route.
   Freeze the cost formula, switching threshold and route update order in `river-v1`.
   Keep each chosen next hop downhill in its destination's current cost
   table. Count a reroute once when a previously planned exit changes for
   the same destination, excluding first assignments and normal progress.
6. Closing a segment rejects new reservations into it in both directions.
   Cars on it and previously committed crossings may drain. Recompute before
   granting another entry. Reject any closure that would disconnect a hub,
   a second simultaneous closure, or an invalid ID without changing traffic.
   Reopening restores eligibility. Never despawn cars to resolve congestion.

A tick applies scheduled commands in order, updates signals and due routing
tables, plans movement and reservations, commits transfers, then samples
counters. A paused intervention changes the network immediately at the
current tick boundary. No simulation time elapses until step or resume.
Count a car as queued after ten consecutive ticks stationary on a lane.
Road flow counts completed exits in both directions over the last 600 ticks.
Keep rolling buckets and totals separate. Record blocked progress for
diagnostics. The canonical scenario must sustain completed trips.

## R5 · Determinism and evidence

Record scenario version, seed and ordered commands with simulation tick,
sequence and resolved road ID. Log the chosen road after a pick, without
screen coordinates. Rendering, playback speed and wall time are excluded
from the traffic digest. Replay with the same integer rules on native,
wasm32 and wasm64. Compare a canonical serialization of signal phases,
lane order, reservations, car positions and destinations, route costs,
random stream states and counters. Never hash raw structs or padding.

The reference replay runs 3,600 ticks. At boundary 600 close Central.
At 1,800 reopen it. Compare against a no-closure run with the same seed.
The acceptance fixture must demonstrate all of the following.

- At least one Central crossing before tick 600, no new Central reservations
  while closed and no remaining Central occupants by tick 900.
- A positive reroute count attributable to the closure and more completed
  North plus South crossings during ticks 900–1,799 than in the control.
  At least one Central crossing completes after reopening.
- Exactly 2,048 cars throughout, no duplicate occupancy or incompatible
  grants, and matching traffic digests across targets at 0, 600, 900,
  1,800 and 3,600. Sample boundaries before commands at that tick.
- Pausing, orbiting and resuming, or feeding the same commands at different
  display rates, preserves the digest at equal simulation ticks.

Publish the two traces and observed differences. Tune the initial demand
before freezing the fixture. Never script diversions, counts or vehicle
positions to obtain the result.

## R6 · Browser integration

### Baseline and opt-in extension

First demonstrate a picked bridge using unmodified scene v1. The complete
dashboard needs commands and typed results. V1 reserves four input words,
rejects unknown records and forbids JavaScript reads of application state.
Keep those guarantees. Use the **opt-in scene v2 envelope** described in the
[protocol appendix](../web-graphics/PROTOCOL.md). Existing v1 modules,
fixtures and callers keep their current behavior.

Keep `scene_version`, `scene_state_bytes`, `scene_output_bytes`, `scene_step`
and exported memory. Only an explicitly enabled Metropolis session accepts
version 2 and profile `MET1`. Version 2 wraps the existing frame and record
stream. Use little-endian u32 fields and bytes on 16-byte boundaries.

| Region | Proposed layout |
|---|---|
| Input, 96 bytes | 16-byte prefix with literal `MET1`, command sequence, opcode and argument, then the unchanged 80-byte v1 input |
| Output, total length returned by the step | 96-byte summary below followed by a complete v1 `KSCN` frame, including its own header and exact inner length |
| Summary, 24 words | `MET1`, acknowledged sequence, result, seed, simulation tick, selected road, closed road, cars, queued cars, recent trips, reroutes, selected queue, selected flow, North flow, Central flow, South flow, speed, overlay, digest low and high words, then four reserved zeros |

The digest describes the last completed tick boundary before new commands
at that tick. Cache it between boundaries. The remaining summary fields
describe the current committed frame, including any paused intervention.
Use tick-by-tick replay for comparisons so a 4× frame cannot skip a sample.

Setup accepts only opcode 1 (initialize with seed) and sequence 1. Idle
frames use three zero command words. Subsequent commands increment the
sequence once. Opcodes 2–7 mean select road, close road, reopen road,
set speed, set overlay and step. The argument is a road ID, speed in
{1,2,4}, overlay in {0,1}, or zero for step. Selection permits zero.
Pause and resume use the host clock. Step requires zero frame delta and
is only offered while paused. Reset disposes and remounts. Acknowledge
the last processed sequence and retain its result until the next command.
Results 0–3 mean applied, invalid argument, already closed or disconnected.
Rejected domain commands consume their sequence. Unknown wire opcodes,
wrong profile, skipped or repeated sequences and malformed fields are
protocol errors. Remount before counters or sequence numbers overflow.

Process at most one command per frame. Queue up to 16 explicit controls
in order. Disable further submissions while full and show a busy state.
Retain v1 pick coalescing between draws. Send a pending pick on an idle
command frame. A car pick selects its current road in Kern. A bridge,
road marking or barrier pick resolves to the same segment as the surface.
Ignore unrelated objects. Keyboard choices use the same road IDs.

Reuse v1 range validation and scene staging. Validate the outer ranges
including prefixes before exposing any subrange. The summary and geometry
commit together. Expose a copied, checked summary to the UI only after
success. Keep private state opaque. Report actual memory from the session
buffer. On traps or invalid frames retire the session, retain the last
valid display and offer restart. On device loss preserve the committed
city and simulation, discard pending picks, restore resources and resume
with zero delta. No duplicate commands or extra simulation step on restore.

### Memory and rendering

Use pointer-free, zero-valid fixed-capacity state and reusable scratch in
Kern. Keep large arrays out of the linear stack. Allocate host ranges once.
Allow only the trap import. Prohibit allocator calls in the simulation
loop and linear memory growth after setup. Respect the protocol's 16 MiB
state and output limits including any envelope, 64 MiB retained payload
limit and 65,535 issued IDs. Return explicit failure on exhausted capacity.

Batch static geometry by district and finish. Retain stable mappings for
picks. Use fixed-size vehicle batches, shared positive-scale transforms
and small pools for signals and barriers. Protocol op 12 replaces a whole
batch with its original count. Never remove and recreate vehicles per
frame. A single 2,048-car matrix stream costs 128 KiB before headers.
Measure additional streams for lights and overlays separately. Upload no
static geometry after setup during ordinary driving or camera changes.

Consume clamped frame deltas using an accumulator, at most four ticks per
display frame. Bound backlog to one tick. Report clamped time and missed
frame budgets in host diagnostics. Interpolate between committed poses for display only.
At low frame rates slow playback gracefully. Never skip a simulation tick
or silently reduce the fleet. Pause, resize and recovery must not cause
a burst of catch-up ticks.

## R7 · Qualification targets

These are proposed budgets. Record measurements before claiming them.

| Check | Acceptance |
|---|---|
| Initial display | Self-contained release page ≤ 5 MiB uncompressed. First interactive frame within 3 seconds from local storage on the named reference desktop, median of five cold loads |
| Desktop | 2,048 cars, 1440 × 900 drawing buffer at 1×. After 10 s warmup, measure 60 s including a closure. Median ≥ 55 fps, p95 frame interval ≤ 25 ms, p95 Kern step ≤ 8 ms on each supported hardware backend |
| Movement | ≤ 512 KiB per ordinary update including summary, no repeated static uploads, no simulated fleet reduction and no memory growth after setup |
| Stability | 30 simulated minutes including 20 close/reopen cycles, 25 mount/dispose cycles, forced loss and recovery. No cumulative scene ID churn, retained listeners, frames or application GPU resources after disposal |
| Compatibility | Test desktop Chrome, Firefox and macOS Safari with wasm32 in auto and each available forced mode. Test wasm64 where supported. Verify picking, traffic, resize, reduced motion and replay. Record actual backend and unsupported modes |
| Mobile | On a named physical iPhone in Safari, verify touch, orientation, readable controls, recovery and ≥ 30 median fps over 60 s at 1×. Record drawing-buffer size. Leave mobile qualification open without hardware evidence |

Use a named desktop, OS, browser, viewport, device pixel ratio, power mode
and renderer for each performance claim. Software-rendered CI checks
correctness, visual landmarks and fallback. Hardware timings and real
device evidence belong in the qualification report.
