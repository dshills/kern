# PAL1 in direct WebGL 2

This isolated backend test exercises rendering only. The synchronous
draw call updates live resources and presents immediately. It cannot
serve as preflight for a transactional PAL1 session.

The renderer expects validated draws with immutable geometry, skin and
palette records. Replace poses through the registry so each write has a new
revision. Both passes fetch three RGBA32F texels per active joint from a
3 × J texture on unit 4. J is 1–256. Attributes 7 and 8 hold four unsigned
short indices and four float weights. The first active joint supplies the
normal when the blended direction cancels. Actor placement follows skinning
once. Geometry buffers are shared by ID, influence buffers by skin record,
and palette storage by ID and joint count. Rewriting even identical rows
uploads once and invalidates affected shadows. Moving a parent reuses the
texture. Unused resources are swept after drawing.

This path handles individual skinned leaves alongside ordinary meshes and
instances. It does not add mapped materials, tangent shading, HDR environments,
backend selection or automatic CPU fallback. A renderer failure is terminal.

## Chrome regression

With Google Chrome installed and dependencies installed via `npm ci` in
`examples/web-graphics`, run from the repository root:

```sh
node --test tests/skeletal-animation/palette-webgl-render/render.test.mjs
```

The test uses Playwright request interception for local modules. It reads
color at the golden A/B rays, then masks triangle color on a second draw to
inspect the receiver at the same XY coordinates at z = −3. It checks the
moving hard shadow, Lambertian tilt, a derived unequal-transform blend,
revision and ancestor invalidation, and shared uploads. PBR with openness
gets a draw and GL error check only. This is a Chrome regression, not a
cross-browser qualification or performance benchmark.
