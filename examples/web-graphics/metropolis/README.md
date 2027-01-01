# Metropolis

[Watch the silent crossing experiment](../../../docs/images/metropolis.mp4) ·
[Native replay](replay/README.md) · [Desktop results](../../../docs/reports/metropolis.md)

![The river runs between office towers and warehouses. The selected gold arch is the middle of three crossings.](../../../docs/images/metropolis.jpg)

Close one road in a working model of a river city. Follow 2,048 cars as
they change routes, wait for traffic signals and complete trips. Every car
has a persistent identity. This is a deterministic experiment, not a
forecast of real traffic.

## Run it

From the repository root, use the [web graphics tools](../README.md#run-the-examples)
with a recent Node, npm, Go, Clang and wasm-ld. The default build uses
wasm32. Set `KERN` to the absolute path of a compiler to skip building it.

```sh
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run metropolis
npm --prefix examples/web-graphics run dev:metropolis
```

Open the printed loopback address. The dev server builds once and serves
only the release page. To share an offline copy, take
`dist/web-graphics/metropolis/index.html`. It includes the Wasm module,
Three.js and its license. No adjacent files or network access are needed.

Add `?renderer=webgl2` or `?renderer=webgpu` to require a backend.
Auto prefers WebGPU. The performance button shows which renderer actually
started and the module width. Add `?paused=1` for a still opening view.
Reduced motion starts paused automatically.

For Memory64-capable Node and browsers, run
`npm --prefix examples/web-graphics run metropolis -- --target wasm64`
and open `dist/web-graphics/metropolis/index64.html`. Each build also
emits a manifest with SHA-256 digests, the standalone Wasm binary and
a private test page. Distribute only the desired release HTML.

## Try the diversion

1. Central Bridge starts selected. Choose **Central** in the bridge list
   for a closer view. Drag to orbit, pinch or scroll to zoom, and use
   **Home camera** to see the whole river.
2. Press **Close road**. Striped barriers appear. Cars already committed
   can finish crossing. Watch Central's recent count fall as early trips
   expire. Select North or South to follow the alternatives.
3. Turn on **Congestion**. Each raised orange bar represents the stationary
   queue in one lane. Pause and use **Step one tick** for 100 ms increments.
   The large clock shows the four-minute visual day. Traffic counters use
   simulation seconds and the performance panel shows the exact tick.
4. **Reopen current road** restores the closed segment even if you have
   selected something else. **Reset simulation** restarts the current seed.
   Open the performance panel to apply a different unsigned 32-bit seed.

All controls work with Tab and Enter or Space. Use the selected-road
menu and arrow keys to reach any road without using the canvas. Select
a car to inspect its road. The rails follow your selection. If you select
another road, the striped barriers stay on the closed road. Pick a
barrier to select that road again.

The bridge rows, selected flow and trip count cover the last 600 ticks,
or the elapsed portion of the first minute. The reroute total includes
normal changes due to congestion. For a controlled comparison use the
[reference traces](../../../tests/web-graphics/metropolis/traffic.json).
They isolate the effect of closing Central at tick 600 and reopening at
1,800. North and South together carried **41 cars instead of 36** during
the 900-tick comparison window.

## Look closer

![The clock tower and office windows reflected in the river below Central Bridge](../../../docs/images/metropolis-waterfront.jpg)

Pause, select **Central** in the bridge list and zoom toward the center
of the arch. Drag upward to lower the camera toward the roadway.
Look for the illuminated cab signs, sloping coupé roofs, swept
windscreens and taller estate cars. On the west bank, look for the clock tower, rooftop
equipment and lit shop windows. Across the river, apartments have
projecting balconies and the warehouses have high windows.

**Step one tick** advances the river along with the cars. Orbit while
paused to see the reflection change with your viewpoint while the wave
pattern stays still. At startup and after a manual step, the cars and
river hold their positions until the next simulation tick. Smooth
motion between ticks then resumes.

![The park on the east bank with the arch visible through the trees](../../../docs/images/metropolis-park.jpg)

From Central, pan toward the park on the east bank with the right mouse
button. The trees have three branching patterns with different crowns.
Zoom closer to see blades of grass and shadows from individual branches.

## Where the work runs

- [traffic](traffic/) owns integer movement, lane order, reservations,
  shared route tables and the replay fingerprint. [replay](replay/) runs
  the same core natively and checks invariants after every tick.
- [main.kern](main.kern) applies commands, advances at most four ticks
  per display frame and produces one validated summary and scene.
  [skyline](skyline/) builds the districts. [vehicles.kern](vehicles.kern)
  and [display.kern](display.kern) update fixed instance batches.
- [culling](culling/) selects the trees and grass for each camera with
  [`std/cull`](../../../docs/cull.md). MET1 fixes the scene's exports, so
  this is a second, small Wasm module. [culling.mjs](culling.mjs) uploads
  fixed chunks of 32 plants once per device, then shows the chunks that the
  main view or the reflection can see. Moving the camera uploads nothing.
  Picking and the shadow map use the original batches. So does any view
  that would draw over 75% of a batch, as the home camera does.
  Enable with `?cull=1`. The original batches remain the default because
  extra draw calls offset the triangle savings in the paired city replay.
  In the test page,
  `metro.cullStats()` compares instances, draws and triangles in each pass.
- [compaction.mjs](compaction.mjs) culls single plants in a WebGPU compute
  pass. Enable with `?cull=gpu`. Kern's culling module supplies a padded box
  per plant at setup and six planes per camera. One dispatch marks visible
  plants, a second per batch copies their matrices and original indices in
  order and writes the indirect draw arguments. Each batch keeps its usual
  number of draws, and no result is read back while rendering.
  The mirror renders in the middle of the main pass, so each
  has its own output buffers. Colors use the original index and
  stay with the plant as others around it disappear. Picking and the
  shadow map use the original batches. On WebGL 2, or a device without
  enough storage buffers, the chunks above take over. The choice is made again
  after a lost device.
  `metro.cullStats().mode` is `gpu`, `chunks` or `off`. Counts known only to
  the GPU are `null`, and Three.js leaves indirect draws out of
  `renderer.info`. For tests, `await metro.cullRead()` reads back the plants
  drawn by each pass and Kern's count for the same camera. Check a build with
  `node examples/web-graphics/metropolis/compaction.browser.mjs`.
- [app.mjs](app.mjs) presents the committed results and configures the
  [shared host](../scene-host.mjs). The opt-in [MET1 envelope](../../../specs/web-graphics/PROTOCOL.md)
  leaves existing v1 examples unchanged. The [prototype](prototype/)
  retains the original two-bridge regression case.
- [materials.mjs](materials.mjs) uses Three.js node materials for both
  renderers. A half-resolution mirror follows the river plane. Ripples
  use a wrapping offset from Kern's interpolated simulation clock.
  The sun casts shadows from static geometry. Moving vehicles carry
  their own contact patches so they leave no stale shadows.
  [planting.mjs](planting.mjs) draws leaf and grass textures once at
  setup. Kern places each branch, leaf cluster and patch of grass.

See the [report](../../../docs/reports/metropolis.md) for verification
commands, performance and limitations. Physical iPhone qualification is open.
