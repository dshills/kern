# Orbit input for direct scenes

`orbit.mjs` adds optional mouse, touch and wheel input to a
[directly rendered scene](README.md). It has no dependencies. Drag to turn
around the camera's target. Scroll or pinch to zoom. Taps stay available for
picking.

```js
import {createOrbit} from './orbit.mjs';

// canvas, renderer, session and pick as in README.md
let picked, pending;
function draw(delta = 0) {
  const {width, height} = canvas;
  session.step({width, height, delta, pick:picked, eye:orbit.eye, target:orbit.target}).commit();
  picked = undefined;
  renderer.draw(directFrame(orbit.view(session.registry), width, height, renderer.backend));
}
function request() {
  pending ??= requestAnimationFrame(() => { pending = undefined; draw(); });
}
const orbit = createOrbit(canvas, {
  resetButton:document.querySelector('#reset'),
  onChange:request,
  onTap(x, y) {
    picked = pick(orbit.view(session.registry), canvas.width, canvas.height, x, y);
    request();
  },
});
draw();
```

Use `onTap` in place of a `click` listener. Browsers also send a click after
a drag.

## API

`createOrbit(canvas, options)` starts listening at once. All options may be
omitted.

| Option | Meaning |
| --- | --- |
| `onChange()` | Input or a reset moved the view. May run several times per frame. |
| `onTap(x, y)` | A primary press ended within 4 CSS pixels. Takes the normalized device coordinates that `pick` expects. |
| `resetButton` | An element whose click resets the view. |
| `minDistance`, `maxDistance` | Limits on the distance to the target. Default 0 and `Infinity`. |
| `maxPolarAngle` | Largest angle from straight above, in radians. `Math.PI/2` stops at the target's height. Default `Math.PI`. |

| Member | Meaning |
| --- | --- |
| `view(registry)` | The committed scene with the orbited camera, for `directFrame` and `pick`. Does not change the registry. |
| `eye`, `target` | Overrides for `session.step`, which Kern reads as `frame.eye` and `frame.target`. Undefined until `view` has seen a camera, so the first step uses the defaults. |
| `reset()` | Returns to the last camera the scene set and ends a drag in progress. |
| `connect(canvas)` | Moves the input to another canvas and keeps the view. Call it when a lost renderer is replaced. |
| `dispose()` | Removes every listener and restores the canvas's `touch-action`. Safe to repeat. |

`orbitEye(eye, target, {theta, phi, scale}, limits)` is the math alone.

Call `view` after every commit. A new camera record moves the view and the
reset position, even with unchanged values. A scene that lets people orbit
must therefore set its camera only when it wants to take over. This is also
how the [standard host](../README.md) behaves.

Use a native `<button>` with visible text for `resetButton`. It then works
with the keyboard and has a name for screen readers:

```html
<button id="reset" type="button">Reset view</button>
```

## Differences from the standard host

Speeds, directions, limits and trackpad pinches match its `OrbitControls`.
Panning is off in both. These details differ:

- The view holds still until a press has moved 4 pixels, then catches up. A
  shaky tap picks from the view it was aimed at.
- The middle mouse button does not zoom.
- The direct renderer keeps the vertical field of view in portrait. The
  standard host widens it.

The canvas has no keyboard orbit or zoom, as in the standard host. Only reset
is available from the keyboard.

The view can come within a millionth of a radian of straight up or down. If
the scene copies `frame.eye` into its own camera, `f32` rounding can then put
the eye exactly above the target, which the protocol rejects. Nudge the eye
sideways in Kern before reusing it. The standard host needs the same care.

## Checks

With the web graphics dependencies and Chrome installed, run from the
repository root:

```sh
node --test tests/web-graphics/direct-orbit.test.mjs
```

It works offline. Real mouse, wheel, touch and keyboard input drives this
module and Three's `OrbitControls` side by side, and both eyes must agree.
It also compares picks with drawn WebGL 2 pixels and counts the listeners
left after disposal.
