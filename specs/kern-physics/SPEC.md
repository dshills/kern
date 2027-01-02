# Kern Physics

**Design proposal · 2027-01-01** · [Implementation plan](PLAN.md) · [Runnable experiment](probe/README.md)

A program should be able to import one spring law, evaluate it on two
positions and pay for that calculation alone. A larger program should be
able to assemble the same calculation into a bridge that breaks under load,
measure the failure, replay it and draw it with Kern Render. Both programs
own their data and control flow.

**Zero cost means zero avoidable abstraction overhead.** Integration,
validation, contact searches and storage have real costs. Every public
operation must say who pays them, how much storage it needs and what happens
when it fails. This is an acceptance requirement awaiting measurement.

## Scope and dependency direction

The first release covers point masses in 3D, axial elastic links with
irreversible tensile failure, connectivity and a reproducible example
driver. A ring and a supported panel must both work before promoting the
shared functions. A flying fragment is initially a group of connected
points. Turning it into a rigid body changes the model and requires an
explicit conversion.

| Layer | Proposed responsibility | Dependencies and exclusions |
| --- | --- | --- |
| `std/dynamics` | Linear kick, drift and point integration | [geometry](../../std/geometry.kern), scalar math. No fracture or clock |
| `std/fracture` | Axial law, failure decision and ordered bond passes | Geometry and scalar math. No graph traversal or presentation |
| [std/graph](../../std/graph.kern) | Caller-buffer undirected components | Integer IDs only. No positions, masses or fracture types |
| Physics Lab in `examples/physics-lab` | Assembly, sizing, commands, checkpoints, diagnostics, optional drawing | Composes the three modules. Remains application code initially |
| Subsequent independent modules | `std/collision`, `std/rigid`, particle neighbors, grid solvers | Promote separately on evidence of reuse |

Names and signatures are proposals. Prototype in ordinary Kern modules.
Avoid an umbrella import, global world, entity registry, implicit scheduler,
runtime type dispatch or compulsory buffer owner. Core kernels must compile
freestanding for native and wasm32 without clocks, files, threads, device
APIs, JS callbacks or a renderer. Test wasm64 as an additional target.
[Scene](../../std/scene.kern) and [render](../../std/render.kern) are consumers.
No language, compiler ABI or scene packet changes are prerequisites.

## State and ownership

Use SI metres, seconds, kilograms, newtons, joules and radians. Positions
are right-handed world-space `geometry.Vec3` in f64. Lab scenes use +Y up.
Gravity is a supplied acceleration. There is no implicit ground, gravity,
drag, damping, unit conversion or random noise.

* Node IDs and link IDs are dense zero-based indices, stable for a model's
  lifetime. A removed link keeps its slot. A topology edit starts a new
  model revision. Multiple physical springs can join the same pair.
* Caller-owned immutable arrays contain mass, a fixed flag per node, and
  links in stable ID order. Each link has two distinct in-range endpoints,
  positive rest length, positive stiffness and nonnegative tensile strain
  limit. All scalar inputs must be finite. Fixed points have positive mass,
  zero velocity and constant position. They still participate in connectivity.
* A committed state holds positions, velocities and one broken flag per link.
  Fresh models start at rest lengths with intact links. Initial velocities
  may be nonzero on free nodes. To start prestressed, validate all live links
  below or at their threshold, then compute initial forces. Reject an
  overstrained initial model. Loading a checkpoint preserves damage.
* Commands specify impulses in N·s at the beginning of a step and forces in
  N held for that step. Apply impulses only to free nodes. Sum loads in
  command order. Fixed loads contribute to support reactions. Store seed
  and sampled parameters with the model. No RNG draws inside the bond law.
* The caller supplies disjoint mutable spans and keeps inputs stable through
  the call. No references escape. Public checked functions accept ordinary
  slices. A prepared path may reuse validated constants and endpoint data
  only while bound to the same immutable revision. A caller-supplied boolean
  cannot certify validation. If Kern cannot enforce the binding, keep index
  checks or use an owned, validated copy with explicit construction costs.

### Interface sketches

These are design signatures, not declarations shipped today. Use small
value returns for one interaction and borrowed spans for batches.

```kern
// dynamics
func kick(v: geometry.Vec3, acceleration: geometry.Vec3, seconds: f64) -> geometry.Vec3
func drift(p: geometry.Vec3, velocity: geometry.Vec3, seconds: f64) -> geometry.Vec3

// fracture
struct Link {
    a: usize
    b: usize
    rest: f64
    stiffness: f64
    limit: f64
}
func validate(nodes: usize, links: view[]Link) -> Result[(), Error]
func forces_into(p: view[]geometry.Vec3, links: view[]Link, broken: view[]bool,
                 force: edit[]geometry.Vec3) -> Result[(), Error]
func damage_into(p: view[]geometry.Vec3, links: view[]Link, before: view[]bool,
                 after: edit[]bool) -> Result[usize, Error]

// graph
func components_into(nodes: usize, a: view[]usize, b: view[]usize,
                     labels: edit[]usize, parent: edit[]usize,
                     size: edit[]usize) -> Result[usize, ComponentErr]
```

Expose scalar extension, threshold and force calculations independently.
The two batch passes can share a fused implementation after measuring
the cost of repeating a length calculation. Keep the simple version as
the reference. Forces overwrite the first N slots with internal forces
including those on supports. Damage writes M flags and returns new break
count. Compute events and energy in separate opt-in passes over old and
new flags and candidate positions. The default path never writes an event,
sums energy, copies a pose for display or rebuilds components.

### Capacity and failure

For N points, M links and L surviving links, the reference Lab step uses
two state banks of N positions, N velocities and M flags each, plus one
reusable N-vector force buffer. That is 5N vectors and 2M flags excluding
inputs. Optional dense external loads add N vectors. A full event buffer
needs M records per step, or count changes first and reserve exactly B
records. Connectivity needs two L-index endpoint spans compacted by the
caller plus N labels and 2N scratch indices. Reserve for L = M to avoid
resizing. Component masses need N scalars indexed by label. Publish byte
counts using target sizes and alignment, with checked additions and
multiplications before indexing. No variable-size stack temporaries.

Check shape and capacity first, then constants and indices, dynamic inputs
and arithmetic in ascending ID order. Report error kind, stage and offending
ID where applicable, or buffer name and required count. Distinguish bad
shape, size overflow, insufficient capacity, invalid parameter, bad endpoint,
nonfinite value and coincident live endpoints. A broken link needs no
direction. Reject zero or numerically unrepresentable live lengths, never
invent a force direction. Pure kick and drift follow floating-point arithmetic.
The checked driver rejects nonfinite intermediates and results.

Preflight errors leave all outputs untouched. After computation starts,
scratch and explicitly designated candidate spans may be partially written
on numerical failure. The committed bank, tick, command cursor, accumulated
totals and published event stream remain unchanged. Validate optional output
capacity before publication. Publish by swapping bank roles and advancing
the tick once. Returned counts delimit initialized prefixes. Preserve extra
capacity. Never silently truncate, heal damage or retry with a changed dt.

## Reference step

For step t → t+1, h is a fixed positive finite number of seconds. The
driver uses velocity Verlet for position-dependent forces.

1. Consume commands for t in sequence order into candidates. Apply each
   impulse J as Δv = J/m. Compute old internal forces from committed positions
   and live links. Add the step's external force and m times gravity.
2. For free points compute v½ = v + h F(old)/(2m), then x′ = x + h v½.
   Hold supports fixed. No link sees a partially drifted configuration.
3. For each live link, d = x′[b] − x′[a], length ℓ = |d|, extension
   e = ℓ − rest. Break exactly when e > limit × rest. Equality survives.
   Compression carries load and never causes failure. All decisions see
   the same positions. A failed link contributes no new force.
4. For each survivor, add d × (stiffness × e / ℓ) to a and its negative
   to b, in link order. Reapply the same step loads. Finish the second
   half kick from v½. Recompute the old force next step unless a proven
   cache preserves the same result when loads change.
5. Optionally emit one record per new break ordered by link ID, stamped
   t+1 with endpoints, extension and released elastic energy ½ k e².
   Count this energy once as dissipation. There is no extra impulse.
   Commit only after all requested passes succeed.

This is a sampled threshold law. Break time resolution is h. A transient
peak between samples may be missed. No material calibration, crack surface
generation, bending resistance, self-contact or safety prediction is implied.
For a linear unstressed spring network, estimate a conservative frequency
bound from max over free nodes of 2 Σ incident k / m. Its square root
bounds angular frequency. Use hω well below 2 and verify by refinement.
This estimate does not certify nonlinear motion or contact stability.

### Connectivity and observation

Build components at initialization and on damage or topology changes when
requested. Union surviving undirected endpoints by size with path compression.
Reuse labels to reduce each root to its minimum member ID, then label every
node. Return the number of roots. Isolates label themselves. Empty input
returns zero. Parallel edges, self edges in the generic graph and reordered
edges leave labels unchanged. Existing allocating, merge-only
`graph.DisjointSets` cannot remove links. Rebuilding costs
O((N + L) α(N)) time and O(N) scratch beyond the endpoints and labels.
Sum masses by ascending node ID. Separately mark groups containing supports
so detached mass excludes anchored groups.

For diagnostics track K, live elastic U, cumulative broken energy D and
external work W. With gravity treated as a load, report
(K + U + D) − (K₀ + U₀ + D₀) − W. W includes constant load dot displacement
and the kinetic energy change at each impulse. Fixed supports do zero work.
Include support impulse from the negative half-step weighted sum of total
forces on fixed points when checking momentum. Report absolute residuals
and normalize by a declared positive energy scale. Avoid division by zero
at rest. Track first break, final mask, component count, largest mass and
anchored mass alongside energy. Measurement is optional and must never
affect subsequent state.

## Reproducibility and presentation

The Lab driver owns a u64 completed-step counter, rational step duration
converted once to f64, and immutable commands ordered by (tick, sequence).
Reject duplicates, past commands, invalid IDs and counter overflow. A
presentation frame may advance zero or many steps. Interactive catch-up
has a work cap and reports remaining debt. Offline capture executes every
required step. Neither mode changes h or silently drops commands.

Checkpoint at a committed boundary. Encode version, solver and model
revision, unit convention, step ratio, tick, command stream identity and
cursor, immutable inputs or their exact reference, positions, velocities,
damage, sampled parameters and any future-affecting RNG, cache or warm-start
state. Preserve requested cumulative diagnostics for seamless reports.
Use explicit little-endian fixed-width fields, u64 counts checked against
target usize, IEEE f64 bits and 0/1 flags. Reject incompatible, truncated,
nonfinite or inconsistent snapshots before replacing state. Never dump
native struct padding or pointers.

Require identical committed state and event order for the same build,
target, floating-point mode, inputs and operation order. Cross-target
checks use declared tolerances and exact discrete outcomes on stable cases.
Report threshold-sensitive disagreements separately. Future parallel work
must preserve reduction order or advertise a separate reproducibility mode.

A viewer reads previous and current poses, interpolates continuous positions
and switches damage at its actual tick. Picking schedules a future command.
Rendering never writes positions back. Batch persistent point and link
instances, check scene capacity before encoding, and measure matrix upload
separately from simulation. Headless runs require no scene objects. Keep
camera, frame pacing, export and rewind UI in the example.

## Evidence and limits

The [reference probe](probe/README.md) uses 64 unit masses on a unit circle
with outward 1 m/s initial velocity, 10,000 N/m links, seeded strain limits
and no external forces. At 0.4 s with 0.25 ms steps the two compiler paths
reported the following.

| Strength | First break | Components | Largest mass |
| --- | ---: | ---: | ---: |
| 1× | 42 ms | 21 | 5 kg |
| 2× | 94.5 ms | 12 | 12 kg |
| 3× | none | 1 | 64 kg |

For 3× the exact radial solution is 1 + sin(ωt)/ω with ω =
2√(k/m) sin(π/64). Peak position error fell from 2.003e−6 m to
3.129e−8 m over three step halvings. At 1.75×, 800, 1,600 and 3,200
steps produced **15, 14 and 15** components while peak relative energy
error fell from 0.151% to 0.075% to 0.035%. Repeating a result and
converging on a result are separate tests. This experiment establishes
a numerical control only. It measures no library overhead.

## Later model boundaries

* **Collision queries** use [spatial](../../std/spatial.kern) bounds and
  [BVH](../../std/bvh.kern) candidates. A swept sphere query returns earliest
  fraction in [0,1], point, outward normal, primitive ID and feature.
  Define initial overlap, zero travel, degenerate triangles, sidedness and
  equal-time ID ties before adding response. Ray hits alone miss edge and
  vertex contacts.
* **Rigid motion** adds positive mass, centre of mass, body-space inertia,
  normalized [quaternion](../../std/linalg.kern), linear and angular
  momentum. [Mesh mass](../../std/mass.kern) alone does not provide inertia.
  Begin with analytic shapes, then ordered contact manifolds, normal and
  friction impulses, restitution thresholds and fixed solver iterations.
  Preserve warm starts in checkpoints. Rigid conversion must account for
  linear and angular momentum and report discarded internal vibration.
* **Particles and fields** share indexing and measurement where useful.
  Neighbor search needs bounded output and stable ordering. Shallow water
  needs conservative face fluxes, nonnegative depth, boundary accounting
  and a wave-speed timestep limit. Compressible gas needs its own equation
  of state and energy tests. None inherit a spring integrator by default.
