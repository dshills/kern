# Profiles along paths (`std/sweep`)

`std/sweep` moves a 2D profile along a 3D path and gives the surface it
draws: rails, cables, pipes, gutters, roads and moldings. The profile can
[change its size](#sizes-along-the-path) on the way, for ribs, horns and
cones. Paths are samples
of a [`std/spline`](spline.md) curve or plain points, open or closed.
Profiles are [`linalg.Vec2`](linalg.md) points. The result has the vertex,
texture coordinate and index types that
[`std/scene`](../std/scene.kern) writes. The module allocates nothing and
works in the interpreter, native builds, freestanding images and
WebAssembly.

The [sweep benchmark](../bench/sweep/README.md) compares generation time,
output size and scratch space for three profiles from Spline Flight.

```kern
module demo
import "std/geometry"
import "std/linalg"
import "std/scene"
import "std/spline"
import "std/sweep"

func rail(frames: edit[]sweep.Frame, vertices: edit[]scene.Vertex, uvs: edit[]scene.Vec2, indices: edit[]u32) -> Result[sweep.Size, sweep.Error] {
    points := [
        geometry.vec3(0.0f64, 0.0f64, 0.0f64), geometry.vec3(4.0f64, 2.0f64, 0.0f64),
        geometry.vec3(8.0f64, 2.0f64, 3.0f64), geometry.vec3(12.0f64, 0.0f64, 3.0f64)
    ]
    // stations at equal distances along a smooth curve through the points
    var table: [25]f64 = zero()
    var samples: [24]spline.PathSample = zero()
    match spline.build_catmull_rom_arc_table_into(points, false, 8usize, table) {
        Ok(arc) => {
            match spline.catmull_rom_path_sample_uniform_into(points, false, arc, table, true, samples) {
                Ok(n) => { }
                Err(e) => trap()
            }
        }
        Err(e) => trap()
    }
    path := sweep.frames_from_samples_into(samples, false, None, frames)?
    bar := [linalg.vec2(-0.1f64, 0.0f64), linalg.vec2(0.1f64, 0.0f64), linalg.vec2(0.1f64, 0.3f64), linalg.vec2(-0.1f64, 0.3f64)]
    surface := sweep.Surface { ring: true, caps: true, crease: 0.0f64, tile: linalg.vec2(1.0f64, 1.0f64) }
    var scratch: [12]u32 = zero()
    return sweep.sweep_into(frames, path, bar, surface, scratch, vertices, uvs, indices)
}

func main() -> i32 {
    var frames: [24]sweep.Frame = zero()
    var vertices: [200]scene.Vertex = zero()
    var uvs: [200]scene.Vec2 = zero()
    var indices: [564]u32 = zero()
    match rail(frames, vertices, uvs, indices) {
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
200 vertices, 188 triangles
```

Pass the used parts to the scene writer:

```kern
module demo
import "std/scene"
import "std/sweep"

func send(w: edit[scene.Writer], id: scene.Geometry, made: sweep.Size, vertices: view[]scene.Vertex, uvs: view[]scene.Vec2, indices: view[]u32) -> Result[(), scene.Error] {
    return w.indexed_uv(id, vertices[0usize:made.vertices], indices[0usize:made.indices], uvs[0usize:made.vertices])
}
```

The work has two steps so that frames can be used again: for a second
profile on the same path, or to place sleepers, posts or a camera.

## Frames

A `Frame` is one station of the path: a `position`, three perpendicular
unit axes, and the `distance` from the start. `tangent` points forward, `up`
is the profile's y, and `right`, which is `tangent` x `up`, is its x. If you
look forward along the path, the profile appears as you drew it.
`frame.place(p)` is the position of a point of the profile.

`frames_from_samples_into` takes the samples of `std/spline` and uses their
tangents. `frames_from_points_into` takes positions alone. There, and for a
sample without a tangent, the direction at a station is halfway between the
steps to it and from it.

Each frame is carried to the next station by `spline.parallel_transport`,
with the smallest rotation that fits. Frames therefore do not spin, and a
vertical stretch is nothing special. They do lean: a path that climbs while
it turns does not keep `up` upright. If a road or a track must stay level,
make the frames yourself. `sweep_into` checks them and does not care where
they come from.

`up` chooses the first frame's direction. `None` means the world's +y, or +z
if the path starts within about 26 degrees of vertical.

### Closed paths

Give each station once. Sample a closed spline with `include_end` false, and
do not repeat the first point at the end.

Carried once around a path that leaves its plane, a frame comes back turned
by some angle. This module turns every frame back a little, in proportion to
its distance, so the profile meets itself. The correction is at most half a
turn for the whole path. `Path.twist` is its rate in radians for each unit of
length. It is 0 for flat loops, but for rounding.

## Profile and surface

A profile is a ring or an open strip. Do not repeat the first corner of a
ring at the end. Rings may have either winding, and the outside of the ring
is the outside of the mesh. A strip is visible from one side: the right,
walking from its first point to its last. A road seen from above goes from
+x to -x.

| `Surface` field | Meaning |
| --- | --- |
| `ring` | Joins the last corner to the first. |
| `caps` | Closes both ends of an open path. It needs a ring, and has no effect on a closed path, which has no ends. |
| `crease` | Corners of the profile that turn by at most this angle, in radians, are shaded smoothly. 0 keeps all corners hard, and `math.pi` none. |
| `tile` | The length that one texture covers, `x` along the path and `y` around the profile. |

Along the path the surface is always shaded smoothly.

## Sizes along the path

`sweep_scaled_into` takes one more slice after `path`: a scale for each
frame. At station `i` the profile is `scales[i]` times as large as you drew
it. This is an architectural rib, broad at its feet and slender at its crown:

```kern
module demo
import "std/geometry"
import "std/linalg"
import "std/math"
import "std/scene"
import "std/sweep"

func rib(vertices: edit[]scene.Vertex, uvs: edit[]scene.Vec2, indices: edit[]u32) -> Result[sweep.Size, sweep.ScaledError] {
    var line: [37]geometry.Vec3 = zero()
    var scales: [37]f64 = zero()
    for i in 0usize..37usize {
        turn := linalg.sin_cos(math.pi * (1.0f64 - f64(i) / 36.0f64))
        line[i] = geometry.vec3(3.3f64 * turn.cos, 6.0f64 * turn.sin, 0.0f64)
        scales[i] = 1.0f64 - 0.34f64 * turn.sin
    }
    var frames: [37]sweep.Frame = zero()
    // the profile's y points away from the opening
    match sweep.frames_from_points_into(line, false, Some(geometry.vec3(-1.0f64, 0.0f64, 0.0f64)), frames) {
        Ok(path) => {
            section := [
                linalg.vec2(-0.4f64, -0.1f64), linalg.vec2(0.4f64, -0.1f64), linalg.vec2(0.4f64, 0.4f64),
                linalg.vec2(0.2f64, 0.6f64), linalg.vec2(-0.2f64, 0.6f64), linalg.vec2(-0.4f64, 0.4f64)
            ]
            surface := sweep.Surface { ring: true, caps: true, crease: 0.0f64, tile: linalg.vec2(1.0f64, 1.0f64) }
            var scratch: [18]u32 = zero()
            return sweep.sweep_scaled_into(frames, path, scales, section, surface, scratch, vertices, uvs, indices)
        }
        Err(e) => return Err(sweep.ScaledError.Mesh(e))
    }
}

func main() -> i32 {
    var vertices: [456]scene.Vertex = zero()
    var uvs: [456]scene.Vec2 = zero()
    var indices: [1320]u32 = zero()
    match rib(vertices, uvs, indices) {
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
456 vertices, 440 triangles
```

- **Scales.** Each is positive and finite. A scale of 0 is an error, so a
  spike needs a small end and not a point. The profile grows about its
  origin, which stays on the path. So draw a rib around the origin to taper
  it evenly, or with one side on y = 0 to keep that side on the path.
- **Between stations** the size changes evenly. `frames[i].distance` and
  `path.length` help you to compute a taper that is even along the path when
  the stations are not. Two stations close together make a shoulder.
- **Closed paths** have one scale for each station too. The last station leads
  back to the first, and the seam closes as it does without scales.
- **Normals** lean with the taper, and on a straight cone they are exact.
  Where the taper changes, the normal is halfway between those of the two
  sides, because surfaces are smooth along the path. For a hard edge, end one
  mesh there and start another.
- **Caps** are as large as their ends, and flat.
- **Textures** do not change: `u`, `v` and the cap textures are those of the
  profile as you drew it, and `tile.y` is a length on that. A texture gets
  narrower with the surface, and its seams still meet.

Room, layout and indices are those of `sweep_into`, and scales of 1 give the
same mesh.

### A size for each axis

`sweep_scaled_xy_into` takes a `linalg.Vec2` for each frame: `x` scales the
profile's x and `y` its y. So a rib can get thinner and keep most of its
depth:

```kern
module demo
import "std/linalg"
import "std/scene"
import "std/sweep"

// At each station the crown is how near it is to the top, from 0 to 1.
func rib(frames: view[]sweep.Frame, path: sweep.Path, crown: view[]f64, section: view[]linalg.Vec2, scratch: edit[]u32, vertices: edit[]scene.Vertex, uvs: edit[]scene.Vec2, indices: edit[]u32) -> Result[sweep.Size, sweep.ScaledError] {
    var scales: [37]linalg.Vec2 = zero()
    expect(len(frames) <= len(scales) && len(crown) == len(frames))
    for i in 0usize..len(frames) {
        taper := 1.0f64 - 0.34f64 * crown[i]
        scales[i] = linalg.vec2(0.85f64 + 0.15f64 * taper, taper)
    }
    surface := sweep.Surface { ring: true, caps: true, crease: 0.0f64, tile: linalg.vec2(1.0f64, 1.0f64) }
    return sweep.sweep_scaled_xy_into(frames, path, scales[0usize:len(frames)], section, surface, scratch, vertices, uvs, indices)
}
```

All of the list above holds, with these additions:

- **Round profiles** are shaded as what they become. A smooth ring drawn as a
  circle gets the normals of an ellipse, exact on a straight elliptic cone.
- **`crease`** is for the angles of the profile as you drew it, so that a corner
  is smooth or hard all along the path, however it is stretched.
- **Slanted sides** change their direction when x and y change differently. Such
  a side is bent between two stations, and two triangles can only come close to
  it. Use more stations where the two scales change quickly.
- **Your own frames** may turn about the path, for example to stay upright. The
  normals follow the turn from each station to the next, and `path.twist` is
  not used. The other two functions use only `path.twist`.
- **Equal scales** give the mesh of `sweep_scaled_into`, but for rounding in the
  normals.

## Storage

All storage belongs to the caller. Longer slices are fine, and their old
contents do not matter. `size` gives the exact counts. With `n` stations,
`m` corners, `e` edges (`m` for a ring, `m - 1` for a strip) and `s` spans
(`n` on a closed path, `n - 1` on an open one):

| Slice | Elements |
| --- | --- |
| `frames` | `n` |
| `scratch` | `scratch_len(m)`, `3m`; none without caps |
| `vertices` and `uvs` | `2e(s + 1)`, and `2m` more with caps |
| `indices` | `6es`, and `6(m - 2)` more with caps |

`frames` must be cut to the length of the path when you pass it to
`sweep_into`.

## Result

| Part | Vertices | Indices |
| --- | --- | --- |
| Edge `k` at station `i` | 2 from `2(ei + k)`: its start and its end | 6 from `6(ei + k)`, for the span after the station |
| Start cap | `m` after the wall, in the order of the profile | `3(m - 2)` after the wall |
| End cap | the last `m` | the last `3(m - 2)` |

The edges of a ring start at `profile[0]` and run counter-clockwise as you
drew it, even if the input is clockwise.

- **Winding.** Triangles are counter-clockwise seen from outside.
- **Closed.** Vertices that meet have equal positions. A ring with caps, or on
  a closed path, has no border: every edge of a triangle is shared.
- **Normals.** They are perpendicular to the surface, not only to the
  profile. On a closed path that twists, the sides lean, and the normals with
  them. Caps are flat.
- **Two vertices for each edge.** Smooth corners have them too, with equal
  normals. This costs memory on round pipes, but the layout is the same for
  every profile and there is always room for the texture's seam.

## Texture seams

u grows along the path and v around the profile, both measured on the mesh
and divided by `tile`. No face is mirrored.

Where a surface comes back to its start, the texture must too. So on a
closed path `tile.x` is stretched to fit a whole number of times, and around
a ring `tile.y` is, at least once. The seam has vertices of its own: on a
closed path the first station is written again at the end, with equal
positions and normals and the last u. A repeating texture shows no seam.

Cap textures are the profile's (x, y) divided by `tile.y`, and the end has
-x, because you see it from the other side.

## Bends

The profile stands across the path. Three things follow:

- On the inside of a bend, corners of the profile move slower than the
  path. If the bend is tighter than the profile is wide they move backwards,
  and the mesh would fold through itself. That is a `Folded` error, not a bad
  mesh. Use a wider bend or a narrower profile. With scales the size at each
  station counts, so a rib may be slender in a tight bend and broad elsewhere.
- Where points turn sharply, the profile stands halfway, and the sides come
  closer together: a turn of 90 degrees leaves 0.71 of the width. Round the
  corner with a spline, which also looks better.
- A direction that is 90 degrees or more from the next step is a `Reversal`.
  It means a path that doubles back, or a curve with too few stations.

The tests look at neighboring stations only. A path that crosses itself
gives a mesh that does as well.

## Errors

`vertices`, `uvs` and `indices` are unchanged after any error. `frames` and
`scratch` may not be. Stations and corners are numbered as in your input.

| Error | Meaning |
| --- | --- |
| `TooFewStations(n)` | A path needs 2 stations, or 3 if it is closed. |
| `FramesTooSmall(len)`, `ScratchTooSmall(len)`, `VerticesTooSmall(len)`, `UvsTooSmall(len)`, `IndicesTooSmall(len)` | That slice needs `len` elements. |
| `BadStation(i)` | The position or tangent has a NaN or an infinity, or the tangent is zero. |
| `RepeatedStation(i)` | Station `i` is at the position of the next one, or too close to it to change the distance. |
| `PathTooLong` | The length is not finite. |
| `Reversal(i)` | The direction at station `i` is 90 degrees or more from a neighboring step. |
| `BadUp` | `up` is not finite, or zero, or along the start of the path. |
| `BadFrame(i)` | The axes are not perpendicular, right-handed and of length 1, or the distances do not grow from 0. |
| `BadPath` | `twist` is not finite, or `length` does not fit the distances. |
| `TooFewCorners(m)` | A strip needs 2 corners, and a ring 3. |
| `OpenCaps` | `caps` without `ring`. |
| `BadCrease`, `BadTile` | `crease` is not from 0 to pi. `tile` is not positive and finite, or the coordinates do not fit in `f32`. |
| `BadCorner(j)` | The corner has a NaN or an infinity or, with caps, is out of the range of [`std/triangulate`](triangulate.md). |
| `RepeatedCorner(j)` | Corner `j` is equal to the next one. |
| `NoArea` | The ring encloses nothing, so it has no outside. |
| `SelfContact(edges)` | With caps, the ring may not cross or touch itself. |
| `TooLarge` | The vertices could not be named by `u32` indices. |
| `OutOfRange(place)` | A vertex does not fit in `f32`. |
| `Collapsed(place)` | The corner and the next one round to the same `f32` position. |
| `Folded(place)` | Between the station and the next, the corner moves backwards or not at all. |

`sweep_scaled_into` and `sweep_scaled_xy_into` have an error type of their own, so that `Error` is as it was:

| `ScaledError` | Meaning |
| --- | --- |
| `ScaleCount(n)` | `scales` must have `n` elements, one for each frame. |
| `BadScale(i)` | The scale of station `i`, or one of its two, is not positive and finite. |
| `Mesh(error)` | Any error above, for the profile at its scaled size. `BadCorner(j)` is also a corner that does not fit in `f32` before it is scaled. |

`place` has the `station` and the `corner`. `Collapsed`, and `Folded` on a
straight path, usually mean coordinates too far from the origin: at the size
of a map coordinate `f32` has steps of half a meter. Subtract a nearby origin
from the points first, and move the mesh with a transform.

Without caps a ring that crosses itself is accepted if its loops do not
cancel. Its outside is that of the larger loop. Caps are cut from the profile
in `f64`, before it is turned into place and rounded.

The time is proportional to the number of vertices. Caps add the square of
the number of corners.
