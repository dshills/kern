# Linear blend skinning (`std/skin`)

`std/skin` bends a mesh with a skeleton. It turns joint transforms into a
palette, then moves every vertex by a weighted blend of up to four palette
entries. It runs on the CPU, works entirely in caller-supplied slices,
allocates nothing, contains no `unsafe` code and runs in the interpreter,
native programs, freestanding images and WebAssembly.

```kern
module demo
import "std/geometry"
import "std/scene"
import "std/skin"

func bend() -> Result[(), skin.Error] {
    // An upper arm at the origin and a forearm at (1, 0, 0), as bound.
    rest := geometry.Transform.identity()
    inverse_bind := [rest, geometry.Transform.translation(geometry.vec3(-1.0f64, 0.0f64, 0.0f64))]
    // Now the forearm is turned +90 degrees about Z.
    forearm := geometry.Transform {
        x_axis: geometry.vec3(0.0f64, 1.0f64, 0.0f64),
        y_axis: geometry.vec3(-1.0f64, 0.0f64, 0.0f64),
        z_axis: geometry.vec3(0.0f64, 0.0f64, 1.0f64),
        origin: geometry.vec3(1.0f64, 0.0f64, 0.0f64)
    }
    globals := [rest, forearm]
    var palette: [2]geometry.Transform = zero()
    skin.palette_into(globals, inverse_bind, palette)?

    // One point twice: all forearm, then half forearm and half upper arm.
    tip := scene.vertex(scene.xyz(2.0f32, 0.0f32, 0.0f32), scene.xyz(0.0f32, 1.0f32, 0.0f32))
    bind := [tip, tip]
    influences := [
        skin.Influence4 { joints: [1u16, 0u16, 0u16, 0u16], weights: [1.0f32, 0.0f32, 0.0f32, 0.0f32] },
        skin.Influence4 { joints: [0u16, 1u16, 0u16, 0u16], weights: [0.5f32, 0.5f32, 0.0f32, 0.0f32] }
    ]
    var posed: [2]scene.Vertex = zero()
    skin.deform_into(bind, influences, palette, posed)?
    expect(posed[0usize].position == scene.xyz(1.0f32, 1.0f32, 0.0f32))
    expect(posed[1usize].position == scene.xyz(1.5f32, 0.5f32, 0.0f32))
    return Ok(())
}

func main() -> i32 {
    match bend() {
        Ok(u) => return 0i32
        Err(e) => return 1i32
    }
}
```

## Operations

| Function | Result |
| --- | --- |
| `palette_into(globals, inverse_bind, dst)` | `dst[j] = globals[j] * inverse_bind[j]` |
| `deform_into(vertices, influences, palette, dst)` | Posed positions and unit normals |
| `deform_tangents_into(tangents, influences, palette, deformed, dst)` | Posed unit tangents, perpendicular to the normals in `deformed` |
| `validate(influences, joint_count)` | Checks a mesh's influences once, when it loads |
| `prepare(joints, weights, joint_count)` | Cuts one vertex's influences to four and reports the fraction of weight discarded |

`globals` are model-space joint transforms. `inverse_bind` holds the inverse
of each at binding time. Neither needs a particular skeleton module. Keep the
actor's world transform out of both and put it on the scene node.

Each frame, call `palette_into` once per skeleton. Meshes bound to the same
skeleton share the palette. Then call `deform_into` on the original bind
vertices, never on the previous frame's output. If the material has a normal
map, pass the vertices just written to `deform_tangents_into` as `deformed`.
Indices and texture coordinates do not change.

## Input rules

- A skeleton has 1 to 256 joints. Every transform must be rigid: a rotation
  and a translation. Bake scale into the mesh when preparing it.
- Each of the four joint indices must be below the palette's length, even
  where the weight is zero. Fill unused slots with joint 0 and weight 0.
- Weights must be finite, not negative, and add up to 1 within 1e-5. Their
  sum then divides them. A vertex with no weight is an error and is never
  attached to the root.
- Normals and tangents must be unit vectors, with the same tolerance as
  `scene.Writer`. A tangent's `w` must be 1 or -1, and is kept.
- Parallel slices must have equal lengths. A destination can be longer, and
  the rest of it is left alone.

Each call checks everything first, including whether results fit in `f32`.
After an `Err` the destination is as it was, so the last good pose stays
drawable.

`prepare` adds up repeated joints and keeps the heaviest four, lower joint
first on a tie. Its input weights can have any positive total. It is for
asset preparation, and compares every pair of entries.

## Where directions cancel

Opposite rotations can blend a normal or tangent to nearly nothing. Below a
length of 1e-6 the direction follows the joint with the most weight, or the
lowest joint on a tie. A tangent that ends up along its normal is replaced by
the coordinate axis furthest from the normal, X before Y before Z, laid into
the surface.

## Limits

Blending matrices loses volume. At a 180° twist, a ring weighted half and
half collapses onto the bone. Spread a twist over several joints to hide it.
Bounds and pick data are not updated here. Use `bvh` or `meshlet` refitting
on the posed vertices.

[`tests/skeletal-animation/skin`](../tests/skeletal-animation/skin/skin_test.go)
checks hand-calculated poses, and compares native and wasm32 results from
both compilers with a separate reference. Run it with

```sh
go test ./tests/skeletal-animation/skin
```

Set `KERN_FRONT` to a Kern-built compiler to include it. Without one, those
subtests are skipped unless `dist/bootstrap/kern-self` exists.
