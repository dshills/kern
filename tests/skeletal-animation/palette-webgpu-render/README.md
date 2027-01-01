# PAL1 direct WebGPU rendering

Run from the repository root with Chrome, hardware WebGPU and the
[web graphics](../../../examples/web-graphics/package.json) dependencies installed.

```sh
node --test tests/skeletal-animation/palette-webgpu-render/render.mjs
```

The test serves local modules through Playwright route interception. It builds
a standalone frame from the PAL1 lit vectors with an orthographic camera, a red
actor, a white receiver and an angled sun. Fixed light bounds make stale maps
observable. Canvas pixels check placement, blended Lambert normals, occlusion
and the shadow left on the receiver. It also exercises unshadowed color,
mixed hard/soft maps, PBR with openness and neutral tone mapping, equal-byte
revisions, and a second registry for shared parts and teardown. Instrumented
queue writes count payload bytes excluding uniforms. They do not measure bus
traffic or peak driver memory.

## Calling the backend

Import `createRenderer` from
[direct/webgpu.mjs](../../../examples/web-graphics/direct/webgpu.mjs) and call
`await createRenderer(canvas, {profile:'PAL1'})`. The default rejects skinned
draws. The standalone pixel test uses synchronous `draw(frame)` and `dispose()`.
The caller must supply a complete, validated frame from one registry snapshot.

* Resolve every op 20 against the candidate registry using
  [paletteDraws](../../../examples/web-graphics/direct/palette-preflight.mjs).
  Keep its node, geometry, skin, palette, world and worldNormal. Add
  `instances:1`, albedo, roughness and metalness. Reject unsupported material
  maps, model assets and HDR environments. Leave ordinary draws unchanged.
* Fit shadows to posed world boxes and ordinary geometry. Run
  `checkPaletteViews(leaves, viewProjection, shadow)` on the final camera and
  light projections before commit. The test uses a known enclosing volume.
  Never mutate records, arrays or revision tokens after publication.
* Qualify the selected device and reachable variants before playback. Budget
  four bind groups for shadowed color, three for depth, two for plain color,
  one vertex-visible read-only storage binding of 48 bytes per joint
  (1–256 joints), three vertex buffers and attribute locations through 6.
  Check maxStorageBufferBindingSize and maxBufferSize, including 8V bytes
  of uint16x4 indices and 16V bytes of float32x4 weights per skin, plus the
  existing bind geometry (6, 8 or 12 floats per vertex), indices, uniforms,
  attachments, shadow maps and in-flight resources. No instance stream or
  tangent-space shading is used for PAL1 leaves.
* A new revision gets a separate storage buffer and bind group shared across
  passes and parts. The renderer sweeps absent resources on the next draw.
  A 64-joint change writes 3,072 palette bytes once. Geometry stays shared by
  ID, influences by skin identity. A renderer failure is terminal.

For playback use [palettePlayer](../../../examples/web-graphics/direct/palette-player.mjs)
with a qualified renderer. It calls `await renderer.prepare(frame)` before
CPU publication. Only one ticket may be outstanding. Discard it on failed
commit, otherwise call `await ticket.submit()`. The queue fence confirms GPU
completion. The browser compositor controls when the result becomes visible.

The [transaction test](../webgpu-transaction/transaction.test.mjs) destroys
the WebGPU device during submission and rebuilds the committed pose on a
fresh device. It checks posed picks on both sides of the loss.
