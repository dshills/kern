# Kern Render

**Proposal · 2027-01-01** · [Implementation plan](PLAN.md)

A Kern application should describe a scene once and run it on the web and
desktop. Kern owns the rendering decisions. The platform adapter owns the
window, device and calls into the graphics API. A scene author should need
no JavaScript, shader source or platform code to get a well-lit, interactive
result.

The first release is an **opt-in, Three.js-free browser renderer** for a
defined subset of [the scene protocol](../web-graphics/PROTOCOL.md).
Sun Pavilion is the acceptance scene. A second, independently authored
scene must use the same library without changes to the renderer. Switching
the default host and retiring Three.js are separate decisions.

## Starting point

| Today | Reuse | Change |
| --- | --- | --- |
| [std/scene](../../std/scene.kern) | Typed scene writer, setup and incremental updates | Preserve the application contract |
| [std/render](../../std/render.kern) | Resolution budgets, exposure gain and highlight curve | Add portable frame decisions around these functions |
| [Direct renderer](../../examples/web-graphics/direct/README.md) | Working WebGPU and WebGL 2 executors, shader pairs and comparison fixtures | Move registry, frame construction, camera, shadow planning and picking out of JavaScript |
| [Kern Render modules](../../examples/web-graphics/render/README.md) | Kern algorithms, Wasm adapters, Three.js shading references | Separate portable data and policy from Three.js objects and TSL |
| [Photographic stage](../../examples/web-graphics/render/photographic.mjs) | Existing visual reference for automatic lighting | Replace the preset's JavaScript decisions with Kern |

The two current renderers cover different feature sets. In particular, the
direct renderer already has optional GGX shading and filtered directional
shadows. It lacks drawn normal maps, HDR environments and general model
assets. Never advertise parity based on the starter box alone.

## R1 · Application contract

- Keep the four v1 exports, IDs, units, frame input, error semantics and
  16 MiB scene output ceiling unchanged. The default web build remains
  wasm32. Preserve existing wasm64 builds on their current paths.
- Select the engine separately from the API and quality. The following proposed
  command would build the pavilion from the repository root.

  ```sh
  npm --prefix examples/web-graphics run scenes -- --project pavilion --engine kern --photographic
  ```

  `--engine three` selects the existing host. `?renderer=auto|webgpu|webgl2`
  selects the device. `?quality=performance|balanced|cinematic` selects the
  pixel budget. Explicit settings win over preset defaults. Capture fixes
  the requested dimensions independently of display density, within the
  documented limits. Report any size reduction.
- A single offline build embeds code, shader variants and local assets.
  No runtime network fetch, application JS or Three.js/TSL import in a
  Kern-engine build. Use a separate bundle entry so dead-code elimination
  is not the only barrier. Report the engine, actual API, profile, dimensions
  and fallback reason through diagnostics.
- Support v1 ops 1–9, 11–14 and 17. These cover groups, indexed geometry,
  instances, transforms, standard materials, lights, camera, removal and
  HDR environment lighting. Preserve UVs and tangents. Model placement
  (10) and normal textures and materials (15–16) are later milestones. Reject unsupported visual
  features with a named diagnostic and affected ID. Preserve the current
  host for other scenes. Never silently switch engines.

## R2 · Ownership and portability

| Layer | Responsibilities |
| --- | --- |
| Application Kern | Geometry, semantic materials, lights, animation, simulation state and response to picks |
| Portable Kern library | Decode and validate records, retain resources, select visible geometry and LOD, plan lights, shadows, exposure, passes, bindings, uploads, picking and quality |
| Browser adapter | DOM, accessibility, event collection, clock, Wasm memory views, device selection, capability queries, GPU handles, command submission, presentation and loss notification |
| Native adapter | Surface and device lifecycle, platform input and the same packet execution contract |
| GPU | Transform, rasterize, shade, filter, resolve and encode output using reviewed shader variants |

Keep pure math and reusable policy in small standard modules. Put the
retained renderer, adapters and shaders in a separately buildable
`render/` package at repository root. Keep dependency direction from
renderer to standard library. No DOM, device handles, JavaScript callbacks
or native SDK dependencies in the portable core. Reuse
[LOD](../../std/lod.kern), [culling](../../std/cull.kern),
[texture filtering](../../std/texture.kern) and [BVH](../../std/bvh.kern)
where they satisfy the contract.

JavaScript may translate an opcode to a GPU call. It must not traverse
scene nodes, choose casters, generate geometry, sort draws, intersect rays,
fit projections or tune a particular location. No per-object Wasm calls.
Keep browser-only accessibility and input handling first class. Zero
JavaScript in the browser is not a requirement.

## R3 · Frame lifecycle

1. Negotiate capabilities and allocate bounded storage for scene and
   renderer. Keep separate Wasm instances initially so existing application
   binaries run unchanged. Copy only the returned scene record range into
   renderer staging. Measure this copy. Do not share raw pointers or grow
   the application's reserved memory.
2. Normalize input to the displayed viewport. Resolve a tap against the
   last presented camera, transforms, clipping and visible instance IDs.
   Supply the result on the next scene step. A drag is not a tap.
3. Step the application once. Validate the entire update against the
   committed registry before replacing any live record. Reject invalid
   lengths, references, cycles, non-finite values and capacity overflow.
   A failed application step or rejected update stops the session. Never
   replay a step that may already have changed application state.
4. Kern composes world transforms, bounds and camera matrices, updates
   dirty resources, chooses visible draws for each view, and emits one
   frame packet. Preserve stable source IDs through batching and LOD.
   Keep camera, reflection and shadow visibility independent.
5. The adapter validates device ranges, resolves handles, executes the
   packet and acknowledges submission. Retain the last presented snapshot
   for picking until its successor is accepted. A rejected device submission
   must not advance residency or silently apply a partial frame.
6. Skip unchanged, paused frames. On resize recompute projection and
   size-dependent targets. On device loss pause simulation, invalidate GPU
   handles, reupload committed CPU data and present the same pose before
   advancing. Reset temporal history on cuts, resize and recovery.

Use right-handed metres, +Y up, camera looking down −Z, column vectors,
parent times local, and linear RGB. Normalize browser pointer coordinates
to +Y up. Convert clip depth once at the backend boundary in Kern's
projection builder. Test both near planes, reflection cameras and
nonuniform normal transforms. Preserve the existing miss and instance
sentinels. For identical hit distances choose the lowest node ID and
then the lowest instance index.

## R4 · Device contract

The scene stream describes the world. The **frame packet** describes how
to draw it. They have different consumers and version independently.
Freeze the byte layout with golden vectors before implementing adapters.

- Inputs include actual backend, pixel dimensions, format and sample
  support, texture and buffer limits, binding alignment, available storage
  and a device generation. Use the common feature subset by default.
- Use little-endian fixed-width words, checked offsets and lengths relative
  to packet start, explicit alignment and zero reserved fields. Header
  carries magic, version, total bytes, generation, frame serial, command
  count and data range. No host pointers, shader text or object names.
- Commands cover create, upload range, begin pass, bind pipeline and
  resources, set viewport, draw indexed/instanced, end pass, resolve,
  present and retire. Order is explicit. The first implementation uses
  fixed pass templates. No general render graph or compute requirement.
- Use typed slot and generation handles. Reject stale generations, reads
  before initialization, overlapping incompatible attachments, unknown
  commands and data overruns before submission. Bound command count,
  staging and resident bytes separately. Report required versus available
  bytes on capacity failure. Keep debug labels in optional side data.
- The adapter consumes borrowed packet bytes synchronously or copies them
  to owned staging before return. Defer reuse of in-flight GPU resources
  until the backend guarantees completion. Dispose is idempotent. A lost
  device invalidates all pending acknowledgements from its generation.
- The CPU registry retains enough data to rebuild. Static meshes upload
  once per generation. Transform or material updates must not reupload
  unchanged vertices, indices or images. Track actual upload bytes.

## R5 · Photographic rendering

The first preset must work without handwritten scene adapters.

- Use the [existing budgets](../../examples/web-graphics/render/quality/README.md)
  and actual device limits. Keep capture and reproducible tests independent
  of timing. Frame-time adaptation is a later opt-in controller with
  hysteresis, bounded scale and a fixed-quality override.
- Start with linear metal/roughness GGX, ambient fill, up to four
  directional lights and one filtered shadow map. Choose the brightest
  eligible directional source deterministically, breaking ties by node ID.
  Derive shadow coverage and bias from scene bounds and texel size. Refit
  on relevant scene or light changes. No sun means no directional shadow
  pass and unity exposure gain. No city coordinates or magic material IDs.
- Use `render.exposure_gain` for the main camera. Apply its gain in linear
  light, then `render.tone_scale` from exposed luminance, then the specified
  display transform and exactly one sRGB encoding. Preserve alpha. Keep
  the existing direct neutral curve as a separate reference mode. Never
  stack two highlight recovery presets accidentally.
- Specify math, transfer functions, light units and binding layouts once
  with independent numeric fixtures. Start with paired WGSL and GLSL ES
  shaders. Keep platform-specific syntax at the edge. Shader generation
  from Kern is a separate proposal after the contract is stable.
- The first release must preserve op 17 radiance above unity and its
  orientation, seam wrapping, replacement and removal rules. Derive diffuse
  irradiance and roughness-filtered reflections once per environment change.
  Leave the background untouched. Publish the sampling and error bounds
  for the common WebGPU and WebGL 2 path.
- Later add normal maps, cascades, contact shading,
  reflections, temporal AA and atmosphere. Water, weathering and vegetation
  depend on explicit surface roles, scale, flow and environment inputs.
  A wall and a pier can share a finish. Color or object ID alone cannot
  establish either role. Freeze an opt-in versioned extension before
  emitting new semantics. Old v1 readers must reject an unknown profile.

## R6 · Qualification and migration

| Fixture | Must demonstrate |
| --- | --- |
| Box | Unchanged application bytes, camera, selection, updates and recovery |
| Sun Pavilion and a second independent scene | Automatic exposure, shadow fit and materials with no per-scene rendering hooks |
| Sculpture | Asset placement, shared model instances and model picks |
| Flange and Wildlife | Accurate edge and instance picks, then deformation and optional PAL1 parity |
| Metropolis and Orbital | Stable simulation checkpoints, lighting, specialist profiles and controls |
| Des Moines | Street, skyline, bridge, reflected river and Capitol at fixed times plus motion and cuts |

Require exact IDs, counts, ordering and protocol bytes for deterministic
fixtures. Define numeric tolerances per operation before implementation.
Use independent CPU references, pixel probes, region comparisons and
human review at native resolution. Save test metadata with compiler,
device, backend, camera, viewport, profile and asset revision. Compare
the same poses at the same resolution. Do not hide missing detail behind
global sharpening or use whole-frame averages to excuse missing geometry.

Measure cold start, bundle composition, CPU planning, bridge copies, upload
bytes, draw counts, GPU completion time where available, peak memory and
steady frame p50/p95 separately. A GPU drain is not GPU-only timing.
No default switch until the qualification matrix and performance gates in
[the plan](PLAN.md) pass. Keep a supported rollback path for each migration.

## R7 · Native scope and exclusions

A native headless test must consume the same input vectors before any
desktop window work. Qualify Metal on macOS and Vulkan on Linux separately.
Native adapters may use narrow platform bindings. Window integration,
shader toolchains and distribution are separate milestones. CUDA may
support offline experiments but is not a rendering dependency.

This proposal does not require a compiler language extension, a general
shader compiler, a physics engine, new asset licensing, or immediate
replacement of every Three.js feature. A browser release is independently
useful while native backends remain experimental.
