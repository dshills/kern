# Sun Pavilion

A small architectural study written in Kern with `std/scene`. It combines stone terraces,
a still pool, a wave of timber fins on bronze columns, a louvred screen,
coursed stone, planters and a twisted metal ribbon. Kern defines the geometry and lights. The shared
photographic stage handles exposure, shadow fitting and display size. There are no assets and no project JavaScript.

- Drag to orbit and scroll or pinch to zoom.
- Tap the ribbon to cycle brass, polished steel and weathered copper.
- Tap a timber slat to turn the louvres.
- The ribbon turns slowly unless motion is paused or reduced.

## Build and test

After [setting up the host](../README.md), run these commands from the
repository root.

```sh
npm --prefix examples/web-graphics run pavilion
node examples/web-graphics/test/pavilion.browser.mjs
```

Open `dist/web-graphics/pavilion/scene.html` offline. Use
`?quality=cinematic` for a higher pixel budget or `?quality=performance`
for a lower one. To compare the plain stage, build the same Kern project
without the photographic preset.

```sh
npm --prefix examples/web-graphics run scenes -- --project pavilion --out ../../dist/pavilion-plain
```
