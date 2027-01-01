# Solid modeling with distances (`std/sdf`)

`std/sdf` describes solids by a signed distance field: a function that takes a
point and says how far it is from the surface. Shapes are combined by combining
their distances, so a model is an ordinary Kern function. You can slice it, hit
it with rays, test a point against it or sample it on a grid.

The module is safe Kern over [`std/geometry`](../std/geometry.kern) and
[`std/spatial`](../std/spatial.kern). It allocates nothing, traps on nothing
and needs no host.

## Conventions

- **Sign.** Negative inside, zero on the surface, positive outside, in the units
  of your coordinates.
- **Arguments.** The sample point comes first, then the shape.
- **Boxes** are `spatial.Aabb`, given by two corners.
- **A torus** has an axis, which needs no particular length. It lies in the plane
  perpendicular to that axis.
- **Subtraction** is `subtract(a, b)` for a with b removed. Some shader
  libraries take these the other way round.
- **Union** is called `unite`, because `union` is a Kern keyword.

## Worked example: a mug

The body is a rounded box. The handle is a torus set into its side, joined with
a small fillet. The cavity is cut last, so it also removes the part of the
handle that would otherwise stick through the wall. It is taller than the body,
so it opens the top.

```kern
module mug
import "std/geometry"
import "std/sdf"
import "std/spatial"

func mug(p: geometry.Vec3) -> f64 {
    body := sdf.rounded_box(p, spatial.Aabb {
        min: geometry.vec3(-1.5f64, 0.0f64, -1.5f64),
        max: geometry.vec3(1.5f64, 4.0f64, 1.5f64),
    }, 0.5f64)
    handle := sdf.torus(p, geometry.vec3(1.5f64, 2.0f64, 0.0f64), geometry.vec3(0.0f64, 0.0f64, 1.0f64), 1.0f64, 0.25f64)
    cavity := sdf.rounded_box(p, spatial.Aabb {
        min: geometry.vec3(-1.2f64, 0.3f64, -1.2f64),
        max: geometry.vec3(1.2f64, 5.0f64, 1.2f64),
    }, 0.3f64)
    return sdf.subtract(sdf.smooth_unite(body, handle, 0.3f64), cavity)
}

func spoon(p: geometry.Vec3) -> f64 {
    stem := sdf.capsule(p, geometry.vec3(0.2f64, 1.0f64, 0.0f64), geometry.vec3(-1.0f64, 5.0f64, 0.0f64), 0.12f64)
    bowl := sdf.sphere(p, geometry.vec3(0.3f64, 0.8f64, 0.0f64), 0.35f64)
    return sdf.smooth_unite(stem, bowl, 0.2f64)
}

func scene(p: geometry.Vec3) -> f64 { return sdf.unite(mug(p), spoon(p)) }

func main() {
    // cut the scene at z = 0 and mark what is solid
    for row in 0usize..22usize {
        for column in 0usize..40usize {
            p := geometry.vec3(f64(column) * 0.125f64 - 1.9375f64, 5.125f64 - f64(row) * 0.25f64, 0.0f64)
            if scene(p) <= 0.0f64 { print_str("#") } else { print_str(".") }
        }
        println()
    }
}
```

Save it as `mug.kern` and use `kern run mug.kern`.

```text
........................................
.......##...............................
........##..............................
........###.............................
.........##.............................
.....#....##..............#.............
....##....##..............##............
....##.....##.............##............
....##.....###............######........
....##......##............#########.....
....##.......##...........##...######...
....##.......##...........##.....#####..
....##........##..........##......####..
....##........###.........##......####..
....##.........##.........##.....#####..
....##..........##........##...######...
....##..........####......#########.....
....##..........#####.....######........
....##..........#####.....##............
....###..................###............
.....######################.............
........................................
```

Order matters. Cut the cavity from the body before adding the handle, and the
handle reaches into the coffee.

## Rays and normals

No point of the surface is nearer than the distance at p, so a ray can move that
far without passing through anything. Repeat until the distance is small. Limit
the number of steps as well: a ray that skims a surface takes many short ones.

The distance grows fastest straight away from the surface, so differences along
each axis give the normal.

```kern
module march
import "std/geometry"
import "std/sdf"

// A ball resting in a ring.
func scene(p: geometry.Vec3) -> f64 {
    ring := sdf.torus(p, geometry.vec3(0.0f64, 0.0f64, 0.0f64), geometry.vec3(0.0f64, 1.0f64, 0.0f64), 2.0f64, 0.5f64)
    return sdf.unite(ring, sdf.sphere(p, geometry.vec3(0.0f64, 1.0f64, 0.0f64), 1.5f64))
}

// The direction must have length 1.
func march(origin: geometry.Vec3, direction: geometry.Vec3) -> Option[geometry.Vec3] {
    var t: f64 = 0.0f64
    for i in 0usize..128usize {
        p := origin.add(direction.scale(t))
        d := scene(p)
        if d < 0.000001f64 { return Some(p) }
        t = t + d
        if t > 100.0f64 { return None }
    }
    return None
}

func normal(p: geometry.Vec3) -> Option[geometry.Vec3] {
    h := 0.0001f64
    x := scene(geometry.vec3(p.x + h, p.y, p.z)) - scene(geometry.vec3(p.x - h, p.y, p.z))
    y := scene(geometry.vec3(p.x, p.y + h, p.z)) - scene(geometry.vec3(p.x, p.y - h, p.z))
    z := scene(geometry.vec3(p.x, p.y, p.z + h)) - scene(geometry.vec3(p.x, p.y, p.z - h))
    return geometry.vec3(x, y, z).normalized()
}

func main() {
    down := geometry.vec3(0.0f64, -1.0f64, 0.0f64)
    match march(geometry.vec3(0.0f64, 9.0f64, 0.0f64), down) {
        Some(p) => {
            expect(p.subtract(geometry.vec3(0.0f64, 2.5f64, 0.0f64)).length() < 0.00001f64)
            match normal(p) {
                Some(n) => expect(n.dot(down) < -0.999f64)
                None => expect(false)
            }
        }
        None => expect(false)
    }
    match march(geometry.vec3(9.0f64, 9.0f64, 0.0f64), down) {
        Some(p) => expect(false)
        None => { }
    }
}
```

Scale the threshold and `h` to your model. These suit one a few units across.

## Shapes

| call | solid |
|---|---|
| `sphere(p, center, radius)` | Ball |
| `aabb(p, box)` | Axis-aligned box |
| `rounded_box(p, box, radius)` | The box with its edges and corners cut round. Its faces do not move. |
| `capsule(p, a, b, radius)` | Every point within `radius` of the segment from a to b |
| `torus(p, center, axis, major, minor)` | Every point within `minor` of a circle of radius `major` |

To move, turn or evenly scale a model, apply the inverse to the sample point.
Spheres, capsules and tori can also be placed at any angle directly. After
sampling at `p / k` to scale by k, multiply the distance by k. Uneven scaling
breaks the distances, and rays may then skip through the surface.

## Operators

| call | solid | exact where |
|---|---|---|
| `unite(a, b)` | In either | Outside |
| `intersect(a, b)` | In both | Inside |
| `subtract(a, b)` | In a, not in b | Inside |
| `smooth_unite(a, b, width)` | In either, with the crease filled | Where a and b differ by `width` or more, as `unite` |

The last column assumes that a and b are exact. Elsewhere the result can be
closer to zero than the true distance, never farther, apart from rounding. Rays
stay safe but may take more steps. Do not read such a value as a clearance.

`width` is a distance. The blend lowers the field by `width / 4` at most, where
a and b are equal, so it can join solids that stand slightly apart. Swapping a
and b gives the same result. Blending three solids in another order does not.

Solids that only touch keep a distance of zero where they meet, as if there
were a wall inside. Overlap parts that should be one piece.

## Degenerate input

| input | result |
|---|---|
| Radius 0, or a flat box | Valid. A point, segment, circle or rectangle, whose distance is never negative. |
| Capsule with a == b, torus with `major` 0 | A sphere |
| Rounding past half the shortest side of a box | Reduced to that half |
| Torus with `minor` > `major` | The hole closes. Inside, the distance may be closer to zero than the true one. |
| Negative radius, swapped box corners, zero axis, or an infinity or NaN in a shape | An empty solid, at distance `sdf.empty` (positive infinity) from everywhere |
| Point with an infinity or NaN | NaN |
| `width` that is not finite and positive | `unite` |

Empty solids need no special case. Uniting with one or subtracting one leaves
the other solid alone, and intersecting with one leaves nothing. This also means
that a mistaken radius makes a part disappear without an error. If a part is
missing, compare its distance with `sdf.empty`.

NaN operands give NaN. Every comparison with NaN is false, so test
`d <= 0.0f64` for solid and a bad point is treated as outside.

Finite points and valid shapes never give NaN, even near the ends of the `f64`
range. The distance becomes infinity when it, or a sum on the way to it, is too
large for an `f64`.
