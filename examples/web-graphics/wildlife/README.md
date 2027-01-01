# Wildlife · A doe hears a sound

The doe walks up an 8% grade, pauses for three seconds to listen and
walks on. Watch the ears just before the head turns. Tap the deer to
restart. Drag to orbit, scroll to zoom and use the shared pause control
to inspect a pose. The camera tracks the animal without replacing your
viewing direction.

From the repository root with the [web graphics prerequisites](../README.md):

```sh
(cd examples/web-graphics && node build-scenes.mjs --project wildlife --out ../../dist/web-graphics/wildlife --title Wildlife --guide "Tap the deer to replay. Drag to orbit.")
node tests/skeletal-animation/wildlife.mjs
node tests/web-graphics/wildlife.browser.mjs
```

Open `dist/web-graphics/wildlife/scene.html` from disk. The default host
prefers WebGPU and falls back to WebGL 2. The browser test exercises both
explicit choices and auto in desktop Chrome. It simulates WebGPU device
loss or WebGL context loss during playback and while paused. With reduced
motion requested at startup, the viewer waits for Play. The test compares
paused screenshots before and after recovery and checks replay by picking.

The headless test runs 10,000
updates including replays and builds direct draw lists for both backends.

## Inspect a pose

Build the separate inspector from the repository root.

```sh
node examples/web-graphics/build-scenes.mjs --project examples/web-graphics/wildlife --wildlife-inspect --out dist/web-graphics/inspect --title Pose --guide "Step at 60 Hz or select a joint to see its influence."
node tests/web-graphics/inspect.browser.mjs
```

Open `dist/web-graphics/inspect/scene.html`. Scrub the 13-second timeline,
use −1 and +1 to step one sixtieth of a second, or jump to a preset.
The camera follows the animal under neutral lights. Select
a joint to see its [weight bands](weights/README.md). Choose Natural coat
to restore all five original materials. The inspection build alone reserves
the extra 992,000 bytes and exposes the optional `wildlife_pose` control.
Toggle **Skeleton** to hide the surface and inspect the joint hierarchy.
**Targets** marks each planned hoof position in green during stance, amber
during swing and red when unreachable. These rings do not measure the
distance from the rendered sole to the ground. **Grid** adds one-metre
squares on the 8% grade. See [inspection](inspection/README.md).

Each control encodes the absolute tick times 256 plus the surface selection
(zero for coat or joint index plus one). Add 32 for bones, 64 for targets
and 128 for the grid. No intermediate frames are needed when seeking.

For timestamped side views with the original actor translation, use the
[cycle capture tool](../../../tests/skeletal-animation/cycle/README.md).

## How the pose reaches the screen

1. [Anatomy](anatomy/README.md) generates five material ranges and the
   29 bind landmarks. [Binding](binding/binding.kern) converts the
   landmarks into parent-relative offsets and assigns skin weights.
2. [Gait](gait/README.md) generates a local pose and actor translation.
   [Carriage](carriage/README.md) adds walk, stop and idle clips to the
   neck, head, ears and tail. [Attention](attention/attention.kern) adds
   the listening gesture relative to the start of the stop. All three
   share one clock, and only the gait moves a leg.
3. [The shared rig](rig/rig.kern) combines joint transforms, computes the
   palette and skins the original vertices into a separate buffer.
   Each range has its own local indices. Only the actor group moves
   in world space. The host receives the five replacement meshes via v1.

The [clearing](clearing/clearing.kern) uses the same 8% grade as the
hoof targets. The trail, leaf litter, grasses, ferns, stones and firs are
sent once at setup. Run `uv run tests/skeletal-animation/clearing/run.py`
to check slope, stack and payload limits independently.

This is the CPU deformation baseline. The neck and legs use overlapping
surfaces. The hoof and pastern rotate together at the fetlock. The
[contact tests](../../../tests/skeletal-animation/hoof/hoof.test.mjs) track
244 vertices per hoof at 120 Hz on flat ground and the 8% slope. The
[attachment tests](../../../tests/skeletal-animation/attachment/attachment.test.mjs)
check the hoof seam and leg deformation through the stride.

### Paired modules for the direct renderer

From the repository root, build both wasm32 variants together.

```sh
node examples/web-graphics/build-scenes.mjs --project examples/web-graphics/wildlife --wildlife-pair --out dist/web-graphics/wildlife-pair
```

This writes two bare Wasm files and `wildlife-pair.json`. Load the files
named in that manifest as byte arrays for [selectWildlife](../direct/wildlife-selection.mjs).
Keep the CPU variant available for fallback. Only request `profile: 'PAL1'`
for the direct renderer. The ordinary scene page still uses CPU skinning.

For a self-contained page with both variants and no Three.js dependency,
build the [offline direct demo](../direct/wildlife-demo/README.md).
Open the resulting HTML from disk and select PAL1 to try GPU skinning.
