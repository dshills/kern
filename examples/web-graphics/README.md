# Build interactive 3D scenes in Kern

The experimental [scene library](../../std/scene.kern) runs a Kern scene
inside a bundled Three.js host. Try the sculpture first. Use the small
[box project](box/main.kern) as a starting point for your own scene.
For a moving camera, procedural car bodies and a wet road that mirrors
the skyline, [build Nightline](nightline/README.md), the README film.

For a wasm32 scene without Three.js, try [Kern Render](../../render/README.md).
It runs scene updates, frame planning, orbit, picking and shadow fitting
in Kern. Use `--engine kern --photographic` with the Pavilion project.

The experimental [direct renderer](direct/README.md) draws a subset of Kern
scenes in WebGPU or WebGL 2 without Three.js. [Porcelain](porcelain/README.md)
turns signed distance fields into four hollow vessels with interactive glazes
and shadows. [Flange Assembly](direct/demo/README.md) shows technical drawing
and picking in the same renderer.

[![Teal knot above the sculpture’s gold pins in the wasm32 WebGPU example](../../docs/images/kinetic-knot.png)](sculpture/main.kern)

**[Wildlife](wildlife/README.md)** follows a doe uphill as she stops to
listen and walks on. Use the pose inspector to step through the motion,
check hoof targets and see how the joints influence the mesh.

**[Flange Assembly](technical/README.md)** uses `std/edges` to draw a
rotating mechanical assembly. Tap the flange to cycle through four line
styles or a bolt to see the exploded view. Build the offline page with
`npm --prefix examples/web-graphics run technical`.

**[City Block Study](block-study/README.md)** circles seven buildings in late
afternoon light. Kern extrudes the footprints and computes the shadows.
Tap a building to highlight it in brass. Build the offline scene with
`npm --prefix examples/web-graphics run block-study`.

**[Spline Flight](spline-flight/README.md)** follows a 24-second loop through
36 arches. Tap an arch to change the lighting. Build the offline page with
`npm --prefix examples/web-graphics run spline-flight`.

**[Metropolis](metropolis/README.md)** runs a city in a standalone page.
Close Central Bridge and watch the other two crossings absorb traffic.
Run `npm --prefix examples/web-graphics run dev:metropolis` after installing
the dependencies below.

**[Orbital](orbital/README.md)** lets you fly a spacecraft to a docking
port, predict the result of a burn and trace an unpowered relative orbit.
Run `npm --prefix examples/web-graphics run dev:orbital` after installing
the dependencies below.

**[Des Moines](des-moines/README.md)** opens with *Freefall*, a 60-second flight
with an original score. Dive down Grand Avenue, climb past 801 Grand
and skim the river under four bridges. Two longer tours are also available. Run `npm --prefix examples/web-graphics run
dev:des-moines` after installing the dependencies below.
Add `?render=all` to try [Kern Render](render/README.md), which adds
procedural finishes, atmospheric scattering, cascaded shadows and local
lighting probes for downtown glass and masonry.

**[Sun Pavilion](pavilion/README.md)** uses the shared photographic stage
with no custom JavaScript. Add `--photographic` to a scene build to try
[automatic resolution, camera exposure and shadows](render/README.md).

## Run the examples

Use a recent Node with npm, Go, Clang with a WebAssembly backend and
`wasm-ld`. Run from the repository root. Set `KERN` to the absolute
path of a compatible installed compiler to skip the Go build.

```sh
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run scenes
npm --prefix examples/web-graphics run dev
```

The last command prints a loopback URL for the sculpture. Stop it with
Ctrl-C. Drag to orbit and scroll or pinch to zoom. Tap the knot to change
the finish shared with the dial, tap one of 1,024 pins to lift it, and tap
the textured base to rebuild the pin assembly. The controls respect reduced
motion. The [Kern program](sculpture/main.kern) owns the interaction and
animation. The host handles input, picking, loading and rendering.

The build also writes standalone `dist/web-graphics/sculpture.html` and
`box.html`. Open them directly for offline use or serve either file over
HTTPS. Browser policies may limit WebGPU on file URLs. Prefer loopback or
HTTPS for testing. Use `?renderer=webgl2` or `?renderer=webgpu` to force
one backend. Auto mode can fall back to WebGL 2. The header reports the
actual backend. The default wasm32 build works in desktop Safari. For
Memory64 engines run `npm --prefix examples/web-graphics run scenes -- --target wasm64`
to generate separate files with a 64 suffix.

## Trace a click from the browser to Kern

The [box](box/main.kern) is a good place to start reading. Its setup
creates a green material with ID 2 and a mesh with node ID 3. After a
pick, the host passes the selected node to Kern in a `scene.Frame`.

```kern
if frame.picked(scene.node(3u32)) {
    s.standard(scene.material(2u32), scene.rgb(1.0f32, 0.4f32, 0.1f32), 0.3f32, 0.1f32)?
}
```

The box turns orange. Reusing the material ID updates the finish while
the geometry stays in place. For a first edit, change that RGB triple to
`0.1f32, 0.3f32, 1.0f32` in the project copy below. Rebuild, then tap
the box to turn it blue.

## Start a project

```sh
project=$(mktemp -d)
cp examples/web-graphics/box/kern.mod examples/web-graphics/box/main.kern "$project/"
# Edit setup and update in main.kern. Keep the four scene exports.
npm --prefix examples/web-graphics run dev -- --project "$project"
# Stop the development server with Ctrl-C before packaging.
npm --prefix examples/web-graphics run scenes -- --project "$project" --out "$project/site"
```

The packaged result is `site/scene.html`. Rebuild after editing. Use
`--module /absolute/path/to/scene.wasm` to supply a prebuilt scene and
`--project` to locate its assets. Pass absolute paths to npm since it runs
inside the example directory. Packaging calls setup to verify the
[scene protocol](../../specs/web-graphics/PROTOCOL.md), so build only
trusted projects. A geometry-only module uses the separate adapter below.

Add an optional [assets.json](sculpture/assets.json) next to `kern.mod`.
Use positive, unique IDs and project-relative GLB paths. The loader accepts
a static opaque triangle subset, with embedded PNG or JPEG textures and a
default scene. The [generator](sculpture/make-base.mjs) recreates the
original MIT-licensed base. See the adjacent output JSON for Wasm and
model hashes, sizes, texture budgets and license metadata. Publish only
the production HTML. The `-test.html` variants expose debugging controls.

### Inspect instance bounds

The scene host refreshes the bounding sphere for culling and picking whenever
instance matrices or geometry change. It clears the batch's `boundingBox`
to avoid scanning every instance twice. If you inspect a Three.js batch
through the view, use `new Box3().setFromObject(batch)` for world bounds.
For local bounds, call `batch.computeBoundingBox()` if `batch.boundingBox`
is null. Read the box again after edits since a previously saved box can
be stale.

## Verify scene authoring

After building the scenes, run these from the repository root. The browser
tests use installed Chrome by default. The hosting check uses OpenSSL and
an ephemeral local certificate. Safari smoke tests use the installed macOS
browser and a temporary loopback server.

```sh
node --test tests/web-graphics/*.test.mjs
npm --prefix examples/web-graphics run test:scenes
node examples/web-graphics/test/hosting.mjs
node examples/web-graphics/test/local-smoke.mjs --scene
```

The scene tests cover both forced modes, picking, buffer writes, group
replacement, device loss, resize and disposal. Use `WASM64=1` after a
wide build. Set `FIREFOX` to a matching Playwright Firefox executable
to exercise that browser. Use `TOUCH=1` to drive every pick by touch.
See the [desktop measurements and qualification gaps](../../docs/reports/web-graphics.md).
The [qualification script](../../scripts/test-web-graphics.sh) builds both
targets, runs the compiler and browser tests and verifies the embedded Wasm.
Use Node 26, Python with `wasmtime==51.0.0` and the locked npm dependencies.
For the desktop matrix, install Firefox with
`examples/web-graphics/node_modules/.bin/playwright install firefox` and run
`scripts/test-web-graphics.sh --desktop` on macOS. This opens local Safari
smoke pages and defers physical iOS. See the [release checklist](../../docs/releasing.md#web-graphics-qualification)
for the stricter device gate.

### Check normal map lighting

Run `node tests/web-graphics/normal-pixels.browser.mjs` from the repository
root with desktop Chrome installed. It renders a Kern wasm32 scene offline
on WebGPU and WebGL 2. The reference tilts small surfaces according to the
height field, independently of the normal texture. The test checks lighting
at each mip level and after swapping, clearing and restoring maps.
Pass `webgl2` or `webgpu` to check just one backend.

### Check HDR environment lighting

Build a [procedural studio sky](ENVIRONMENT.md) and pick the box to swap
between neutral and warm lighting.

Call `Writer.environment` to light standard materials and reflections while
keeping the background unchanged. Update the same ID at the same dimensions.
To resize, remove the old ID first and supply a fresh ID.

Run `node tests/web-graphics/environment.browser.mjs` from the repository root
to check reflected directions, the longitude seam, HDR values, updates and
removal in offline Chrome. It runs both WebGPU and WebGL 2 by default.
Pass `webgpu` or `webgl2` to select one.

### Check HDR recovery in Spline Flight

From the repository root, build the demo and run the offline Chrome test.

```sh
npm --prefix examples/web-graphics run spline-flight
node tests/web-graphics/environment-recovery.browser.mjs
```

The test switches palettes while paused, then triggers WebGPU device loss or
WebGL 2 context loss through the browser APIs. It also checks automatic
fallback by denying the next WebGPU adapter request. The recovered view must
match a reference on the same backend and still respond to picks. Pass
`webgpu`, `webgl2` or `fallback` to select a case. The fallback case also runs
WebGL 2 to capture its reference.

## Embed Kern geometry in an existing Three.js app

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

### Supply your own scene

Use the wasm32 bytes from `dist/wasm/webgl/knot32.wasm` for `bytes` below.
The import paths assume a module beside [main.mjs](main.mjs) and a
bundler that resolves `three`. Supply your own `scene` and `material`.

```js
import * as THREE from 'three';
import {openLibrary} from '../wasm64/host.mjs';
import {attachKnot, knotSignatures} from './knot.mjs';

const geometry = new THREE.BufferGeometry();
const library = openLibrary(bytes, knotSignatures, 'wasm32',
  {mesh_bytes: 'usize', knot_mesh: 'i32'});
const knot = attachKnot(THREE, library, geometry);
knot.update(3, 0.18);
scene.add(new THREE.Mesh(geometry, material));
```

Supply an empty geometry and a fresh checked instance. The caller owns
the geometry, material, scene, controls and render loop. Call `update`
only for changes to the winding (3, 5 or 7) or radius (0.04 through 0.24).
It returns counts and bounds. Disposing the producer leaves the geometry
usable until its owner disposes it. The JS adapter has no renderer dependency.

## Earlier Memory64 geometry measurements

On macOS arm64 at dddaf3c the existing Go CLI produced 1,409 bytes with
Clang/LLD 23.1.8. The trigonometric oracle and guard checks passed.
The original experimental driver had already been replaced in this checkout.
Both pages embed the same CLI output. Three.js 0.188.0 and its MIT license
are bundled locally. The test page also includes the legacy WebGLRenderer.

Chrome 159 passed auto, forced WebGPU, forced WebGL 2, legacy WebGL and
simulated missing WebGPU. The original harness checked rendered pixels against a
ray pick, changed both parameters, and counted writes over 120 synchronous
draws. The [frame-by-frame test](../../docs/reports/web-graphics.md#matched-knot-comparison)
subsequently caught and fixed repeated uploads across animation frames.
Screenshots go to `dist/web-graphics`. The browser test requires an installed
Chrome by default. Select a Playwright channel with CHROME_CHANNEL, or set
FIREFOX to a Playwright Firefox executable and pass the desired modes as
arguments. Hardware availability and browser policy affect WebGPU support.

## Portable geometry measurements

The loader checks the ABI marker, memory address type and typed function
signatures before calling exports in the example above. For the optional
Memory64 build, pair `knot.wasm` with `'wasm64'`. Set `KERN` to the absolute
path of a compatible compiler to skip the raw builder's Go build.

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
