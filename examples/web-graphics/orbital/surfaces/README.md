# Spacecraft surfaces

Tileable solar cells, thermal blanket and machined panels, generated in
Kern. Use them as texture maps on Orbital hardware or any other model.
The library does not allocate memory or depend on a renderer. Orbital's
[direct WebGPU and WebGL 2 renderers](../diagnostic/README.md) use the
solar and blanket maps. Choose **PBR shading**, then **Surfaces on**.
The machined panel is available in the swatch sheet.

## See the swatches

With Go, Clang, `wasm-ld` and Node installed, run from the repository root:

```sh
node examples/web-graphics/orbital/surfaces/build.mjs
```

This writes `surfaces.wasm` and `swatches.png` to
`dist/web-graphics/orbital/surfaces/`. Nothing opens a browser, starts a
server or uses the network. Set `KERN` to skip building the compiler. To
try another size or seed, add them in that order, such as `1024 42`.

Each row of the sheet is a material: solar, blanket, panel. The columns are
albedo, roughness, height and a lit view. Each swatch is shifted by half a
tile, so opposite edges of the texture meet in the middle. A seam would
show there as a cross. The lit view and its tints are only a preview
approximation, not Orbital's lighting.

## Maps

A tile is square, with a side of 64, 128, 256, 512, 1024 or 2048 texels.
Each material has two RGBA8 maps, stored top row first with no padding.

| Map | R | G | B | A |
| --- | --- | --- | --- | --- |
| Albedo | sRGB red | sRGB green | sRGB blue | 255 |
| Relief | Height, high byte | Roughness | Height, low byte | 255 |

Relief is linear data. Red and green are the channels that Three.js reads
for `bumpMap` and `roughnessMap`, so one texture serves both. A custom
shader can avoid 8-bit steps on gentle slopes by reading height as
`(r * 256.0 + b) / 257.0`. This also works with linear filtering. In both
cases, 0 is lowest and 1 is highest.

| Code | Material | Albedo | In one tile |
| --- | --- | --- | --- |
| 0 | Solar | Final color. Use a white base color. | 4 × 4 cells, 16 traces per cell, 3 ribbons |
| 1 | Blanket | Near-white. The base color tints it. | 4 × 2 quilted pockets with stitched seams |
| 2 | Panel | Light gray. The base color tints it. | 4 rows of 2 plates, half of them with milled pockets |

The same material, size and seed always give the same bytes, in native and
Wasm builds alike. The seed changes the folds, plate joints and color
variation. The cell grid, seams and plate rows stay put. Thin lines fade
at small sizes instead of breaking up.

## Call it from Kern

Import [maps](maps/maps.kern) and pass two buffers of exactly
`maps.Bytes(size)` bytes. From Orbital's own modules the path is
`surfaces/maps`.

```kern
import "surfaces/maps"

match maps.Generate(maps.Material.Blanket, 512usize, 7u32, albedo, relief) {
    Ok(done) => upload(albedo, relief)
    Err(e) => reject(e)
}
```

Errors leave both buffers untouched. The generator keeps two 12 KiB
tables on the stack.

## Call it from JavaScript

[main.kern](main.kern) exports three functions. The host owns the output.

| Export | Result |
| --- | --- |
| `surface_version()` | 1 |
| `surface_bytes(size)` | Bytes for both maps, or 0 for an unsupported size |
| `surface_generate(material, size, seed, output, capacity)` | Bytes written, with albedo first and then relief. -1 if `capacity` is too small, -2 for any other bad argument. |

```js
import {openLibrary} from '../../../wasm64/host.mjs';

const library = openLibrary(wasm, {
  surface_bytes: ['u32'],
  surface_generate: ['u32','u32','u32','usize','u32'],
}, 'wasm32', {surface_bytes: 'u32', surface_generate: 'i32'});
const size = 512, bytes = library.call('surface_bytes', size);
const output = library.reserve(bytes);

function maps(material, seed) {
  if (library.call('surface_generate', material, size, seed, output, bytes) !== bytes)
    throw Error('Surface generation failed');
  const both = library.view(output, bytes).slice();
  return {albedo: both.subarray(0, bytes/2), relief: both.subarray(bytes/2)};
}
```

`reserve` grows memory on every call. Call it once and reuse the region.

## Using the maps in Orbital's Three.js host

The Three.js materials are in [materials.mjs](../materials.mjs). Its
`wrap` helper currently receives canvas textures for these IDs:

| ID | Registry material | Map | Notes |
| --- | --- | --- | --- |
| 24 | solar | 0 | Keep `color.setScalar(1)` |
| 23 | foil | 1 | The registry color makes it gold |
| 31 | fabric | 1 | Use another seed and a smaller `bumpScale` |
| 20, 22 | white, steel | 2 | These also cover small parts. See below. |

```js
function texture(data, srgb, repeat) {
  const t = new T.DataTexture(data, size, size, T.RGBAFormat);
  if (srgb) t.colorSpace = T.SRGBColorSpace;
  t.wrapS = t.wrapT = T.RepeatWrapping;
  t.repeat.set(...repeat);
  t.magFilter = T.LinearFilter;
  t.minFilter = T.LinearMipmapLinearFilter;
  t.generateMipmaps = true;
  t.anisotropy = 8;
  t.needsUpdate = true;
  return t;
}

const {albedo, relief} = maps(1, 7);
const shape = texture(relief, false, [2, 2]);
foil.map = texture(albedo, true, [2, 2]);
foil.roughnessMap = foil.bumpMap = shape;
foil.roughness = 1; // the map holds the final value
foil.bumpScale = 2; // a guess, not tuned in the renderer yet
```

- Three.js multiplies `roughness` by the map, so set it to 1.
- Data textures put the first row at v = 0. Canvas textures flip it. This
  only mirrors the pattern.
- Orbital's box and lathe UVs run from 0 to 1 over each part, whatever its
  size. Large panels look right with a repeat of a few tiles, but the same
  material on a strut or bolt would squeeze a whole panel into it. Give
  hull sections their own material before applying panels.
- Dispose of the textures with the others in `cleanup`.

For the direct renderers, [surface.mjs](../diagnostic/surface.mjs)
builds the mip levels once and scales the pattern to each part.

## Speed

Fastest of several runs on an Apple silicon desktop that was busy with
other work, so treat these as rough upper figures:

| Milliseconds | Solar | Blanket | Panel |
| --- | --- | --- | --- |
| Native, 512 | 25 | 48 | 24 |
| wasm32, 256 | 11 | 15 | 10 |
| wasm32, 512 | 32 | 55 | 36 |
| wasm32, 1024 | 113 | 210 | 124 |

Generate once at startup. At 1024 and above, use a worker to avoid a
visible pause. The release Wasm module is 21 KB, or 7 KB with gzip.

## Test

After building, run both suites from the repository root:

```sh
node --test tests/web-graphics/orbital/surfaces.test.mjs
(cd examples/web-graphics/orbital/surfaces && ../../../../dist/kern-surfaces test --human maps/*.kern)
```

The Kern tests compare points just inside opposite edges and check that
folds have no steps. The Node tests look for seams in the finished maps at
five sizes, check the exports, and compare native output with wasm32 byte
for byte.
