# Interactive 3D scenes in Kern for the web

**Proposed v0.1 · 2026-12-30** · [Implementation plan](PLAN.md) · [Scene protocol](PROTOCOL.md)

## Decision

Let a Kern program build a scene, respond to a picked object and animate
thousands of instances. Use **Three.js** as the first browser implementation.
Its [WebGPURenderer](https://threejs.org/docs/pages/WebGPURenderer.html)
can select WebGPU or WebGL 2. Both backends must pass the same scene tests.
Ship **wasm32 by default** for browser examples, including Safari. Offer
wasm64 as an explicit build for engines that pass the Memory64 checks.

Two choices are independent. The Wasm target determines how Kern represents
addresses. The renderer determines how the browser draws the scene.
A Safari session running wasm32 on WebGPU is a primary configuration.

The first useful deliverable is a Kern geometry module that works inside an
existing Three.js application. The second is a scene library that lets a Kern
author use a stock browser host without writing JavaScript for each scene.
Keep the geometry adapter independently usable.

## Scope and evidence

The [existing experiment](../../tools/kern-wasm/webgl/README.md) draws a
12,288-vertex knot with 24,576 triangles in Chrome and Firefox. Its custom
WebGL 2 host owns the camera, shaders, indices and input. The experimental
wasm64 module failed to compile in the tested WebKit engines. A separate
local macOS 27.2.1 WKWebView probe accepted two 12-byte vertex attributes
at offsets 0 and 12, produced a red pixel through WebGPU and rejected a
minimal Memory64 binary. Neither test qualifies Safari itself.

[WebKit shipped WebGPU in Safari 26](https://webkit.org/blog/17333/webkit-features-in-safari-26-0/).
Applications must still handle unavailable devices, context restrictions and
[secure context requirements](https://developer.mozilla.org/en-US/docs/Web/API/GPU).
The release gate uses actual Safari on macOS and iOS.

V1 covers indexed geometry, a scene hierarchy, physically based opaque
materials, directional and ambient lights, a perspective camera, orbit
controls, animation, instancing, picking and local textured models. It
guarantees this subset on both renderers. General GPU compute, custom
shaders, WebGL 1, direct browser imports, an editor, physics, skeletal
animation and a complete translation of Three.js are outside v1.

## 1. Developer experience

### R1. Build and run

The following are proposed commands from the repository root. The ordinary
Go-based Kern CLI builds libraries. The example package supplies the pinned
browser dependencies, static host, bundler and development server.

```sh
kern check --target=wasm32 examples/web-graphics/knot
kern build --target=wasm32 --opt=release -o knot.wasm examples/web-graphics/knot
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run dev -- --module "$PWD/knot.wasm"
```

The dev command serves only the selected module, bundled host and declared
assets on loopback. Print the URL. Display the actual renderer on the page.
Provide a static bundle command for HTTPS deployment with local dependencies
and an offline, self-contained procedural example. No remote scripts or
runtime package downloads. Document setup for a fresh project, an installed
compiler and an existing Three.js app. Building or checking Kern requires
no JavaScript tools. Preserve the existing native default of `kern build`.

Ship a starter with an entry adapter in Kern source, a sample user module,
explicit capability declarations and an asset manifest. No hand-written
JavaScript is required to change the scene, geometry, behavior or assets.
No new grammar, GPU target triple, per-method browser bindings or general
foreign import permission.

### R2. Programming model

Provide a small `std/scene` library with typed resource and node IDs,
value types for vectors, quaternions and transforms, a bounded scene writer,
indexed geometry helpers and typed input. Keep raw pointers and wire encoding
inside the adapter and library. Expose capacity failures as ordinary errors.
Use caller-provided storage so the library works without a system allocator.
A representative authoring sketch follows. The method spellings are
illustrative. [PROTOCOL.md](PROTOCOL.md) fixes the interoperable contract.

```kern
module sculpture
import "std/scene"

// Called once by the starter. IDs are chosen by the application.
func setup(s: edit[scene.Writer]) -> Result[(), scene.Error] {
    shape := scene.geometry(1u32)
    finish := scene.material(2u32)
    s.box(shape, 1.0f32, 1.0f32, 1.0f32)?
    s.standard(finish, scene.rgb(0.04f32, 0.6f32, 0.4f32), 0.3f32, 0.1f32)?
    s.mesh(scene.node(3u32), scene.root(), shape, finish)?
    s.ambient(scene.node(4u32), scene.white(), 1.0f32)?
    s.orbit_camera(scene.node(5u32), scene.xyz(2.0f32, 2.0f32, 4.0f32))?
    return Ok(())
}

// A pick updates the shared finish. The vertex buffer stays resident.
func update(s: edit[scene.Writer], frame: view[scene.Frame]) -> Result[(), scene.Error] {
    if frame.picked(scene.node(3u32)) {
        s.standard(scene.material(2u32), scene.rgb(1.0f32, 0.4f32, 0.1f32), 0.3f32, 0.1f32)?
    }
    return Ok(())
}
```

After setup the host calls one synchronous update per animation tick. Kern
can read time, viewport and picks, update its own state, and submit only
changed objects. For example a pick on node 3 can change material 2 without
rebuilding geometry 1. A failed update is never replayed automatically.
Ship tested setup and update examples using the actual final API.

The browser owns DOM events, timing, asset decoding, renderer objects and
presentation. Kern owns application state, procedural geometry, object IDs,
hierarchy and animation decisions. Orbit controls own the active camera
pose between explicit Kern camera changes. The host passes its current pose
back on the next tick. The application never handles a JS object or GPU
pointer. One host instance owns one scene and one renderer.

### R3. Existing Three.js applications

Export a documented browser adapter accepting an application-provided
Three.js module, a checked Wasm instance wrapper and an existing
`BufferGeometry`. Support the [original knot exports](../../tools/kern-wasm/webgl/knot.kern)
without the scene protocol. A successful update fills position and normal
attributes and installs or reuses triangle indices. Return counts and bounds.
The caller retains ownership of its geometry, scene, controls, renderer and
animation loop. Dispose only resources the adapter owns. Do not bundle a
second copy of Three.js into an existing application.

For the knot, keep the original 384 × 32 topology and parameter validation.
Build the closed index grid once. On shape changes copy the new vertex
range, mark the attribute dirty and recompute bounds. On a camera-only
frame invoke neither the mesh generator nor a geometry upload. Rejected
parameters preserve the last usable geometry. Also exercise an ordinary
Three.js `WebGLRenderer` with this adapter.

## 2. WebAssembly library targets

### R4. Relationship to the wasm64 proposal

Adopt [wasm64 v0.1 R1–R12](../wasm64/SPEC.md) for both library widths,
with the explicit extensions below. This is a proposed amendment to its
wasm32 exclusion and target allowlist. Its native defaults, library roots,
budget and capability checks, pre-optimization reachability, stack checks,
trap behavior, diagnostics, output publication and toolchain gates remain
in force. Neither proposal implies that the production CLI ships today.

Accept `wasm32` and `wasm32-unknown-unknown` as equivalent. Canonicalize
to the latter before conflict checks, reporting, caching and budget
selection. Apply the same command and environment rules as wasm64, including
`--env=wasm`. Reject other Wasm triples, WASI, unsupported flags and
executable actions as in the base proposal. The browser starter selects
wasm32 explicitly. No user-agent sniffing, hidden recompilation or silent
change of target on failure.

### R5. Width is a language property

Follow [language §4.1](../initial/AI_Native_Systems_Language_SPEC.md)
and the [Wasm ABI](https://github.com/WebAssembly/tool-conventions/blob/main/BasicCABI.md).
The target must be known before resolving constants or implicitly loading
the prelude. A single immutable target description governs type checking,
layout, specialization, lowering, proofs, cost reports, code generation and
all target-dependent cached results. No process-global mutable width.

| Observable property | wasm32 | wasm64 |
|---|---:|---:|
| Pointer, usize, isize size and alignment | 4 | 8 |
| Sequence access or slice size / alignment | 8 / 4 | 16 / 8 |
| Ordinary function value / closure size | 4 / 8 | 8 / 16 |
| i64, u64, f64 size and alignment | 8 | 8 |
| Slot containing RawPtr[u8] then u32, size / tag offset | 8 / 4 | 16 / 8 |
| Six f32 vertex, size / alignment | 24 / 4 | 24 / 4 |

Use target width for literal ranges, signed minima, conversions, wrapping,
checked arithmetic, shifts, size and alignment intrinsics, array lengths,
address arithmetic, indexing, closure environments and all nested layouts.
Keep explicit fixed-width types and generation handles unchanged. Preserve
packed storage rules. Avoid host integer overflow when aligning, multiplying
or adding layout sizes. Reject lengths or layouts beyond the target's
representable range before emission, including those arising only after
generic substitution. The existing compiler size ceiling also applies.
A representable layout alone does not guarantee memory is available.

Out-of-range literals use `TYPE_MISMATCH`. For a target-unrepresentable
aggregate use `WASM_ABI` at its type use, naming size or length, type and
target. Preserve earlier language errors. The ordinary prelude must check
on both widths, including unreferenced definitions. An invalid user literal
must never be truncated to make the prelude compile.

### R6. Binary and JavaScript boundary

| Property | wasm32 | wasm64 |
|---|---|---|
| Defined, exported unshared memory | memory32 | Memory64 |
| Single `kern.abi` custom section payload | `02` hex | `01` hex as proposed |
| RawPtr, usize | i32 / unsigned Number | i64 / unsigned BigInt |
| isize | i32 / signed Number | i64 / signed BigInt |
| `env.kern_trap` parameters | i32, i64, i64, i32 | i32, i64, i64, i64 |
| Host growth by one page | `memory.grow(1)` | `memory.grow(1n)` |

Reserve the distinct wasm32 ABI byte so a wasm64-only loader rejects it.
Check both the byte and actual memory type. Both widths preserve i32/u32,
i64/u64 and floating-point mappings from the base proposal. Span offsets
stay i64. Only the file pointer changes width in the optional trap import.
Require BigInt integration even for wasm32 where i64 crosses the interface.
No Memory64 feature may be required by the wasm32 module. Verify linked
imports, exports, signatures, feature set, memory flags and ABI marker before
publication. Load the exact selected artifact and validate its interface
before invocation. Compiling a real module is essential. Constructing an
i64 memory object alone gave a false positive in the WebKit probe.

Check host input type, signedness, integrality, range and exact conversion
before crossing the boundary. Decode unsigned results with `>>> 0` or
`BigInt.asUintN(64, value)` only after the call. Compute ranges with wide
checked arithmetic, allowing an exclusive end equal to the memory length.
Never turn a one-past address into a wrapped pointer. Check alignment,
bounds and exact representability as host indices before constructing views.
Reserve new 65,536-byte pages between calls, recreate views after growth
and never borrow a range across a call that can invalidate it. Growth
failure must prevent invocation. Keep all stack checks from wasm64 R8,
including checks for wrapping subtraction, on both targets.

## 3. Browser behavior

### R7. Renderer selection

Expose `auto` (default), `webgpu` and `webgl2`. With the pinned Three.js
release, await initialization and inspect the actual backend before drawing.
Report it alongside the Wasm target. A renderer class name is insufficient.

- Auto prefers WebGPU. Accept Three.js's built-in WebGL 2 selection.
  If GPU initialization fails before presentation, allow one explicit
  WebGL 2 attempt on a fresh canvas if that backend has yet to be tried.
- Force WebGL 2 with `forceWebGL`. In forced WebGPU mode reject a fallback.
  Neither forced mode may silently substitute the other.
- Distinguish capability failure from invalid Wasm, malformed scene data,
  shader errors and application traps. Only renderer availability failures
  may trigger startup fallback. Report both attempts if neither works.
  Never fall back to a different CPU target.

For developer builds show which backend ran, the selected target and
any fallback reason. Pin core, renderer and addons to the same version.
Use built-in materials supported by both backends. Let Three.js choose projection and
depth conventions. The scene format contains no GL enums, shader source,
device handles or renderer-specific clip matrices.

### R8. Scene and resource rules

[Protocol v1](PROTOCOL.md) defines the scene commands, frame input, limits,
ownership and validation rules. Maintain a retained scene. A geometry or
material may be shared by multiple meshes. Preserve local transforms and
world-space picking under nested groups. Recompute bounds after geometry
or instance edits. Use a single [InstancedMesh](https://threejs.org/docs/pages/InstancedMesh.html)
per compatible batch. Mark its matrix data dirty once per changed batch.
No per-vertex, per-instance or per-node Wasm callbacks.

The starter reads `assets.json` beside `kern.mod` during packaging. A procedural
scene may omit it. Each entry has a unique positive u32 ID and a relative
path inside the project. Reject absolute paths, URLs and paths resolving
outside the project. This manifest declares one model.

```json
{"models":[{"id":1,"path":"assets/base.glb"}]}
```

Load a declared, locally packaged glTF 2.0 binary model through
[GLTFLoader](https://threejs.org/docs/pages/GLTFLoader.html). V1 accepts
static triangle meshes, opaque metallic-roughness materials, embedded
PNG/JPEG textures and embedded buffers. Require the default scene. Reject
external references, required extensions, compressed data, skins, animation,
morph targets and unsupported primitives at packaging. Ship a small original
fixture. Preload before setup. Clone the node tree per model placement and
share immutable geometry and textures. Map child picks to the placement ID.
Track and dispose shared asset resources once, including decoded bitmaps.
A missing or failed asset reports its manifest ID before any partial scene.

### R9. Timing, failure and recovery

Use one animation loop, a monotonic clock, CSS coordinates for pointer
mapping and actual drawing-buffer dimensions for projection. Fit resize
and pixel ratio changes to device limits. Suspend at zero size and in
hidden documents. Reset the delta on resume. Avoid geometry work on
idle frames. Orbit, zoom and picking must work with mouse and touch.

On WebGL context loss or WebGPU device loss, suspend rendering and ticks,
invalidate pending callbacks and preserve the last validated CPU scene.
Recreate backend resources, camera, controls, transforms and assets from
host-owned data. Respect forced mode. In auto mode allow one WebGL 2
recovery if WebGPU recovery fails. Bound recovery to one reinitialization
per attempted backend per loss and surface failure. Do not rerun setup,
advance simulation during loss, or create duplicate loops. Teardown must
be idempotent even during asynchronous initialization.

Any exceptional Wasm call permanently retires that instance, including
a trap handler that returns or an engine exception. Discard incomplete
output. Never let graphics recovery revive it. A restart creates a fresh
instance and fresh scene. Keep the original diagnostic. Browser failures
use stage codes `MODULE`, `MEMORY`, `ASSET`, `RENDERER`, `FRAME`, `TRAP`
or `DEVICE_LOST`, plus the actual target, backend if known, and relevant
object, offset or source span. Expose errors to the host and visibly in
the examples. Keep these separate from compiler diagnostics.

## 4. Acceptance

### R10. Release evidence

| ID | Required result |
|---|---|
| A1 | Base wasm64 A1–A8, plus equivalent wasm32 coverage in debug and release. Native and freestanding regressions pass. Width switches in one process match clean builds. |
| A2 | Actual bytes, layout reports and intrinsics match R5, including Slot, nested unions, packed arrays, slices and closures. Test boundary values, oversized types, stack and arithmetic traps, unsigned offsets and checked host growth. |
| A3 | Original knot passes its numerical and guard-byte tests at both widths. Reuse its geometry in an existing Three.js scene and in the stock host. No upload on camera-only frames. |
| A4 | A Kern-only example places a procedural mesh, a textured model and 1,024 instances under transformed parents. Orbit, pick, change one material, animate, remove and recreate with fresh IDs. No app-specific JS. |
| A5 | WebGPU and forced WebGL 2 produce the expected projected landmarks, occlusion, picked IDs and visible material changes. Verify actual backend and automatic fallback. No required feature depends on compute or custom shaders. |
| A6 | Reject malformed buffers without partial mutation. Exercise lost devices, startup failure, stale picks, traps, resize, resource disposal and repeated mount/unmount. |
| A7 | Run released wasm32 bytes on real macOS Safari and physical iOS Safari, Chrome and Firefox. Verify WebGL 2 on all, auto on all, forced WebGPU on supported devices including both Safari platforms. Record versions and exceptions. |
| A8 | Publish reproduction commands, selected backends, artifact hashes, tool versions, test counts, measured frame timings and transfer sizes. Missing evidence stays unqualified. |

The [plan](PLAN.md) fixes the fixtures and release gates. A working
prototype, a software-only GPU run or a WebKit automation build alone cannot
satisfy the Safari release gate.
