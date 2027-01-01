# Wildlife · A doe hears a sound

The doe walks up an 8% grade, pauses for three seconds to listen and
walks on. Watch the ears just before the head turns. Tap the deer to
restart. Drag to orbit, scroll to zoom and use the shared pause control
to inspect a pose. The camera tracks the animal without replacing your
viewing direction.

From the repository root with the [web graphics prerequisites](../README.md):

```sh
(cd examples/web-graphics && node build-scenes.mjs --project wildlife --out ../../dist/web-graphics/wildlife --title Wildlife --guide "Tap the deer to replay. Drag to orbit.")
node tests/skeletal-animation/wildlife.mjs
node tests/web-graphics/wildlife.browser.mjs
```

Open `dist/web-graphics/wildlife/scene.html` from disk. The default host
prefers WebGPU and falls back to WebGL 2. The browser test exercises both
explicit choices and auto in desktop Chrome. The headless test runs 10,000
updates including replays and builds direct draw lists for both backends.

## How the pose reaches the screen

1. [Anatomy](anatomy/README.md) generates five material ranges and the
   29 bind landmarks. [Binding](binding/binding.kern) converts the
   landmarks into parent-relative offsets and assigns skin weights.
2. [Gait](gait/README.md) generates a local pose and actor translation.
   [Attention](attention/attention.kern) adds the listening gesture
   relative to the start of the stop. The two motions share one clock.
3. [The scene](main.kern) combines joint transforms, computes the
   palette and skins the original vertices into a separate buffer.
   Each range has its own local indices. Only the actor group moves
   in world space. The host receives the five replacement meshes via v1.

This is the CPU deformation baseline. The terrain and close-up attachment
checks are still in progress. The render uses overlapping surfaces at
the neck and leg joints.
