# Detail for the image, from very wide to portrait

[`std/lod`](../../../std/lod.kern) has two ways to choose the level of a sphere.
`choose` and `update` bound the error of the whole outline. `image_choose` and
`image_update` bound only what the image can show, which takes more arithmetic and
fewer triangles. This benchmark measures both sides in the
[camera flight](../README.md), for six images.

**For this flight, use `choose` first, and `image_choose` only from level 4 up.** That keeps over
99.9% of the saving for 10 to 22% of the added time. Calling `image_choose` for
every visible sphere costs 2.4 to 3.0 times as much as `choose`.

## Running it

Run from the repository root.

```sh
go build -o ./kern ./cmd/kern
./kern build --opt=release -o /tmp/image bench/lod/image/image.kern
/tmp/image smoke              # answers only, under a second
/tmp/image                    # about a minute
/tmp/image 10000 1200 8       # instances, frames, timed rounds: as recorded
(cd bench/lod/image && ../../../kern test --human)
```

All numbers but the times are the same in every run.

## Images

| Image | Vertical view | Axis to a corner | Focal length |
| --- | ---: | ---: | ---: |
| 3840 × 1080 | 60° | 64.9° | 935 px |
| 2560 × 1080 | 60° | 56.0° | 935 px |
| 1920 × 1080, as in the flight | 60° | 49.7° | 935 px |
| 1080 × 1080 | 60° | 39.2° | 935 px |
| 1080 × 1920, turned | 91° | 49.7° | 935 px |
| 1080 × 1920, narrow | 60° | 33.5° | 1663 px |

The first five draw a sphere in the middle at the same size, so only the shape
differs. "Turned" is the usual image on its side. "Narrow" keeps 60° from top to
bottom, which many engines do. It shows less of the scene at a larger scale.

## Triangles

10,000 spheres, 1,200 frames, levels 0 to 6, half a pixel, slack 0.2. All are
triangles a frame, after culling.

| Image | Visible | `choose` | `image_choose` | Fewer | `update` | `image_update` | Fewer |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 3840 × 1080 | 2,747 | 547,924 | 522,122 | 4.7% | 599,880 | 571,446 | 4.7% |
| 2560 × 1080 | 2,225 | 368,557 | 347,614 | 5.7% | 397,275 | 375,887 | 5.4% |
| 1920 × 1080 | 1,815 | 279,704 | 260,695 | 6.8% | 295,592 | 275,637 | 6.8% |
| 1080 × 1080 | 1,105 | 160,561 | 146,643 | 8.7% | 165,347 | 151,348 | 8.5% |
| 1080 × 1920, turned | 1,394 | 226,898 | 210,612 | 7.2% | 235,092 | 218,581 | 7.0% |
| 1080 × 1920, narrow | 640 | 164,777 | 154,896 | 6.0% | 167,817 | 157,860 | 5.9% |

The saving comes from a few spheres: 376 to 993 in the whole flight, of 0.8 to 3.3
million. It is largest in number for the widest image, and largest as a part
of all triangles for the square one. In the worst frame it matters more:

| Image | `choose` | `image_choose` | `update` | `image_update` |
| --- | ---: | ---: | ---: | ---: |
| 3840 × 1080 | 874,280 | 774,140 | 986,060 | 888,080 |
| 2560 × 1080 | 669,720 | 542,620 | 679,380 | 606,840 |
| 1920 × 1080 | 489,280 | 416,460 | 495,320 | 446,120 |
| 1080 × 1080 | 313,200 | 250,100 | 330,660 | 270,260 |
| 1080 × 1920, turned | 448,860 | 365,260 | 450,780 | 373,960 |
| 1080 × 1920, narrow | 358,860 | 275,400 | 359,160 | 283,740 |

Each column has its own worst frame.

## CPU cost

Time for a frame: culling 10,000 spheres, and a level for each visible one. "Two
steps" is `choose`, then `image_choose` if the level is 4 or more.

| Image | Cull only | `choose` | `image_choose` | Two steps | `update` | `image_update` |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 3840 × 1080 | 143.4 µs | 212.9 µs | 335.3 µs | 239.7 µs | 240.9 µs | 349.6 µs |
| 2560 × 1080 | 134.5 µs | 187.0 µs | 281.3 µs | 205.3 µs | 205.5 µs | 290.6 µs |
| 1920 × 1080 | 126.6 µs | 170.0 µs | 242.2 µs | 180.4 µs | 179.7 µs | 247.9 µs |
| 1080 × 1080 | 115.4 µs | 141.5 µs | 184.4 µs | 146.9 µs | 145.6 µs | 186.0 µs |
| 1080 × 1920, turned | 113.7 µs | 150.4 µs | 202.9 µs | 155.4 µs | 153.6 µs | 205.8 µs |
| 1080 × 1920, narrow | 108.4 µs | 124.4 µs | 155.9 µs | 127.6 µs | 125.8 µs | 156.2 µs |

These are sums of the least time of each frame over 8 rounds. The paired
differences say how sure they are. Each is the median of the rounds, with the
smallest and largest round after it, in ns for each visible sphere:

| Image | `image_choose` − `choose` | Two steps − `choose` | `image_update` − `update` | Control |
| --- | ---: | ---: | ---: | ---: |
| 3840 × 1080 | 45.9 (43.9 to 53.5) | 9.6 (7.9 to 11.1) | 41.6 (40.0 to 47.6) | −0.3 (−1.6 to 1.1) |
| 2560 × 1080 | 43.3 (41.4 to 49.0) | 8.0 (6.8 to 9.2) | 39.1 (38.1 to 45.5) | −0.1 (−1.3 to 1.2) |
| 1920 × 1080 | 41.1 (39.0 to 44.8) | 5.5 (4.9 to 6.4) | 39.0 (37.6 to 42.3) | −0.2 (−1.5 to 1.0) |
| 1080 × 1080 | 41.3 (39.1 to 47.0) | 4.9 (4.2 to 5.7) | 39.0 (37.0 to 43.4) | −0.1 (−1.8 to 0.9) |
| 1080 × 1920, turned | 39.9 (37.8 to 46.3) | 3.8 (3.2 to 4.3) | 38.7 (37.8 to 46.6) | −0.0 (−1.0 to 0.7) |
| 1080 × 1920, narrow | 56.0 (51.0 to 62.6) | 5.7 (4.9 to 6.1) | 53.4 (49.4 to 60.1) | −0.1 (−0.9 to 0.6) |

- **The shape hardly matters for one sphere**, at the same focal length: 40 to 46
  ns more. A wide image costs more because more spheres are visible. The narrow
  one shows each sphere larger, so more levels are tried for it.
- **A frame gets 30 to 122 µs longer** with the image functions, up to 0.7% of the
  time it has at 60 Hz. For each triangle saved that is 2.9 to 4.7 ns. Whether the GPU
  gains more than that was not measured.
- **Two steps add 3 to 27 µs**, or 0.3 to 1.0 ns for each triangle saved. They draw at
  most 8 triangles a frame more than `image_choose`.
- **A second run** of 8 rounds gave the same answers, and medians within 4.3 ns of these,
  while the load rose to over 100.
- **The control** is a second pass with `choose`. Its medians are within 0.3 ns of
  the first one, so the differences above are not from the order of the passes.

Two steps work because levels below 4 are already within the tolerance, and have
few triangles to lose. The same idea should work for `update`, but it was not
tried: its slack would need care where the level crosses 4.

Measured on an Apple M4 Pro, macOS 27.2.1, with Homebrew Clang 23.1.8 and the Go-built
release compiler at `be024afb`, with the same `std/lod` as `b9156016`. The machine was
busy: the one-minute load was 24 before and 30 after, on 14 cores.
[`m4-pro.txt`](m4-pro.txt) is the whole output.

## Errors

| Image | Level 4 and up | Close | Cut by the near plane | Cut may be visible | Above 0.5 px | Largest `image_error` |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 3840 × 1080 | 24,752 | 372 | 201 | 2 | 21 | 1.174 px |
| 2560 × 1080 | 13,850 | 261 | 144 | 0 | 6 | 0.765 px |
| 1920 × 1080 | 9,594 | 209 | 114 | 0 | 3 | 0.569 px |
| 1080 × 1080 | 5,188 | 139 | 84 | 0 | 0 | 0.500 px |
| 1080 × 1920, turned | 8,250 | 183 | 100 | 0 | 3 | 0.569 px |
| 1080 × 1920, narrow | 8,723 | 92 | 53 | 0 | 4 | 0.610 px |

These count spheres over the whole flight, once for each frame. "Close" means that
`lod.error` is above half a pixel even at level 6. "Above 0.5 px" is the same for
`image_error`, and includes the two with no bound.

**A very wide image needs more care next to the camera.** Its corners are stretched
more, so 21 spheres need more than level 6. They need the same with `choose`, as the
finest level is the same. The near plane may also show a cut in two of them, so keep the
camera `near / cos(corner)` away from surfaces: 0.24 here, and 0.155 at 1920 × 1080.

## Method

- **Flight.** Scene, camera path and limits are copied from `../flight.kern`, as it
  has its own `main`. The triangles at 1920 × 1080 are the same as in its README and in
  [`docs/lod.md`](../../../docs/lod.md).
- **Pairs.** All seven passes run on a frame one right after the other, before the
  next frame. So both sides of a pair see the same spheres and nearly the same
  load. Each frame starts with another pass, and every other round goes the other
  way around.
- **Statistics.** In each round, a pair gives the median of its 1,200 differences.
  The table has the median and the range of 8 rounds. The range is not a confidence
  interval.
- **Passes** have the same code but for the call that chooses the level. The
  matrices, the frustum and the checks are not timed.

## Checks

A wrong answer prints an error and ends the run. Before timing, for every visible
sphere in every frame and image:

- Culling must agree with the distances to the six planes.
- `lod.error` and `lod.image_error` must agree with a version that uses angles, at
  each of the seven levels, to one part in a million. `image_error` must never be
  above `error`.
- `choose` and `image_choose` must give the coarsest level within the tolerance. The
  updates must keep a level if the slack says so, and never take a finer one than
  is needed or was there before.
- Where `image_choose` takes a coarser level, the real mesh is measured in up to
  32 directions. It must be within `image_error`. The largest was off by 0.414 px.

Each timed pass must then draw exactly the triangles that were checked. The tests add
cuts at all four edges of each image, and compare the interpreter with native code.

Seven broken versions of `std/lod` were tried, and each was caught. `smoke` found
a corner from the width alone, an edge that stops at the corner, a search that ends one
level early, and an update without slack. The tests found a window with the wrong
height and two updates that leave the level before when near a cut.

## Limits

- One machine, one thread, one scene, and the smooth flight only. A scene with more
  spheres next to the camera saves more.
- Level 4 for the second step fits this tolerance and these sizes. For others, count
  which levels have most of the triangles.
- The errors are about outlines, and a mesh has one orientation.
- `outline_error` here tests all three edges of a triangle. The one in `../close` tests
  two, and misses edges that come third in both of their triangles: 20 of 480 at
  level 2. That can only make its measured errors too large, never its bounds wrong.
