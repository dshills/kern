# Physics Lab

Watch a 64-point ring burst or pull apart a supported panel. Both use
the same [Kern spring and fracture library](../../docs/physics.md) and
fixed-step solver as the headless checks. The display stretches 400 ms of
motion over eight seconds. Each tick advances 0.25 ms.

From the repository root, with Go, Node, npm and the Wasm toolchain installed:

```sh
npm --prefix examples/web-graphics ci
node examples/physics-lab/build.mjs
```

Open `dist/physics-lab/index.html` directly. The file bundles the wasm32
scene and Three.js host. The header reports the selected backend. Append
`?renderer=webgpu` or `?renderer=webgl2` to force a backend.

Pause and pick a free point, then advance one tick. Drag the timeline back
to replay the impulse. Picking again after rewinding replaces later inputs.
Reset restores the preset. The log holds 64 commands including the three
initial panel loads. A full log ignores further picks until reset.

Try the two panel loads. At 4 N·s per loaded point some links fail but
the panel remains connected. At 8 N·s the free half separates. Colors
show connectivity, with eight colors reused for larger fragment counts.
The energy residual accounts for applied work and energy removed at breaks.
This is a point-mass experiment without contact or material calibration.

## Repeat the checks

```sh
(cd examples/physics-lab && kern test --engine=native main.kern types.kern step.kern models.kern checkpoint.kern playback.kern draw.kern)
bash examples/physics-lab/check/run.sh
node examples/physics-lab/check/scene.mjs dist/physics-lab/scene.wasm
node examples/web-graphics/build-scenes.mjs --project "$PWD/examples/physics-lab" --engine kern --out "$PWD/dist/physics-study/direct" --title "Physics Lab"
node examples/physics-lab/check/browser.mjs
```

The browser check needs Chrome. It also exercises the standalone Kern Render
scene, which omits the dashboard. The headless comparison accepts
`TARGET=wasm64` and `OPT=debug`. Set `KERN` to an absolute compiler path
to override the Go build in the scene and comparison scripts.

For optional checkpointing, copy the active bank before the first tick.
Pass that independent copy to both `save` and `restore` along with the same
model and command log. See [the format](checkpoint.kern) and
[the viewer replay test](main_test.kern). The format validates model
identity and state invariants. Use an external checksum for file integrity.
