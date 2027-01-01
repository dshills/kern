# Wildlife in desktop Safari

Run explicitly on a Mac with Safari remote automation already enabled.
Use the [web graphics prerequisites](../../../examples/web-graphics/README.md)
and build the shared Wildlife viewer from the repository root.

```sh
node examples/web-graphics/build-scenes.mjs --project examples/web-graphics/wildlife --out dist/web-graphics/wildlife --title Wildlife --guide "Tap the deer to replay. Drag to orbit."
python3 tests/skeletal-animation/safari/run.py
```

The runner serves only the built `wildlife/scene-test.html` on loopback.
It checks auto, WebGL 2 and WebGPU in order. Auto accepts either backend.
A forced mode must match the actual canvas context and wasm32 header.
For a WebGL-only run, append `--mode auto --mode webgl2`.

The probe starts playback if reduced motion is active, checks movement and
geometry updates, pauses, dispatches synthetic pointer events to pick the
doe, checks the rewind and resumes playback. Inspect the screenshots at
`dist/web-graphics/safari-mac-wildlife-<mode>.png` for visual defects.
This smoke does not verify native pointer delivery or compare pixels.
