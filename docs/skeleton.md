# Skeletons and poses (`std/skeleton`, `std/pose`)

`std/skeleton` finds where the joints of a rig are in model space.
`std/pose` mixes two poses before that. Use them to move a skinned mesh, or
rigid parts on their own, such as a crane or a robot arm.

Both modules work in slices you supply. They allocate nothing, contain no
`unsafe` code and do no recursion. Their work is linear in the joints.

```kern
module demo
import "std/geometry"
import "std/linalg"
import "std/pose"
import "std/skeleton"

func still(x: f64) -> skeleton.Local {
    return skeleton.Local { translation: geometry.vec3(x, 0.0f64, 0.0f64), rotation: linalg.Quat.identity() }
}

func bend_elbow() -> Result[geometry.Vec3, pose.Error] {
    // a shoulder at the origin and an elbow 1 m along x
    joints := [skeleton.Joint { parent: -1i32, bind: still(0.0f64) }, skeleton.Joint { parent: 0i32, bind: still(1.0f64) }]
    var rest: [2]skeleton.Local = zero()
    var bent: [2]skeleton.Local = zero()
    var mixed: [2]skeleton.Local = zero()
    pose.rest_into(joints, rest)?
    pose.rest_into(joints, bent)?
    // a quarter turn about z
    bent[1usize].rotation = linalg.quat(0.0f64, 0.0f64, 1.0f64, 1.0f64)
    pose.blend_into(rest, bent, 1.0f64, mixed)?

    var inverse: [2]geometry.Transform = zero()
    var globals: [2]geometry.Transform = zero()
    match skeleton.bind_inverse_into(joints, inverse) {
        Ok(done) => { }
        Err(e) => return Err(pose.Error.Bind(e))
    }
    match skeleton.globals_into(joints, mixed, globals) {
        Ok(done) => { }
        Err(e) => return Err(pose.Error.Bind(e))
    }
    // where the wrist, at x = 2 when the mesh was made, is now
    return Ok(globals[1usize].compose(inverse[1usize]).point(geometry.vec3(2.0f64, 0.0f64, 0.0f64)))
}

func main() -> i32 {
    match bend_elbow() {
        Ok(wrist) => {
            expect(wrist.subtract(geometry.vec3(1.0f64, 1.0f64, 0.0f64)).length() < 0.000000000001f64)
            print_str("the wrist is above the elbow\n")
            return 0i32
        }
        Err(e) => return 1i32
    }
}
```

## Joints

A `Joint` has a `parent` and a `bind` transform. A pose is a slice of `Local`
transforms, one for each joint in the same order.

- Joint 0 is the root and alone has parent -1. Every other parent comes before
  its children. This rules out cycles and second roots.
- A `Local` rotates, then translates. It takes points from the joint's space to
  its parent's. The root's takes them to model space. There is no scale.
- `bind` is the local transform in the pose that the mesh was made in.
- Conventions are those of [`std/linalg`](linalg.md): column vectors,
  right-handed axes and quaternions in the order x, y, z, w.
- Rotations need not be unit quaternions. Any finite one but zero will do.

Where the whole character stands is not part of the skeleton. Apply that
transform to the results.

## Functions

| Function | Writes |
| --- | --- |
| `skeleton.validate(joints)` | Nothing. Checks the tree and bind transforms. |
| `skeleton.validate_locals(locals)` | Nothing. Checks the numbers of a pose. |
| `skeleton.globals_into(joints, locals, dst)` | The model-space transform of each joint. |
| `skeleton.bind_inverse_into(joints, dst)` | The inverse of each model-space bind transform. |
| `pose.rest_into(joints, dst)` | A copy of the bind transforms. |
| `pose.blend_into(from, to, factor, dst)` | A mixture, from `from` at 0 to `to` at 1. |
| `pose.blend_masked_into(from, to, factor, mask, dst)` | The same, with the factor of joint j multiplied by `mask[j]`. |

Compute the bind inverses once for a rig. They do not change with the pose.

To move the mesh, take each vertex through `globals[j].compose(inverse[j])`. At
rest this is the identity, up to rounding. For a hat or a tool held in a hand,
use `globals[j].compose(offset)` instead, without the inverse.

## Mixing

Translations follow a straight line and rotations the shorter arc, at constant
speed. `q` and `-q` are the same rotation and mix as such. Two rotations
half a turn apart have two equally short arcs, and rounding may decide
between them. Add a pose in between if that matters.

At a weight of exactly 0 or 1 the result is an exact copy, including the length
of the quaternion. In between it is a unit quaternion.

A joint with mask 0 keeps its transform from `from`, relative to its parent. If
its parent moves, it moves along. The source and destination of a mixture are
different slices, so mixing three poses takes one more buffer.

## Errors

`skeleton.Error` has the number of the first joint at fault where there is one.

| `skeleton.Error` | Meaning |
| --- | --- |
| `Empty`, `TooMany` | There are no joints, or more than `max_joints`, which is 256. |
| `Length` | The pose does not have one transform for each joint. |
| `Capacity` | `dst` is shorter than the joints. |
| `Parent(j)` | The parent is not -1 for joint 0, or not an earlier joint for another. |
| `Translation(j)` | A component is NaN or beyond `max_translation`. |
| `Rotation(j)` | The quaternion is zero, infinite or NaN. |

| `pose.Error` | Meaning |
| --- | --- |
| `Length` | The poses, or the mask, differ in length. |
| `Capacity` | `dst` is shorter than the pose. |
| `Factor`, `Mask(j)` | The factor, or a weight, is NaN or outside 0 to 1. |
| `Bind(e)`, `From(e)`, `To(e)` | The joints or a pose have the `skeleton.Error` inside. |

On an error `dst` is exactly as it was, so the last good pose stays usable. This
needs no spare buffer: all input is checked first, and nothing can fail after
that. A longer `dst` is fine. Its other elements are not written.

Equal lengths do not show that a pose belongs to a skeleton. That is yours to
know.

## Numerical limits

Arithmetic is `f64`. Translation components may be up to 1e30 in size, more than
the width of the observable universe in metres. With at most 256 joints, no
checked input can then overflow.

Rounding grows slowly along a chain. In the tests, which include 256 joints in
a row, no component is off by more than 1e-13 for transforms of about unit size.

The tests in [`tests/skeletal-animation/hierarchy`](../tests/skeletal-animation/hierarchy/)
compare native programs and wasm32 libraries with a separate matrix
calculation. To run them:

```sh
node --test tests/skeletal-animation/hierarchy/hierarchy.test.mjs
```
