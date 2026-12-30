# Nightline

[![A neon coupe passing a pair of Kern signs on a wet expressway](../../../docs/images/nightline.jpg)](../../../docs/images/nightline.mp4)

[Watch the eight-second loop](../../../docs/images/nightline.mp4) ·
[Read the scene](main.kern) · [Explore the renderer](film.mjs)

The trick to filming this chase is keeping the car almost still. In
`draw`, the road and city travel 128 metres in eight seconds. Traffic
moves half that distance relative to the camera. The lamps, buildings
and cars repeat at those intervals, so the camera can swing around
both shoulders and come back to its starting position.

## Run it

Use the [web graphics prerequisites](../README.md#run-the-examples).
From the repository root, run

```sh
npm --prefix examples/web-graphics ci
node examples/web-graphics/nightline/build.mjs
```

Open `dist/nightline/index.html` in a browser. The file includes the
compiled wasm32 scene, Three.js and the Kern logo. Tap the lead car to
switch between blue silver and copper. Press **Pause** to inspect the
bodywork. If your system prefers reduced motion, press **Play** to start.

The header reports the active renderer. Auto mode tries WebGPU first and
can fall back to WebGL 2. Append `?renderer=webgpu` or `?renderer=webgl2`
to force a backend. If your browser restricts local files, serve
`dist/nightline` over localhost.

## Redesign the car

Start in [`coupe`](main.kern). Each row of `haunch` describes one slice of
a fender in metres. The five numbers give its depth, distance from the
centre line, height, half-width and half-height. `Shell.loft` connects
the slices with rings of vertices. `Shell.strip` sweeps a narrow tube
along a path to draw the lights. The other lanes reuse these meshes
with different scales and finishes.

Try asking a coding agent to **lower the rear fins while keeping the
lights attached**. Review the ends of `spine`, `wing` and `lip` together.
Rebuild, then pause the scene from both sides to check the silhouette.
The WebAssembly scene controls geometry, motion and clicks. Changes to
the puddles, bloom or reflections belong in [the film pass](film.mjs).

## Check the scene and capture a new take

With Chrome installed, run the browser checks after building. They
verify the reported backend, paint change, playback and pause in auto
mode and each forced mode. Both backends must be available for the
full check. Set `CHROME_BIN` to select a specific Chrome executable.

```sh
node examples/web-graphics/nightline/capture.mjs verify
```

To render, allow about 600 MB of scratch space. Encoding uses FFmpeg
with libx264 and the WebP utility `img2webp`.

```sh
node examples/web-graphics/nightline/capture.mjs
node examples/web-graphics/nightline/encode.mjs
```

Capture advances the scene by 1/30 second between PNGs regardless of
render speed. Frame 240 would repeat the opening pose, so only frames
0–239 are saved. The encoder writes three files in `dist/nightline/`.

| File | Use |
| --- | --- |
| `nightline.mp4` | Silent 1920 × 800 H.264 film at 30 fps |
| `nightline.webp` | Looping 864 × 360 README preview at 15 fps |
| `nightline.jpg` | 1200 × 500 still for reduced motion |

Review the result before copying these three files to `docs/images/`.
