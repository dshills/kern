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
Each run prints the browser version, backend, module digest, the
range of each close-up and 39 PNG paths.

Read each sheet left to right, top to bottom. Labels give elapsed simulation
seconds and actor Z in metres. The stride includes both endpoints. Stop lands
at row 4 column 1 and walking resumes at row 1 column 4 of restart, using
the four-stride 8% grade plan. Profile includes the trail and cast shadow.
Left and right isolate the skin for joint inspection. These samples cannot
establish continuous sole contact.

## Close-ups

Each phase also has ten `close-*` sheets: shoulder, knee, hock, fore hoof
and hind hoof on both sides. The camera follows the centre of the skin ring
at that joint, so the joint holds still and the limb turns around it. The
hoof views include the fetlock. Only the doe, her shadow and the bare 8%
grade are drawn, because grass would hide the contact.

`sole` is the height of the lowest hoof vertex above the grade. The cyan
line lies on the grade 30 mm outside the centre of the hoof. Its ticks are
50 mm apart, fixed in the world and numbered in centimetres along -Z. A
planted hoof must keep its place against the numbers from frame to frame.
The line is an overlay and is not depth tested.

In every phase the run fails if a hoof is more than 5 mm below the grade,
if it never lifts 20 mm, or if a limb segment turns less than 10 degrees.
Shape and creases need eyes: check the front of the elbow at full fold, the
point of the shoulder, the hock outline and the top edge of the hoof.
