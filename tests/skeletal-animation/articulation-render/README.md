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

## Optional P2 visual inspection

To save a contact sheet for each backend outside the checkout, run from the root:

```sh
capture=$(mktemp -d)
ARTICULATION_CAPTURE="$capture" node tests/skeletal-animation/articulation-render/render.mjs
echo "$capture"
```

Open `webgl2.png` and `webgpu.png`. Columns progress from 0° through 45°,
90° and 135°. Rows show the front (+Z), side (+X) and a grazing view into
the inner crease along the bend bisector, about 7° above the XY plane.
Each 1200 × 780 tile centers on the pivot and may crop the ends. The
inspection draws omit the axes, rigid copy and shadow receiver.

In Chrome 159 on Apple M4 Pro, both sheets showed a continuous silhouette
with no visible seam cracks. The inner bend rounded smoothly at 45°,
narrowed to a notch at 90° and pinched into a sharp fold at 135°. The
grazing view showed a distinct shading boundary across that fold with no
background showing through. The folded surfaces obscure the deepest part
of the crease, so these views cannot rule out self-intersection. At 0°
the side view shows only the end cap. Use the front and grazing rows to
inspect the straight sleeve.
