# Optional Wildlife smoke test in Firefox

Use the [shared viewer build](../../../examples/web-graphics/wildlife/README.md)
and the Playwright Firefox matching the web graphics lockfile. From the repository root
with the web graphics prerequisites installed, run

```sh
(cd examples/web-graphics && npm ci && node build-scenes.mjs --project wildlife --out ../../dist/web-graphics/wildlife --title Wildlife --guide "Tap the deer to replay. Drag to orbit.")
node tests/skeletal-animation/firefox/wildlife.mjs
FIREFOX_HEADED=1 node tests/skeletal-animation/firefox/wildlife.mjs
```

If the browser is missing, run `npx playwright install firefox` in
`examples/web-graphics` or set `FIREFOX` to a matching Playwright executable.
The headed run needs a desktop session.

Each run checks the wasm32 viewer in auto mode and prints the actual canvas
context. Either WebGPU or WebGL 2 can pass. If neither initializes, the test
fails and reports the viewer error and graphics API probes. It checks a
reduced-motion start, walking, pause, click-to-replay while paused and a
drag that moves the camera and redraws the paused scene. It does not force
a backend or simulate device loss.
