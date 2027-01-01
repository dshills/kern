# Directional shadows

One directional light of a [direct scene](README.md) can cast shadows, on
WebGPU and WebGL 2 and with diffuse or physically based shading. Shadows are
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

The filter compares the receiver with 5 by 5 texels, weighted toward the
center. Blur is thus constant in texels: a smaller map gives softer and less
exact shadows. Penumbras do not widen with distance from the caster.

Each receiver moves along the normal of its triangle before the comparison.
The distance follows from the slope and the filter and is just enough for a
flat surface. It is at most about 4.2 texels plus `bias`, and much less when
the sun is overhead. Objects thinner than that can lose their shadow.

Both sides of a triangle cast. A single-sided panel has a shadow even from
where the panel itself is invisible.

The map sees triangles and not smooth normals. On a coarse round mesh, the
facets next to the day and night boundary can show as a jagged shadow. Use
more triangles, or raise `bias`.

## Cost

The renderer keeps the map and draws the selected casters into it only when it
would change. An orbiting camera, a new material, `bias`, or a new light color or
intensity costs no depth draws. The whole map is drawn again after a change of:

- the geometry, transform or instance matrices of a caster, or the set of casters
- the light's direction, or which light casts
- the map's size or `bounds`, or the scene's bounding box, which any node can move

So one moving caster still draws every caster twice. Registry arrays count as
changed when they are replaced. Do not edit them in place.

The map takes 4 bytes per texel, which is 16 MiB at the default size. The first
frame with a shadow compiles shaders. The renderer frees the map on the first
frame without a shadow, when the size changes and when it is disposed or fails.
A new renderer, such as after a lost context, starts without a map.

## Checks

The Chrome test compares lit and shadowed pixels with a CPU ray caster on both
backends. It moves objects, the light and the camera, looks for acne in 32
light directions and counts GPU resources. It also counts depth draws in an orbit
and after each kind of edit, and compares every picture with a new renderer's.
`--measure` prints frame times.

```sh
node --test tests/web-graphics/direct-shadow.test.mjs
node tests/web-graphics/direct-shadow.browser.mjs
node tests/web-graphics/direct-shadow.browser.mjs --measure
```
