# Skeletal animation verification

[Specification](../../specs/skeletal-animation/SPEC.md) · [Plan](../../specs/skeletal-animation/PLAN.md) · [Asset preparation](../guides/skeletal-animation.md)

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
These measurements cover the solver fixture. The wildlife scene still
needs its own contact measurements.

## P2 · Skinning and articulation

The skin package passed with the Go seed and installed self-hosted driver.
The articulation test compares all 1,634 sleeve vertices against independent
rotation and weight calculations at 45°, 90°, 135° and rest. Both drivers
passed. Direct frame generation passed for both backends. The shared
Chrome viewer passed mouse picks at all four angles in auto (WebGPU),
explicit WebGPU and WebGL 2. The sharp bend shows the expected inside
pinch. Direct GPU drawing and Safari remain unverified for this example.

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
on a mouse pick in auto (WebGPU), WebGPU and WebGL 2. The initial
[scene](../../examples/web-graphics/wildlife/README.md) has no terrain yet.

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

## P7 · WebGPU feasibility

The [storage-buffer probe](../../tests/skeletal-animation/palette-webgpu/README.md)
ran on Chrome 159 with a non-fallback Apple Metal 3 adapter. For 45
model-space vertex samples, maximum position error was 2.3842e-7 m and
normal error was 6.0786e-8. This is a compute readback, not a rendering
benchmark. The opt-in direct frame tests also check mixed static and
skinned draw lists, sharing and rejection of unsafe placements before
publication. Device preparation, drawing and presentation remain separate.
