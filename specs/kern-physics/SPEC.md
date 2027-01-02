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
when it fails. The [first measurements](../../bench/physics/README.md) cover the force and
integration kernels. Whole-step costs are still open.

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
| Subsequent independent modules | `std/collision`, `std/rigid`, particle neighbors | Promote separately on evidence of reuse |
| [Scientific computing](#scientific-computing) | Sparse linear algebra, finite elements, conservative flow solvers | Assembled elasticity uses sparse algebra. Explicit flow remains independent |
| Optional extensions | Metal compute adapter and Lab validation tools | Neither is linked by ordinary CPU users |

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

In a separate sweep of this probe at 1.75× (seeds 0–255, 0.4 s, 1,600 vs
3,200 steps), 13 pairs differed in final damage mask, nine in component
count and one in largest mass. Both existing wasm32 builds agreed on these
three final outputs for every run on Node 26.15.1, macOS arm64. These are
observations for the [S0 study](PLAN.md#scientific-milestones), not universal
thresholds. The 18-row probe checker alone does not run this sweep.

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
* **Particles** require bounded neighbor lists with stable ordering. The
  grid models below operate on cell averages independently of particle lists.

## Scientific computing

The [scientific milestones](PLAN.md#scientific-milestones) extend the library
beyond the initial fracture release. The following are proposed contracts.
Keep the same sizing, disjoint storage and failure rules as the point model.
A failed solve may expose a labeled candidate for diagnosis. Only a
successful result can replace committed data. Static solves have no clock.
Flow solvers own their timestep rules. Neither requires the fracture driver.

### Scientific validation and uncertainty

Each model names the question, observable, units, initial and boundary
conditions, valid parameter range and acceptance criterion before running.
The Lab stores a reproducible case description and a result record including
input sources, build, backend, precision, mesh, timestep history, solver
tolerances, sampled parameters, raw observations and failures. Recording
is optional and external to the numerical kernels.

Follow the [NASA distinction between verification and validation](https://www.grc.nasa.gov/www/wind/valid/tutorial/overview.html)
and report uncertainties alongside both.

* **Verification** checks equations and implementation against independent
  solutions, balance laws and refinement. Vary spatial resolution, timestep
  and iterative tolerance independently where applicable. Compare at matching
  physical positions and times. Preserve disagreements in discrete events.
* **Validation** compares a stated prediction with independent measurements.
  Keep calibration data separate. Specify the measurement procedure, units,
  uncertainty and acceptable discrepancy. Limit any claim to the tested
  observable and conditions. Unknown measurement error stays unknown.
* **Uncertainty** distinguishes discretization error, uncertain inputs and
  model assumptions. Pair runs on identical sampled inputs across resolutions,
  retain seed lists and report sample counts, spread and failures. Sensitivity
  to an assumed range alone cannot establish real-world probabilities.

### Sparse linear algebra

Prototype `std/sparse` with independent assembly, matrix-vector product and
iterative solve operations. A real f64 compressed sparse row matrix has
R + 1 monotone offsets starting at zero and ending at the entry count, with
finite values and strictly increasing in-range column IDs within each row.
Allow empty rows. Assembly orders triplets by row, column and contribution
ID, adding duplicates in that order. Size for the input count before
compaction. Expose matrix storage, assembly scratch and solve workspace
separately. A product never builds a preconditioner or copies the matrix.

Start with [preconditioned conjugate gradients](https://petsc.org/release/manualpages/KSP/KSPCG/)
for symmetric positive definite systems. Support identity and Jacobi
preconditioning by static selection. For an n-vector solve, publish space
for the candidate solution, residual, search direction, matrix product and
any preconditioned residual or cached diagonal. Positive definiteness is a caller
precondition. A positive diagonal alone cannot prove it. Accept an initial
guess, finite nonnegative absolute and relative tolerances and an iteration
limit. Check the initial guess and confirm success by recomputing
`||b − Ax||₂ ≤ max(atol, rtol × ||b||₂)`. Report iterations and true
residual on completion. Distinguish bad dimensions, invalid Jacobi diagonal,
nonpositive search curvature, nonfinite arithmetic and iteration exhaustion.
Keep a failed iterate separate from an accepted solution.

### Finite element methods

Prototype `std/fem` with small-strain static elasticity on supplied meshes.
Use a two-node axial bar as the assembly control and four-node linear
tetrahedra for 3D solids. Each node has three displacement components in
node-major order. Use metres, newtons and pascals. Require positive area
for bars, positive Young's modulus and, for isotropic solids, Poisson ratio
strictly between −1 and 0.5. Document conditioning near incompressibility.
Reject invalid connectivity, inverted elements and near-degenerate geometry
using a declared scale-relative threshold.

Expose element stiffness and strain recovery separately from global assembly.
For a tetrahedron form `Kₑ = V Bᵀ D B` with constant strain operator B and
isotropic elasticity tensor D. Assemble in element ID order. Eliminate
prescribed displacements symmetrically, adjusting the right-hand side
for nonzero values. Solve the constrained system only with adequate supports
and recover reactions from the original equations. Return displacements,
reactions, element strain, stress and elastic energy. Report unresolved
rigid modes or solver breakdown without silently adding supports. Treat
bending as a mesh-convergence question. Plasticity, large rotations and
crack propagation require separate material and evolution laws.
See the [DOLFINx elasticity example](https://docs.fenicsproject.org/dolfinx/main/python/demos/demo_elasticity.html).

### Computational fluid dynamics

Start with explicit finite volumes on a uniform 1D grid. Store cell averages
in caller buffers. Compute each interior face flux once and apply equal and
opposite contributions to adjacent cells. Declare face orientation, boundary
states, source terms and the admissible Courant number for each scheme.
Estimate an admissible step from cell widths and bounding wave
speeds. Reject oversized steps before publication. For adaptive runs record
every accepted step and split at command times. Replay checks the recorded
steps against the stability limit. Account separately for boundary transport,
sources and numerical corrections. Reject inadmissible states without
silently flooring them or changing the step.

* [Shallow water](https://www.clawpack.org/riemann_book/html/Shallow_water.html)
  evolves depth and discharge per unit width. Specify bed elevation, gravity,
  wet/dry treatment and zero discharge in dry cells. Preserve nonnegative
  depth and a lake at rest over a varying bed. Report gauge depth, arrival
  time at a declared threshold and water balance.
* [Compressible Euler flow](https://www.clawpack.org/riemann_book/html/Euler.html)
  evolves mass, momentum and total energy densities. Begin with an ideal gas,
  γ > 1, `p = (γ − 1)(E − ρu²/2)` and positive density and pressure. Exclude
  vacuum initially. Report shock location and all three conservation balances.
  Heat transport needs a separate energy flux, material coefficients, thermal
  boundary conditions and a diffusion timestep or implicit solve.

### Optional GPU compute

Use a native [Metal compute](https://developer.apple.com/documentation/metal/performing-calculations-on-a-gpu)
adapter first. Specify each operation by buffer layouts, dimensions, precision,
ownership, read/write ranges, synchronization points and reduction order.
Keep device setup, pipeline creation, allocation, dispatch and transfers
outside portable Kern kernels. Require an explicit caller choice of CPU or
device path. No dependency on a display, renderer or graphics backend.

Keep the f64 CPU reference. Qualify device precision separately, including
an equivalent-precision CPU comparison for any f32 experiment. Expose
unsupported precision, unavailable device, insufficient memory and failed
completion. Publish only after synchronization and result checks. A failed
device run may restart from the last committed CPU checkpoint on explicit
request. Record the backend change. A parallel reduction with variable
order cannot claim deterministic replay. Carry the same operation contract
to any subsequent backend and requalify its numerical behavior and cost.
