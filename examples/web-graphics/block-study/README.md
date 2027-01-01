# Block Study

An architect's model of a city block in late sun, built in Kern for the
shared [web graphics host](../README.md). Seven buildings stand on
[`std/extrude`](../../../docs/extrude.md) footprints, and a camera circles
them on a closed [`std/spline`](../../../std/spline.kern) curve.

Tap a building to bring it forward: it turns to brass and the others to bare
plaster. Tap it again, or the ground, to let go. Drag or scroll to take the
camera. The flight waits until you have left it alone for 2.5 seconds, then
eases back around the block. Pause to keep the camera for yourself.

## Build

With Go, Clang with a WebAssembly backend, `wasm-ld` and Node, from the
repository root:

```sh
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run block-study
```

Set `KERN` to the absolute path of a compiler to skip building one. Open
`dist/web-graphics/block-study/scene.html` from disk. It needs no server or
network. Add `?renderer=webgpu` or `?renderer=webgl2` to require a backend.
The page header names the one in use.

## How it is made

| File | Contents |
| --- | --- |
| [pen.kern](pen.kern) | Draws faces into a mesh and lays the shadows on them |
| [parts.kern](parts.kern) | Footprints, facades, cornices, mansards, gables, roof furniture |
| [city.kern](city.kern) | The seven buildings |
| [ground.kern](ground.kern) | Streets, garden, traffic and trees |
| [flight.kern](flight.kern) | The camera, and how it gives way to the visitor |
| [main.kern](main.kern) | Colors, setup, picks and the scene exports |

**Footprints.** The courtyard building is a U, the corner block and the
tower's podium are Ls, both towers step back as notched crosses, the crescent
is a quarter ring, and the pavilion is a chevron. `extrude_into` raises each
of them, and every setback, floor slab and drum. The demo reads the walls
back from its mesh, using the texture coordinates as lengths to divide
each facade into bays and storeys.

**Shadows.** The host has no shadow maps, so Kern draws the shadows as
geometry, once, during setup. A first pass over the city collects the sunlit
faces of the large solids, about 4,200 of them. For each sunlit face drawn
later, bounds across the light and the planes along the sun through the edges
of both shapes rule out nearly every caster that cannot shade it.
[`std/projectshadow`](../../../docs/projectshadow.md) finds the shadow of each
one left. It is drawn 0.005 above the face in the same material, with a normal
turned square to the sun. It loses the sunlight and keeps the sky, and when a
pick changes the material the shadow follows. If storage runs out, or a face
is not flat and convex, setup reports an error and draws nothing.

**Glass.** Windows lie behind their piers and bands, which shade them. Each
pane has slightly different normals that tilt up toward its head, so the
glass is uneven and catches the sun one pane at a time.

**Cost.** Kern groups consecutive shadow casters in runs of 16. Nearby
parts tend to occur together, so a single bounds check often skips the
entire run. The remaining casters stay in their original order.

Setup writes 206,574 triangles in 12,542,928 bytes. In 12 interleaved
wasm32 release runs in Node on an Apple silicon Mac, median setup time
including host decoding fell from 121 ms to 77 ms. The setup output
was byte-for-byte identical. The extra bounds use about 68 KB of state.
Each subsequent flight frame sends one camera record, 68 bytes including
the frame header. Picking changes materials without uploading geometry.

## Verify

After the build, with desktop Chrome installed:

```sh
node --test tests/web-graphics/block-study.test.mjs
node tests/web-graphics/block-study.browser.mjs
```

The first test runs without a browser. It compares the shadows on the ground
and on the buildings with an independent ray tracer, looks down through the concave footprints,
flies a whole loop, takes the camera and gives it back, and picks every
building. The second opens the pages from disk, offline, in auto, WebGPU and
WebGL 2 mode. It drags, picks each building with the mouse, counts uploads
and saves captures in `dist/web-graphics/block-study/captures`.

On 31 December 2026 both passed on an Apple silicon Mac in headless Chrome.
Auto mode chose WebGPU. Safari, Firefox, touch input and phones were not
tested.

## Limits

- The sun cannot move: the shadows belong to the setup frame. A new sun
  would mean sending the geometry again.
- The piers at the ends of a wall throw shadows. Those between them, window
  bands and the blocks under cornices shade only the glass behind them. On
  open ground none of 329 points the test compares differ. On the buildings
  11 of 339 do.
- Tree shadows are octagons, and a tree is entirely in sun or in shade.
- The glass has no reflections of the city. The host offers no environment
  map or transparency.
