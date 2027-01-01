# Volumes from sections

This benchmark slices closed meshes into parallel sections, joins each section
into loops, and adds up the loops' signed areas. That gives the volume a second
time, to compare with `mass.measure`. It uses
[`std/section`](../../std/section.kern), [`std/contour`](../../std/contour.kern)
and [`std/mass`](../../std/mass.kern) together, and asks three things: do they
agree, what does slicing cost, and how much storage does it need?

The [Flange Assembly benchmark](flange/README.md) also closes the cut mesh
and checks its edges, volume and cut-face area against the drawing.

Run these commands from the checkout root with Go, Clang and Python 3.11 or
later installed.

```sh
python3 bench/section/slicing.py --smoke    # answers only, a few seconds
python3 bench/section/slicing.py            # one or two minutes
python3 -m unittest discover bench/section
```

`-o FILE` keeps every sample as JSON, and `--show FILE` prints its tables
again. `--rounds` changes the number of samples. By default the script builds
`./cmd/kern` from the checkout. `--kern PATH` uses another compiler, with its
own standard library.

## What is measured

- **Part.** A turned part from [`std/revolve`](../../std/revolve.kern): a
  flange, a tapered body, a tapered bore through everything and a ring-shaped
  channel in the top. It is cut across its axis, and at a slant.
- **Sphere.** A geodesic sphere from
  [`std/icosphere`](../../std/icosphere.kern), with radius 1, cut at the same
  slant.

Both have 1,280, 5,120 and 20,480 triangles: 64, 256 and 1,024 segments around
the part, and levels 3, 4 and 5 of the sphere. Nothing is random, and nothing
is read from a file.

Each is cut into 16, 64 and 256 slabs of equal thickness, with one section in
the middle of each. The volume is the sum of the sections' areas times the
thickness. Outlines run counter-clockwise and count as positive, and holes run
clockwise and count as negative.

`cut`, `join` and adding up areas are timed apart, each for the 16 sections of
the first stack. Whole integrations are timed for all three stacks. They use
one set of slices again for every section.

A timing sample is the thread's processor time for 4 calls on the small mesh
or 1 on the others, and 16 times as many for areas and `mass.measure`. One
call before it is not timed. In each of the 12 rounds all 63 combinations run
one after the other, in an order that changes. Ratios are taken within a
round. The tables give medians, and quartiles in brackets. Allocation and
checks run outside the timer.

## What is checked

Before any timing, for every section:

- `cut` and `section.measure` agree, and no face lies in the plane.
- `join` gives closed loops only. They use every segment once, and each
  segment starts where the one before it ends.
- Every loop runs the right way for its place. One inside an even number of
  others must be an outline, and any other a hole. The places are found
  without using any direction.
- Across the part's axis, the areas of outlines and of holes are both those of
  the drawing, within 2e-6. There is one of each below the channel, and two
  of each through it.
- The sphere has one outline at most and no hole. Its area is between those of
  the spheres inside and around the mesh.

For every mesh, `mass.measure` must give the part's volume from its drawing
within 1e-6, and the sphere's error must fall by about 4 with each level. Four
times the slices must divide the slicing error by 14 to 18 across the axis, and
by more than 10 elsewhere. The storage reported as least is used for a whole
integration and must give the same volume, bit for bit.

The unit tests draw the slanted sections of the small part again in Python, as
pictures made from the drawing, and compare the number of outlines and holes
and their areas.

The answer is erased before each timing sample, and must equal the checked one
after it. Any failure stops the run with exit status 1. No speed is ever a
failure.

Ten faults put into copies of the library were each caught: all segments
reversed, only the bore's reversed, crossings at the middle of edges, and a
skipped triangle in `std/section`; a path one segment short, lost directions
and unjoined loops in `std/contour`; a missing triangle and a wrong divisor in
`std/mass`; and a sphere stretched along one axis.

## Results

Measured on an Apple M4 Pro with Homebrew Clang 23.1.8 and the Go-built release
compiler at `b480cf51`, with `std/contour` from `44f8f8d3`. The machine was
busy: the one-minute load was 18 before and 93 after, on 14 cores. See
[the raw samples](m4-pro.json).

### Convergence

Errors are relative to `mass.measure` on the same mesh.

| Case | Triangles | Volume by `mass.measure` | 16 slices | 64 slices | 256 slices |
| --- | ---: | ---: | ---: | ---: | ---: |
| Part, across the axis | 1,280 | 5.162236 | +5.7e-06 | +3.5e-07 | +2.2e-08 |
| Part, across the axis | 5,120 | 5.170019 | +5.7e-06 | +3.5e-07 | +2.2e-08 |
| Part, across the axis | 20,480 | 5.170505 | +5.7e-06 | +3.5e-07 | +2.2e-08 |
| Part, slanted | 1,280 | 5.162236 | +7.5e-04 | -3.2e-05 | -1.0e-06 |
| Part, slanted | 5,120 | 5.170019 | +7.5e-04 | -3.3e-05 | -1.1e-06 |
| Part, slanted | 20,480 | 5.170505 | +7.5e-04 | -3.3e-05 | -1.1e-06 |
| Sphere, slanted | 1,280 | 4.152741 | +1.9e-03 | +1.2e-04 | -5.3e-06 |
| Sphere, slanted | 5,120 | 4.179739 | +2.0e-03 | +1.3e-04 | +4.9e-06 |
| Sphere, slanted | 20,480 | 4.186525 | +2.0e-03 | +1.2e-04 | +8.0e-06 |

- **The two agree.** Across the axis the error falls by 16 for every 4 times
  as many slices, as the midpoint rule's must, down to 2e-8.
- **The direction matters more than the mesh.** 64 slanted
  slices of the part still have a larger error than 16 across its axis. The
  number of triangles hardly changes the errors.
- At a slant, the area has a kink at every vertex. So the error does not fall
  by exactly 16, and can change sign.

### Working storage

Scratch for one section at a time, in slices the caller supplies. The library
allocates nothing.

| Case | Triangles | Largest section | Mesh | Enough for any plane | As timed | Least |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Part, across the axis | 1,280 | 512 segments | 45.5 KiB | 155.0 KiB | 71.1 KiB | 50.1 KiB |
| Part, across the axis | 5,120 | 2,048 segments | 180.5 KiB | 620.0 KiB | 284.1 KiB | 200.1 KiB |
| Part, across the axis | 20,480 | 8,192 segments | 720.5 KiB | 2,480.0 KiB | 1,136.1 KiB | 800.1 KiB |
| Part, slanted | 1,280 | 470 segments | 45.5 KiB | 155.0 KiB | 68.1 KiB | 46.0 KiB |
| Part, slanted | 5,120 | 1,834 segments | 180.5 KiB | 620.0 KiB | 269.0 KiB | 179.2 KiB |
| Part, slanted | 20,480 | 7,302 segments | 720.5 KiB | 2,480.0 KiB | 1,073.5 KiB | 713.2 KiB |
| Sphere, slanted | 1,280 | 96 segments | 30.0 KiB | 155.0 KiB | 41.8 KiB | 9.4 KiB |
| Sphere, slanted | 5,120 | 192 segments | 120.0 KiB | 620.0 KiB | 153.5 KiB | 18.8 KiB |
| Sphere, slanted | 20,480 | 384 segments | 480.0 KiB | 2,480.0 KiB | 587.0 KiB | 37.5 KiB |

- **Enough for any plane** is one element per triangle in all four slices:
  segments, results, paths and links.
- **As timed** has room for every triangle in `cut`'s slice only. `join`'s
  slices fit the largest section. A shorter slice makes `cut` count first,
  which doubles its work.
- **Least** fits all four slices to the largest section.

The sphere's sections grow with the square root of its triangles, and the
part's with the number itself, because each of its walls is one band of
triangles from top to bottom. So fitting the slices saves far more on the
sphere.

### Time of each step, for 16 sections

| Case | Triangles | Segments | `cut` | `join` | Areas | `cut`, per triangle | `join`, per segment | `join` / `cut` |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Part, across the axis | 1,280 | 6,144 | 156 µs | 961 µs | 8.12 µs | 7.6 ns | 156 ns | 5.8x (5.5 to 6.1) |
| Part, across the axis | 5,120 | 24,576 | 618 µs | 4.75 ms | 32.4 µs | 7.5 ns | 193 ns | 7.8x (7.5 to 8.1) |
| Part, across the axis | 20,480 | 98,304 | 2.45 ms | 22.1 ms | 133 µs | 7.5 ns | 225 ns | 9.0x (8.6 to 9.3) |
| Part, slanted | 1,280 | 3,054 | 145 µs | 432 µs | 4.03 µs | 7.1 ns | 142 ns | 3.1x (2.7 to 3.3) |
| Part, slanted | 5,120 | 11,870 | 540 µs | 2.26 ms | 15.7 µs | 6.6 ns | 190 ns | 4.0x (4.0 to 4.2) |
| Part, slanted | 20,480 | 47,126 | 2.11 ms | 10.1 ms | 64.9 µs | 6.4 ns | 214 ns | 4.7x (4.6 to 4.8) |
| Sphere, slanted | 1,280 | 1,182 | 135 µs | 106 µs | 1.56 µs | 6.6 ns | 90 ns | 0.8x (0.7 to 0.8) |
| Sphere, slanted | 5,120 | 2,378 | 489 µs | 280 µs | 3.14 µs | 6.0 ns | 118 ns | 0.6x (0.5 to 0.6) |
| Sphere, slanted | 20,480 | 4,746 | 1.9 ms | 705 µs | 6.3 µs | 5.8 ns | 149 ns | 0.4x (0.3 to 0.4) |

- **`cut` pays for every triangle**, 6 to 8 ns, whether the plane meets it or
  not.
- **`join` pays for every segment**, 90 to 225 ns, and more in larger
  sections. It sorts twice and searches, in O(n log n).
- So the share of triangles that a plane meets decides which one dominates.
  On the part `join` takes 3 to 9 times as long as `cut`, and on the sphere
  less time than `cut`.

### Time of a whole integration

| Case | Triangles | `mass.measure` | 16 slices | 64 slices | 256 slices | 16 slices / `mass.measure` |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Part, across the axis | 1,280 | 20.1 µs | 1.13 ms | 4.65 ms | 16.7 ms | 55x (53 to 59) |
| Part, across the axis | 5,120 | 79 µs | 5.48 ms | 21.7 ms | 85.5 ms | 70x (67 to 74) |
| Part, across the axis | 20,480 | 319 µs | 25.1 ms | 100 ms | 399 ms | 78x (76 to 81) |
| Part, slanted | 1,280 | 19.9 µs | 589 µs | 2.55 ms | 10.3 ms | 30x (29 to 31) |
| Part, slanted | 5,120 | 80.9 µs | 2.82 ms | 11.3 ms | 44.5 ms | 34x (34 to 36) |
| Part, slanted | 20,480 | 324 µs | 12.1 ms | 48.4 ms | 199 ms | 39x (37 to 40) |
| Sphere, slanted | 1,280 | 19.4 µs | 232 µs | 1.05 ms | 4.29 ms | 12.3x (11.6 to 12.6) |
| Sphere, slanted | 5,120 | 79.2 µs | 768 µs | 3.28 ms | 13.1 ms | 9.4x (9.3 to 9.7) |
| Sphere, slanted | 20,480 | 314 µs | 2.59 ms | 10.6 ms | 42.6 ms | 8.0x (7.8 to 8.7) |

For volume alone, use [`mass.measure`](../../docs/mass.md). It avoids
slice approximation and still has floating-point limits. In these tests,
16 slices took 8 to 78 times as long. When you need the sections anyway,
adding up their areas costs little extra.

## Limits

- There are two shapes, both closed, and no section has a junction or a pair
  of segments that cancel.
  [`tests/section_test.go`](../../tests/section_test.go) covers harder input
  for `cut`.
- No plane goes exactly through a vertex. On the largest slanted part, 4 of
  744,508 cuts are too short for `f32` and have no segment. Their loops are
  closed without them.
- Every call repeats the same input with warm caches and mapped pages. The
  cost of allocating storage is not included.
- Processor time leaves out waiting, but not the effects of shared caches and
  clock speed. Prefer ratios within a run to times from different runs.
- The results cover the Go-built compiler on one arm64 Mac. The self-hosted
  compiler, x86-64 and Wasm were not measured.
