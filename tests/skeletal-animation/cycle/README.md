# Wildlife cycle inspection

From the repository root, install the web graphics dependencies and build
[Wildlife](../../../examples/web-graphics/wildlife/README.md) once. With
Chrome installed, capture offline using the direct renderer.

```sh
export CAPTURES="$PWD/tests/skeletal-animation/cycle/.forge/captures"
node tests/skeletal-animation/cycle/capture.mjs
BACKEND=webgpu node tests/skeletal-animation/cycle/capture.mjs
```

An optional first argument selects another wildlife wasm32 build. The default
is `dist/web-graphics/wildlife/scene.wasm`. Set `CHROME_BIN` to select Chrome.
Each run prints the browser version, backend, module digest and nine PNG paths.

Read each sheet left to right, top to bottom. Labels give elapsed simulation
seconds and actor Z in metres. The stride includes both endpoints. Stop lands
at row 4 column 1 and walking resumes at row 1 column 4 of restart, using
the four-stride 8% grade plan. Profile includes the trail and cast shadow.
Left and right isolate the skin for joint inspection. These samples cannot
establish continuous sole contact.
