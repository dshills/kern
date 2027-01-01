# Articulation on the direct renderers

From the repository root with Go, Node and hardware-accelerated Chrome installed, run

```sh
npm --prefix examples/web-graphics ci
node tests/skeletal-animation/articulation-render/render.mjs
```

The test builds the checkout's compiler and release wasm32 articulation scene
in a temporary directory. Set `KERN` or `CHROME_BIN` to select an executable
by absolute path. Both WebGL 2 and WebGPU must run in offline Chrome.

At 1200 × 780, four fixed rays sample the forearm at 0°, 45°, 90° and 135°.
Only the current ray should hit node 5 and see teal in the PBR color buffer.
Each of the first three hits advances the actual scene. A silver box behind
the scene receives shadows from node 5 alone and stays out of the pick registry.
With a fixed light projection, more than 1,000 unchanged bright pixels must
enter shadow and another 1,000 leave it between bind and 90°.

A paused step must emit only the 16-byte header, cause no vertex or index
uploads and reproduce the bent picture within eight levels per RGB channel.
This covers direct drawing and registry picks. See the existing
[geometry test](../../web-graphics/articulation.test.mjs) for topology and the
[shared viewer test](../../web-graphics/articulation.browser.mjs) for pointer input.
