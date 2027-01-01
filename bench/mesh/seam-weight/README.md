# Other weights for uneven texture seams

[The seam benchmark](../seams/README.md) found that
`mesh.smooth_tangents` leaves 3.8 of 10.6 degrees of error at the seam of a
sphere with uneven columns. Can a better average remove the rest? This
prototype tries three, with exact vertex normals. Nothing in `std/` changes.

- **Yes, on that mesh.** Dividing each weight by the triangle's width in `u`
  takes the largest error from 3.79 to 0.31 degrees, and the mean from 2.01
  to 0.04.
- **Uniform meshes stay as they were**, within 0.0001 degrees.
- **Mirrored seams keep their handedness**, on even and uneven meshes.
- **It should not replace the weights in std.** If a flat cell beside the
  seam is cut in two, a uniform sphere goes from 0.01 to 2.46 degrees of
  error. Angle weights do not notice the cut.

## Why uneven columns are wrong

A flat cell has one direction of `u`, which is right at the middle of the
cell. At the seam it is off by about half the width of the cell, to opposite
sides for the two copies. Angle weights count both about equally, so the
errors cancel only if both cells are equally wide. Dividing by the width
makes them cancel for any two widths, up to smaller terms.

## Rules

Each rule divides the angle that std uses as a weight.

| Rule | Divided by |
| --- | --- |
| `angle` | Nothing. This gives the bits of `smooth_tangents` |
| `texture` | Width in `u`: the longest line of constant `v` across the triangle |
| `world` | The length of that line in space |
| `line` | The length in space of the line of constant `v` that starts at the vertex. One length for each copy |

## Results

Largest error at the wrap seam with the `tilt` map at 12 segments, in
degrees. The jump between the two sides is 0 in every row.

| Mesh | angle (std) | texture | world | line |
| --- | ---: | ---: | ---: | ---: |
| Sphere | 0.01 | 0.01 | 1.01 | 0.01 |
| Torus | 0.11 | 0.11 | 0.59 | 0.11 |
| Uneven sphere | 3.79 | **0.31** | 0.89 | 0.38 |
| Uneven sphere, `v` flipped or in halves | 3.79 | **0.31** | 0.89 | 0.38 |
| Uneven sphere, same `u` for every column | 3.79 | 3.79 | 0.89 | **0.38** |
| Sphere, cells right of the seam cut in two | **0.01** | 2.46 | 3.31 | 2.46 |

With more segments the error of std halves each time, and that of the
width rules falls to about a quarter. On the uneven sphere:

| Segments | angle (std) | texture | line |
| ---: | ---: | ---: | ---: |
| 12 | 3.79 | 0.31 | 0.38 |
| 24 | 1.87 | 0.09 | 0.10 |
| 48 | 0.92 | 0.03 | 0.03 |
| 96 | 0.46 | 0.01 | 0.01 |

The largest remaining tangent error is at the two open edges, where each
copy has one cell and the corner angles differ. Elsewhere on the seam it is
below 0.15 degrees.

Inside the cells beside the seam the gain is small with the `tilt` map, 2.06
to 1.99 degrees, and larger with `bumps`, 3.75 to 1.66. Interpolation across
a 44 degree cell causes much of that error, and no weight can change it.

## Tradeoffs

- **`texture`** is the simplest and best where `u` follows the width of the
  columns. If every column gets the same share of `u`, it does nothing.
- **`line`** does not depend on how `u` is spread. It needs a length for each
  copy, and a group keeps the result of std if the line leaves one of its
  copies without entering a triangle.
- **`world`** looks natural but is wrong on uniform meshes. The two triangles
  of a cell have different widths in space, so the result depends on which
  diagonal was chosen.
- **All three depend on how a flat surface was cut up.** `std/mesh` promises
  that its averages do not. A cut halves the width without making the
  direction any better.
- **Mirror lines in `u`** keep their jump. Their copies have opposite
  handedness and are never averaged, so weights cannot help.

Averaging all vertices by `texture`, not only the grouped ones, also helps
between uneven columns away from the seam. The mean bitangent error falls
from 0.36 to 0.04 degrees at 12 segments. It changes tangents that
`smooth_tangents` promises to leave alone.

If this is wanted in std, it fits better as an option for grids whose
columns are known to follow the curve. `line` is the safer rule for that.
Spacing the columns evenly beside the seam needs no option at all.

Only these surfaces were tried, with exact normals and the seams that cross
`u`. Estimated normals, noisy scans and the running time were not measured.

## Reproduce

```sh
bench/mesh/seam-weight/run.sh
```

The script requires Go and Clang. It uses the checkout’s compiler and
[seams.kern](../seams/seams.kern), which supplies the surfaces, shading
and measurements. The script compiles it with [weights.kern](weights.kern) as one module, after
renaming its `main`. So the files here do not build on their own.

It runs the tests and compares new measurements with
[results.csv](results.csv). Nothing is timed or random. Recorded on macOS
arm64, where debug and release builds printed the same table.

| Column | Meaning |
| --- | --- |
| `change` | `even u` and `cut` are the last two meshes in the first results table |
| `averaged` | `seam` for grouped vertices only, `all` for every vertex |
| `jump`, `error`, `band` | As in `bench/mesh/seams`, for the maps `tilt` and `bumps` |
| `bitangent` | From the exact direction of `v`, over the vertices of the grid |
| `moved_max` | Largest turn of a tangent from that of `smooth_tangents` |
| `w_changed`, `w_wrong`, `group_split` | Handedness faults, 0 in every row |
