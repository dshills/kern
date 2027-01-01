# Skeletal animation in Kern

**Proposal · 2027-01-01** · [Implementation plan](PLAN.md)

A Kern program should be able to pose a joint hierarchy, play and blend
motion, plant a foot on uneven ground and deform a continuous mesh. The
same program should run in native tests and a wasm32 browser scene. A
character's motion should survive a change of renderer.

The first demonstration is a bent, skinned elbow with a visible skeleton.
The acceptance scene is a deer walking uphill, stopping, looking around
and walking on. Both use original, redistributable assets. A rigid linkage
can use the same joint hierarchy without any skinning.

## Scope and decisions

- Kern owns time, poses, movement, constraints and picking semantics.
  The host handles input, resources and drawing. No compiler feature,
  C runtime entry, network service or GPU is required for pose evaluation.
- Start with rigid joints, linear blend skinning (LBS), explicit rigs and
  sampled clips. Support one skeleton per character with multiple meshes.
  Share immutable rig and clip data across independently posed characters.
- Keep a CPU reference usable on its own. First draw through the existing
  [scene protocol](../web-graphics/PROTOCOL.md). A later optional GPU path
  sends joint transforms instead of replacing every vertex each frame.
- Rig generation and motion synthesis are asset preparation tasks. A
  hand-authored clip, a procedural gait and a future generated clip must
  feed the same evaluator. No training, CUDA dependency or learned model
  ships in the initial runtime.

## R1 · Data and spaces

Use metres, seconds, radians, right-handed coordinates, +Y up and model
forward −Z. Convert source axes and units once during asset preparation.
Use column vectors, parent times child, quaternion order x, y, z, w and
active rotations. A local joint maps a point into its parent's space by
rotating then translating. The root maps into model space. Keep the
actor's world transform separate. Bake mesh placement into model-space
bind vertices and adjust inverse binds consistently.

| Proposed type | Contract |
| --- | --- |
| `skeleton.Local` | Translation as `geometry.Vec3`, rotation as `linalg.Quat`, both f64 |
| `skeleton.Joint` | Parent i32 and bind local. Joint 0 alone has parent −1. Every other parent is in [0, joint index). |
| `pose` buffers | One `skeleton.Local` and one model-space `geometry.Transform` per joint. |
| `skin.Influence4` | Four u16 joint indices and four f32 weights per vertex. Zero-fill unused slots. |
| `motion` tracks | Joint index, translation or rotation channel, interpolation mode and range into typed, flat key arrays. Times are f64 seconds. |
| Skin palette | One model-space bind-to-current transform per joint, shared across meshes with the same binding. |

Require at least one joint. The portable asset profile allows 256 joints
and four influences per vertex. Reject larger profiles explicitly. Labels
and source-to-runtime index maps live in tools. Reorder all dependent
streams together when sorting joints. Use explicit joint maps for clip
compatibility. Matching counts alone do not establish identity. Bind clips to a stable rig identifier covering joint order, parent indices and bind locals. Reject a mismatch before sampling.

Reject cycles, extra roots, bad ranges, nonfinite data, zero quaternions,
animated scale, shear and reflection at the runtime joint boundary.
Normalize nonzero rotations during preparation. A tool may bake constant
scale before validation. Verify supplied inverse binds against bind globals
after conversion. Report the offending joint if they disagree.

## R2 · Evaluation and memory

The proposed modules use ordinary Kern functions. Names below are API
targets, subject to implementation review. Reuse [linear algebra](../../docs/linalg.md),
[geometry](../../std/geometry.kern) and [animation](../../std/animation.kern).
Keep the import graph acyclic. Motion and IK consume skeleton types.
Skin consumes transforms and vertices without importing motion or IK.

| Module | Proposed operations | Work |
| --- | --- | --- |
| `std/skeleton` | `validate`, `bind_inverse_into`, `globals_into` | Linear in joints, iterative |
| `std/pose` | `rest_into`, `blend_into`, `blend_masked_into` | Linear in joints |
| `std/skin` | `validate`, `palette_into`, `deform_into` | Linear in joints plus active influences |
| `std/motion` | `validate_clip`, `sample_into`, `root_delta` | Rest copy plus binary search per track |
| `std/ik` | `solve_two_bone` | Constant work per chain, plus global refresh |

Inputs use `view[]`, destinations and scratch use caller-owned `edit[]`.
Do not return slices into temporaries. Report required counts before use.
A prepared character must step without heap allocation, recursion, large
stack copies or Wasm growth. Keep bind data immutable. Store mutable state
per actor, with scratch reusable between sequential evaluations.

Use typed `Result` failures for invalid topology, incompatible bindings,
invalid numbers, bad keys, bad weights, degenerate chains, unsupported
features and insufficient capacity. Check sizes and index arithmetic
before writing. On validation failure leave destinations untouched. On
arithmetic failure discard scratch and preserve the last published pose,
actor transform and scene. Commit only after the whole update succeeds.

Evaluate in this order on each time change.

1. Sample local poses from absolute clip times. Blend locals and compute
   actor movement once. Apply procedural local overrides.
2. Compute globals in parent order. Convert world targets into model
   space, solve constraints in declared order and refresh affected globals
   before the next constraint reads them.
3. Build the palette. Update deformation, bounds and pick data for the
   same pose revision. Submit changes together. A still, unchanged scene
   emits the 16-byte empty v1 frame after setup.

For joint j with local transform L, parent p, global G and bind global B:

```text
G[0] = L[0]
G[j] = G[p] × L[j]
P[j] = G[j] × inverse(B[j])
worldPoint = actorWorld × sum(weight[j] × P[j] × bindPoint)
```

At rest every palette entry is identity. Attach a rigid prop using
`actorWorld × G[j] × propOffset`, without the inverse bind. For example,
a child at (1,0,0) rotated +90° about Z takes a fully weighted bind point
(2,0,0) to (1,1,0). A 50/50 blend with a stationary root gives (1.5,0.5,0).
This fixture catches rotation about the wrong pivot and double placement.

## R3 · Deformation

Validate every index, including padding. Require finite, nonnegative
weights with sum within 1e-5 of one. Normalize by that sum. Reject zero
total weight. Tools combine duplicates, sort by descending weight with
lower joint index breaking ties, keep four, report discarded mass and
renormalize. Never silently assign a vertex to the root.

Always start from immutable bind vertices. Blend positions as points and
normals as rotated directions, then normalize normals. Transform tangents
as directions, remove their normal component, normalize and preserve
handedness. If a blended direction has length below 1e-6, use the
highest-weight joint's rotation on the bind direction. For a still
degenerate tangent use the coordinate axis least aligned with the final
normal, breaking ties X then Y then Z, projected onto its tangent plane.
Keep UVs, index order and seams unchanged. Apply the actor normal matrix
separately. Reject nonfinite f32 output before submission.

LBS can lose volume under twist. Include a 180° forearm twist in visual
tests. Evaluate dual-quaternion skinning separately against that example
after the baseline is measured.

## R4 · Motion and transitions

- Each clip has a positive finite duration and a declared rig binding.
  At most one track per joint and channel. Nonempty tracks have strictly
  increasing times within [0,duration]. Reject duplicate times. Missing
  channels use bind values. Hold first and last values outside their key
  span. A single key is constant.
- Support step and linear keys. At a key use its exact value. Between
  keys use the preceding step, vector lerp or shortest-arc
  `linalg.Quat.slerp`. Antipodal quaternions describe the same rotation.
  Reject other modes unless an offline tool resamples them explicitly.
- Clamp playback includes the final key. Loop playback uses
  `t − floor(t / duration) × duration`, including reverse playback.
  Seeking is independent of frame history. An explicit seek resets
  contact locks and the movement baseline without moving the actor.
- Blend in local space with a finite [0,1] factor multiplied by an
  optional per-joint mask in [0,1]. Use the same translation and rotation
  interpolation as sampling. Transition duration zero switches immediately.
  Freeze clocks and transition progress on pause. A changed target or
  explicit seek may still redraw.
- By default keep all root motion in the pose and leave the actor fixed. Optional extraction
  moves root XZ translation into the actor, preserving bind XZ, height and
  rotation in the pose. For root displacement d relative to time zero,
  accumulate `floor(t / duration) × d(duration) + d(wrappedTime)` in loop
  mode. Subtract the previous accumulated value, rotate by actor heading
  and apply once. During a fade blend the two interval deltas with the
  midpoint fade weight. Never blend absolute positions from unrelated
  clips. Test forward, reverse and multiple wraps in a single update.

## R5 · Contact and constraints

The first solver takes a direct three-joint chain, a model-space end
target and pole point. Preserve both segment lengths. Clamp target
distance to the reachable interval [abs(a−b), a+b] for lengths a,b.
Return reached or clamped plus residual distance. Reject zero-length
segments. For a coincident target keep the previous chain direction, or
the bind direction on first use. For a collinear pole use the previous
bend plane, then the bind plane, then a deterministic perpendicular.
Handle the equal-length fully folded case without dividing by zero.
Convert solved rotations back to parent-local space and preserve twist
with minimal swing. Leave unrelated joints unchanged.

The demo locks each planted hoof in world space between authored contact
events, releases on lift and blends into the next contact. Align the hoof
to the terrain normal after solving. Report unreachable contacts separately
from slip. A deer needs an articulated hock. Drive the extra segment from
the gait and solve the remaining two links against an offset ankle target.
Validate the actual hoof tip. Longer constrained chains are follow-up work.

## R6 · Rendering and interaction

**Baseline.** Reuse [scene.Writer](../../std/scene.kern) indexed geometry
replacement under stable IDs. Keep each independently deformed geometry
distinct. Use wasm32, the four scene exports and the shared Three.js host
in auto mode. Exercise the [direct renderer](../../examples/web-graphics/direct/README.md)
with the same scene. Keep v1's 16 MiB state and output limits and 64 MiB
retained payload budget. Size the mesh before deployment.

**Acceleration.** A later opt-in profile must define immutable influences,
mesh binding and replaceable palettes. Use three f32 rows of four values
per affine transform, explicitly packed from Kern's columns. Translation
occupies the fourth lane of each row. A 64-joint update therefore needs
3,072 bytes of matrix payload per actor. Keep the same shader math in
surface, depth and shadow passes. Unsupported hosts load the CPU variant
before playback. Never send unfamiliar records to a stock v1 or MET1 host.
Freeze any new wire layout in a reviewed protocol appendix before use.

**Visibility.** CPU deformation can use [BVH refitting](../../std/bvh.kern)
and [meshlet refitting](../../std/meshlet.kern). For GPU deformation,
precompute one bind-space box per joint enclosing all vertices it affects.
The enclosing AABB of all transformed boxes contains every convex blend.
Include a numerical margin and use conservative visibility when uncertain.
Pick against the displayed pose, using CPU deformation on demand for
candidate actors. Preserve node and instance identity. On device recovery
restore the last committed palette and binding without advancing time.

## R7 · Acceptance and boundaries

Run fixtures on native and wasm32 with both compiler drivers. Compare
f64 transforms to 1e-9 absolute per component for unit-scale fixtures,
f32 CPU positions to 1e-5 m and GPU positions to 1e-4 m. Compare rotations
by angular distance, allowing 1e-5 radians. Require finite unit normals
within 1e-4 and absolute tangent-normal dot at most 1e-4. Test cancellation
fallback separately. Bit identity across hardware is not required.

Require no new per-step Kern allocations, stable Wasm memory and stable
registry IDs through 10,000 updates. On reachable flat and ramp contacts
target at most 1 cm horizontal drift and 5 mm penetration during full
stance, excluding authored blend windows. Report maximum errors and
frame numbers. Require no missed visible geometry or stale picks against a previous pose.

Defer automatic rigging, unrestricted imports, cloth, ragdolls, learned
motion generation and crowd scheduling. Revisit them with measured
examples. The [Text2Motion project](https://github.com/bralani/text2motion)
inspired the separation of rig preparation, skinning and motion. No
external weights, datasets or code are required by this proposal.
