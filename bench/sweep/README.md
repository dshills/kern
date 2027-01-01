# Sweeps: one size, a uniform taper, and one per axis

This measures the three ways in which [`std/sweep`](../../std/sweep.kern)
makes a mesh: `sweep_into`, `sweep_scaled_into` and `sweep_scaled_xy_into`. It
asks what a taper costs, and what the scaled functions cost when every scale
is 1 and the mesh is the same.

**Use the simplest sweep that fits.** On these shapes, a uniform taper
takes 1.55 to 2.25 times as long as no taper. Independent scales take
2.37 to 3.38 times as long. The rib takes 23.6 µs with two-axis taper,
and the 144-station deck takes 65.7 µs. These are mesh generation costs.
Spline Flight builds its meshes once at setup.

Run it from anywhere in a checkout, with Go, Clang and Python 3 installed:

```sh
python3 bench/sweep/sweeping.py --smoke    # answers only, a few seconds
python3 bench/sweep/sweeping.py            # under a minute
python3 -m unittest discover bench/sweep
```

`-o FILE` keeps every sample as JSON, and `--show FILE` prints its tables
again. `--rounds` and `--calls` change the number of samples and the calls in
each. `--kern PATH` uses another compiler, with its own standard library.

## What is measured

The shapes have the dimensions of
[Spline Flight](../../examples/web-graphics/spline-flight/README.md):

| Shape | Path | Profile | Taper |
| --- | --- | --- | --- |
| rib | the arch, 37 stations, open with caps | the 8 corners of the outer rib | the demo's: 1 to 0.66 outward, 1 to 0.949 in depth |
| deck | the closed loop, 144 stations | 6 corners | the same amounts, once around the loop |
| rail | the closed loop, 144 stations | 4 corners of the left rail | as for the deck |

Two things differ from the demo. Its arches use upright frames, while here `frames_from_points_into` carries the frames along the arch. Its
track has one size, so the loop's taper is made up. A uniform taper uses the
outward scale for both axes.

Each shape is swept in six ways. Two of them, scales of 1, must give the mesh
of `sweep_into`. A third gives `sweep_scaled_xy_into` the uniform taper as
equal pairs, and must give the mesh of `sweep_scaled_into`.

A sample is the processor time of the thread for 200 calls in a row, after one
call that is not timed. There are 60 rounds. In each the six ways run one
after the other, and the order changes so that each takes every place equally
often. Ratios are taken within a round, which cancels most of a busy host's
load; the tables give their median and quartiles. The steps from points to
frames are timed apart, because every sweep shares them.

## What is checked

Before any timing, for each shape and each way:

- The mesh has the size from `sweep.size`, which is also counted apart in the
  program and in the script.
- Every position is exactly where its frame, corner and scale put it.
- Normals have length 1, every triangle faces the way of its normals, and the
  volume inside is positive.
- Slices of the exact size are enough, and nothing is written past the mesh. One
  element less in any of them is refused by name, with the outputs unchanged.
- Equivalent meshes have equal positions, texture coordinates and indices.
  Normals are equal too for `sweep_scaled_into`, and within 1e-6 for
  `sweep_scaled_xy_into`, whose documentation allows for rounding. They were
  equal in all of these shapes.
- A taper keeps the indices and texture coordinates, and changes positions.

After each sample the mesh must equal the one that was checked. Any failure
stops the run with exit status 1, and the script refuses incomplete output. No
speed is ever a failure. The tests of the library itself, with surfaces in
closed form and a search for cracks, are in
[`tests/`](../../tests/sweep_test.go).

## Results

Measured on an Apple M4 Pro running macOS arm64 with Homebrew Clang 23.1.8
at `9e0d07f7`. The one-minute load ranged from 20.4 to 21.6 on 14 cores.
Use the paired ratios when comparing methods on this busy machine.
See [the raw samples](m4-pro.json).

### Memory

| Shape | Stations | Corners | Vertices | Triangles | Output | Scratch | Frames | Scales | Scales per axis |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| rib | 37 | 8 | 608 | 588 | 26,512 B | 96 B | 3,848 B | 296 B | 592 B |
| deck | 144 | 6 | 1,740 | 1,728 | 76,416 B | 0 B | 14,976 B | 1,152 B | 2,304 B |
| rail | 144 | 4 | 1,160 | 1,152 | 50,944 B | 0 B | 14,976 B | 1,152 B | 2,304 B |

Output is vertices of 24 bytes, texture coordinates of 8 and indices of 4. It
does not depend on the way of sweeping, and nor does the scratch: 3 elements
of `u32` for each corner for caps, and none without. The scaled functions
need only their scales on top, 8 or 16 bytes for each station. `std/sweep`
allocates nothing; all of this is the caller's.

### Time for one mesh

| Shape | Sweep | Median | Fastest | Time / plain |
| --- | --- | ---: | ---: | ---: |
| rib | `sweep_into` | 6.97 µs | 6.73 µs | 1 |
| rib | `sweep_scaled_into`, scales of 1 | 8.12 µs | 7.85 µs | 1.17x (1.16 to 1.17) |
| rib | `sweep_scaled_xy_into`, scales of 1 | 23.6 µs | 22.6 µs | 3.38x (3.36 to 3.41) |
| rib | `sweep_scaled_into`, taper | 15.7 µs | 15.2 µs | 2.25x (2.24 to 2.27) |
| rib | `sweep_scaled_xy_into`, same taper | 23.6 µs | 22.7 µs | 3.38x (3.35 to 3.40) |
| rib | `sweep_scaled_xy_into`, taper per axis | 23.6 µs | 22.7 µs | 3.38x (3.36 to 3.40) |
| deck | `sweep_into` | 27.7 µs | 27.5 µs | 1 |
| deck | `sweep_scaled_into`, scales of 1 | 30.9 µs | 30.7 µs | 1.11x (1.11 to 1.12) |
| deck | `sweep_scaled_xy_into`, scales of 1 | 65.5 µs | 65.1 µs | 2.36x (2.35 to 2.37) |
| deck | `sweep_scaled_into`, taper | 42.9 µs | 42.7 µs | 1.55x (1.54 to 1.55) |
| deck | `sweep_scaled_xy_into`, same taper | 65.6 µs | 65.3 µs | 2.37x (2.36 to 2.38) |
| deck | `sweep_scaled_xy_into`, taper per axis | 65.7 µs | 65.4 µs | 2.37x (2.36 to 2.38) |
| rail | `sweep_into` | 18.7 µs | 18.6 µs | 1 |
| rail | `sweep_scaled_into`, scales of 1 | 21.1 µs | 21 µs | 1.13x (1.13 to 1.13) |
| rail | `sweep_scaled_xy_into`, scales of 1 | 45.3 µs | 44.9 µs | 2.42x (2.41 to 2.43) |
| rail | `sweep_scaled_into`, taper | 28.9 µs | 28.8 µs | 1.55x (1.54 to 1.55) |
| rail | `sweep_scaled_xy_into`, same taper | 45.4 µs | 45 µs | 2.42x (2.41 to 2.44) |
| rail | `sweep_scaled_xy_into`, taper per axis | 45.5 µs | 45.1 µs | 2.43x (2.42 to 2.44) |

`sweep_scaled_into` takes a short way at stations whose neighbors have the same
scale, so that scales of 1 cost it 11 to 17%. `sweep_scaled_xy_into` has no such
way: it takes the same time whatever the scales. For the same uniform taper:

| Shape | Same taper: per axis / uniform |
| --- | ---: |
| rib | 1.50x (1.49 to 1.51) |
| deck | 1.53x (1.53 to 1.53) |
| rail | 1.57x (1.56 to 1.57) |

The two-axis sweep measures how each frame turns relative to its neighbors.
It now shares the two angles across groups of up to eight profile edges.
This avoids repeating the arctangents at every vertex. Even a constant
scale still needs those angles when the caller supplies upright frames.

### Time for the path

| Path | Step | Median | Fastest |
| --- | --- | ---: | ---: |
| rib | frames | 3.3 µs | 3.18 µs |
| deck | table | 40.6 µs | 39.3 µs |
| deck | samples | 158 µs | 153 µs |
| deck | frames | 14.6 µs | 14.5 µs |
| rail | table | 40.4 µs | 39.3 µs |
| rail | samples | 157 µs | 153 µs |
| rail | frames | 14.6 µs | 14.5 µs |

`table` is the arc length table of the spline, `samples` the 144 even stations
and `frames` the frames from those. The rib's points are given, and only its
frames are timed. The loop's rows are the same work, measured twice.

These measurements use native arm64. The [wasm32 benchmark](wasm/README.md)
compares the same inputs in Node and native Kern.
