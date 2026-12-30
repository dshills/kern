# Kern geometry in Three.js

Run from the repository root with Go, Clang, LLD, Node and Chrome installed.

```sh
node tools/kern-wasm/webgl/build.mjs
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run build
npm --prefix examples/web-graphics test
npm --prefix examples/web-graphics run test:browser
```

Open `dist/web-graphics/index.html` in Chrome. The page embeds the checked
Wasm64 library and renderer. Drag to orbit, scroll to zoom and click a
surface to switch finishes. Use `?renderer=webgl2` or `?renderer=webgpu`
to require a backend. Auto mode reports which backend initialized. The
raw WebGL comparison lives in `dist/wasm/webgl/index.html`.

## Use your own scene

```js
import * as THREE from 'three';
import {openLibrary} from '../wasm64/host.mjs';
import {attachKnot, knotSignatures} from './knot.mjs';

const geometry = new THREE.BufferGeometry();
const knot = attachKnot(THREE, openLibrary(bytes, knotSignatures), geometry);
knot.update(3, 0.18);
scene.add(new THREE.Mesh(geometry, material));
```

Supply an empty geometry and a fresh checked instance. The caller owns
the geometry, material, scene, controls and render loop. Call `update`
only for changes to the winding (3, 5 or 7) or radius (0.04 through 0.24).
It returns counts and bounds. Disposing the producer leaves the geometry
usable until its owner disposes it. The JS adapter has no renderer dependency.

## M1 evidence

On macOS arm64 at dddaf3c the existing Go CLI produced 1,409 bytes with
Clang/LLD 23.1.8. The trigonometric oracle and guard checks passed.
The original experimental driver had already been replaced in this checkout.
Both pages embed the same CLI output. Three.js 0.188.0 and its MIT license
are bundled locally. The test page also includes the legacy WebGLRenderer.

Chrome 159 passed auto, forced WebGPU, forced WebGL 2, legacy WebGL and
simulated missing WebGPU. The harness checks rendered pixels against a
ray pick, changes both parameters, and counts actual buffer writes during
a 120-frame orbit. Each path made zero extra vertex or index uploads.
Screenshots go to `dist/web-graphics`. The browser test requires an installed
Chrome by default. Select a Playwright channel with CHROME_CHANNEL, or set
FIREFOX to a Playwright Firefox executable and pass the desired modes as
arguments. Hardware availability and browser policy affect WebGPU support.
