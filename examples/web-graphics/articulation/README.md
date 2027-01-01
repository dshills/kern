# Articulation

Tap the sleeve to bend the elbow through 45°, 90°, 135° and back to rest.
Drag to orbit. The orange bars mark the joint axes in front of the surface.
The silver copy below the elbow stays rigid. Look at the taper on the
inside of the bend at 135° to see where linear blending loses volume.
At that angle the inside wall folds through itself. The
[mesh diagnostic](../../../tests/skeletal-animation/articulation-intersections/README.md)
measures the overlap even where the outer surface hides it.

From the repository root, with the [web prerequisites](../README.md) installed:

```sh
cd examples/web-graphics
node build-scenes.mjs --project articulation --out ../../dist/web-graphics/articulation --title Articulation --guide "Tap to bend the elbow. Drag to orbit."
cd ../..
node --test tests/web-graphics/articulation.test.mjs
```

Open `dist/web-graphics/articulation/scene.html` from disk. The same
wasm32 module supplies the shared viewer and the direct frame tests.
