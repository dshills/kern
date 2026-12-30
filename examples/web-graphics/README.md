# Kern geometry in Three.js

Run from the repository root with Go, Clang, LLD, Node and Chrome installed.

```sh
node tools/kern-wasm/webgl/build.mjs
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run build
npm --prefix examples/web-graphics test
npm --prefix examples/web-graphics run test:browser
```

Open `dist/web-graphics/index.html` in Safari, Chrome or Firefox.
The page embeds the checked wasm32 library and renderer. Use
`index64.html` for an explicit Memory64 comparison. Drag to orbit, scroll to zoom and click a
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

## M2 portable geometry

Pass the requested target explicitly when opening a portable knot module.

```js
const library = openLibrary(bytes, knotSignatures, 'wasm32',
  {mesh_bytes:'usize', knot_mesh:'i32'});
```

The loader checks the ABI marker, memory address type and typed function
signatures before calling exports. The first example above uses the default
wasm64 loader for compatibility. Set KERN to the absolute path of an
installed binary when running the raw builder to avoid a Go build.

On macOS 27.2.1, the same 1,381-byte wasm32 artifact passed forced WebGPU
and forced WebGL 2 rendering and ray picks on Safari 27.2, Chrome 159 and
Playwright Firefox 148. The separately built wasm64 artifact used 1,409
bytes. No claims about iOS follow from the desktop results.

- Run `node examples/web-graphics/test/local-smoke.mjs` on macOS to open a
  self-testing page in Safari. Its loopback listener serves only the test
  page, reports rendered pixel counts, checks picks and a 120-frame orbit,
  then exits. It does not require enabling remote automation.
- With Safari WebDriver configured, `python3 examples/web-graphics/test/safari.py`
  exercises a separate automated session.
- Run browser tests with WASM64=1 for the optional target. For Firefox,
  use the executable matching the pinned Playwright revision.
