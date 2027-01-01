# Two-bone inverse kinematics

Import `std/ik` to place the end of a direct three-joint chain. For a
hip, knee and ankle, the solver changes only the hip and knee local
rotations. The two animated translation lengths set the reach. Each
rotation uses the shortest swing from its animated direction in the
updated parent frame, retaining axial twist. For exactly opposite
directions the rotation arc uses a deterministic perpendicular axis.

## One solve

Use a validated, parent-ordered skeleton and a sampled local pose with
unit rotations. Supply a rigid model-space global for the joint above
the hip, or `geometry.Transform.identity()` if the hip is the root.
Both the target and pole are **points in model space**. The pole selects
the side toward which the knee bends.

```kern
module leg
import "std/geometry"
import "std/ik"
import "std/skeleton"

func place(joints: view[]skeleton.Joint, pose: edit[]skeleton.Local,
           pelvis: geometry.Transform, ankle: geometry.Vec3,
           pole: geometry.Vec3, previous: ik.State) -> Result[ik.Solution, ik.Error] {
    chain := ik.Chain { root: 1usize, mid: 2usize, tip: 3usize }
    return ik.solve_two_bone(joints, pose, chain, pelvis, ankle, pole, previous)
}
```

Keep one `ik.State` per actor and chain. Start with `zero()` and save
`solution.state` when the frame commits. Reset on a discontinuous seek.
Refresh globals before solving another constraint that reads this chain.
The solver takes constant work and needs no heap or scratch slices.

- `clamped` is true outside the closed interval from `abs(a-b)` to
  `a+b`. The residual is the distance to that interval in model units.
- A target at the hip reuses the previous direction, then the bind reach,
  then the first bind segment if the bind itself is fully folded. Equal
  lengths fold along the bend direction with no division by distance.
- A pole on the axis or within 1e-8 radians of it reuses the previous
  bend plane, then the bind plane, then a deterministic perpendicular.
  Outside that tolerance an opposite pole explicitly requests a mirrored
  knee. Keep authored poles on the intended side throughout stance.
- `BadChain` indicates invalid indices or a skipped parent. Pose capacity
  must be at least `tip + 1` or the solver returns `Short(required)`.
  A zero link returns `Degenerate`. Invalid numeric inputs or failed
  rotation arithmetic return `InvalidNumber`. Errors leave the pose intact.

## Contact fixture

Run `tests/skeletal-animation/ik/run.sh` from the repository root with
Go, Clang, wasm-ld, Node and a self-hosted Kern compiler on PATH. Set
`KERN_FRONT` to override the self-hosted executable. The script builds
the Go driver from this checkout. Run again with `OPT=release` to check
optimized code. Debug native runs check the runtime allocation counter.
Both modes check Wasm memory over 10,000 updates and print maxima in
metres with zero-based frame numbers for each two-stride course.

The [Des Moines walk](../examples/web-graphics/des-moines/README.md)
cancels hip travel by moving the shoe backward during stance. The
[fixture](../tests/skeletal-animation/ik/driver.kern) does the equivalent
by subtracting actor travel from a world-space toe lock. It holds frames
0–59 of each 100-frame stride, then lifts and blends toward the next
lock. Gait flexes the hock. The fixture subtracts the hock and sole
offsets before solving, aligns the hoof to the terrain normal and
reconstructs the toe through forward kinematics.

Flat and ramp courses check knee motion as the pole becomes collinear.
A step changes the landing height. Reachable stance permits 10 mm of
horizontal drift and 5 mm of penetration. A sliding control must exceed
the drift limit. An elevated pelvis forces unreachable contacts, which
contribute only to the residual and link checks, never to slip statistics.
