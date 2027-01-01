# CPU and PAL1 wildlife, drawn side by side

From the repository root with Chrome, Go and the
[web graphics](../../../examples/web-graphics/package.json) dependencies installed.

```sh
node tests/skeletal-animation/wildlife-render/render.mjs
CAPTURES=/tmp/wildlife node tests/skeletal-animation/wildlife-render/render.mjs cpu.wasm pal1.wasm
```

Without arguments the tool builds `wildlife/main.kern` and
`wildlife/palette/main.kern` for wasm32, with KERN or a compiler from this
checkout. Two paths skip the builds. It needs the PAL1 entry and a backend whose
`createRenderer(canvas,{profile:'PAL1'})` draws skinned meshes. `BACKEND=webgl2`
checks WebGL 2 the same way. A backend that ignores the profile fails at setup.

## What it checks

Both builds run in one page, in lockstep at 30 Hz, each with its own session,
canvas and device. Every tick is drawn through `directFrame` with PBR and a
shadow fitted to the whole scene, PAL1 with `{profile:'PAL1'}`. At the gait
moments of [direct](../direct/wildlife.browser.mjs), after picking each part, and
from the other flank, the tool compares

* **color**, the normal picture,
* **shadow**, white surfaces under the casting sun alone, where only the deer
  casts. `ground` is the part outside of the deer, and `shadowMask` counts
  pixels that only one build shades,
* **ids**, the mesh at each pixel, drawn through the same vertex stage,
* **picks** on a grid, both registries against each other and against the drawn
  IDs away from edges. `PICKS=9` makes the grid four times as dense and the
  run several times as long. Picking each of the five parts must restart both
  builds at the setup pose,
* **resources**. `cost` has the least and most non-uniform bytes and depth passes
  per tick. `idle` is the cost of drawing the same content again, and `live`
  counts GPU objects, which must not change between phases or remain at the end.

A picture difference counts from 1 level of 255 (`any`) and above 8 (`visible`).
Visible differences may cover 1/4000 of the deer's pixels. `stale` redraws
PAL1 with the palette of one tick before. While the deer walks, that must exceed
the limit tenfold, which shows that the comparison would notice it.

With CAPTURES, each picture shows CPU, PAL1 and 32 times their difference, color
above shadow. The numbers are in a JSON file beside them.

## Limits

* Pixels are read back from a 960 by 540 canvas in headless Chrome. Browser
  presentation, pointer events and frame times are not covered.
* Resource counts come from wrapped browser calls. They are not driver memory,
  and WebGPU objects count as released once their device is destroyed.
* `repeat` records how much the same frame varies when drawn again. Shadowed
  WebGPU frames of both builds occasionally vary by a few levels.
* One hard shadow, PBR and diffuse shading run here. Soft and multiple shadows,
  openness and tone mapping belong
  to the backend's own test, `palette-webgpu-render`.
