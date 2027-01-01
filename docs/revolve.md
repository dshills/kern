# Surfaces of revolution (`std/revolve`)

`std/revolve` turns a 2D profile once around the y axis, as a potter's wheel
or a lathe does: bowls, vases, domes, shafts, washers and pulleys. Profiles
are [`linalg.Vec2`](linalg.md) points, where `x` is the distance from the
axis and `y` the height. The result has the vertex, texture coordinate and
index types that [`std/scene`](../std/scene.kern) writes. The module
allocates nothing and works in the interpreter, native builds, freestanding
images and WebAssembly.

To move a profile along another path, use [`std/sweep`](sweep.md).

```kern
module demo
import "std/linalg"
import "std/revolve"
import "std/scene"

func main() -> i32 {
    // from the middle of the foot, up the outside, and down the inside
    bowl := [
        linalg.vec2(0.0f64, 0.0f64), linalg.vec2(0.5f64, 0.0f64), linalg.vec2(1.0f64, 0.4f64), linalg.vec2(1.2f64, 1.0f64),
        linalg.vec2(1.1f64, 1.0f64), linalg.vec2(0.9f64, 0.45f64), linalg.vec2(0.45f64, 0.1f64), linalg.vec2(0.0f64, 0.1f64)
    ]
    surface := revolve.Surface { segments: 48usize, ring: false, crease: 0.9f64, tile: linalg.vec2(0.5f64, 0.5f64) }
    // room for any 8 corners: size_bound(8, false, 48)
    var vertices: [686]scene.Vertex = zero()
    var uvs: [686]scene.Vec2 = zero()
    var indices: [2016]u32 = zero()
    match revolve.revolve_into(bowl, surface, vertices, uvs, indices) {
        Ok(made) => {
            print_u64(u64(made.vertices))
            print_str(" vertices, ")
            print_u64(u64(made.indices / 3usize))
            print_str(" triangles\n")
        }
        Err(e) => return 1i32
    }
    return 0i32
}
```

```text
684 vertices, 576 triangles
```

Pass the used parts to the scene writer:

```kern
module demo
import "std/revolve"
import "std/scene"

func send(w: edit[scene.Writer], id: scene.Geometry, made: revolve.Size, vertices: view[]scene.Vertex, uvs: view[]scene.Vec2, indices: view[]u32) -> Result[(), scene.Error] {
    return w.indexed_uv(id, vertices[0usize:made.vertices], indices[0usize:made.indices], uvs[0usize:made.vertices])
}
```

## Profiles

A profile is an open strip or a ring.

- **A strip** is visible from one side: the right, walking from its first
  point to its last. Going up it faces away from the axis, and going down
  towards it. So draw a vessel up its outside and down its inside. A strip
  with both ends on the axis makes a closed mesh.
- **A ring** is the cross-section of a solid part. It may have either
  winding, and its outside is the outside of the mesh. Do not repeat the first
  corner at the end. A washer is a rectangle beside the axis. A solid shaft
  may have an edge along the axis, which makes no triangles.

A ring that crosses itself is not detected, unless its areas cancel out: then
it has `NoArea`. Parts of its mesh face inwards.

Here is a stepped shaft with a bore at one end, from its section:

```kern
module demo
import "std/linalg"
import "std/revolve"
import "std/scene"

func main() -> i32 {
    section := [
        linalg.vec2(0.0f64, 0.0f64), linalg.vec2(12.0f64, 0.0f64), linalg.vec2(12.0f64, 20.0f64), linalg.vec2(8.0f64, 20.0f64),
        linalg.vec2(8.0f64, 60.0f64), linalg.vec2(5.0f64, 60.0f64), linalg.vec2(5.0f64, 45.0f64), linalg.vec2(0.0f64, 45.0f64)
    ]
    surface := revolve.Surface { segments: 64usize, ring: true, crease: 0.0f64, tile: linalg.vec2(10.0f64, 10.0f64) }
    match revolve.size(section, surface) {
        Ok(need) => {
            print_u64(u64(need.vertices))
            print_str(" vertices, ")
            print_u64(u64(need.indices))
            print_str(" indices\n")
        }
        Err(e) => return 1i32
    }
    return 0i32
}
```

```text
908 vertices, 2304 indices
```

## Surface

| `Surface` field | Meaning |
| --- | --- |
| `segments` | The flat sides around the axis, from 3 to 65536. |
| `ring` | Joins the last corner to the first. |
| `crease` | Corners of the profile that turn by at most this angle, in radians, are shaded smoothly. 0 keeps all corners hard, and `math.pi` none. |
| `tile` | The length that one texture covers, `x` around the widest part and `y` along the profile. |

Around the axis the surface is always shaded smoothly.

## Poles

A corner on the axis is a pole. An edge that ends there becomes a fan with
one triangle for each segment, so there are no triangles without area.

At a pole the profile meets its mirror image, and `crease` applies to that
corner as to any other. The top of a dome turns little and gets one normal
along the axis. The tip of a pointed cone turns more, and each of its
triangles gets a normal for its own side. Its texture coordinate `u` is in the
middle of the side too.

A radius of at most 2^-20 (about one millionth) of the widest is taken to be
on the axis, even if it is slightly negative. So a half circle made with sines
and cosines ends in poles, although they rarely give an exact 0.

## Seams

The texture needs two vertices where it starts and ends, at +x. Their
positions and normals are equal, and `u` goes from 0 to a whole number there.
On a ring, `v` covers a whole number too. Each profile edge has its own
vertices, so `v` and the normals may jump at a corner while positions meet.
Meshes therefore have no cracks.

## Room and layout

`size` gives the exact room for a profile, and every error that
`revolve_into` would report but for slices that are too small.
`size_bound(corners, ring, segments)` is enough for any profile with that many
corners, which helps when the profile changes and the storage does not.
No scratch space is needed.

Each edge with `n` segments takes:

| Edge | Vertices | Indices |
| --- | --- | --- |
| Off the axis | `2 * n + 2` | `6 * n` |
| One end on the axis | `2 * n + 1` | `3 * n` |
| On the axis | 0 | 0 |

Edges come in the order of the profile. Those of a ring start at corner 0 and
run counter-clockwise, so both windings give the same mesh. Side `i` starts at
angle `2 * pi * i / n` from +x towards -z. Vertex `2 * i` of an edge is its
start there and `2 * i + 1` its end. In a fan, `2 * i` is the vertex off the
axis and `2 * i + 1` the one on it. Triangles are counter-clockwise seen from
outside, and no face is mirrored in the texture.

## Errors

On an error the slices are unchanged. Corners are numbered as in your profile.

| Error | Meaning |
| --- | --- |
| `BadSegments(n)` | `segments` is not from 3 to 65536. |
| `TooFewCorners(n)` | A strip needs 2 corners, and a ring 3. |
| `BadCrease`, `BadTile` | `crease` is not from 0 to pi, or `tile` is not positive and finite, or gives coordinates that do not fit in f32. |
| `BadCorner(j)` | A coordinate is infinite or NaN. |
| `BehindAxis(j)` | `x` is negative. |
| `OutOfRange(j)` | The corner does not fit in f32, or is off the axis by less than 2^-100. |
| `RepeatedCorner(j)` | The corner is equal to the next one. |
| `Collapsed(j)` | The corner and the next differ by at most 2^-20 of their radius in f32. |
| `NoSurface` | The whole profile lies on the axis. |
| `NoArea` | The ring encloses no area. |
| `TooLarge` | `size_bound` gives `None`: too many vertices for u32, or indices for usize. |
| `VerticesTooSmall(n)`, `UvsTooSmall(n)`, `IndicesTooSmall(n)` | The slice needs this many elements. |

Corners are rounded to f32 before anything else, so normals fit the mesh that
you get. Far from height 0, f32 steps are large: build a part near the origin
and move it with its transform.
