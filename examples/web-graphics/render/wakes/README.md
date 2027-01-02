# Pier wakes

`supports.mjs` finds the bridge supports standing in the water and `index.mjs`
bakes and samples their wakes. The river flows toward +z.

```js
import {bakeWakes} from '../render/wakes/index.mjs';
import {collectPiers} from '../render/wakes/supports.mjs';

const piers = collectPiers(groups, boxGeometry, concrete, (x, z) => 0);
const wakes = bakeWakes(piers);
```

`collectPiers(groups, geometry, material, waterAt, options)` returns
`{x, z, width, length, yaw}` in world space, with yaw in radians.

- `groups` is any iterable of Three objects. Their world matrices are updated.
  A group and its descendant must not both be listed.
- A support is a mesh or instanced mesh using exactly `geometry` and
  `material`, so collect before replacing materials.
- `waterAt(x, z)` returns the water elevation at the centre of a box. The box
  must start below it and reach `options.clearance` metres above it (default 0).
  Raise the clearance to skip collars and footings that break the surface.
- `options.recursive` (default true) searches all descendants, not only direct
  children. `options.instancedOnly` (default false) ignores plain meshes.
- Boxes that are tilted, flat or scaled to zero are skipped. Sheared transforms,
  such as uneven parent scale over a turned child, are not corrected for.
  Visibility is not checked.

`supportFootprint(matrix, waterAt, {clearance, box})` does the same for one
world matrix and returns null if the box does not qualify.

Test from `examples/web-graphics`:

```sh
node --test render/wakes/test.mjs render/wakes/supports.test.mjs
```
