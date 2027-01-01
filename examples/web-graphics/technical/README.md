# Flange Assembly

A technical illustration that redraws itself as it turns, built in Kern for
the shared [web graphics host](../README.md). A bored flange with a filleted
hub carries a stepped shaft with a keyway at one end and splines at the
other. A key, a gasket, six bolts and six washers complete it.
[`std/edges`](../../../docs/edges.md) finds every line in the drawing.

Tap the flange or shaft for the next line style:

1. **Engraving:** heavy contours, fine creases, dark steel and brass
2. **Hidden lines:** the same, with the edges behind the surface dashed
3. **Ink:** vermilion contours and black creases on tinted paper
4. **Contours:** the outline alone

Tap a bolt or washer to take the assembly apart, and again to put it back.
Drag or scroll to look around. While paused, or with reduced motion, taps
take effect at once.

Select **Cutaway** to see the shaft inside the flange and gasket. Drag the
angle slider or use its arrow keys to rotate the cut in one-degree steps
from 0° to 359°. The plane turns with the assembly. Clear the checkbox to
restore both parts. The shaft, key and fasteners stay whole.

## Build

With Go, Clang with a WebAssembly backend, `wasm-ld` and Node, from the
repository root:

```sh
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run technical
```

Set `KERN` to the absolute path of a compiler to skip building one. Open
`dist/web-graphics/technical/scene.html` from disk. It needs no server or
network. Add `?renderer=webgpu` or `?renderer=webgl2` to require a backend.
The page header names the one in use.

## How it is made

| File | Contents |
| --- | --- |
| [parts.kern](parts.kern) | The six parts, as lofts and drilled plates |
| [solid.kern](solid.kern) | Welding, shading normals, creases and prepared silhouettes |
| [assembly.kern](assembly.kern) | The slow turn and the exploded view |
| [lines.kern](lines.kern) | Ribbons, dashes, center lines and the trace of each piece |
| [styles.kern](styles.kern) | Widths and colors of the four styles |
| [main.kern](main.kern) | Setup, picks and the scene exports |

[cutaway](cutaway/README.md) cuts a part in half and closes it, in fixed storage.
[cut.kern](cut.kern) rebuilds the two halves when the angle changes.
The plane normal turns from local +X toward +Y. Picking includes the flat
caps, while the line pass skips their triangulation. The host opts into
the extra `flange_cutaway` export and sends 360 to disable the cut.

**Contours and creases.** Setup saves the corner angles as it builds each
triangle, then welds each part and calls `prepare_welded` once. The prepared
face normals and corner angles give the shading normal at each vertex.
Each link pairs two faces, so the same 24° cutoff marks creases directly
without sorting the edges again. After that,
`silhouettes` finds the contours for each new view without sorting. The
camera is taken into the space of each piece, so six turning bolts share one
prepared mesh. Both lists are in the same order. One pass draws each contour
heavily, each other crease finely, and nothing twice. Creases between two
faces that look away are skipped.

**Closed parts.** An open edge would be a contour from everywhere, and a part
made of overlapping solids would have false contours at every step. So each
part is one closed mesh. Setup reports an error if it is not.

**Ribbons.** The host draws only triangles, so each line is an instance of a
square that faces the camera, with its width set in pixels. A contour lies
just outside the surface, which would otherwise cover half of it. The lamps
move with the viewer, and the ribbons' normals point away from them. They
show their plain color in the ambient light.

**The depth test.** Scaling about the eye moves a ribbon closer without
changing where it appears. Each visible line is moved by 0.35% of its
distance, but by no more than 0.08 units. That lifts it off its own surface,
and the ordinary depth test against the opaque parts hides the rest. Without
the limit, lines seen from far away would pass through thin parts. Dashes
are moved by half the distance, in front of everything. They have the color
of the visible lines and are thinner, so they vanish where those are drawn.
While dashes show, a tap on a line is traced to the part behind it.

**Cost.** The intact parts have 10,260 triangles. Only the flange and gasket
are resent when the cut changes. Contours and creases use
batches of 256 ribbons. The axes use one batch of 112. Updates send only
active or newly cleared batches, about 320 KB a frame in
the first style and 600 KB with hidden lines. A still picture sends nothing.

## Verify

After the build, with desktop Chrome installed:

```sh
node --test tests/web-graphics/technical.test.mjs tests/web-graphics/technical/cutaway.test.mjs
node tests/web-graphics/technical/picking.mjs dist/web-graphics/technical/scene.wasm
node tests/web-graphics/technical.browser.mjs
node tests/web-graphics/technical/controls.browser.mjs dist/web-graphics/technical/scene-test.html auto webgpu webgl2
```

The headless suite checks that the parts are closed,
compares the lines of six views with a separate edge finder, and covers
widths, smooth motion and picks. The browser suite opens the pages from disk,
offline, in auto, WebGPU and WebGL 2 mode. It looks up contours in the
picture to check the depth test, taps and drags with the mouse, measures
frame times and saves captures in `dist/web-graphics/technical/captures`.

Three more views place the camera 60 units from the assembled parts.
The test traces contours back to the original edges and draws visible and
covered lines separately. It then restores the old uncapped lift as a
control. On both backends, 1,666 of 1,671 visible contours appeared and
none of the 154 covered contours leaked. All 154 appeared with the old lift.

On 31 December 2026 both passed on an Apple silicon Mac in headless Chrome.
Auto mode chose WebGPU. All 406 sampled contours that should show were
drawn. None of the 2,195 that should be covered, and lie apart from every
line that may show, had contour color at their middle. Each backend ran at
60 frames a second, with a median of 1.5 ms a frame to compute, decode and
apply the first style and 2.6 ms with hidden lines. The machine was busy with
other work. These times leave out the GPU. Safari, Firefox, touch input and
phones were not tested.

## Limits

- Curves are polygons, of 96 sides at the rim. Close up, the corners show.
- A line has one width along its length, taken at its middle.
- A covered line can show if it lies less than its lift behind a surface. At
  the opening distance that is about 0.04 units, a fiftieth of the rim's
  radius, and never more than 0.08. A smaller lift would hide more of these,
  but lose more of the lines that should show.
- Lines are cut at the surface of other parts, but no line is drawn where
  two parts intersect.
- The bolts are drawn without threads.
- A touch screen may report no pointer position after a tap. With hidden
  lines showing, a tap exactly on a dash then counts for the dash's own part.
