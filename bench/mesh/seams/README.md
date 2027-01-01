# Normal maps across texture seams

Does `mesh.smooth_tangents` remove the line that a normal map shows where a
texture wraps around? This experiment shades both sides of each seam, with
the tangents of `mesh.tangents` (before) and of `mesh.smooth_tangents`
(after), and compares both with the exact surface.

- **Wrap seams close completely.** At 12 segments the largest jumps were
  13.6 to 15.8 degrees apart, except on the cylinder, which never had a jump.
  Afterwards they get the same normal.
- **On evenly spaced meshes the result is also right.** The largest error at
  the seam falls from 7 or 8 degrees to 0.13 or less.
- **Uneven columns keep an error.** With seam columns of 16 and 44 degrees,
  the line goes, but 3.8 of 10.6 degrees of error remain.
- **Handedness is preserved.** No `w` changed on any mesh, and all match the
  exact surface.
- **Mirror lines in u do not improve.** See [below](#mirror-lines).

## Reproduce

```sh
bench/mesh/seams/run.sh
```

The script builds the compiler and standard library from HEAD in a temporary
directory using Go and Clang. Pass a Git revision to test another version.
It runs the tests,
then compares new measurements with [shading.csv](shading.csv) and
[handedness.csv](handedness.csv). Nothing is timed or random. Recorded on
macOS arm64, where debug and release builds and the interpreter printed the
same shading table.

## Results at the wrap seam

The largest values at 12 segments, in degrees:

| Surface | Map | Jump before | Jump after | Error before | Error after |
| --- | --- | ---: | ---: | ---: | ---: |
| Cylinder | bumps | 0.00 | 0.00 | 0.00 | 0.00 |
| Sphere | tilt | 14.39 | 0.00 | 7.24 | 0.01 |
| Sphere | bumps | 14.50 | 0.00 | 7.28 | 0.02 |
| Sphere, v flipped | bumps | 14.50 | 0.00 | 7.28 | 0.02 |
| Uneven sphere | tilt | 14.41 | 0.00 | 10.55 | 3.79 |
| Uneven sphere | bumps | 14.55 | 0.00 | 10.68 | 3.35 |
| Torus | tilt | 14.87 | 0.00 | 7.48 | 0.11 |
| Torus | bumps | 13.58 | 0.00 | 6.83 | 0.13 |
| Torus, v in halves | bumps | 15.83 | 0.00 | 7.95 | 0.13 |

A jump of 14.5 degrees can change diffuse light by 0.25 of full brightness.
Before smoothing, more segments only make the jump smaller. On the sphere
with bumps:

| Segments | Jump before | Largest light step | Jump after |
| ---: | ---: | ---: | ---: |
| 12 | 14.50 | 0.250 | 0.00 |
| 24 | 7.25 | 0.126 | 0.00 |
| 48 | 3.62 | 0.063 | 0.00 |
| 96 | 1.81 | 0.032 | 0.00 |

The cells beside the seam improve too. At 12 segments the sphere's largest
error at the middle of their triangles falls from 5.6 to 0.9 degrees with
bumps. A flat map has no jump before or after, because it never uses the
tangents. Test normal mapping with a map that leans.

The torus also wraps in v. That seam had no jump to remove, because this
grid gives both sides of it the same tangents.

## Mirror lines

`handedness.csv` counts vertices. In each mesh no `w` changed, none is
wrong, copies in a group with the same handedness have equal tangents, and
vertices without a partner kept theirs. Where a wrap seam crosses a mirror
line on the torus, four copies share a group. The two pairs are smoothed
separately, as they should be.

On the sphere whose texture runs up one half and back down the other, the
copies on a mirror line have opposite handedness. `smooth_tangents` averages
those separately, so each vertex has nothing to average with and keeps its
tangent. The bumps are continuous across that line, but the 14.5 degree jump
stays. This follows the documented behavior. Until something handles such
lines, use more segments there or map details that are flat at the line.

With the tilt map the exact surface has a 60 degree crease on that line,
since mirroring turns the lean around. `exact_jump` holds this, so compare
jumps with it and not with zero.

## Method

Each surface has a formula for its normals and for the directions of u and
v. Vertex normals are the exact ones, so errors come from the tangents
and from interpolation. The sphere stops at latitudes of 75 degrees, since
poles have no common direction. Meshes go through `split_mirrored` first, as
[docs/mesh.md](../../../docs/mesh.md) recommends.

Shading uses the formula of three.js for meshes with tangents. Each
vertex makes its bitangent from its normal and tangent. All three are
interpolated, rescaled separately, and combined by the map. It is computed
here in f64. Nothing is drawn, and filtering or compression of a real texture
would add errors of their own.

| Map | Normal in tangent space |
| --- | --- |
| `flat` | (0, 0, 1) |
| `tilt` | 30 degrees towards u everywhere |
| `bumps` | Smooth waves up to 45 degrees, continuous across repeats and mirror lines |

Every seam edge is sampled at nine points, including both ends. All angles
are in degrees.

| Column | Meaning |
| --- | --- |
| `exact_jump` | Largest jump that the texture itself has there |
| `jump` | Between the normals of the two sides at one point |
| `error` | From the exact normal, on either side |
| `band` | The same at the middle of each triangle in the cells beside the seam |
| `lambert` | Largest change in max(0, normal · light) that any light can show across the largest jump |
| `bitangent` | From the exact direction of v, over all vertices |

The tests check the jump against its closed form and the exact frames against
the surfaces. They also break the meshes on purpose. Setting every `w` to 1
leaves no jump but gives errors above 60 degrees, so the jump alone is not enough to
judge a seam.
