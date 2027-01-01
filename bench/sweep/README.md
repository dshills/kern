# Sweeps: one size, a uniform taper, and one per axis

This measures the three ways in which [`std/sweep`](../../std/sweep.kern)
makes a mesh: `sweep_into`, `sweep_scaled_into` and `sweep_scaled_xy_into`. It
asks what a taper costs, and what the scaled functions cost when every scale
is 1 and the mesh is the same.

**Use the simplest one that fits.** A uniform taper takes 1.6 to 2.2 times as
long as no taper. A scale for each axis takes 5 to 7 times as long, even where
all scales are 1. In absolute terms that is 51 µs for an arch and 0.16 ms for
a loop of 144 stations. It is little for a mesh that is made once, and a lot
for many that are made again in each frame.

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

An Apple M4 Pro, macOS arm64, Homebrew Clang 23.1.8, at `3289901a` plus this
directory. The machine was busy, with a one-minute load of about 11.5 on 14 cores,
so expect somewhat better times on a quiet one. A second run gave the
same median ratios within 3%. The samples are in [m4-pro.json](m4-pro.json).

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
| rib | `sweep_into` | 7.53 µs | 7.37 µs | 1 |
| rib | `sweep_scaled_into`, scales of 1 | 8.77 µs | 8.65 µs | 1.17x (1.16 to 1.18) |
| rib | `sweep_scaled_xy_into`, scales of 1 | 51.6 µs | 50.5 µs | 6.83x (6.79 to 6.87) |
| rib | `sweep_scaled_into`, taper | 16.3 µs | 16 µs | 2.17x (2.16 to 2.18) |
| rib | `sweep_scaled_xy_into`, same taper | 51.5 µs | 50.5 µs | 6.83x (6.80 to 6.90) |
| rib | `sweep_scaled_xy_into`, taper per axis | 51.4 µs | 50.5 µs | 6.83x (6.79 to 6.88) |
| deck | `sweep_into` | 31.9 µs | 28.5 µs | 1 |
| deck | `sweep_scaled_into`, scales of 1 | 35.5 µs | 31.6 µs | 1.11x (1.09 to 1.15) |
| deck | `sweep_scaled_xy_into`, scales of 1 | 159 µs | 148 µs | 5.04x (4.88 to 5.18) |
| deck | `sweep_scaled_into`, taper | 51.4 µs | 46.5 µs | 1.62x (1.56 to 1.67) |
| deck | `sweep_scaled_xy_into`, same taper | 160 µs | 148 µs | 5.08x (4.88 to 5.18) |
| deck | `sweep_scaled_xy_into`, taper per axis | 162 µs | 148 µs | 5.08x (4.92 to 5.17) |
| rail | `sweep_into` | 19.9 µs | 19 µs | 1 |
| rail | `sweep_scaled_into`, scales of 1 | 22 µs | 21.3 µs | 1.12x (1.10 to 1.13) |
| rail | `sweep_scaled_xy_into`, scales of 1 | 101 µs | 98.6 µs | 5.11x (5.02 to 5.19) |
| rail | `sweep_scaled_into`, taper | 32.3 µs | 31.2 µs | 1.63x (1.60 to 1.66) |
| rail | `sweep_scaled_xy_into`, same taper | 102 µs | 98.9 µs | 5.14x (5.03 to 5.23) |
| rail | `sweep_scaled_xy_into`, taper per axis | 101 µs | 98.9 µs | 5.16x (5.06 to 5.22) |

`sweep_scaled_into` takes a short way at stations whose neighbors have the same
scale, so that scales of 1 cost it 11 to 17%. `sweep_scaled_xy_into` has no such
way: it takes the same time whatever the scales. For the same uniform taper:

| Shape | Same taper: per axis / uniform |
| --- | ---: |
| rib | 3.15x (3.14 to 3.17) |
| deck | 3.15x (3.05 to 3.21) |
| rail | 3.13x (3.11 to 3.18) |

A profile of the running program puts most of that time in the normals, in
`stretched_normal` and in the arctangent of `turn_between`, which measures the
turn of the frames on both sides of every vertex. That turn is the same for all
corners of a station, so there may be room to save. This was not tried.

### Time for the path

| Path | Step | Median | Fastest |
| --- | --- | ---: | ---: |
| rib | frames | 3.33 µs | 3.28 µs |
| deck | table | 43.8 µs | 39.5 µs |
| deck | samples | 167 µs | 151 µs |
| deck | frames | 16.2 µs | 15.1 µs |
| rail | table | 40.9 µs | 39.3 µs |
| rail | samples | 156 µs | 151 µs |
| rail | frames | 15.4 µs | 15.1 µs |

`table` is the arc length table of the spline, `samples` the 144 even stations
and `frames` the frames from those. The rib's points are given, and only its
frames are timed. The loop's rows are the same work, measured twice.

Only native arm64 code was measured. The demo itself runs as wasm32.
