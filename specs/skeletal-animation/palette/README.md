# PAL1 · Skeletal palette transport

**P6 protocol appendix.** Reviewed addition to [scene v1](../../web-graphics/PROTOCOL.md)
for [R3 and R6](../SPEC.md). PAL1 uses an explicit opt-in session. The [P5 measurement gate](../PLAN.md) still applies. The unit of
animation is an actor's palette. Geometry and influences can outlive any
one actor. A pose update names no mesh and carries no vertex data.

## Selection and framing

Package separate wasm32 CPU and accelerated variants from the same rig,
clips and mesh. Before instantiation the loader must have explicit opt-in,
a matching PAL1 module descriptor, a PAL1-aware session and a qualified
direct backend with sufficient limits for the asset (including vertex
storage or float texture fetch, attributes, bindings and all render passes).
The descriptor must cover the union of reachable features, including
later replacements. Check each backend independently for geometry layouts,
influence formats, material and lighting modes, textures, model assets,
environment, picking, depth, every enabled shadow configuration and their
combinations. Require matching deformation in every position-consuming
pass. Reject bind-only substitutes and silently dropped features. Current
[direct](../../../examples/web-graphics/direct/README.md) support excludes
model assets, drawn normal maps and HDR environments. The experimental
WebGPU and WebGL 2 paths render PAL1 fixtures. The renderer factory accepts
an asynchronous `qualify(renderer)` callback to test each backend before
use. Throw to reject the candidate. Auto mode then tries the next backend
on a fresh canvas. The loader owns the decision to use CPU v1 if both fail.
A valid wire record does not qualify a backend. Recheck actual resources
and final draw combinations per frame. Undeclared or unsupported use after
selection fails preflight. Before selection, if any gate fails,
select ordinary CPU v1 from setup. If unavailable, fail before
playback. Stock Three.js stays on CPU. Never probe support by stepping
the accelerated module. After instantiation verify exports and version
before setup. A mismatch is a load error. Switching variants requires a
fresh session.

| Session selection | scene_version() | Input | Output |
|---|---:|---|---|
| Absent | 1 | v1, 80 bytes | KSCN 1 |
| MET1 | 2 | 16-byte command + v1 | 96-byte summary + KSCN 1 |
| ORB1 | 3 | 16-byte controls + v1 | 384-byte telemetry + KSCN 1 |
| Explicit `profile: 'PAL1'` | 4 | v1, 80 bytes | KSCN 4 |

Version 3 is already taken in [scene-session.mjs](../../../examples/web-graphics/scene-session.mjs).
Reject unknown or combined profiles. Use the four v1 functions and memory,
no control setter. PAL1 is the selector, never a byte prefix. A distinct
KSCN version keeps even empty frames unambiguous. A single ordered stream
allows references and removals across old and new kinds in one transaction.

All scalars are little-endian, u32 unless specified. At byte offsets
0/4/8/12 the frame has literal ASCII KSCN, 4, total returned bytes including
header, record count. Empty is 16 bytes. Each record has opcode, total
record bytes including header, subject ID, zero at the same relative offsets.
Records follow contiguously, four-byte aligned, with no implicit padding,
pointers or trailing bytes. Inherit v1 ops 1–17 and all v1 validation and
lifetime rules except the explicit extensions below.

## Records

Offsets are decimal bytes from the **record start**. J is 1–256 inclusive.
A rig key is two words, low then high, jointly nonzero. Asset preparation
assigns a stable key for the ordered hierarchy and bind locals, rejects
collisions between distinct rigs and verifies clip compatibility before
sampling. The host compares both words exactly. Counts alone cannot do this.

| Op | Subject | Fields at byte offsets | Exact bytes |
|---:|---|---|---:|
| 18 | New skin | 16 geometry ID, 20 V, 24 J, 28 rig low, 32 rig high, 36 V influences | 36 + 24V |
| 19 | New palette | 16 actor group ID, 20 J, 24 rig low, 28 rig high, 32 J transforms | 32 + 48J |
| 20 | New skinned mesh | 16 actor group ID, 20 skin ID, 24 palette ID, 28 material ID | 32 |
| 21 | Live palette | 16 original J, 20 J transforms | 20 + 48J |

**Influence.** V must equal the referenced indexed geometry's vertex count
(ops 2/13/14, at least 3), in vertex order including duplicates at seams.
The frame limit also bounds V to floor((16777216 − 16 − 36)/24) for op 18.
Each 24-byte entry has four u16 joint indices at 0/2/4/6 and four f32
weights at 8/12/16/20. Check every index below J, including unused lanes.
Require finite nonnegative weights with absolute sum error at most 1e−5
using f64 accumulation. Divide by the sum before use. Emit combined,
positive lanes first, descending by weight, ties by ascending index.
Require distinct active indices in that order and zero index and weight
in remaining lanes. After R3 reduction and normalization narrow each
weight independently, canonicalize zeros to padding and re-sort surviving
pairs by packed weight then index. Recheck the sum. Use the first active
lane for fallback even if the pre-pack ranking differed. Reject malformed
streams without sorting or dropping influences on receipt.

**Transform.** One model-space current global × inverse bind per joint
in rig order. For [Kern columns](../../../std/geometry.kern) X, Y, Z and
origin T, store these three consecutive f32 vec4 rows at 0, 16 and 32.

```
X.x  Y.x  Z.x  T.x
X.y  Y.y  Z.y  T.y
X.z  Y.z  Z.z  T.z
```

The last row is implicitly (0,0,0,1). This differs from v1 instance
matrices. Require finite lanes and test decoded columns in f64 as in
[std/skin](../../../std/skin.kern). Each squared axis length differs from
one by at most 1e−5, absolute pairwise dots are at most 1e−5 and
(X cross Y) dot Z is positive. Pack explicitly and validate after narrowing.
Use row dots with (p,1) for points and (d,0) for directions. Follow R3 for
blending, normalization, cancellation fallback and tangent handedness.
Reject nonfinite f32 results before submission. Apply actor world and
normal transforms separately, once. Surface, depth and shadows share the
same pose. Op 21 replaces the entire array. Allow only one write per
palette ID per frame including creation. No ranges or implicit rest reset.

## References and teardown

Use v1's single nonzero subject namespace and issued-ID history. Resolve
each edge to an earlier live object in the shadow registry. Ops 18–20
create fresh IDs only. Op 21 changes neither references nor rig identity.

* A skin holds its geometry. Block all geometry replacements, even with
  identical counts, until the last skin referencing it is removed. Ordinary
  meshes may still read that bind geometry. Multiple skins can use it.
* A palette holds its actor group (op 1, never root). Allow one live
  palette per actor group. Two actors with identical rigs still require
  distinct groups and palettes. Unused palettes retain their owner edge.
* A skinned mesh is an identity-local leaf child of that group. It holds
  its skin, palette and material. Require matching palette owner, rig key
  and J. Resolve geometry through the skin. Apply v1 final material/UV
  checks to that geometry too. Multiple parts of one actor may share its
  palette with different skins. Place the actor with op 6 on the group.
  Reject ops 6 and 12 on the leaf. Return its own mesh ID and instance
  0xffffffff for picks. Keep ordinary instance semantics unchanged.
* Op 11 removes only unreferenced live subjects and releases outgoing
  edges immediately in the shadow. Remove leaves before palettes, palettes
  before owner groups, and the last user before a shared skin, material
  or geometry. No cascading removal or ID recycling. To rebind, remove
  and recreate the leaf with a fresh ID. Session disposal releases all
  remaining resources after last use.

## Limits, commit and failure

Keep 16 MiB each for state and output (minimum output 16 bytes), separate
16-byte-aligned state/input/output ranges, fixed memory after allocation,
depth 64 edges, 65,535 issued IDs per session and 65,535 records per step.
Check returned range, capacity, alignment, counts, products and exact
lengths without wrap before allocation or reading arrays. Reject unknown
ops, invalid reserved words and bad references. At each record enforce
64 MiB (67,108,864 bytes) in aggregate on the staged live set.

| Live resource | Retained payload bytes per resource ID |
|---|---:|
| Geometry | V × (24, 32 or 48) + 4I |
| Instance matrices | 64N |
| Environment / normal texture | 12WH / sum of 4wh over mip levels |
| Skin | 24V |
| Palette | 48J |

Count arrays once regardless of fan-out. Replacement charges new minus
old, removal subtracts the old charge. Fixed headers, IDs and edges add
no payload charge. Budget actual peak host copies, staging, bounds,
pick scratch, GPU alignment and in-flight allocations separately and
report them alongside packaged assets. A successful payload check does
not guarantee device capacity.

## Preflight and publication

1. Capture one committed revision. Copy changed arrays out of Wasm. Op 21
   creates a fresh immutable palette value with a unique revision token,
   even for equal bytes. Keep the ID stable. Never patch a published array,
   binding, GPU slot or cached map in place while observable. Resolve
   every surviving leaf against the final palette, including unchanged
   leaves. Retain the old snapshot while displayed or in flight.
2. Before commit validate the final graph, camera, world transforms,
   materials, capabilities and finite bounds below. Build the candidate
   draw list, derived state and pass plans. Check limits, reserve peak
   storage, prepare pipelines, bindings and isolated upload destinations
   and complete fallible preparation before publication. No writes to
   live resources or presentation during preflight.
3. At a frame boundary compare the base revision again. Reject stale
   work. Publish the entire prepared CPU snapshot and resource references
   atomically. A failed preparation cannot leave a partial commit.
   Submit that revision only. Advance the displayed snapshot and its
   camera and pick state together on successful presentation. Serialize
   steps through presentation. Retire resources after last use.

On −1/−2/−3 (capacity/input/application), other invalid returns, traps,
buffer changes, invalid frames, stale commits or preflight failure,
discard staging and stop the session. Report phase, record offset and ID
when available. Preserve the prior arrays, ID history, edges, charges,
bounds, maps and picks. Never retry a step because Wasm state may have
advanced. Restart from setup.

A submission or presentation failure **after commit** leaves the new CPU
revision committed. Do not roll it back or claim the device showed it.
Stop stepping, presentation and picking, drop pending picks, report the
failure and invalidate device caches including partially written maps.
Commands may already have run. For recoverable device loss requalify the
backend and rebuild all resources from the last committed CPU revision,
including shared bindings and each actor's palette. Redraw without stepping
time and resume only after successful presentation. Otherwise terminate
and require fresh setup. Inject failures before commit and after commit
on single to require recovery sources setup and single respectively
(the former is a retained snapshot check, not permission to resume Wasm).

### Finite admission

Finite lanes and a finite final f64 answer are insufficient. Require a
conservative proof for the actual f32 evaluation paths before commit,
including separate multiply/add as well as contraction and permitted
reassociation. Use outward-rounded intervals including f32 rounding at
each operation, or a tighter proven enclosure. Reject if any intermediate
can exceed finite f32 range, or a divisor or normalization length can
vanish. Account for backend flush-to-zero. Guard cancellation before
inverse length, including the fallback and tangent projection branches.
If an interval straddles a branch threshold, bound both reachable paths
under their guards or refine. An inconclusive proof fails admission.

For example start with per-joint absolute bind extents. Bound each row
by the sum of absolute products plus absolute translation for points,
rounding bounds up through products and partial sums. Bound normalized
weights and weighted partial sums, direction dots, squared lengths,
cross products, world composition, normal matrix construction, world
and camera/light projection, depth conversion and padded bounds too.
Use all active influences and include any padding arithmetic actually
executed by shaders. Recheck dependencies on placement, camera or light
changes even without op 21. A cheap box proof may refine per vertex.
Conservative visibility is no substitute for finite arithmetic.

### Derived state and display

Build immutable bind boxes once per skin, shared across actors and parts.
Include each vertex in every positive-weight joint box, skip empty boxes.
For each (skin, palette revision) enclose all eight transformed corners
of each box in one model AABB. Convex blends lie inside in exact arithmetic.
Expand outward by the proven rounding error including weight normalization,
then transform conservatively to world with further rounding margin.
Key world data by leaf and full ancestor world revision as well. Op 6 on
any ancestor invalidates descendant world boxes, culling, light fitting,
caster data and world pick acceleration even with the same palette.
Op 21 invalidates every dependent part, leaving other actors independent.
Keep uncertain finite candidates visible to both camera and lights.

Use posed bounds in [shadow fitting](../../../examples/web-graphics/direct/shadow.mjs)
and caster selection, including off-camera casters. Extend mapContent and
sameContent with skin identity and palette revision for each op 20 caster
alongside geometry, world, caster membership and light projection/depth.
Even identical fitted bounds and unchanged bind arrays cannot justify
reuse across poses. Refit and redraw affected maps for every light.

Extend [picking](../../../examples/web-graphics/direct/pick.mjs) traversal
to op 20. Pin the last presented snapshot. Broad-phase against its posed
boxes, then CPU-deform candidate indexed triangles from bind data with
that palette and placement. Never use bind-only geometry caches. Key
refits and scratch results by the same dependencies. Compare against
ordinary draws with v1 front-face, inclusive camera-plane, nearest and
tie rules. Return the leaf ID, never the group, skin or palette.
The [session input check](../../../examples/web-graphics/scene-session.mjs)
must accept a live op 20 leaf with instance 0xffffffff in PAL1 only.
Test a hit through the following scene step as well as the renderer.

## Golden frames

Run locally from this directory with Node, no dependencies.

```sh
node --test golden.test.mjs
# Intentional regeneration only
node generate.mjs --write
node --test golden.test.mjs
```

Each [binary](golden/) is a complete returned range. Replay the positive
sequence in order. All IDs below are decimal.

| File stem | Bytes | Retained after commit | Expected result |
|---|---:|---:|---|
| setup | 6688 | 6300 | Camera 1, triangle 2 (84 bytes), material 3, skin 4 (72 bytes), groups 10/20, palettes 11/21 at rest, leaves 12/22. Group 20 translated +3 X. |
| single | 3108 | 6300 | Only palette 11 changes. 16 frame + 16 record + 4 count + 3072 matrix bytes. |
| swap | 6200 | 6300 | Restore 11 and move 21 in one commit. |
| retire | 64 | 3228 | Remove 12, 11, 10. Actor 20 still draws with the moved pose. |
| release | 112 | 0 | Remove 22, 21, 20, 4, 2, 3. Camera remains. |

In single, joint 1 rotates +90° about Z around (1,0,0). Vertex 1 moves
from (2,0,0) to (1,1,0). Vertex 2 blends (1,2,0) and (−1,0,0) equally
to (0,1,0). Actor 20's vertex 1 remains at world (5,0,0) until swap,
then becomes (4,1,0).

Start each bad-setup case empty. For each other bad case in this table use a fresh
committed setup. Expect terminal rejection and unchanged committed state.

| bad- suffix | Reason |
|---|---|
| setup-padding / setup-weight / setup-rig | Joint 64 in unused lane / zero sum / palette key 43 against skin key 42 |
| owner / palette / geometry | Cross-actor palette / referenced palette removal / locked geometry replacement |
| length / short / count | Wrong record size / missing last f32 with adjusted frame length / J = 0xffffffff |
| reflection / nan | Negative determinant / nonfinite translation |
| duplicate / remove | Second write to 11 / removal of referenced skin 4 after valid movement of 11 |

In both multi-record failures palette 11 must remain at rest. Rebuild
from that snapshot to test recovery.

### Additional independent branches

* From setup, share adds skin 30 on geometry 2 and leaf 31 on palette 11
  (6372 retained bytes). Single must move both 12 and 31, leave 22 at rest
  and pick 12 on a tie. Unshare releases 31 then 30. Continue with swap,
  retire and release. Separately after setup + share, bad-share-release
  removes 12 then attempts to remove 11 while 31 holds it. Reject both
  edits and retain both leaves.
* From fresh setup each time, reject bad-group (palette still holds group
  after leaf removal), bad-second (second palette on group 10), bad-map
  (mapped leaf on op 2 lacks UVs) and bad-world (joint 1 translates by
  maximum f32 M, then world computes 2M − M, overflowing the product).
  Check bad-map structurally with map capability enabled.
* Start lit from empty, independently of setup. Its source weights for
  joints 0 and 1 are 0.5 ∓ 2⁻²⁷ respectively. Both narrow to 0.5.
  Require order 0,1. Reject bad-lit-tie from empty for reversing the first
  pair only. From lit, optional lit-map replaces 12 with 13 using mapped
  material 41 and texture 40. Require CPU selection for that package
  unless mapped skinned draws are qualified. Test the plain branch below
  without lit-map.

### Lit probes

Replay lit → lit-pose → lit-parent with a square viewport, diffuse shading
and a hard directional shadow along −Z. Receiver 7 at z = −3 spans the
whole test. Use sufficient resolution (e.g. 2048²) and small bias.
Both active joints rotate about Y with cosine 0.6 and sine 0.8 and
translate +3 X. The rest triangle (0,0,0), (2,0,0), (0,1,0) becomes
(3,0,0), (4.2,0,−1.6), (3,1,0), wholly beyond bind X. Normal +Z becomes
(0.8,0,0.6), tangent +X becomes (0.6,0,−0.8), w remains −1 and increasing
v stays −Y. The diffuse cosine drops from 1 to 0.6. Only ancestor 8
moves in lit-parent (−3 X), preserving the tilted basis.

A and B have (x,y) = (0.4,0.2) and (3.4,0.2). Pick from (2,0,10)
through each at z = 0. Independently inspect direct light visibility on
the receiver at those XY coordinates, even where hidden from the eye.

| Frame | Pick A / B (instance 0xffffffff) | Receiver A / B |
|---|---|---|
| lit | 12 / 7 | shadow / lit |
| lit-pose | 7 / 12 | lit / shadow |
| lit-parent | 12 / 7 | shadow / lit |

### Evidence boundary

The Node tests compare generated bytes, inspect selected fields and
edges, exercise stock v1 rejection and v1 prefixes, and calculate analytic
triangle coverage and basis expectations. These are golden inputs and
oracles only. They do **not** execute PAL1 validation, transactions,
failure injection, culling, shading, map reuse, picking or recovery.
Require separate writer, host and real backend runs against these
expectations before claiming runtime support.
