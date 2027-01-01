# A closed half section of a flange

This benchmark cuts a machined part in half and closes it again, so that the
half is a solid with a volume of its own. The part is the flange of the
[technical drawing example](../../../examples/web-graphics/technical/README.md),
with a gasket as a second, simpler case. Both are made by the example's own
`solid.kern` and `parts.kern`, compiled in place.

[`half/half.kern`](half/half.kern) is the reusable piece. It needs only the
standard library. Supply a closed, outward-wound mesh and a cut that
produces no holes in the new face.

```kern
var h: half.Half = half.Half.New()
match h.Slice(vertices, indices, plane, 0.000001f64) {
    Ok(r) => draw(h.Vertex.as_view(), h.Index.as_view())
    Err(e) => report(e)
}
```

| Step | Work | Library call |
| --- | --- | --- |
| `Cut` | The outline of the face, as loose segments | `section.cut` |
| `Keep` | The part of each triangle below the plane | `section.height`, `section.crossing` |
| `Join` | The segments in order, as loops | `contour.join` |
| `Fill` | Triangles over each loop | `triangulate.triangulate_into` |

To use it in another project, copy the `half` directory and `import "half"`.

## Run

```sh
bench/section/flange/check.sh          # tests and a small sweep, some seconds
FULL=1 bench/section/flange/check.sh   # the whole sweep and the times as well
```

`KERN=PATH` uses an existing compiler instead of building one.

## What is checked

[`audit.kern`](audit.kern) shares no code with `half`.

- **Closed.** Every edge, by the exact positions of its ends, is walked as
  often one way as the other. No tolerance is involved and no thin triangle is
  skipped.
- **Contact cuts.** For these vertical cuts, `WallContact` finds opposite
  segments that cancel during joining and checks whether their midpoint
  lies inside the cap. This detects isolated ridges independently of the
  cap triangles. It assumes the ridge never crosses the outline. The
  timed loop excludes this diagnostic.
- **Volume.** The flange's profile is written out a second time, and its volume
  follows from the formula for a frustum, less six holes. Half a turn maps the
  part onto itself, so a plane through the axis must leave exactly half.
- **Face.** The area of the cut face must be that of the profile, twice, less
  the two bolt holes where the plane passes through them.
- **Two sides.** Elsewhere, the results for a plane and its reverse must add up
  to the whole.

The sweep uses 192 directions around the axis, which covers every corner of the
96-sided rings and the middle of every side, and 21 distances from it. Each
plane is used both ways round.

| Part | Triangles | Tolerance | Cuts | Merged | Grazing | Open edges | Contact cuts | Worst volume error |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Flange | 4,440 | 0 | 8,064 | 14 | 16 | 0 | 0 | 2.8e-7 |
| Flange | 4,440 | 1e-6 | 8,064 | 0 | 0 | 0 | 0 | 2.8e-7 |
| Gasket | 1,368 | 0 | 8,064 | 2 | 0 | 0 | 0 | 8.9e-9 |
| Gasket | 1,368 | 1e-6 | 8,064 | 0 | 0 | 0 | 96 | 8.9e-9 |

The volumes are 6.591 and 0.420. The uncut flange is already 2.1e-7 from its
drawing, because its corners are `f32`.

## Use a small tolerance

With a tolerance of 0, 32 of the 16,128 cuts are refused:

- **Merged.** Rounding leaves two points of the outline that differ only across
  the plane. In the plane they are one point, `triangulate_into` skips the
  second, and the face would have a crack. It succeeds all the same, so `Fill`
  compares the number of triangles with the number of points.
- **Grazing.** A plane that touches the rim gives an outline along one line,
  with no area to fill.

A tolerance of 1e-6, for a part 4 across, puts such corners on the plane and
removes both.

`Keep` must also classify corners exactly as `section.cut` does. It takes the
plane from `section.check`, which makes the normal a unit vector. Heights from
the normal as given can round to the other side.

## Times

Microseconds, least / median of 101 rounds, on an Apple M4 Pro with a release
build. Other work was running (load average 18 on 14 cores), so read them as
rough.

| Part, plane through | `Cut` | `Keep` | `Join` | `Fill` | All |
| --- | ---: | ---: | ---: | ---: | ---: |
| Flange, bolt holes | 28.3 / 29.1 | 96.9 / 99.3 | 0.6 / 0.7 | 2.8 / 2.8 | 129.3 / 132.1 |
| Flange, solid plate | 28.3 / 28.9 | 97.3 / 99.4 | 0.6 / 0.6 | 2.8 / 2.9 | 129.0 / 131.9 |
| Gasket, bolt holes | 9.0 / 9.2 | 30.0 / 30.7 | 0.2 / 0.3 | 0.3 / 0.4 | 39.7 / 40.6 |
| Gasket, solid plate | 8.8 / 9.0 | 30.4 / 30.7 | 0.1 / 0.2 | 0.2 / 0.2 | 39.8 / 40.0 |

## Limits

- A face with a hole is refused with `Error.Hole`, since `std/triangulate`
  takes none. Cutting the flange across its axis gives one.
- Balanced edges establish closure. They cannot establish that the surface
  is manifold. At tolerance 1e-6, the cap touches the gasket bore along a
  ridge in all 96 forward cuts through bore vertices at offset 1.1.
  Only three cuts (30°, 90° and 150°) use that ridge as a cap diagonal.
  Two wall triangles and two cap triangles then share it. The audit counts
  one extra traversal in each direction, giving six crowded entries for
  three ridges. The other 93 contacts are invisible to this edge count.
- Only native arm64 macOS was measured. WebAssembly was not run.
