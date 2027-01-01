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
faces of the large solids. Each sunlit face drawn later clips those casters to
the space in front of it, projects them along the sun and clips them to its
own outline. What is left is drawn 0.005 above the face in the same material,
with a normal turned square to the sun. It loses the sunlight and keeps the
sky, and when a pick changes the material the shadow follows.

**Glass.** Windows lie behind their piers and bands, which shade them. Each
pane has slightly different normals that tilt up toward its head, so the
glass is uneven and catches the sun one pane at a time.

**Cost.** Setup writes about 180,000 triangles in 11 MB, in roughly 0.15 s on
the desktop described below. After that a frame in flight is one 52-byte
camera record. A pick changes materials only. Nothing but uniforms is
uploaded.

## Verify

After the build, with desktop Chrome installed:

```sh
node --test tests/web-graphics/block-study.test.mjs
node tests/web-graphics/block-study.browser.mjs
```

The first test runs without a browser. It compares the shadows on the ground
with an independent ray tracer, looks down through the concave footprints,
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
- Piers, window bands and the blocks under cornices shade the glass behind
  them but throw no shadow on the ground or on other buildings. The edge of
  a building's shadow can therefore be off by a pier's depth, about 0.1. Of
  329 points the test compares, 3 differ, all on the shadow of a corner.
- Tree shadows are octagons, and a tree is entirely in sun or in shade.
- The glass has no reflections of the city. The host offers no environment
  map or transparency.
