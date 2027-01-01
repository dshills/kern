# Directional shadows

One directional light of a [direct scene](README.md) can cast shadows, or
[several can](#several-lights), on WebGPU and WebGL 2 and with diffuse or
physically based shading. Shadows are
off by default, and frames without them use the same shaders as before.

```js
const frame = directFrame(session.registry, width, height, renderer.backend,
  {shading: 'pbr', shadow: true});
renderer.draw(frame);
```

By default every mesh and instance casts and receives. Ambient light and the other
directional lights stay unshadowed. Pass an options object in place of `true` to customize the map.

| Option | Default | Meaning |
|---|---|---|
| `casters` | all meshes | Array of mesh or instance batch node IDs to draw into the map. All nodes still receive shadows. An empty array disables shadows. |
| `light` | first directional light | Scene ID of the light that casts shadows. An unknown ID throws. |
| `size` | 2048 | Width and height of the map in texels, from 64 to 8192. A size above the device limit throws from `draw`, which ends that renderer. |
| `bias` | 0.5 | Extra distance in texels between a surface and what can shade it. |
| `softness` | 0 | Width of the blur along each edge in world units. 0 selects the default filter. See [soft edges](#soft-edges). |
| `bounds` | whole scene | `{center, radius}` of the sphere that the map covers, in world units. |

Without a directional light or a mesh, the frame simply has no shadow.

## Coverage

By default the map covers the whole scene, wherever the camera looks, so an
orbiting camera never changes a shadow. The covered sphere grows and shrinks
in steps of about 9% and moves by whole texels. Moving objects therefore do
not make the edges of other shadows crawl, except at the moment of a step.

The sphere fits the scene's bounding box, so one distant object makes every
shadow coarser. Set `bounds` to spend the map on the part that matters. This
also prevents steps. Points outside of the bounds are fully lit, with a hard
border. Casters outside still count if their shadow falls inside. Moving
bounds snap to texels too, as long as the radius stays the same.

## Edges and bias

The default filter compares the receiver with 5 by 5 texels, weighted toward the
center. Blur is thus constant in texels: a smaller map gives softer and less
exact shadows. Penumbras do not widen with distance from the caster.

WebGL 2 requests `LINEAR` depth comparisons so each lookup blends the results
of four comparisons. Firefox can warn that some systems use `NEAREST` instead.
On those systems shadow edges may look coarser. The warning alone does not
tell you which filter ran.

In Firefox 148.0.2 on the Mac tested, forcing `NEAREST` changed the paused
[Wildlife](wildlife-demo/README.md) picture in both CPU and PAL1. Restoring
`LINEAR` restored every pixel. In the [shadow tests](../../../tests/web-graphics/direct-shadow.browser.mjs)
run with Firefox, all 13 picture comparisons against WebGPU differed by
at most one level out of 255, including the edges. The suite's final console
check failed on the filtering warning and the warning from the deliberate
context loss.

Each receiver moves along the normal of its triangle before the comparison.
The distance follows from the slope and the filter and is just enough for a
flat surface. It is at most about 4.2 texels plus `bias`, and much less when
the sun is overhead. Objects thinner than that can lose their shadow.

Both sides of a triangle cast. A single-sided panel has a shadow even from
where the panel itself is invisible.

The map sees triangles and not smooth normals. On a coarse round mesh, the
facets next to the day and night boundary can show as a jagged shadow. Use
more triangles, or raise `bias`.

## Soft edges

Set `softness` for the wide edges of a studio lamp:

```js
{shading: 'pbr', shadow: {size: 1024, softness: .35, bounds: {center: [0,1,0], radius: 13}}}
```

The number is the width of the whole penumbra, measured across the light in world
units. On a surface that the light meets at a slant, it is longer. The width stays
the same when you change `size` or when the map grows with the scene, within these
limits: the blur is at least 6 texels wide, like the default filter, and at most
14. A texel is `2 * radius / (size - 16)` wide, so the largest useful softness is
`28 * radius / (size - 16)`. That is 0.18 for the radius above at a size of 2048,
and 0.36 at 1024. Wider values have no further effect. Choose a smaller map to go
beyond, which also makes depth passes cheaper but loses small details.

The blur is a smooth ramp without noise or steps. It differs from a real lamp and
from the default filter as follows:

- The width is the same everywhere. Penumbras do not get sharper toward the
  point where an object stands on the floor.
- A shadow is lighter where its caster is close to the receiver, which means
  closer than about three times the softness along the light. Thin objects that
  lie on a surface can lose their shadow. In return, the lit sides of a crease do
  not shade each other, and facets of finely curved meshes show less.
- Shadow edges stay in place, while the default bias moves them by a few texels
  on slanted surfaces.
- A flat surface shades itself a little when the light is less than 6 degrees
  above it.
- At the border of `bounds` shadows fade out over 7 texels, just outside of the
  covered sphere, and do not end abruptly.

## Several lights

Pass a list to let up to four lights cast, each with options of its own from the
table above:

```js
const bounds = {center: [0,1,0], radius: 13};
const shadow = [
  {light: key, softness: .18, bounds},
  {light: edge, softness: .18, bounds},
  {light: fill, size: 1024, softness: .35, bounds},
  {light: top, size: 1024, softness: .35, bounds},
];
```

The order does not matter. An entry without `light` means the first light, and two
entries for the same light throw. An entry that casts nothing drops out, and a list
with one left draws exactly like that entry alone, with the same shaders. In a frame,
`shadow` is a list only if at least two lights cast.

Each light has a map, a cache and a filter of its own. Moving one light, or changing
its `casters`, `size` or `bounds`, redraws only its map, and lights can join or leave
without redrawing the others. A moving caster redraws every map that it casts into.
Surfaces that face away from a light skip its filter.

### What it is worth

The [occlusion study](../../../bench/occlusion/README.md) found that the lamps
without shadows cause most of the remaining error in the Porcelain gallery. These
are renderer pictures of 640 by 400 with true normals and no occlusion, compared with ray
traced ones in which all four lamps cast sharp shadows. Each entry is the root mean square
difference in steps of 255, with the mean in brackets. Positive is too bright. Both
backends agree within 0.02.

| Lamps that cast | Map memory | Wide view | Close view |
|---|---:|---:|---:|
| none | 0 | 15.1 (+6.4) | 15.2 (+7.8) |
| key | 16 MiB | 8.4 (+2.9) | 8.1 (+4.1) |
| key and edge | 32 MiB | 6.6 (+1.7) | 4.8 (+1.1) |
| key, edge and top | 48 MiB | 6.0 (+1.2) | 3.7 (+0.4) |
| all four | 64 MiB | 4.2 (+0.4) | 3.7 (+0.2) |
| all four, all maps at 1024 | 16 MiB | 4.6 (+0.5) | 4.1 (+0.3) |
| all four, as in the code above | 40 MiB | 4.3 (+0.5) | 3.8 (+0.3) |

The first rows use `softness: .18` at a size of 2048. About 4 steps remain because
these shadows are soft and the traced ones are sharp; 1.7 and 0.4 are left without
any shadows. So:

- **Two lamps give most of the gain.** Choose the brightest ones that light different
  sides. The edge lamp adds long shadows that the gallery lacks.
- **A lamp from above prints the outline of its caster** around the foot. At .18,
  the flutes of a vessel show as scallops around its plinth. At .35 they are gone. Give such
  a lamp a small map and a wide blur, which saves memory but no time.
- **Shadows painted into a scene count twice.** The gallery darkens its floor beside each
  plinth by itself, and should stop where a lamp casts.

## Cost

The renderer keeps the map and draws the selected casters into it only when it
would change. An orbiting camera, a new material, `bias`, `softness`, or a new light
color or intensity costs no depth draws. The whole map is drawn again after a change of:

- the geometry, transform or instance matrices of a caster, or the set of casters
- the light's direction, or which light casts
- the map's size or `bounds`, or the scene's bounding box, which any node can move

So one moving caster still draws every caster twice. Registry arrays count as
changed when they are replaced. Do not edit them in place.

The default filter reads the map 9 times for each shaded sample of a pixel. The
soft one reads it 21 to 49 times, and never more, however large `softness` is. In
the Porcelain gallery with PBR shading at 1440 by 900, in Chrome 159 on a busy
Apple M4 Pro, a frame took this many milliseconds. Phones are untested.

| Shadows | WebGPU | WebGL 2 |
|---|---|---|
| none | 0.36 | 0.61 |
| default, 2048 | 0.44 | 0.80 |
| `softness: .1`, 2048 (7.8 texels wide) | 0.93 | 1.89 |
| `softness: .18`, 2048 (14 texels wide) | 1.14 | 2.40 |
| `softness: .35`, 1024 (13.6 texels wide) | 1.13 | 2.32 |

More lights add maps, filters and depth passes. The same gallery with `softness: .18`
at 2048 took this long in later runs, again with other work on the machine. Ranges span the
medians of two or three runs.

| Lights that cast | WebGPU | WebGL 2 | WebGPU, all maps redrawn | WebGPU, default filter |
|---|---|---|---|---|
| none | 0.37 to 0.42 | 0.60 to 0.65 | | |
| 1 | 1.15 to 1.20 | 2.1 to 2.2 | 1.3 to 1.5 | 0.46 to 0.51 |
| 2 | 1.45 to 1.70 | 2.5 to 3.0 | 1.7 to 2.0 | 0.53 to 0.56 |
| 4 | 2.5 to 3.0 | 4.3 to 6.1 | 3.1 to 3.6 | 0.77 to 0.79 |

Steady maps cost only filtering. WebGL 2 times drifted, and frames that redraw were
no slower there than steady ones, so read them as rough. Every combination of hard and soft
filters is a shader of its own, compiled by the first frame that needs it.

Each map takes 4 bytes per texel, which is 16 MiB at the default size, 64 MiB for four
lights and 1 GiB for four of size 8192. Nothing limits the total, so choose sizes
with phones in mind. The first
frame with a shadow compiles shaders. The renderer frees a map on the first
frame that does not need it, when the size changes and when it is disposed or fails.
A new renderer, such as after a lost context, starts without a map.

## Checks

The Chrome test compares lit and shadowed pixels with a CPU ray caster on both
backends. It moves objects, the light and the camera, looks for acne in 38
light directions and counts GPU resources. It also counts depth draws in an orbit
and after each kind of edit, and compares every picture with a new renderer's.
For soft edges it also compares penumbras with a CPU reference that
averages rays, and checks a crease, a fluted mesh and the border of the map. With two
to four lights, the ray caster decides for each light which pixels it reaches, and
edits of one light must leave the other maps alone. Name one or more of `pictures`,
`reuse`, `acne`, `soft`, `several` and `kept` to run only those parts. They
can run side by side. `--measure` prints frame times and needs a quiet computer.

```sh
node --test tests/web-graphics/direct-shadow.test.mjs
node tests/web-graphics/direct-shadow.browser.mjs
node tests/web-graphics/direct-shadow.browser.mjs --measure
```
