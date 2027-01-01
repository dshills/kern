# Planar shadows (`std/projectshadow`)

`std/projectshadow` computes the shadow that one flat convex polygon throws
on another in parallel light, such as the sun's. The shadow is a polygon too,
so a scene can have sharp shadows without a shadow map: draw each one just
above the face it falls on. It is safe Kern over
[`std/geometry`](../std/geometry.kern), allocates nothing, and works in the
interpreter, native builds, freestanding images and WebAssembly.

```kern
module demo
import "std/geometry"
import "std/projectshadow"

func main() -> i32 {
    // the ground, 4 by 4, and a wall that stands in it
    ground := [
        geometry.vec3(0.0f64, 0.0f64, 0.0f64), geometry.vec3(0.0f64, 0.0f64, 4.0f64),
        geometry.vec3(4.0f64, 0.0f64, 4.0f64), geometry.vec3(4.0f64, 0.0f64, 0.0f64)
    ]
    wall := [
        geometry.vec3(1.0f64, -1.0f64, 1.0f64), geometry.vec3(1.0f64, -1.0f64, 3.0f64),
        geometry.vec3(1.0f64, 2.0f64, 3.0f64), geometry.vec3(1.0f64, 2.0f64, 1.0f64)
    ]
    sun := geometry.vec3(-1.0f64, 1.0f64, 0.0f64)
    var results: [9]geometry.Vec3 = zero() // results_len(4, 4)
    var work: [22]geometry.Vec3 = zero() // work_len(4, 4)
    match projectshadow.shadow_into(wall, ground, sun, 0.0f64, results, work) {
        Ok(s) => {
            // the 2 above the ground, and not the 1 below it
            expect(s.count == 4usize)
            expect(s.area > 3.999999f64 && s.area < 4.000001f64)
            expect(s.share > 0.249999f64 && s.share < 0.250001f64)
            print_u64(u64(s.count))
        }
        Err(e) => return 1i32
    }
    println()
    return 0i32
}
```

```text
4
```

## Input

`shadow_into(caster, receiver, toward, clearance, results, work)`

- **`caster`** and **`receiver`** are rings of at least three corners, in
  either winding and in any plane. Each must be flat and convex. Split other
  shapes first, for instance with [`std/triangulate`](triangulate.md). A
  corner may be repeated or lie in the middle of a straight edge.
- **`toward`** points to the light, at any length. The direction in which
  light travels is the opposite one.
- **`clearance`** is a height above the receiver's plane, measured square to
  it. What the caster has below it throws no shadow. See [below](#clearance).
- **`results`** and **`work`** belong to the caller. Longer slices are fine,
  and their old contents do not matter.

Flat and convex are tested with a tolerance, so that positions stored as
`f32` pass: about one part in a million of the polygon's size, or in sixteen
million of its largest coordinate, whichever is more. Inside that tolerance
the receiver's plane is the one through its first corner square to its average
normal.

## Capacity

For a caster of `n` corners and a receiver of `m`, `results` must have
`results_len(n, m)` entries, which is `n + m + 1`. `work` must have
`work_len(n, m)`, which is `2 * (n + m + 1) + m`. That is enough for every
shadow, because each cut of a convex polygon adds at most one corner. Both
lengths are checked first, whatever the shadow turns out to need, so storage
that works once works for all polygons with as many corners.

| `n` | `m` | `results` | `work` |
| --- | --- | --- | --- |
| 3 | 3 | 7 | 17 |
| 4 | 4 | 9 | 22 |
| 8 | 4 | 13 | 30 |
| 8 | 8 | 17 | 42 |

## Result

The shadow is every point of the receiver from which a line toward the light
meets the caster. `results[0:count]` are its corners.

- **Side.** The side of the receiver toward the light has the shadow. Its
  winding does not matter here. To draw no shadow on the back of a wall, test
  its outward normal against `toward` before the call.
- **Casters through the plane.** Only the part on the lit side counts. A
  caster wholly on the other side gives `count` 0.
- **Winding.** The corners run the way the receiver's do, whichever way the
  caster's run. Draw them as a fan, `0, i, i + 1`, with the receiver's normal.
- **Position.** The shadow lies in the receiver's plane. Lift it a little
  along the normal, or use a depth offset, to draw it over the receiver.
- **Nothing.** `count` is 0 when there is no shadow, and when it is no wider
  than the rounding error, such as that of a caster seen edge-on by the light.
  Otherwise it is at least 3.
- **`share`** is the part of the receiver in shadow, from 0 to 1. Near 1, it
  can be simpler to darken the receiver itself. `area` is in the square of
  the caller's unit.

Shadows of different casters may overlap, and each call knows of one only.
Draw them in one opaque color, not blended, or the overlaps will show. Their
shares do not add up either, for the same reason.

There is no search for casters here. For a scene, compare bounds first, for
instance in the plane across the light. One call takes time proportional to
`n * n + m * (n + m)`.

## Clearance

A face should not shadow itself, or others in the same plane. At a clearance
of 0 a caster in the receiver's plane throws no shadow as long as its corners
are there to the last few digits of `f64`. Positions that went through `f32`
are not that exact, and need a clearance above their rounding. It costs the
shadow a strip where the caster touches the receiver, as wide as the
clearance divided by the tangent of the light's angle to the plane, for a
caster that stands square to it.

## Light along the receiver

As the light comes closer to running along the receiver, shadows grow without
limit, and so does the effect of rounding. `least_slope` is the least sine of
the angle between the two that is accepted: 2^-20, about 0.00006 degrees.
Below it the result is `Err(Parallel)`, which for most callers means the same
as no shadow, because such a face gets no light to speak of. Above it the
answer is the true one, cut to the receiver. To leave out faint shadows
sooner, test the receiver's normal against `toward` before the call.

A caster along the light is not an error. Its shadow has no width, and
`count` is 0.

## Precision

Corners are off by a few units in the last place of the largest coordinate,
of either polygon, divided by the sine of the light's angle to the receiver.
Corners closer together than that are merged. If it comes to more than about
a thousandth of the receiver's size, the result is `Err(Precision)`. That
takes coordinates 10^11 times the receiver's size when the light is square to
it, and about 10^5 times at the lowest angle.

The sine and the unit vectors are computed once for each call, so two
receivers that share an edge get shadows that meet there to rounding, and not
always exactly.

## Errors

They are tested in this order. After any of them `results` is as it was.
`work` may not be.

| `Error` | Meaning |
| --- | --- |
| `Capacity` | `results` or `work` is too short |
| `Range` | a coordinate or the clearance is a NaN or beyond `coordinate_limit` (2^320, about 2.1e96), or the clearance is negative |
| `Light` | `toward` is zero, infinite or a NaN |
| `Receiver` | the receiver is not a flat convex polygon with an area |
| `Caster` | the caster is not a flat convex polygon with an area |
| `Parallel` | the light runs along the receiver |
| `Precision` | the corners are too far apart for `f64` to place the shadow |

A polygon that goes around twice, crosses itself or has all its corners in
one line is refused like any other that is not convex. No result contains a
NaN or an infinity.
