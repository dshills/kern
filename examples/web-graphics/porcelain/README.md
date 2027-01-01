# Porcelain

Four hollow ceramic vessels stand on plinths in a dark room. Kern models
them as signed distance fields, turns the fields into meshes and lights
them. There are no model files and no textures.

- **Meridian:** a high shoulder, a drawn neck and a rolled lip
- **Oculus:** a full moon with a passage through it
- **Corolla:** an open flower of nine petals
- **Sway:** a tall reed that leans twice on its way up

Tap a vessel or its plinth to bring it to the front. Tap the front one to
change its glaze: bone, celadon, smoke blue, blush or iron. While no time
passes, as in a paused host, picks take effect at once.

## Build and test

With Go, Clang with a WebAssembly backend, `wasm-ld`, Node and desktop Chrome,
from the repository root:

```sh
npm --prefix examples/web-graphics ci
node examples/web-graphics/porcelain/build.mjs
node examples/web-graphics/porcelain/viewer.test.mjs
node examples/web-graphics/porcelain/test.mjs
```

Open `dist/web-graphics/porcelain/porcelain.html` directly from disk. The
offline viewer uses the direct renderer with PBR shading, neutral tone mapping
and [soft directional shadows](../direct/shadow.md#soft-edges). The gallery
uses a 2048² map with a fixed shadow edge width of 0.18 scene units.
Drag to orbit, scroll or pinch to zoom, or choose Reset
view. The header reports the active backend. Append `?renderer=webgl2` or
`?renderer=webgpu` to force one. The viewer test checks both and auto in
Chrome, including a phone-sized viewport.

Set `KERN` to the absolute path of a compiler to skip building one. The separate diffuse scene test
writes `scene.wasm` and its captures to `dist/web-graphics/porcelain`. It
checks the meshes, the openings, every pick and the motion in Node. A separate
[test module](quality/main.kern) runs `std/mesh` quality checks on the vessel
triangles and compares them with an independent calculation from side lengths.
The gallery ships without this module. The test then
draws the scene offline with the [direct renderer](../direct/README.md) on
WebGPU and WebGL 2 and compares the two. To run parts side by side, name
them: `mesh`, `motion`, `webgpu` or `webgl2`.

To view the scene in the standard host:

```sh
npm --prefix examples/web-graphics run dev -- --project "$PWD/examples/web-graphics/porcelain"
```

## Baked ambient light

An opt-in page shows the gallery with true normals on the vessels and with
ambient light dimmed by [baked occlusion](../../../bench/occlusion/README.md).
The default page and its module stay as they are.

```sh
node examples/web-graphics/porcelain/build.mjs --openness
node examples/web-graphics/porcelain/viewer.test.mjs openness
node examples/web-graphics/porcelain/openness/test.mjs
```

It needs a direct renderer with the `openness` option, and the build stops
without one. Build the default page too, and open `openness.html` beside it. The
test saves pairs of captures in `dist/web-graphics/porcelain/openness/captures`.

- **Better:** the inside of Corolla is smooth and keeps its color, the passage
  through Oculus has depth, and a dark gap sets each plinth on the floor.
- **Worse:** lamps shine into the deep necks of Meridian, Oculus and Sway, which
  the original darkens. Openness dims ambient light alone, and only the key
  lamp casts a shadow.

[variant.mjs](openness/variant.mjs) patches a copy of the source, bakes it
offline and compiles the result into the module. The floor and the sides of the
plinths keep their turned normals. With true ones the plinths seemed to float.
While plinths move, Kern only looks up the floor's openness by distance. The
first build takes some seconds more to bake, and later ones reuse the result.

On an Apple M4 Pro the first picture came after 387 ms on WebGPU and 414 ms on
WebGL 2, against 438 and 459 ms for the original page (medians of nine local
loads in Chrome). Setup no longer samples the field for shade. The module grows from
59,377 to 307,456 bytes, or from 22 to 116 KB with gzip. The setup frame is
14.1 MB.

## How it is made

| File | Contents |
| --- | --- |
| [vessel.kern](vessel.kern) | The four forms and their distance field |
| [kiln.kern](kiln.kern) | Sampling, extraction, normals and occlusion |
| [room.kern](room.kern) | Lamps, plinths and the floor with its shadows |
| [main.kern](main.kern) | Setup, picks, motion and the scene exports |

**The field.** A vessel is a turned profile with twisted flutes. `std/sdf`
cuts the hollow, rounds the edges, opens the passage in Oculus and adds the
bead of the lip. Distances are divided by the slope of the surface. Otherwise
the clay would be too thin wherever it is steep.

**The pieces.** `std/isosurface` extracts the skin and hollow separately so
a thin wall cannot fall between two samples. The skin uses horizontal spacing
of 0.0245 to 0.026 scene units. The hollow uses 0.048 on the smooth forms,
0.029 around the passage in Oculus and 0.026 inside Corolla’s petals.
The lip has the finest grid and overlaps both surfaces. Samples close to
the surface snap to zero so neighboring triangles share a vertex instead
of making slivers.

**The normals.** Each vertex moves onto the true surface along the gradient
of the field, which also gives its normal. The gradient is taken over about a
cell, since anything sharper makes the light look serrated. On Corolla the
position adjustment uses a narrower gradient so neighboring vertices stay
apart at the folds. Shading still uses the wider gradient. `std/mesh`
computes the normals of the plinths.

**The shadows.** The default diffuse pass uses ambient light and lamps. No
lamp here shines from below. So a normal turned toward the ground receives
less light, as if something stood in the way. Kern uses this to darken the
flutes, the hollows and the floor around each plinth. The floor is rebuilt for
every frame in which the plinths move.

## For a host

- The setup frame is 12.1 MB of the 16 MiB that the scene protocol allows, with
  497,978 triangles in 29 draws. The finer sampling grids use about 1.8 MB
  more temporary storage than the original version. Each piece reuses it.
- Kern sets the camera once. The vessels have nodes 300 to 335, ten to a
  vessel, and the plinths 120 to 123. A page can send these as picks, for
  example for keyboard controls.
- Under diffuse lighting the floor fades to the default background of the direct renderer, sRGB
  (0.13, 0.17, 0.23). Over another background, such as the one in the
  standard host, its far edge shows.
- The view is framed for a wide picture. In a tall one the outer vessels are
  cut off unless the host widens the field of view.

## Measurements

On an Apple M4 Pro with other work running, setup took about 0.4 s in Node
26 and in Chrome. A step during a glide took 1.3 to 1.6 ms in Node. Both
backends held 60 frames a second at 1440 × 900. The module is 59,377 bytes. Safari,
Firefox and phones are untested.

## Limits

- The standard smoke test leaves cast shadows off. The soft shadow beside each plinth follows the
  plinth and not the vessel on it.
- Fine serrations remain visible on some folds and around the opening in
  Oculus up close.
