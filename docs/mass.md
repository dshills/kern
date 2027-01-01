# Mesh area, volume and centroid (`std/mass`)

`std/mass` measures an indexed triangle mesh: its surface area, its signed
volume, and the centroid of the solid it encloses. It takes the vertex and
index types that [`std/scene`](../std/scene.kern) writes. It allocates
nothing, contains no `unsafe` code and runs in the interpreter, native
programs, freestanding images and WebAssembly.

```kern
module demo
import "std/mass"
import "std/scene"
import "std/str"

func at(x: f32, y: f32, z: f32) -> scene.Vertex { return scene.vertex(scene.xyz(x, y, z), scene.uniform(0.0f32)) }

func put(label: view[]u8, x: f64) {
    s := str.String.from(label)
    s.push_f64(x)
    print_str(s.as_view())
    println()
}

func main() -> i32 {
    // a square pyramid, 4 wide and 3 high
    vertices := [
        at(-2.0f32, -2.0f32, 0.0f32), at(2.0f32, -2.0f32, 0.0f32), at(2.0f32, 2.0f32, 0.0f32), at(-2.0f32, 2.0f32, 0.0f32),
        at(0.0f32, 0.0f32, 3.0f32)
    ]
    indices := [
        0u32, 2u32, 1u32, 0u32, 3u32, 2u32,
        0u32, 1u32, 4u32, 1u32, 2u32, 4u32, 2u32, 3u32, 4u32, 3u32, 0u32, 4u32
    ]
    match mass.measure(vertices, indices) {
        Ok(m) => {
            put("area ", m.area)
            put("volume ", m.volume)
            match m.centroid {
                Some(c) => put("centroid height ", c.z)
                None => print_str("no solid\n")
            }
        }
        Err(e) => return 1i32
    }
    return 0i32
}
```

```text
area 44.84441020371192
volume 16
centroid height 0.75
```

## Result

`measure(vertices, indices)` returns a `Mass`. Its fields are `f64`, in the
units of the positions.

| Field | Meaning |
| --- | --- |
| `area` | The total area of the triangles, counted on one side. |
| `volume` | The volume enclosed. It is negative if the mesh is inside out. |
| `centroid` | The centre of the solid, for a uniform density, or `None` if there is no volume. It is not the average of the vertices or the centre of the surface. |

Multiply the volume by a density to get a mass. The time is linear in the
number of vertices and indices.

## What the mesh must be

The area is right for any triangles. The volume and centroid have a meaning
only if the mesh is:

- **Closed.** Every edge is shared, so that the surface has no open side.
- **Consistently wound.** Two triangles that share an edge run along it in
  opposite directions.

`measure` does not check these, because that takes storage and a sort. If
the mesh breaks them, you still get `Ok` and ordinary-looking numbers, but
the volume and centroid may depend on the reference point. Check a mesh
you did not build yourself with [`std/edges`](edges.md):

```kern
module demo
import "std/edges"
import "std/math"
import "std/mesh"
import "std/scene"

// Each work array is as long as indices, and groups and keys as vertices.
func solid(vertices: view[]scene.Vertex, indices: view[]u32, groups: edit[]u32, keys: edit[]mesh.Key, results: edit[]edges.Edge, work: edit[]edges.Side) -> bool {
    match mesh.weld(vertices, groups, keys) {
        Ok(n) => { }
        Err(e) => return false
    }
    match edges.extract_welded(vertices, indices, groups, math.pi, results, work) {
        Ok(r) => return r.boundaries + r.nonmanifold + r.flipped + r.skipped == 0usize
        Err(e) => return false
    }
}
```

This is stricter than necessary. Triangles that are too thin to have a
direction, and edges that four triangles share, can belong to a valid solid.

- **Winding.** Triangles are counter-clockwise seen from outside, as in
  [`std/mesh`](mesh.md). Reversing them all negates the volume and leaves the
  area and centroid. For a single closed, consistently wound solid without
  self-intersections, positive volume indicates outward winding.
- **Seams.** Only positions matter. Vertices repeated for sharp edges or
  texture seams need no welding, but their positions must be equal.
- **Hollows.** Wind the walls of a hollow the other way, so that they face
  into it. Its volume is then subtracted.
- **Several pieces.** Separate solids add up. Where two overlap, the overlap
  counts twice, and the surface inside counts towards the area.
- **Crossings.** A surface that passes through itself can enclose some parts
  inside out. Those count as negative, and the centroid can then be
  outside the mesh.

## Zero volume

`volume` is exactly 0 whenever `centroid` is `None`, and at no other time.
That happens for:

- a mesh with no triangles, which also has no area
- a flat mesh, or a sheet with triangles on both sides
- parts that cancel, such as a solid and its own reverse
- a volume too small to tell from rounding

The last case uses a fixed limit, relative to the size of the mesh. It is 2^-40
of the sum of `|a| |ab| |ac|` over the triangles, where `a` is the vector from the
middle of the mesh to a corner and `ab` and `ac` are the edges there. For
a flat plate, that is a thickness of about 10^-12 of its width.

The limit allows for rounding in the calculation, but not for rounding in
your `f32` positions. A plate one millionth as thick as its width passes,
but if it is tilted, `f32` may not have stored its thickness to even one digit.

Triangles without area, including those with repeated corners, are valid.
They are not skipped, and add at most rounding.

## Accuracy

Inputs are `f32` and the arithmetic is `f64`, so no finite mesh overflows or
underflows it.

- **Distance.** Volumes are measured from the middle of the box around the
  triangles, not from the origin. A solid keeps its full accuracy however
  far away it is, apart from what `f32` lost when its positions were stored.
  Unused vertices do not affect the middle.
- **Size.** Compensated sums reduce rounding error when adding many triangles.
- **Thin solids.** For an ordinary solid, expect about 15 correct digits.
  The relative error grows as the volume shrinks beside the limit's sum.
  Near the limit, only a few digits may be reliable.

The centroid is `f64`. Rounding it to `f32` for `std/scene` is less exact
far from the origin.

## Errors

`measure` returns a `mesh.Error` and never panics.

| `mesh.Error` | Cause |
| --- | --- |
| `Length` | The index count is not a multiple of 3. |
| `Index` | An index is not below the vertex count. |
| `NonFinite` | A position is infinite or NaN, even if no triangle uses it. Normals can be anything. |
| `Capacity` | There are more vertices than `u32` can number. |

`Normal` is never returned.
