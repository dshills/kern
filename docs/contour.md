# Section contours (`std/contour`)

`std/contour` joins the segments of [`std/section`](section.md) into loops
and open paths, in order. Use it to fill a floor plan, extrude an outline or
drive a tool along the layers of a 3D print.

The module works in slices you supply. It allocates nothing, contains no
`unsafe` code and runs in the interpreter, native programs, freestanding
images and WebAssembly.

```kern
module demo
import "std/contour"
import "std/geometry"
import "std/scene"
import "std/section"

func at(x: f32, y: f32, z: f32) -> scene.Vertex { return scene.vertex(scene.xyz(x, y, z), scene.uniform(0.0f32)) }

// Positive for an outline and negative for a hole. normal has length 1.
func area(path: view[]section.Segment, normal: geometry.Vec3) -> f64 {
    var sum: geometry.Vec3 = zero()
    for s in path { sum = sum.add(section.wide(s.start).cross(section.wide(s.end))) }
    return 0.5f64 * sum.dot(normal)
}

func main() -> i32 {
    // a cube from 0 to 1, two triangles for each face
    vertices := [
        at(0.0f32, 0.0f32, 0.0f32), at(1.0f32, 0.0f32, 0.0f32), at(0.0f32, 1.0f32, 0.0f32), at(1.0f32, 1.0f32, 0.0f32),
        at(0.0f32, 0.0f32, 1.0f32), at(1.0f32, 0.0f32, 1.0f32), at(0.0f32, 1.0f32, 1.0f32), at(1.0f32, 1.0f32, 1.0f32)
    ]
    indices := [
        1u32, 3u32, 7u32, 1u32, 7u32, 5u32, 0u32, 4u32, 6u32, 0u32, 6u32, 2u32, 2u32, 6u32, 7u32, 2u32, 7u32, 3u32,
        0u32, 1u32, 5u32, 0u32, 5u32, 4u32, 4u32, 5u32, 7u32, 4u32, 7u32, 6u32, 0u32, 2u32, 3u32, 0u32, 3u32, 1u32
    ]
    up := geometry.vec3(0.0f64, 0.0f64, 1.0f64)
    plane := section.Plane { point: geometry.vec3(0.0f64, 0.0f64, 0.25f64), normal: up }
    var segments: [12]section.Segment = zero()
    cut := 0usize
    match section.cut(vertices, indices, plane, 0.0f64, segments) {
        Ok(r) => cut = r.count
        Err(e) => return 1i32
    }

    var results: [12]section.Segment = zero()
    var paths: [12]contour.Path = zero()
    var work: [12]contour.Link = zero()
    match contour.join(segments[0usize:cut], results, paths, work) {
        Ok(r) => {
            for p in paths[0usize:r.loops] {
                with loop := results[p.first:p.first + p.count] {
                    for s in loop {
                        print_i64(i64(s.start.x * 100.0f32))
                        print_str(",")
                        print_i64(i64(s.start.y * 100.0f32))
                        print_str(" ")
                    }
                    print_str("area ")
                    print_i64(i64(area(loop, up) * 100.0f64))
                    println()
                }
            }
        }
        Err(e) => return 1i32
    }
    return 0i32
}
```

```text
0,0 25,0 100,0 100,25 100,100 25,100 0,100 0,25 area 100
```

The square has 8 points because each side of the cube is two triangles.
`join` keeps points in the middle of a straight line.

## The function

`join(segments, results, paths, work)` returns a `Report`. The result depends
on the set of segments, and not on their order.

| Storage | Always enough, for `n` segments |
| --- | --- |
| `results` | `n` `section.Segment`s |
| `paths` | `n` `Path`s |
| `work` | `n` `Link`s, and it must be at least that |

Fewer `results` and `paths` will do if the segments and paths written fit.

The segments of a `Path` are `results[first]` to `results[first + count - 1]`.
Each starts where the one before it ends, and keeps its `triangle`. The points
of a loop are the `start` of each segment. An open path has one more point,
the `end` of its last segment.

| `Path` | Meaning |
| --- | --- |
| `first`, `count` | Its place in `results` |
| `closed` | The last segment ends where the first starts. A closed path has at least 3 segments. |
| `start`, `finish` | What the path meets at each end, as below |

| `End` | Meaning |
| --- | --- |
| `Joined` | The path's own other end. Only loops have this. |
| `Free` | Nothing. The mesh has an open edge or a gap there. |
| `Junction` | Several segments start there, or several end there. |

| `Report` | Meaning |
| --- | --- |
| `count`, `paths` | Segments and paths written |
| `loops` | Closed paths. They are `paths[0]` to `paths[loops - 1]`, and the open paths follow. |
| `cancelled` | Segments left out because another is their reverse |
| `points` | Segments left out because their ends are equal |
| `junctions` | Distinct points that are junctions |
| `gaps` | `Free` ends |

Loops, and then open paths, are in increasing order of their first point, by
`x`, then `y`, then `z`. Those from the same point are in order of the first
segment's end, then its triangle. A loop starts at its least point, unless it
passes through a junction. Then it starts there.

## Direction and holes

No segment is reversed. With triangles counter-clockwise seen from outside,
the solid stays on the left of each, seen from the side the plane's normal
points to. Outlines are counter-clockwise there and holes clockwise, as the
sign of the area in the example shows.

`join` does not say which outline a hole is in. For a fill you do not need to
know: give every loop to a nonzero winding rule.

## Opposite segments

Two segments with the same ends and opposite directions cancel. Neither is in
the result:

- A roof ridge that touches the plane from below gives such a pair and
  disappears.
- Two solids that share a wall become one outline, if both have the same
  points along that wall.

Cancelling leaves every winding number as it was. Each segment cancels at most
one other. Where three run one way and one the other, two remain, with the
lowest triangle numbers.

Only whole segments cancel. Where opposite segments overlap in part, both
stay.

## Junctions

A point where one segment ends and one starts joins them. Where more meet,
there are several ways to go on. Two squares that touch at a corner could be
two loops or one that crosses itself, and the segments do not say which.
`join` does not guess. Every path ends at a junction, and the junction is
counted.

- A path that returns to the junction it left is a loop. Two outlines that
  touch at one point therefore give their two loops.
- Outlines that touch at two or more points give open paths between the
  junctions, with `Junction` at both ends.
- Segments that are all repeated in the same direction, as from two copies of a
  mesh, have a junction at every point. Remove the copy first.
- Two segments that only end at a point, or only start there, are a junction
  too. Neighbouring triangles are then wound against each other.

To close open paths yourself, continue at each junction with an unused path
that starts there. If as many start as end at every junction, all the paths
become loops whatever you choose, and the winding numbers are the same.
Choose by angle if the loops must not cross.

If `loops == paths`, every segment is in a loop. If `gaps` is not 0, the mesh
was not closed. A junction where a different number of segments start than end
also means that, and is not in `gaps`.

## Limits

- Points match when they are equal, by `==`. There is no tolerance. The ends
  from one call of `section.cut` match exactly where triangles share an edge.
  Move or round points only if equal points stay equal.
- A corner partway along another triangle's edge does not match it, and leaves
  gaps or junctions.
- Join the segments of one plane at a time. Segments of several planes may
  meet at points and form junctions.
- Segments that cross or touch between their ends are not detected.
- A coordinate of -0 is written as 0. No other coordinate changes.
- There is room for 4294967295 segments.

`join` takes O(n log n) time for `n` segments, also when they all meet at one
point or are all the same.

## Errors

After an error `results` and `paths` are as they were. `work` may have changed.

| `Error` | Meaning |
| --- | --- |
| `NonFinite` | A coordinate is infinite or NaN. |
| `Capacity` | `work` is shorter than `segments`, what is to be written does not fit in `results` or `paths`, or there are too many segments. |

The segments are `section.Segment`s, but need not come from `std/section`. Any
directed segments in space will do.
