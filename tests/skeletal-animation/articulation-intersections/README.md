# Articulation sleeve self-intersection diagnostic

Numerically checks nonadjacent triangle-triangle intersections on the actual
release `wasm32` [articulation](../../../examples/web-graphics/articulation/)
sleeve mesh (`geometry(4)`) across its four poses (0°, 45°, 90°, 135°) and the
cycled return to 0°.

## Run

From the repository root with Go and Node installed:

```sh
node tests/skeletal-animation/articulation-intersections/check.mjs
node --test tests/skeletal-animation/articulation-intersections/intersections.test.mjs
```

Set `KERN` to an absolute compiler path (for example `KERN="$(command -v kern)"`)
to check an installed compiler instead of building `./cmd/kern`.

## Method

- Builds `examples/web-graphics/articulation` (`--target=wasm32 --opt=release`)
  into a temporary directory, loads the real scene via `openScene`, and advances
  through the four poses with actual picks on node 5.
- Welds the 1,634 raw vertices by exact bind-pose position into 1,570
  topological vertices so the 64 duplicated hard-normal end-cap rim vertices are
  recognized as adjacent to the side wall (and verifies zero seam separation in
  every pose).
- Evaluates all 4,896,192 nonadjacent welded triangle pairs (3,136 triangles)
  using exact `BigInt` predicates (`f32 * 2^149`), avoiding epsilon tuning and
  classifying closed intersections into `transverse_interior`,
  `coplanar_interior`, `coplanar_boundary`, `boundary_segment`, and
  `boundary_point`.
- Cross-checks against `selfCrossings` in `tests/skeletal-animation/shoulder/loops.mjs`,
  computes minimum nonadjacent Euclidean clearance, checks 1-shared-vertex
  opposite-edge piercings, and checks triangle orientation against vertex normals.

## Reproducible counts

| Pose | Closed nonadj. | Transverse interior | Boundary point | Coplanar | `loops.mjs` | Unique tris | 1-shared cusp | Flipped tris | Min nonadj. dist |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `0deg` | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0.019078 |
| `45deg` | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0.018711 |
| `90deg` | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0.006739 |
| `135deg` | 92 | 90 | 2 | 0 | 91 | 92 | 2 | 39 | 0.000000 |
| `0deg-cycled` | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0.019078 |

At `135deg`, all 92 closed nonadjacent intersections lie on the inner bend wall
(station bands `15..32`, azimuth indices `0..6` and `26..31`, bbox
`x ∈ [-0.375, -0.0196]`, `y ∈ [0.0073, 0.179]`, `z ∈ [-0.134, 0.1367]`), with
0 end-cap intersections. The forearm inner wall loops beneath the upper arm
through the crease and re-emerges between upper-arm stations `15..16` and
forearm stations `32..33`.

## Caveats

- **End-cap vertex duplication**: without bind-position welding, the 64
  duplicated rim vertices produce 320 false-positive nonadjacent rim contacts
  at rest (64 `boundary_segment` + 256 `boundary_point`, 0 `transverse_interior`).
- **Symmetry-plane tie breaking (`90` vs `91` vs `92`)**: at `135deg`, two
  exact `boundary_point` pairs (`(960, 2111)` and `(1023, 2048)`) meet where the
  `z = 0` edges `(480, 512)` and `(1024, 1056)` cross while their triangle
  interiors remain on opposite sides of `z = 0`. Because `loops.mjs` uses strict
  `det > 0` (treating `0` as `false`), it counts one of these two symmetric
  boundary touches and drops the other, yielding `91` instead of `90` strict
  interior crossings or `92` closed intersections.
- **Adjacent fold-over excluded from nonadjacent counts**: strictly nonadjacent
  checks skip pairs sharing a welded vertex. At `135deg`, 39 triangles in the
  central crease bands (`19` in band 23, `20` in band 24) invert against their
  vertex normals, and 2 single-shared-vertex pairs (`(1482, 1546)` and
  `(1525, 1589)`) exhibit opposite-edge interior piercing at the two crease cusps.
- **Scope**: measurements inspect the emitted release `wasm32` `f32` CPU-skinned
  vertex buffer at the scene's four discrete poses only (not intermediate bend
  angles, GPU shaders, or rasterized pixels).
