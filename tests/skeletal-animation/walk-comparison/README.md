# P4 · Des Moines and the doe

Run `node --test tests/skeletal-animation/walk-comparison/walk.test.mjs`
from the repository root with Node, Go, clang and wasm-ld. The gait harness
builds the checkout compiler (or uses `KERN`) and cleans up both wasm32
builds. The probe splices named sections of the film and IK fixture into a
temporary module. If those sections move, check the extraction boundaries.

Both samples use flat ground at 120 Hz. Drift is peak 3D displacement
from each observed touchdown until lift-off. A stance already in progress
at the first frame has no anchor. Each foot had three observed touchdowns.

| Sample | Contact point | Stance samples | Peak drift | Peak lift |
| --- | --- | ---: | ---: | ---: |
| Pedestrian 0, film seconds [17, 21) | Shoe matrix origin above the 0.32 m deck | 50.10% | 0.00763 mm | 89.45 mm |
| Doe, seed 1, strides [1, 4) of six | Hoof tip from forward kinematics | 61.74% | < 1e-9 mm | 114.29 mm |

The biped advances phase by distance divided by scaled stride. Its feet
alternate half a cycle apart. During the first half the local shoe travels
back at body speed. Both feet count as down at the exact handoff. The
doe schedules lifts at 0, 0.2, 0.5 and 0.7 strides (hind left, fore left,
hind right, fore right). Each swing lasts 0.38 strides, leaving two or
three supports. It holds a world target and accounts for hoof orientation
and the extra leg segments around the two-link solve.

Replaying both film ankles with two 0.443 m links and a forward pole
gave peak knee disagreement of 2.19e-7 m or less and ankle error below
3e-16 m in unscaled hip space. This supports sharing `std/ik` for reachable
planar geometry. The film uses f32 and the doe uses f64. Their drift
difference says little about solver quality. Keep timing and foothold
selection in the demos. This checks neither rendered soles nor turns,
lateral sway in the planar replay, terrain or unreachable targets.
