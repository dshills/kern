# Light a scene with a procedural HDR studio sky

`Writer.environment` in [`std/scene`](../../std/scene.kern) sends a small
panorama of linear RGB radiance. It supplies indirect light and reflections
and leaves the background unchanged. This guide paints one in Kern, with a
dim gradient and two softboxes.

The [web graphics host](README.md) supports [environment lighting](../../specs/web-graphics/PROTOCOL.md#environment-lighting)
on WebGPU and WebGL 2. Older hosts that lack op 17 reject the frame.

## Copy the helper

`studio_sky` fills a buffer you own. It allocates nothing.

```kern
module starter
import "std/animation"
import "std/linalg"
import "std/scene"

// Full radiance within `inner` radians of `toward`, fading to none at `outer`.
// Keep `toward` unit length and 0 <= inner < outer <= pi.
struct Softbox { toward: scene.Vec3; radiance: scene.Vec3; cos_inner: f64; cos_outer: f64 }

func softbox(toward: scene.Vec3, radiance: scene.Vec3, inner: f64, outer: f64) -> Softbox {
    a := linalg.sin_cos(inner)
    b := linalg.sin_cos(outer)
    return Softbox { toward: toward, radiance: radiance, cos_inner: a.cos, cos_outer: b.cos }
}

func add_scaled(base: scene.Vec3, v: scene.Vec3, k: f32) -> scene.Vec3 {
    return scene.xyz(base.x + v.x * k, base.y + v.y * k, base.z + v.z * k)
}

// Fill a 2*height by height map, +Y row first. Blend from `down` at -Y to
// `up` at +Y, then add each softbox.
func studio_sky(pixels: edit[]scene.Vec3, height: usize, down: scene.Vec3, up: scene.Vec3, lights: view[]Softbox) {
    pi := 3.141592653589793f64
    width := 2usize * height
    for i in 0usize..len(pixels) {
        u := (f64(i % width) + 0.5f64) / f64(width)
        v := (f64(i / width) + 0.5f64) / f64(height)
        a := linalg.sin_cos(2.0f64 * pi * (u - 0.5f64))
        b := linalg.sin_cos(pi * (0.5f64 - v))
        toward := scene.xyz(f32(b.cos * a.cos), f32(b.sin), f32(b.cos * a.sin))
        t := f32(0.5f64 + 0.5f64 * b.sin)
        var c: scene.Vec3 = add_scaled(add_scaled(scene.uniform(0.0f32), down, 1.0f32 - t), up, t)
        for light in lights {
            k := animation.smoothstep_range(light.cos_outer, light.cos_inner, scene.dot64(toward, light.toward))
            c = add_scaled(c, light.radiance, f32(k))
        }
        pixels[i] = c
    }
}
```

Append this scene to complete `main.kern`, and use the [box starter's
`kern.mod`](box/kern.mod). Picking the metal box swaps the key light between
neutral and warm.

```kern
// The host zeroes this state once and keeps it between steps.
struct App { warm: bool; pixels: [2048]scene.Vec3 }

func send_sky(s: edit[scene.Writer], app: edit[App]) -> Result[(), scene.Error] {
    tint := scene.uniform(1.2f32)
    if app.warm { tint = scene.rgb(1.8f32, 0.75f32, 0.2f32) }
    key := softbox(scene.xyz(-0.64f32, -0.6f32, 0.48f32), tint, 0.2f64, 0.4f64)
    rim := softbox(scene.xyz(-0.48f32, 0.6f32, -0.64f32), scene.rgb(1.0f32, 2.0f32, 4.0f32), 0.15f64, 0.35f64)
    lights := [key, rim]
    down := scene.uniform(0.03f32)
    up := scene.rgb(0.3f32, 0.35f32, 0.4f32)
    studio_sky(app.pixels[0usize:2048usize], 32usize, down, up, lights[0usize:2usize])
    return s.environment(scene.node(4u32), 64u32, 32u32, app.pixels[0usize:2048usize])
}

func draw(s: edit[scene.Writer], frame: view[scene.Frame], app: edit[App]) -> Result[(), scene.Error] {
    box := scene.node(3u32)
    if frame.setup {
        s.box(scene.geometry(1u32), 1.0f32, 1.0f32, 1.0f32)?
        s.standard(scene.material(2u32), scene.uniform(0.8f32), 0.25f32, 1.0f32)?
        s.mesh(box, scene.root(), scene.geometry(1u32), scene.material(2u32))?
        s.orbit_camera(scene.node(5u32), scene.xyz(2.0f32, 2.0f32, 4.0f32))?
        return send_sky(s, app)
    }
    if frame.picked(box) {
        app.warm = !app.warm
        return send_sky(s, app)
    }
    return Ok(())
}

extern "C" func scene_version() -> u32 { return 1u32 }
extern "C" func scene_state_bytes() -> u32 { return u32(size_of[App]()) }
// The environment record takes 24,604 bytes. Leave room for the others.
extern "C" func scene_output_bytes() -> u32 { return 28672u32 }
extern "C" func scene_step(state: RawPtr[u8], input: RawPtr[u8], output: RawPtr[u8], capacity: u32) -> i32 {
    return scene.step(state, input, output, capacity, draw)
}
```

## Place lights by direction

Each texel holds the light arriving from one world direction. Row 0 is
nearest +Y, and columns go around the horizon:

| Direction | −X | −Z | +X | +Z | −X again |
|---|---|---|---|---|---|
| `u`, left to right | 0 | 0.25 | 0.5 | 0.75 | 1 |

- **Point toward the light.** `directional` takes the direction the light
  *travels*, so negate it. The key at (−0.64, −0.6, 0.48) matches a directional
  light travelling along (0.64, 0.6, −0.48). The key sits below the horizon
  so the front face reflects it toward the elevated camera.
- **Think from the subject.** With the camera on the +Z side, a softbox toward
  +Z lights the faces you see and one toward −Z lights the far side.
- **Compare directions, not columns.** The dot product in `studio_sky` crosses
  the −X seam cleanly and keeps a softbox round near the poles.

## Choose radiance

Values are linear, so doubling one doubles the light. They are not sRGB bytes
or hex colors, and nothing limits them to 1. The writer accepts finite
components from 0 through 65504 and returns `Invalid` for anything else. It
never clamps.

Brightness and size work together. Under a uniform sky of radiance 1, an
ideal white matte surface reflects radiance 1. A small softbox facing that
surface contributes roughly

```text
radiance × solid angle / π
solid angle = 2π × (1 − (cos(inner) + cos(outer)) / 2)
```

The neutral key covers 0.31 steradians, so its radiance of 1.2 adds about
0.12. To make a softbox smaller without dimming the matte surfaces, raise its
radiance as the solid angle falls. Its reflection gets tighter and brighter.
Overlapping softboxes add. Start with the gradient low, since it fills every
shadowed side.

## Pick a size

Width must be exactly twice the height, and height must be 1 through 128.
Pass exactly `width × height` texels. The record takes
`28 + 12 × width × height` bytes.

| Map | Texels | Record bytes | Degrees per texel at the equator |
|---|---:|---:|---:|
| 32 × 16 | 512 | 6,172 | 11.3 |
| 64 × 32 | 2,048 | 24,604 | 5.6 |
| 128 × 64 | 8,192 | 98,332 | 2.8 |
| 256 × 128 | 32,768 | 393,244 | 1.4 |

64 × 32 is a good start for broad softboxes. Make the fade from `inner` to
`outer` at least two texels wide. The key's 0.2 radian fade spans 11.5
degrees, about two texels here. Use a larger map for a sharper edge, or a
directional light for a tiny bright source.

To change size, update all four places together: the `App` array, the slices,
the dimensions passed to `studio_sky` and `environment`, and
`scene_output_bytes`. The box starter's 1,024 output bytes are too few for
any map here. A frame that does not fit fails with `Capacity` and ends the session.
Keep the texels in `App`, not in a local variable, so the buffer stays off the
stack.

## Update the sky

- **Send it on setup, then only on change.** An unchanged environment stays
  live. Every update sends the whole map, so respond to events where you can
  and do not resend an identical sky each frame.
- **Replace with the same ID and dimensions.** The pick above does this.
- **Resize with a fresh ID.** Only one environment can be live. Call
  `s.remove(old)?` first, then define the new size under an ID the session has
  never used.
- **Turn it off with `s.remove(id)?`.** That ID cannot return either. To
  dim the studio without changing IDs, send darker values under the same ID.

Each update makes Three.js filter the map again for reflections at different
roughness levels. The [Spline Flight benchmark](../../bench/scene/environment/README.md)
measures this separately from camera motion. For a continuous fade, profile
the GPU cost before sending a new map every frame.

The writer checks a map's dimensions, length and values. It does not track
live IDs, so reusing one wrongly fails in the host and not in your Kern code.
