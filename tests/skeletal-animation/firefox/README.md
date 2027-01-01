# Optional Wildlife smoke test in Firefox

Use the [shared viewer build](../../../examples/web-graphics/wildlife/README.md)
and the Playwright Firefox matching the web graphics lockfile. From the repository root
with the web graphics prerequisites installed, run

```sh
(cd examples/web-graphics && npm ci && node build-scenes.mjs --project wildlife --out ../../dist/web-graphics/wildlife --title Wildlife --guide "Tap the deer to replay. Drag to orbit.")
node tests/skeletal-animation/firefox/wildlife.mjs
node tests/skeletal-animation/firefox/wildlife.mjs webgpu
node tests/skeletal-animation/firefox/wildlife.mjs webgl2
FIREFOX_HEADED=1 node tests/skeletal-animation/firefox/wildlife.mjs
```

If the browser is missing, run `npx playwright install firefox` in
`examples/web-graphics` or set `FIREFOX` to a matching Playwright executable.
The headed run needs a desktop session.

Omit the argument or pass `auto` to exercise the viewer's default selection.
Either WebGPU or WebGL 2 can pass in auto. Pass `webgpu` or `webgl2` to
require that backend. A fallback fails the explicit run. Each run checks
the host backend against the canvas context and the wasm32 status header.
On failure the test reports the viewer error and graphics API probes.

The smoke test checks reduced-motion startup, walking, pause, click-to-replay
while paused and a drag that moves the camera and redraws the paused scene.
It does not simulate device loss.
