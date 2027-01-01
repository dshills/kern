# Prepare a skeletal asset for Kern

Start with a mesh in its bind pose, a named joint hierarchy and local
animation keys. Keep the bind mesh, rig and clips immutable. Each actor
needs its own clock, world transform and working buffers. The
[hinge example](#check-a-hinge-without-a-renderer) tests the whole path
with one vertex.

## Convert the bind pose

1. Convert the mesh, joints and keys together to metres, seconds and radians.
   Use right-handed axes, +Y up, forward −Z, column vectors and active
   rotations. Store quaternions as **x, y, z, w**. Reject nonfinite values
   and zero quaternions. Normalize rotations before export.
2. Bake mesh placement into model-space bind positions. Transform normals
   by the inverse transpose of the linear part and renormalize. If the
   conversion changes handedness, correct winding and tangent handedness.
   Bake constant scale consistently into geometry and offsets. Runtime
   joints support only rotation and translation. Reject animated scale,
   shear and reflections in joint transforms.
3. Number 1–256 joints with the sole root at index 0 and parent −1.
   Every other parent must precede its children. Reject unknown parents,
   cycles and duplicate names. Save the name-to-index map and use it for
   parents, inverse binds, weights, tracks, masks and attachments.
4. Each `skeleton.Local` rotates then translates into parent space. The
   root maps into model space. Given model-space bind transforms `B`,
   export `inverse(B[parent]) * B[child]` for each child. Leave the
   actor's world transform outside the rig.
5. Run `skeleton.validate(joints)` and compute model-space inverse binds
   once with `skeleton.bind_inverse_into(joints, inverse)`. If importing
   inverse binds that acted on mesh-local points, account for the baked
   mesh placement `M` by right-multiplying them by `inverse(M)` in the
   converted basis. Check `B[j] * inverse[j]` against identity for each
   supplied inverse. Report the joint name and index on disagreement.

For a rest test, call `pose.rest_into(joints, locals)`, then run the
[global transforms](../skeleton.md), palette and deformation steps below.
Check every palette entry, including joints with no weighted vertices.
Positions and normals should reproduce the bind mesh within rounding
error. A rest test alone cannot catch swapped weights because every
palette entry is then the identity.

## Pack one weight row per final vertex

Copy weights when splitting vertices at UV seams or hard edges. Remap
joint indices before calling `skin.prepare(indices, weights, len(joints))`
with u16 indices and f32 weights. It merges duplicate joints, keeps the
four heaviest (lower index wins ties) and normalizes them. Store the
returned `influence`. Inspect vertices with the largest `discarded`
fraction in bent poses and repaint if the silhouette changes.

Run `skin.validate(influences, len(joints))` and separately check that
the row count matches the final vertex count. All four indices must be
valid even at zero weight. Pad with joint 0 and weight 0. Weights must
be finite, nonnegative and sum to one within 1e-5. Fix unweighted
vertices at the source. Supply unit normals and, for normal maps, unit
tangents with handedness ±1.

## Export and check a clip

Try the [named fixture](../../tests/skeletal-animation/motion/authored.json)
from the repository root. The [converter](../../tools/skeletal-animation/convert.py)
expects runtime axes and units and emits JSON for inspection.

```sh
python3 tools/skeletal-animation/convert.py tests/skeletal-animation/motion/authored.json | python3 -m json.tool
```

Although `tip` appears first in the source, the output puts `root` at 0
and `tip` at 1. Two tip contributions of 0.25 become one of 0.5. The
converter reports discarded weight in source units. Its rig ID covers
ordered names, parents and normalized bind locals. Read the hexadecimal
ID directly as u64. Pass the loaded rig's ID independently of the clip's
ID so that a different rig with the same joint count fails validation.

- Give `motion.Clip` a positive finite duration. Export at most one
  `motion.Track` per joint and channel. Keys replace local translation
  or rotation. Missing channels retain their bind values.
- Set `first_time` and `first_value` independently. Each selects `count`
  elements from the flat f64 time stream and the appropriate Vec3 or
  quaternion stream. Times must increase strictly **within each track**
  and lie in [0, duration]. Use `motion.step` or `motion.linear`. Linear
  rotation follows the shorter arc. Add intermediate keys to specify
  the direction of a half turn or preserve a longer spin.
- Run `motion.validate_clip` before sampling and after any edit. Sampling
  relies on validated key contents. For a loop, inspect the seam with
  looping disabled first. Looping wraps the exact end back to zero.

## Check a hinge without a renderer

The hinge sits at x = 1. A point at x = 2 swings to x = 0 after a half
turn about Z. Give the hinge three quarters of the weight and the fixed
root the rest. The blended point should finish at x = 0.5. The first
sample checks the bind pose, the second checks the pivot and weights.
The rig ID is a placeholder for this self-contained example.

```kern
module hinge
import "std/geometry"
import "std/linalg"
import "std/motion"
import "std/scene"
import "std/skeleton"
import "std/skin"

func main() -> i32 {
    origin := geometry.vec3(0.0f64, 0.0f64, 0.0f64)
    pivot := geometry.vec3(1.0f64, 0.0f64, 0.0f64)
    identity := linalg.Quat.identity()
    joints := [
        skeleton.Joint { parent: -1i32, bind: skeleton.Local { translation: origin, rotation: identity } },
        skeleton.Joint { parent: 0i32, bind: skeleton.Local { translation: pivot, rotation: identity } }
    ]
    var inverse: [2]geometry.Transform = zero()
    match skeleton.bind_inverse_into(joints, inverse) {
        Ok(done) => { }
        Err(e) => return 1i32
    }
    bind := [scene.vertex(scene.xyz(2.0f32, 0.0f32, 0.0f32), scene.xyz(0.0f32, 0.0f32, 1.0f32))]
    weights := [skin.Influence4 { joints: [1u16, 0u16, 0u16, 0u16], weights: [0.75f32, 0.25f32, 0.0f32, 0.0f32] }]
    rig := 42u64
    clip := motion.Clip { rig: rig, joints: 2usize, duration: 1.0f64 }
    tracks := [motion.Track { joint: 1usize, channel: motion.rotation, mode: motion.linear,
                              first_time: 0usize, first_value: 0usize, count: 2usize }]
    times := [0.0f64, 1.0f64]
    vectors := [origin] // unused by the rotation track
    rotations := [identity, linalg.quat(0.0f64, 0.0f64, 1.0f64, 0.0f64)]
    match motion.validate_clip(clip, rig, len(joints), tracks, times, vectors, rotations) {
        Ok(done) => { }
        Err(e) => return 2i32
    }

    var locals: [2]skeleton.Local = zero()
    var globals: [2]geometry.Transform = zero()
    var palette: [2]geometry.Transform = zero()
    var posed: [1]scene.Vertex = zero()
    expected := [2.0f32, 0.5f32]
    for i in 0usize..2usize {
        match motion.sample_into(clip, rig, joints, tracks, times, vectors, rotations,
                                 times[i], false, false, locals) {
            Ok(done) => { }
            Err(e) => return 3i32
        }
        match skeleton.globals_into(joints, locals, globals) {
            Ok(done) => { }
            Err(e) => return 4i32
        }
        match skin.palette_into(globals, inverse, palette) {
            Ok(done) => { }
            Err(e) => return 5i32
        }
        match skin.deform_into(bind, weights, palette, posed) {
            Ok(done) => { }
            Err(e) => return 6i32
        }
        expect(posed[0usize].position == scene.xyz(expected[i], 0.0f32, 0.0f32))
    }
    print_str("hinge passed\n")
    return 0i32
}
```

Save the block as `hinge.kern` and run these commands from the repository
root with the path to that file. A successful run prints `hinge passed`.

```sh
tmp=$(mktemp -d)
go run ./cmd/kern build -o "$tmp/hinge" hinge.kern
"$tmp/hinge"
```

The two flags after the sample time disable looping and root extraction.
Exit codes 1–6 identify the failed call in order. In an importer, retain
the error payload as well. For example, `motion.Error.BadKey` carries the flat
time index. The exact position comparisons here use binary fractions
and axis-aligned endpoints. Use tolerances for arbitrary assets.

## Qualify the moving mesh

- Scrub one joint at a time. A point on the pivot should stay fixed
  when only that joint rotates. A rigid attachment uses
  `globals[j].compose(offset)`. A skinned vertex uses the palette
  `globals[j] * inverse[j]`. Share it across meshes with the same bind.
- Always deform from the original vertices. For normal maps follow with
  `skin.deform_tangents_into(tangents, influences, palette, posed, dst)`.
  Refresh bounds and picking data separately. Inspect extreme twists
  under side lighting. [Linear blending](../skin.md) loses volume and
  can collapse a 50/50 ring at 180°. Distribute twist over more joints.
- For locomotion, either leave travel in the root or enable extraction
  and apply `motion.root_delta` through `motion.world_delta` once per
  interval. Keep the clock unwrapped. Check for double travel, sliding
  feet and jumps at loop boundaries. See [motion](../motion.md) for
  crossfades and [IK](../ik.md) for planted feet.
- Sample and blend into scratch buffers, refresh globals after local
  corrections, and publish the pose, clock and actor placement together
  only when every step succeeds. Keep the last good frame on error.
