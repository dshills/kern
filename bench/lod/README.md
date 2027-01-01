# Adaptive sphere detail in a camera flight

A camera flies through 10,000 spheres of very different sizes. This benchmark
compares drawing them all at one level of [`std/icosphere`](../../std/icosphere.kern)
with the levels that [`std/lod`](../../std/lod.kern) chooses, after culling
with [`std/frustum`](../../std/frustum.kern). It counts triangles, projected
errors and level switches, and times the selection. It renders nothing.

All of it is Kern: program, checks, tables and tests. From the checkout root:

```sh
go build -o ./kern ./cmd/kern
./kern build --opt=release -o /tmp/flight bench/lod/flight.kern
/tmp/flight smoke             # answers only, well under a second
/tmp/flight                   # under a minute
/tmp/flight 50000 600 5       # instances, frames, timed rounds
(cd bench/lod && ../../kern test --human)
```

`std/lod` must be in the compiler's library. All numbers but the times are the
same in every run.

## Results

Cull, then use `update` with a slack of 0.2. Compared with level 6, the only
fixed level that is as good everywhere, `choose` draws 1/532 of the triangles.

| Level | Triangles a frame, no culling | Culled | Most in a frame | Above 0.5 px | 99th percentile error |
| --- | ---: | ---: | ---: | ---: | ---: |
| fixed level 2 | 3,200,000 | 580,952 | 967,040 | 3.47% | 1.25 px |
| fixed level 3 | 12,800,000 | 2,323,807 | 3,868,160 | 0.44% | 0.32 px |
| fixed level 4 | 51,200,000 | 9,295,228 | 15,472,640 | 0.05% | 0.08 px |
| fixed level 6 | 819,200,000 | 148,723,644 | 247,562,240 | 0.00% | 0.01 px |
| `choose` | 22,154,816 | 279,704 | 489,280 | 0.00% | 0.50 px |
| `update`, slack 0.2 | 23,650,321 | 295,592 | 495,320 | 0.00% | 0.49 px |

- **Against a fixed level you might really pick**, the gain is smaller. Level 3
  draws 8.3 times the triangles of `choose`, and still has about 8 spheres
  a frame above half a pixel.
- **Cull before choosing.** Without culling, `choose` draws 79 times as many
  triangles. `std/lod` ignores the sides of the view, and gives spheres beside
  the camera a very fine level.
- **The tolerance is not always met.** A few spheres close to the camera, 0.00%
  after rounding, need more than level 6. The largest finite error was 246 pixels.
  One sphere in every ten frames is cut by the near plane and has no bound.
  These rare spheres at level 6 take 9% of all triangles.

### Projected size and error

| Chosen level | Spheres a frame | Triangles a frame | Image radius | Mean error | Largest error |
| --- | ---: | ---: | ---: | ---: | ---: |
| 0 | 870.44 | 17,409 | 0.3 to 1.7 px | 0.310 px | 0.500 px |
| 1 | 688.20 | 55,056 | 0.7 to 6.6 px | 0.237 px | 0.500 px |
| 2 | 193.66 | 61,973 | 2.8 to 26.5 px | 0.235 px | 0.500 px |
| 3 | 55.18 | 70,630 | 10.8 to 104.5 px | 0.228 px | 0.500 px |
| 4 | 7.04 | 36,066 | 38.1 to 272.7 px | 0.203 px | 0.499 px |
| 5 | 0.64 | 13,107 | 108.4 to 446.5 px | 0.220 px | 0.500 px |
| 6 | 0.22 | 17,681 | 181.2 to 790.0 px | 3.389 px | 245.820 px |
| 6, cut by the near plane | 0.10 | 7,782 | – | – | no bound |

Errors are the upper bounds of `lod.error`. The image radius is the one the
sphere would have in the middle of the view. The ranges overlap because
perspective stretches spheres near the edges.

### Hysteresis

| Camera | Slack | Switches a frame | Reversed within 30 frames | Triangles |
| --- | ---: | ---: | ---: | ---: |
| smooth | 0.0 | 7.88 | 0.10 | +0.00% |
| smooth | 0.1 | 7.06 | 0.00 | +2.41% |
| smooth | 0.2 | 6.37 | 0.00 | +5.68% |
| shaky | 0.0 | 8.10 | 0.31 | +0.00% |
| shaky | 0.1 | 7.06 | 0.00 | +2.39% |
| shaky | 0.2 | 6.38 | 0.00 | +5.60% |
| hovering, shaky | 0.0 | 0.43 | 0.42 | +0.00% |
| hovering, shaky | 0.1 | 0.00 | 0.00 | +0.04% |
| hovering, shaky | 0.2 | 0.00 | 0.00 | +0.04% |

A slack of 0 is `choose`. Most switches come from the flight itself, and slack
cannot remove them. It removes the reversed ones, which are what flickers:
nearly all of the switches of a camera that hovers. Here 0.1 is enough, at less
than half the extra triangles of 0.2. Only switches of spheres that stay
visible count.

### Selection cost

| Pass | Fastest, a frame | Median round, a frame | Per sphere in the scene | Added per visible sphere |
| --- | ---: | ---: | ---: | ---: |
| cull, fixed level | 122.5 µs | 154.7 µs | 12.3 ns | – |
| cull, `choose` | 192.9 µs | 232.6 µs | 19.3 ns | 38.8 ns |
| cull, `update` | 173.7 µs | 206.0 µs | 17.4 ns | 28.2 ns |
| `choose`, no culling | 408.6 µs | 486.0 µs | 40.9 ns | – |

`update` adds 51 µs to a frame, 0.3% of the time a frame has at 60 Hz. It costs
less than `choose`, which calls `update` in a way that walks the levels twice.

Measured on an Apple M4 Pro with Homebrew Clang 23.1.8 and the Go-built
release compiler at `237ec3b3`, with `std/lod` from `d722778f`. The machine was
busy: the one-minute load was 52 before and 35 after, on 14 cores. So compare
the "fastest" column, and do not read much into differences of a few percent.
[`m4-pro.txt`](m4-pro.txt) is the whole output.

## Method

- **Scene.** Centers are uniform in a box of 200 × 60 × 160. Radii go from 0.05
  to 6, and the number above a radius falls as one over it: half are below 0.1.
  A scene with more large spheres would gain less.
- **Camera.** 1920 × 1080, 60° vertical field of view, near plane 0.1 and far
  plane 250. A lap takes 1,200 frames. The shaky camera is moved by up to 0.05
  on each axis, anew in each frame. The hovering one does that in one place.
- **Levels** are 0 to 6, with a tolerance of half a pixel. A hidden sphere keeps
  its level until it is visible again.
- **Times** are for one thread and the smooth flight, by the monotonic clock.
  Each pass computes the level of each sphere and the count of each level. The
  passes take turns. "Fastest" adds up the least time of each frame over
  20 rounds, which leaves out most interruptions. Building the matrices and the
  frustum is not included.

Spheres hidden behind others still count, as nothing tests for that.

## Checks

Every run, also `smoke`, tests each sphere in each frame of the smooth flight:

- Culling must agree with distances to the six planes worked out from the field
  of view.
- For spheres that get a level up to 5, `lod.error` must agree with the formula with tangents, to
  one part in a million.
- `choose` must give the coarsest level within the tolerance, and `update` never
  a coarser one.
- The timed passes must draw what the checked ones did.

`flight_test.kern` also projects real meshes of levels 0 to 3: their outlines
stay within the bound. It looks for visible points of culled spheres, and
compares totals with those of a separate program, written in Python with
angles for this purpose and not kept.
`kern test` runs it in the interpreter and in native code, and compares the two.
