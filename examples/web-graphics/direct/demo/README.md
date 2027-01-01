# Flange Assembly, drawn directly

One HTML file that shows the [Flange Assembly](../../technical/README.md)
through the [direct renderer](../README.md). It needs no server, network or
package, and contains no Three.js. The Kern scene is the unmodified
`technical` project, built for wasm32.

## Build and test

From the repository root, with Go, Clang with a WebAssembly backend,
`wasm-ld`, Node and desktop Chrome:

```sh
npm --prefix examples/web-graphics ci
node examples/web-graphics/direct/demo/build.mjs
node examples/web-graphics/direct/demo/test.mjs
```

Set `KERN` to the absolute path of a compiler from this tree to skip building
one. Open `dist/web-graphics/direct/flange-assembly.html` from disk.

## Use

- Tap a bolt or washer to toggle the exploded view. Tap another solid to cycle styles.
- Drag to orbit, scroll or pinch to zoom, and choose **Reset view** to restore the camera.
- **PBR shading** uses roughness and metalness for highlights. The original drawing uses diffuse shading.
- **Shadows** lets the solid parts cast shadows. Drafting lines stay out of the shadow map.
- **Cutaway** enables **Cut angle**. Use the slider or arrow keys to rotate the cut from 0° to 359°. Turning it off preserves the angle.
- **Line style** picks one of the four styles.
- **Take apart** and **Put together** move the parts.
- **Pause** holds the picture. While paused, other changes take effect at
  once. With reduced motion the page starts paused.
- **Renderer** names the API in use. Its links set `?renderer=auto`,
  `?renderer=webgpu` or `?renderer=webgl2`. Without a query the page uses
  auto, and says why if it had to fall back.

All controls work from the keyboard.

## How it works

| File | Contents |
| --- | --- |
| [app.mjs](app.mjs) | Controls, frames, resizing and recovery |
| [view.mjs](view.mjs) | The camera for a picture of any shape |
| [page.html](page.html) | Layout and the colors around the drawing |
| [build.mjs](build.mjs) | Compiles the scene and packs the page |
| [test.mjs](test.mjs) | Checks the built page in Chrome, offline |

**Controls.** Style and assembly buttons send Kern picks, as taps would. A pick of node
30, the flange, moves to the next style. A pick of node 34, the bolts, takes
the assembly apart or puts it together. Kern only knows the next style, so a
choice further on sends several picks in one frame, a microsecond apart. Kern
then blends from the picture on show to the last one.

The last cut angle requested before a frame travels with its final step,
including any pick. The session calls `flange_cutaway` once per change
(360 turns it off). A paused page then waits for the next input.

The page keeps its own record of the style and of whether the parts are
together, because the scene does not report them. Pointer hits and controls use
the same queue. The picker uses the displayed camera and ignores drafting
overlays so hidden lines cannot intercept a tap on a solid.

**Camera.** Kern sizes its lines for a host that widens the view of a tall
picture, as the Three.js host does. `directFrame` keeps the vertical angle
fixed, so `view.mjs` widens it. It also steps the eye back by up to a fifth
when the parts are spread out in a narrow picture.

**Recovery.** After a lost device or context the page makes a new renderer and
redraws the last committed scene. After a second failure within ten seconds,
auto moves to WebGL 2 and a forced mode tries once more. A third stops the
page with a message. The WebGPU renderer reports a loss only at its next draw,
so a paused page stays blank until it is resized, shown again or used.

## Limits

- There is no orbit or zoom.
- Shading is diffuse only, like the rest of the direct path.
- In the ink style, Kern's pale center lines are faint against the paper.
- The test covers desktop Chrome. Safari, Firefox and phones are untested.
