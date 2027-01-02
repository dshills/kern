# Kern Render

Kern Render is an experimental wasm32 engine for existing KSCN v1 scenes.
Try it from the repository root with the graphics dependencies installed.

```sh
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run scenes -- --project pavilion --engine kern --photographic --out ../../dist/kr-pavilion
```

Open `dist/kr-pavilion/scene.html` directly. Tap the metal ribbon to change
its finish, tap the screen to move its slats, drag to orbit and scroll to
zoom. Pause freezes the scene clock. You can still select, orbit and reset.
The header shows the effective API and drawing buffer size. Hover over it
for the reason if automatic WebGPU selection fell back to WebGL 2.

## Use your own scene

Start with the [box](../examples/web-graphics/box/main.kern) and its
`kern.mod`. Set `--project` to the directory containing your manifest.
The four exports, scene writer, IDs and pick handling are unchanged.
Omit `--photographic` for diffuse lighting. A scene that supplies an HDR
environment requires the photographic preset. Use `--engine three` to
return to the default host. The page never switches engines on its own.

| Feature | Scope |
| --- | --- |
| Device | `?renderer=auto`, `webgpu` or `webgl2`. Forced modes fail visibly. |
| Resolution | `?quality=balanced`, `cinematic` or `performance`. Use `?capture` for fixed density. |
| Geometry | Indexed triangles, groups, transforms, instance batches and updates, removal, UV and tangent storage |
| Lights | Ambient and up to four directional sources. The photo preset adds GGX, a single filtered 2048² sun map, exposure and optional HDR sky. |
| Limits | 4096 IDs including removals, 16 MiB scene update, 32 MiB retained arena. Use static skies up to 256 × 128. |
| Future work | External models, normal maps, PAL1, MET1, ORB1, wasm64 on this path, native GPU devices and city-specific passes |

## What runs where

The application emits updates in its own Wasm memory. The [Kern core](core/)
validates and retains them, computes world and normal matrices, orbits the
camera, tests ray hits, chooses a light and fits a shadow map. It submits
all live meshes in creation order. There is no frustum or occlusion pass yet.
An unchanged scene reuses the draw list. The arena, scratch and output
buffer form one session and must stay paired until disposal.

The [browser stage](stage.mjs) collects events and drives the clock.
[Session](session.mjs) copies the returned range, and [the adapter](packet.mjs)
checks the packet and owns upload snapshots. The [direct backends](../examples/web-graphics/direct/)
still use JavaScript to manage GPU objects, filter each new environment
and supply WGSL and GLSL ES shaders. The build writes a module manifest
beside each page and rejects Three.js and application-specific imports.
Filtering a new sky costs startup time. Avoid animating it every frame.

See the [qualification log](../docs/reports/kern-render.md), [packet contract](../specs/kern-render/PACKET.md)
and [remaining work](../specs/kern-render/PLAN.md).
