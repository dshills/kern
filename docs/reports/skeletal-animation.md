# Skeletal animation verification

[Run the checks](../../tests/skeletal-animation/README.md) · [Specification](../../specs/skeletal-animation/SPEC.md) · [Plan](../../specs/skeletal-animation/PLAN.md) · [Asset preparation](../guides/skeletal-animation.md)

## P0 · Reference math

On 2027-01-01 the Go driver built from 58d4bd67 and the local
`dist/bootstrap/kern-self` both passed the following on macOS.

```sh
node tests/skeletal-animation/reference/check.mjs
KERN="$PWD/dist/bootstrap/kern-self" node tests/skeletal-animation/reference/check.mjs
```

Both release targets (native and wasm32) agreed with the independent
matrix fixture. Reversing the parent and child changed component 1,
dropping the inverse bind changed component 2 and reading the wrong
translation lanes changed component 10. These are one-based offsets.
This checks math conventions before the new libraries are linked.

Fixture SHA-256 for [fixtures.json](../../tests/skeletal-animation/reference/fixtures.json)
is `0da29f9256fc27ee47695ad00969e0a6ac341129a7b253799a1633512e5c966e`.

## P1 · Hierarchies and poses

The hierarchy suite passed 23 tests per driver on macOS with the Go
seed and installed self-hosted compiler. Both exercised native and
wasm32 debug and release. The release wasm32 rest palette differed
from identity by at most 3.50e-14 in the Go seed run. Memory stayed
fixed over 10,000 steps. The portable implementation rejects local
translation components above 1e30 metres to bound intermediate values.

```sh
node --test tests/skeletal-animation/hierarchy/hierarchy.test.mjs
KERN="$(command -v kern)" node --test tests/skeletal-animation/hierarchy/hierarchy.test.mjs
```

## P3 · Playback

`python3 tests/skeletal-animation/motion/run.py` passed against P1
at cbc0f0fd with both drivers, native and wasm32. The integration case
samples two times, masks out the root and checks the half-faded child.
The suite checks 5 m forward and reverse, no native allocations and
stable Wasm memory. The converter checks include reordered inputs.

## P4 · Two-link contacts

`bash tests/skeletal-animation/ik/run.sh` passed in debug and with
`OPT=release` against the integrated skeleton. Both drivers ran native
and wasm32. Each Wasm run retained 131,072 bytes over 10,000 steps.
The synthetic sliding case measured 59 mm of drift, and an unreachable
target left a 563.8 mm residual. The flat, ramp and step cases passed.
These measurements cover the solver fixture. See [hoof contact](#hoof-contact) for the separate Wildlife measurements.

## P2 · Skinning and articulation

The skin package passed with the Go seed and installed self-hosted driver.
The articulation test compares all 1,634 sleeve vertices against independent
rotation and weight calculations at 45°, 90°, 135° and rest. Both drivers
passed. Direct frame generation passed for both backends. The shared
Chrome viewer passed mouse picks at all four angles in auto (WebGPU),
explicit WebGPU and WebGL 2. The sharp bend shows the expected inside
pinch. The [direct renderer test](../../tests/skeletal-animation/articulation-render/README.md)
passed in Chrome 159 on M4 Pro with WebGL 2 and WebGPU. The forearm color
and picked ID agreed at all four angles. At 90°, a paused step emitted
16 bytes with no geometry uploads or pixel changes above tolerance.
A test backdrop received the moving shadow. Safari remains unverified.

The 24 front, side and grazing views showed no visible seam cracks.
The [mesh diagnostic](../../tests/skeletal-animation/articulation-intersections/README.md)
confirmed that the 135° sleeve folds through itself. After welding duplicate
cap rims, 90 nonadjacent triangle pairs cross through their interiors and
two more touch at a point. At rest, 45° and 90° there were no nonadjacent
intersections. This fixture illustrates a limitation of linear blending.

```sh
KERN_ROOT="$PWD" KERN_FRONT="$(command -v kern)" go test -count=1 ./tests/skeletal-animation/skin
node --test tests/web-graphics/articulation.test.mjs
# Build the scene as described in the articulation README first.
node tests/web-graphics/articulation.browser.mjs
```

## P5 · Deer bind fixture

The Go seed and self-hosted driver both passed the anatomy wasm32
probe and the native and wasm32 binding checks. The probe builds all
29 joints from the same landmarks as the mesh and skins 6,510 vertices
in batches of 256. Every bind position was preserved within 1e-5 m.
This does not check moving attachments or hoof placement.

```sh
bash tests/skeletal-animation/anatomy/run.sh
node tests/skeletal-animation/binding/check.mjs
```

## P5 · First animated wildlife scene

On macOS both drivers passed 29 attention tests and 31 gait tests each.
The shared Chrome viewer advanced the doe uphill, paused and replayed
on a mouse pick in auto (WebGPU), WebGPU and WebGL 2. This early run predates the clearing and the 32nd gait test, which
checks joint motion across 168 courses.

The two wasm32 builds each ran 10,000 updates at a simulated 0.1 s per
step, restarting every 180 steps. Each held 4,259,840 Wasm bytes and
307,920 retained registry payload bytes with a peak update of 308,164
bytes after setup. These are scene and draw-list checks, not frame
timings. Physical hoof and attachment checks remain separate.

## P5 · Clearing and CPU measurements

The clearing passed the slope and capacity probes with both drivers.
Chrome passed auto (WebGPU), WebGPU and WebGL 2 playback, pause and
replay. The two wasm32 builds each completed another 10,000 updates.
The clearing raised retained registry payload to 1,135,464 bytes.
Wasm memory stayed at 4,259,840 bytes and peak update size at 308,164
bytes. The scene has no dynamic contact shadows in the shared viewer.

The [synthetic benchmark](../../bench/skeletal-animation/README.md)
measures 20,000 vertices per actor. On the M4 Pro, one wasm32 actor
took 0.958 ms median to deform and 0.929 ms to write to the scene.
A separate GPU palette experiment is justified. Display timing and
the smaller wildlife mesh must be measured independently.

The [Chrome run](../../bench/skeletal-animation/browser/README.md) on the
integrated clearing advanced 1,000 frames per mode at 60 fps. The p95
interval was 16.7 ms for auto and explicit WebGPU and 16.8 ms for WebGL 2.
These measurements describe browser cadence on the M4 Pro.

Run `node tests/skeletal-animation/direct/wildlife.browser.mjs` to check
the direct renderer in Chrome. Both explicit backends passed deformation,
cast shadows, pause, picking and exact mesh restoration after replay.
Run `node tests/skeletal-animation/attachments/check.mjs` for the 32-pose
standing gesture. The seams stayed closed and no triangle flipped. This
check does not measure hoof contact during the walk.

### Integrated motion and inspection

After the gait update, the [shoulder test](../../tests/skeletal-animation/shoulder/check.mjs)
found one continuous intersection loop per foreleg across 781 frames.
The left blade stood out at most 32.1 mm and the right 31.8 mm.
The [pose comparison](../../tests/skeletal-animation/pose-parity/README.md)
checks the live scene against the inspector. The [inspector lifetime test](../../tests/skeletal-animation/inspector-lifetime/inspector-lifetime.test.mjs)
completed 10,000 seeks at 5,242,880 bytes of Wasm memory in release.
The [cycle capture tool](../../tests/skeletal-animation/cycle/README.md)
records the walk, stop and restart for visual review. Safari remains untested.

### Hoof contact

The [sole regression](../../tests/skeletal-animation/hoof/hoof.test.mjs)
samples all 244 vertices per hoof at 120 Hz on flat terrain and an 8%
ramp. With the hoof and pastern turning together, worst horizontal drift
in full stance rounds to 0.000 mm on both native and wasm32. The
[seam regression](../../tests/skeletal-animation/attachment/attachment.test.mjs)
also checks leg thickness and stretch. On build `2110d39c`, Chrome 159 produced 39
[inspection sheets](../../tests/skeletal-animation/cycle/README.md) per
backend on WebGPU and WebGL 2. The sampled feet cleared the slope and
settled without visible separation at the fetlock. The right elbow showed
a dark crease around 2.13 s and the left shoulder a spur at 1.52 s.
Sampling at 76–95 ms intervals cannot rule out a shorter transient.

## P6 · Palette transport

The Go and self-hosted drivers produced identical [PAL1 fixture bytes](../../specs/skeletal-animation/palette/README.md)
in wasm32 debug and release builds. The writer test passes its first five
frames directly through the registry. The 64-joint update uses 3,108 bytes
and the final release leaves zero retained payload bytes.

```sh
node --test tests/skeletal-animation/palette-writer/writer.test.mjs
node --test tests/web-graphics/palette-*.test.mjs
```

These tests cover wire validation, stale commits, failed preparation,
CPU picking against the posed mesh and numeric bounds. The view checks
run independently of device preparation. They do not establish that
either browser backend renders a PAL1 draw or recovers after submission.

## P7 · GPU feasibility

The [storage-buffer probe](../../tests/skeletal-animation/palette-webgpu/README.md)
ran on Chrome 159 with a non-fallback Apple Metal 3 adapter. For 45
model-space vertex samples, maximum position error was 2.3842e-7 m and
normal error was 6.0786e-8. This is a compute readback, not a rendering
benchmark. The opt-in direct frame tests also check mixed static and
skinned draw lists, sharing and rejection of unsafe placements before
publication. Device preparation, drawing and presentation remain separate.

Chrome 159 on Apple M4 Pro also passed the isolated
[WebGPU](../../tests/skeletal-animation/palette-webgpu-render/README.md)
and [WebGL 2](../../tests/skeletal-animation/palette-webgl-render/README.md)
color and moving-shadow tests. Those tests draw controlled fixtures.
The [player](../../examples/web-graphics/direct/palette-player.mjs) tests
use simulated transactions to check failure before commit, redraw after
submission loss and disposal during preparation. The [WebGPU transaction test](../../tests/skeletal-animation/webgpu-transaction/transaction.test.mjs)
also destroys a Chrome hardware device during submission and verifies the
new pose through picking after recovery on a fresh device. Safari and
spontaneous hardware resets remain untested.

The [Wildlife variant comparison](../../tests/skeletal-animation/wildlife-palette/wildlife-palette.test.mjs)
replays the same 60 Hz motion in debug and release. Setup grows from
1,139,456 to 1,297,320 bytes. A typical animated packet drops from
308,112 to 1,536 bytes. These are Wasm output lengths. They measure
neither GPU bus traffic nor frame time. The default demo still uses v1.

```sh
node --test tests/skeletal-animation/{hoof,attachment,wildlife-palette}/*.test.mjs
node --test tests/skeletal-animation/palette-webgpu-render/render.mjs
node --test tests/skeletal-animation/palette-webgl-render/render.test.mjs
```

### Wildlife pixel and pick comparison

The [paired replay](../../tests/skeletal-animation/wildlife-render/README.md)
ran on Chrome 159, Apple M4 Pro, at 960 × 540. It compares CPU and PAL1
within each backend using synchronous draws. Transaction and context-loss
tests run separately. Across 19 checkpoints per backend, at most two color
pixels and three shadow-view pixels per checkpoint differed by more than
8/255. The ground shadow matched exactly. A deliberately stale pose changed
thousands of pixels during walking.

Both backends agreed with CPU picking at all 5,057 grid points each. The
interior comparisons against the drawn mesh IDs also passed (4,765 WebGL 2,
4,759 WebGPU). During motion, non-uniform GPU uploads fell from 156,240 to
1,392 bytes per update. This excludes setup and measures API payloads.
It does not establish a frame rate.

### Selection and timing

The [Wildlife selector](../../examples/web-graphics/direct/wildlife-selection.mjs)
requires explicit PAL1 selection, wasm32, matching rig metadata and successful
warmup. Chrome 159 played the first two frames through the selector on each
hardware backend. The supported mode uses diffuse shading and one default
shadow. The separate PBR pixel comparison exercises a broader renderer path.

The [paired Wildlife benchmark](../../bench/skeletal-animation/wildlife-webgpu/README.md)
measured 0.450–0.460 ms median savings through WebGPU queue completion
in three 240-pair runs. The [64-joint transport benchmark](../../bench/skeletal-animation/palette/README.md)
covers one and four actors and ends at registry publication. Neither measures
display latency.

The [pair builder](../../examples/web-graphics/wildlife/README.md#paired-modules-for-the-direct-renderer)
packages the CPU and PAL1 entries with one manifest. Six packaging tests
and two [pick regressions](../../tests/skeletal-animation/wildlife-picks/wildlife-picks.test.mjs)
passed. Replacing only the current deformation with an earlier pose reversed
both a deer hit and a sky miss. A paused miss emitted an empty frame and
a hit restarted the walk.

### Frame preparation with shadows

At `be233c8b` the [full preflight run](../../bench/skeletal-animation/palette/PREFLIGHT.md)
used the Go driver built from that checkout, Node 26.15.1 and an Apple M4 Pro.
Five alternating pairs used 120 warmups and 1,000 timed updates each.
Values are medians across runs in milliseconds. Other graphics tests ran
concurrently. The WebGPU frame planner ran on the CPU without a GPU device.

| Actors | Path | Cold median | Steady median | Steady p95 |
| ---: | --- | ---: | ---: | ---: |
| 1 | CPU v1 | 1.254 | 1.249 | 1.394 |
| 1 | PAL1 | 6.446 | 0.053 | 0.062 |
| 4 | CPU v1 | 5.330 | 4.507 | 5.706 |
| 4 | PAL1 | 5.938 | 0.163 | 0.207 |

PAL1 paid more at setup and saved CPU work on repeated poses. These totals
end after preflight and shadow fitting. They exclude GPU submission and display.
An earlier run with the installed compiler (`b979351db2e1`) measured 8.015
and 0.176 ms respectively for four actors. Use the same compiler for comparisons.

The existing `scripts/test-web-graphics.sh --fast` suite passed on this
checkout with Wasmtime 51.0.0, 259 Node tests and 31 verified artifact files.
The broader `scripts/test-web-graphics.sh --ci` run on isolated commit
`9dea5a80` also passed all 259 Node tests with zero skips and verified
31 artifacts. Chromium 159.0.8154.113 and Firefox 148.0.2 passed the
profile’s WebGPU and WebGL 2 checks. Neither profile covers Safari or
physical iOS. The separate strict Firefox shadow check is described below.

### Shared Wildlife viewer

On macOS arm64, Apple M4 Pro, Chrome 159.0.8154.113 at 1200 × 780,
`node tests/web-graphics/wildlife.browser.mjs` passed all eight cases.
Default auto chose WebGPU. Both forced backends and auto recovered during
playback and pause under normal and reduced motion. Paused recovery repainted
once without updating geometry. Same-backend screenshots matched exactly in that run.
With WebGPU disabled at startup or unavailable on retry, explicit auto
used WebGL 2. The cross-backend case checked state and canvas type only.

In a follow-up with the clips on Apple Metal WebGPU, two of 40 paused
recoveries differed by one red-channel level in one pixel. Waiting for
queue completion and another second did not remove the difference.
A redraw did, but would hide the first recovered frame. The cause remains
unconfirmed. The Chrome test still requires identical PNG bytes and now
reports the pixel count, maximum channel difference and location on
failure. A subsequent eight-case run passed.

The [Firefox smoke test](../../tests/skeletal-animation/firefox/README.md)
passed on the revised Wildlife mesh in Playwright Firefox 148.0.2 on
macOS arm64 at 1200 × 780. Auto used WebGPU headless and WebGL 2 in a
desktop window. Both exposed `navigator.gpu`. The test verified the canvas
context and viewer header, reduced-motion startup, play, pause, click
to replay and orbit while paused. Headless checks with the clips also
passed with WebGPU and WebGL 2 explicitly selected. Each forced run
requires the requested backend. The Firefox checks did not simulate
device loss. Safari and physical iOS remain unverified.

`node tests/skeletal-animation/wildlife.mjs` checked replay of all five parts
over 10,000 steps with 4,259,840 bytes of Wasm memory and 1,135,464 retained
registry bytes. Both stayed constant.

### Five-run browser benchmark

The [browser qualification results](../../bench/skeletal-animation/palette/browser/README.md#five-run-qualification-on-apple-m4-pro)
cover 20,000 paired updates across two backends and two actor counts.
Each pair compared positions and normals outside the timers. On the M4 Pro
both paths met the one-actor p95 goal through observed queue completion.
With four actors the median of the five p95 measurements fell from 8.545
to 3.150 ms on WebGPU and from 8.005 to 3.275 ms on WebGL 2. These detached
canvases measure neither display cadence nor isolated shader execution.

A separate [GPU timing run](../../bench/skeletal-animation/gpu-timing/README.md)
measured 20,000 pairs using timestamp queries on WebGPU and elapsed-time
queries on WebGL 2. With four actors, PAL1 reduced the median paired step
by 3.950 ms and 3.910 ms respectively. The paired mean change in summed
shadow and color time was +0.005 ms and +0.010 ms. The WebGPU estimate
falls below the 0.065536 ms resolution of a single timestamp. Compare
within each API because the two color passes resolve antialiasing differently.

The opt-in [synthetic pixel parity test](../../tests/skeletal-animation/palette-pixels/README.md)
reuses the same browser benchmark players and 1280 × 720 scene to compare
actual rendered CPU and PAL1 pixels on Chrome 159 (Apple M4 Pro) across seven
ticks (`0, 1, 40, 80, 119, 120, 180`). Across both hardware WebGL 2 and WebGPU
for one and four actors, zero pixels differed visibly (`> 8/255`) and worst
channel difference was `0` (1 actor) or `1/255` (4 actors), while one-tick
staleness (`v1(120)` vs `pal1(119)`) differed visibly on `366`–`369` pixels
(1 actor) and `2,340`–`2,344` pixels (4 actors). At tick 120 with four actors,
both backends matched on inter-actor cast shadows (`613` WebGL 2 and `614`
WebGPU shadowed pixels, `0` mask differences). The unmodified one-actor scene
casts no self-shadow, and sampling covers seven ticks on detached diffuse
canvases in Chrome on macOS only.

### Foreleg revision

In Wildlife wasm32 build `961af643`, four rings share the elbow bend and
the front and back of each shoulder follow the ribs. The dark slit at
full flexion and the pointed shoulder spur visible in `2110d39c` cleared
in the comparison views. A soft seam remains between the shoulder and
the separate torso shell. Across 781 poses the left and right shoulder
ridges peaked at 28.7 and 28.3 mm. The rebuilt CPU and PAL1 variants
passed the Wildlife render comparison on WebGL 2 and WebGPU in Chrome 159.

The direct CPU Wildlife test passed on the revised mesh in Chrome 159.
It exercised both forced backends, automatic WebGPU and startup fallback
to WebGL 2. A fresh renderer redrew the committed stride after device or
context loss with matching pixels and picks.

The [Safari smoke runner](../../tests/skeletal-animation/safari/README.md)
could start SafariDriver, but desktop Safari refused session creation
because remote automation was disabled. No Safari rendering result is
available. The browser settings were left unchanged.

### Walk, stop and idle clips

The [carriage layer](../../examples/web-graphics/wildlife/carriage/README.md)
runs between procedural leg placement and the masked listening gesture.
Across 781 sampled frames, the actor path, root, trunk and leg joints matched
the previous build bit for bit. The 130 focused tests passed on Node 26,
including native and wasm32 clip comparisons, wasm64 inspection, hoof
contact, inspector parity, CPU and PAL1 scene comparisons and picking.
The revised shared wasm32 replay completed 10,000 steps with 4,259,840
bytes of linear memory and 1,135,464 retained scene bytes.

Chrome 159 captured 39 [inspection sheets](../../tests/skeletal-animation/cycle/README.md)
per backend on WebGL 2 and WebGPU using build `cf73abde`. Both passed
the movement checks on the 8% slope. In each phase every hoof reached at
least 42.8 mm of clearance and the lowest sole height rounded to 0.00 mm.
The final landing at 4.6512 s and restart at 7.6512 s held the same actor
position. In the WebGL 2 close-ups the planted hooves held their ground
marks as the neck lifted and lowered. The earlier elbow slit and shoulder
spur were no longer visible. Soft seams remain where the shoulder and
neck overlap the torso. The sheets sample every 76–95 ms. The 120 Hz
[hoof checks](#hoof-contact) cover contact between those samples.

Across the 39 paired sheets, 1,859,775 of 256,988,160 pixels (0.72%)
differed by more than 8/255 in at least one RGB channel between APIs.
The three profile sheets with the full clearing accounted for 1,267,126
of those pixels. This compares two renderers using the same CPU animation,
separate from the CPU versus PAL1 comparison within each renderer.
The largest difference (152/255) was in grass next to a leg. Across 96
isolated deer frames, each silhouette pixel had a match within one pixel
in the other renderer. The largest silhouette centroid shift was 0.173
pixels. That is consistent with edge coverage differences, although
screenshots cannot establish identical geometry.

Firefox 148.0.2 on macOS arm64 repeated the interaction checks with
the clips enabled. The shared viewer and direct CPU build used the same
wasm32 module (`cf73abde`). Shared auto selected WebGPU headless and
WebGL 2 in a desktop window, as it did before the clip update. Two
headless direct runs passed all six combinations of CPU and PAL1
(`8c75c93f`) with auto, WebGPU and WebGL 2. Every PAL1 run retained GPU
skinning. These runs checked playback controls and camera interaction.
They did not simulate device loss or judge the motion visually. The
[34 clip tests](../../tests/skeletal-animation/carriage/carriage.test.mjs)
separately verified the animation data and fades.

### Offline direct viewer

The [Chrome suite](../../tests/skeletal-animation/wildlife-demo/README.md)
passed 47 desktop tests with the revised mesh. The click test identifies body parts
by omitting individual draws and comparing pixels after orbiting. Loss
tests simulated failures while paused and during playback. Across both APIs,
CPU and PAL1 resumed the last committed step after a loss between frames
or after commit. PAL1 restarted when interrupted before commit. All ten
mid-walk cases matched reference pixels at recovery and 20 steps later.

Headless Firefox 148.0.2 passed the [offline checks](../../tests/skeletal-animation/direct-firefox/run.mjs)
at 960 × 640 in both CPU and PAL1 modes. Auto chose WebGPU and both
explicit backends passed. The test waited for the composited picture to
settle before comparing replay and reset. Firefox emitted a WebGL 2 depth
filtering warning in the initial run. The interaction checks do not establish
shadow correctness.

The [Firefox filtering check](../../examples/web-graphics/direct/shadow.md)
found that switching to nearest comparisons changed the image and restoring
linear comparisons restored the original pixels. All 13 cross-backend
shadow comparisons agreed within one level out of 255. The strict Firefox
console check failed on the filtering advisory and the induced context loss.
The renderer and console assertions are unchanged.

### Offline touch controls

The [touch suite](../../tests/skeletal-animation/wildlife-touch/touch.test.mjs)
passed six cases in desktop Chrome emulating a 390 × 844 viewport.
For each of CPU and PAL1, explicit WebGPU ran at 2× device pixel ratio,
and auto and WebGL 2 ran at 3×. Both densities used the intended 2×
canvas cap. Pinching enlarged the visible body without scrolling or
zooming the page. A tap on a body pixel outside the old silhouette
replayed the walk. This does not measure physical phone performance.

### Offline frame cadence

In the [paired cadence trials](../../bench/skeletal-animation/wildlife-cadence/README.md),
both profiles submitted one frame per observed callback interval at about
60 Hz in headless Chrome on the M4 Pro. PAL1 had longer p95 submission
gaps in all four WebGPU pairs. WebGL 2 results varied. The viewer counts
CPU draws and awaited PAL1 submissions at different synchronization points.
These measurements support keeping CPU skinning as the Wildlife default.
They do not establish physical display timing.

### Wildlife compiler agreement

The [cross-driver regression](../../tests/skeletal-animation/driver-parity/wildlife.test.mjs)
compared release wasm32 from the Go seed built at `975a7601` and installed
self-hosted Kern `b979351db2e1`. For each profile (shared CPU and PAL1),
all 1,262 scene packets and their decoded records matched across compilers.
The sequence includes setup, 1,200 updates at 60 Hz, a replay pick and another
60 updates. This compares output for the same profile across drivers.
CPU and PAL1 use different wire formats.

### Clip preparation cost

In a headless Node comparison, each tick of a 20-second replay ran
wasm32 release builds before and after the carriage change in rotating
order. Median PAL1 `scene_step` time rose from 8.8 to 13.5 µs with the
Go seed and from 16.2 to 22.8 µs with the installed compiler. Median
paired increases were 4.6 and 6.5 µs respectively, rising to 9.9 and
14.1 µs during the fade into walking. These measurements exclude browser
rendering. The machine was heavily loaded, so the absolute timings may
vary. Shared CPU skinning showed a small increase with the seed and no
repeatable increase with the installed compiler.

That initial version rebuilt the active clip when sampling. The extra work is small
for one animal and keeps arbitrary seeks independent of playback history.
For a crowd, measure sharing prepared clips across actors before adding
per-actor caches.

### Prepared Wildlife clips

The rig now builds the three carriage clips once at bind time and skips
the listening gesture outside its active window. The clips add 15,408
bytes of wasm32 state. Neither profile required another Wasm memory page.
Time remains an input, so actors can seek independently.

Run `node bench/skeletal-animation/wildlife-pair.mjs pal1 before.wasm after.wasm`
with matching release builds from one compiler. Use `cpu` for the shared
viewer. The [runner](../../bench/skeletal-animation/wildlife-pair.mjs)
alternates order each tick, verifies packet bytes and memory, warms up
one 20-second replay and measures five more. Each number below is the
median of five per-run statistics for `scene_step` in microseconds, measured
against `c034e5f4` on the M4 Pro. Paired deltas are computed per tick.

| Driver | Profile | Median before | Median after | Median paired delta | p95 before | p95 after |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Go seed | PAL1 | 13.71 | 7.29 | −6.42 | 38.42 | 17.21 |
| Installed rc.2 | PAL1 | 24.42 | 14.79 | −9.50 | 46.71 | 26.42 |
| Go seed | CPU | 265.00 | 259.63 | −6.00 | 441.29 | 398.42 |
| Installed rc.2 | CPU | 632.04 | 630.79 | −0.17 | 922.04 | 962.08 |

Other tests ran concurrently. The installed CPU tail worsened in this
run and its paired median barely changed. These timings exclude decoding,
GPU work and presentation.

### Indexed geometry submission

The CPU viewer replaces its deformed geometry each frame. After validation
and reservation, the writer copies the plain vertex stream and index stream
in bulk. UVs and tangents still use interleaved field writes. The existing
writer test exercises a 760-byte exact fit, a one-byte shortage and a
trailing canary.

On the same M4 Pro, comparing the prepared clips and bulk writer together
against `c034e5f4`, the paired Wildlife runner measured the following CPU
scene generation times in microseconds. All packet bytes matched and both
modules stayed at 4,259,840 bytes of linear memory.

| Driver | Median before | Median after | Median paired delta | p95 before | p95 after |
| --- | ---: | ---: | ---: | ---: | ---: |
| Go seed | 257.63 | 221.38 | −36.42 | 289.71 | 244.67 |
| Installed rc.2 | 603.79 | 358.54 | −241.96 | 1130.54 | 776.71 |

To isolate submission, the 20,000-vertex single-actor smoke benchmark
measured median submit times of 0.530 → 0.072 ms native and 0.955 → 0.119 ms
wasm32 with the installed driver, before and after the writer change alone.
These are eight-sample smoke runs under concurrent load. Use the full
protocol for release comparisons.

### Combined replay with CPU skinning

The [skin benchmark](../../bench/skeletal-animation/skin/README.md) isolates
matrix blending and direction normalization. In the complete Wildlife
replay, the prepared clips, bulk writer and faster skinning together gave
these median and p95 scene generation times in microseconds against
`c034e5f4` on the M4 Pro. Each row compares two builds in the same run.
All packets matched byte for byte. Neither profile grew linear memory.

| Driver | Profile | Median before | Median after | p95 before | p95 after |
| --- | --- | ---: | ---: | ---: | ---: |
| Go seed | CPU | 230.54 | 142.25 | 249.08 | 156.13 |
| Installed rc.2 | CPU | 554.42 | 255.29 | 597.63 | 272.54 |
| Go seed | PAL1 | 12.13 | 6.42 | 17.21 | 9.92 |
| Installed rc.2 | PAL1 | 20.54 | 12.42 | 28.13 | 17.63 |

The byte-identical comparison above ends at `295b44f6`. The subsequent
gait correction changes how the elbow direction is computed and reduces
periodic motion before evaluating the cosine. In a 1,200-frame standard
walk compared with `295b44f6`, the largest absolute change in an f32
packet component was below 7.1e−17 for both profiles and both drivers.
Use matching gait revisions for byte-exact performance comparisons.
