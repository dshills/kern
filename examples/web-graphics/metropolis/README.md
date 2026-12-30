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
a car to inspect its road. Selection alone never closes it.

The bridge rows, selected flow and trip count cover the last 600 ticks,
or the elapsed portion of the first minute. The reroute total includes
normal changes due to congestion. For a controlled comparison use the
[reference traces](../../../tests/web-graphics/metropolis/traffic.json).
They isolate the effect of closing Central at tick 600 and reopening at
1,800. North and South together carried **41 cars instead of 36** during
the 900-tick comparison window.

## Where the work runs

- [traffic](traffic/) owns integer movement, lane order, reservations,
  shared route tables and the replay fingerprint. [replay](replay/) runs
  the same core natively and checks invariants after every tick.
- [main.kern](main.kern) applies commands, advances at most four ticks
  per display frame and produces one validated summary and scene.
  [skyline](skyline/) builds the districts. [vehicles.kern](vehicles.kern)
  and [display.kern](display.kern) update fixed instance batches.
- [app.mjs](app.mjs) presents the committed results and configures the
  [shared host](../scene-host.mjs). The opt-in [MET1 envelope](../../../specs/web-graphics/PROTOCOL.md)
  leaves existing v1 examples unchanged. The [prototype](prototype/)
  retains the original two-bridge regression case.

See the [report](../../../docs/reports/metropolis.md) for verification
commands, performance and limitations. Physical iPhone qualification is open.
