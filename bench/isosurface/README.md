# Meshes from sampled fields

This benchmark times the steps from a signed distance function to a shaded
mesh. It measures `sample`, `measure` and `extract` from
[`std/isosurface`](../../std/isosurface.kern), and `normals` from
[`std/mesh`](../../std/mesh.kern). It asks what each costs, and how that
changes with the model and the grid.

Run these commands from the checkout root with Go, Clang and Python 3.11 or
later installed.

```sh
python3 bench/isosurface/extraction.py --smoke    # answers only, a few seconds
python3 bench/isosurface/extraction.py            # about a minute
python3 -m unittest discover bench/isosurface
```

`-o FILE` keeps every sample as JSON, and `--show FILE` prints its tables
again. `--rounds` changes the number of samples. By default the script builds
`./cmd/kern` from the checkout. `--kern PATH` uses another compiler, with its
own standard library.

## What is measured

There are two models, both built with [`std/sdf`](../../std/sdf.kern):

- **Sphere.** One call of `sdf.sphere`, with radius 1.
- **Bracket.** A rounded plate with a boss blended onto it and a ring below,
  then a bore and four bolt holes cut out. It evaluates nine shapes for every
  sample. The bore, the bolt holes and the ring make six ways through it.

Each is sampled in the same cube with 32, 64 and 128 cells along an axis.

The four steps are timed apart. `measure` and `extract` read samples made
before, and `normals` reads a mesh made before. `extract` always measures
first, so its time includes one `measure`. A caller who wants exact storage
calls both and pays for measuring twice.

A timing sample is the processor time of the thread for 16 calls on the small
grid, 4 on the medium or 1 on the large. One call before it is not timed.
There are 48 rounds. In each, all 24 combinations of step, model and grid run
one after the other, and the order changes so that each takes every place
equally often. Ratios are taken within a round. The tables give their median
and quartiles. Allocation and checks run outside the timer, except that each
timed call checks its result and reads one output value.

## What is checked

Before any timing, for each model and grid:

- Points known from the drawing are inside or outside the model, and every
  sample is the field's value at its own point.
- The number of vertices is what the samples give. The check counts edges
  with ends on different sides, without using the library's traversal.
- `extract` agrees with `measure`, and no solid sample is on the grid's
  outside.
- The mesh is one closed piece. Every edge has exactly two triangles, which
  run along it in opposite directions.
- Vertices - edges + triangles is 2 for the sphere and -10 for the bracket,
  which means 0 and 6 ways through.
- No vertex is further from the surface than interpolation allows.
- The mesh's volume is positive, so triangles face out. It is as near to the
  volume of the solid samples as half a cell over the whole surface.
- Every normal is a unit vector, and points out wherever the model is smooth
  for a cell around.

The script then compares the grids. Halving the cells must divide the
sphere's largest distance and its volume error by about 4, and its mean normal
error by about 2. The bracket's volume must settle too. The unit tests count
the small sphere's cells, vertices and triangles again in Python, from its
formula.

The answer is erased before each timing sample, and must equal the checked
one after it. Any failure stops the run with exit status 1. No speed is ever a
failure.

Eight faults put into a copy of `std/isosurface` were each caught: reversed
winding, vertices at the middle of edges, one wrong tetrahedron case, a
missing pair of tetrahedra, mixed-up layers, a snapping distance of a quarter
edge, swapped axes, and skipped cells.

## Skipping inactive cells

The extractor now shares a four-bit sign mask between neighboring cells and
only gathers the eight field values when a cell crosses the surface. It also
skips clearing scratch layers that have stayed empty.

On the M4 Pro, 12 interleaved release rounds gave the following median
extraction times. The ratio is the median of the paired ratios.

| Model | Cells | Baseline | With masks | Ratio |
| --- | ---: | ---: | ---: | ---: |
| Sphere | 32³ | 1.86 ms | 1.43 ms | 0.776 |
| Sphere | 64³ | 9.67 ms | 6.27 ms | 0.664 |
| Sphere | 128³ | 56.7 ms | 29.7 ms | 0.524 |
| Bracket | 32³ | 1.94 ms | 1.52 ms | 0.791 |
| Bracket | 64³ | 10.2 ms | 6.69 ms | 0.661 |
| Bracket | 128³ | 59.0 ms | 31.4 ms | 0.538 |

A separate six-round check gave 29.4 ms and 31.1 ms for the two 128³
models. Dense noise and checkerboard grids at 32³ took about 1–2% longer
in the paired run. These measurements cover extraction only. Evaluating
the bracket's field still dominates its total cost.

## Sampling without scaling

`sdf.capsule` and `sdf.torus` scale coordinates near the end of the f64
range, and used to multiply and divide all others by 1. They now test for the
usual case once and leave the scaling out. Every distance is the same, bit for
bit.

On the M4 Pro, 8 interleaved release rounds gave these median times for
`sample`, with other work running on the machine. The ratio is the median of
the paired ratios.

| Model | Cells | Baseline | Without scaling | Ratio |
| --- | ---: | ---: | ---: | ---: |
| Bracket | 32³ | 4.06 ms | 1.98 ms | 0.494 |
| Bracket | 64³ | 30.7 ms | 15.1 ms | 0.498 |
| Bracket | 128³ | 233 ms | 123 ms | 0.511 |

The sphere uses neither shape, and its code did not change.

## Baseline before skipping inactive cells

Measured on an Apple M4 Pro with Homebrew Clang 23.1.8 and the Go-built release
compiler at `0887c4e5`. The one-minute load was 11.3 before and 5.8 after, on
14 cores. See [the raw samples](m4-pro.json).

| Model | Grid | Samples | Active cells | Vertices | Triangles | Euler | Largest distance | Mean normal error |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| sphere | small, 32³ cells | 35,937 | 2,976 (9.1%) | 8,912 | 17,820 | 2 | 0.0024 | 0.018 |
| sphere | medium, 64³ cells | 274,625 | 11,934 (4.6%) | 35,698 | 71,392 | 2 | 0.00059 | 0.0089 |
| sphere | large, 128³ cells | 2,146,689 | 47,714 (2.3%) | 142,752 | 285,500 | 2 | 0.00015 | 0.0044 |
| bracket | small, 32³ cells | 35,937 | 2,948 (9.0%) | 10,214 | 20,448 | -10 | 0.044 | 0.033 |
| bracket | medium, 64³ cells | 274,625 | 11,924 (4.5%) | 40,970 | 81,960 | -10 | 0.02 | 0.033 |
| bracket | large, 128³ cells | 2,146,689 | 47,328 (2.3%) | 164,580 | 329,180 | -10 | 0.012 | 0.016 |

An active cell is one the surface passes through. Distance is the largest
field value at a vertex. On the bracket it falls more slowly, because sharp
edges are cut off. Normal errors are distances between unit vectors. They
leave out vertices near an edge of the model. Finer grids leave out fewer, so
the bracket's column does not compare like with like.

| Step | Model | Grid | Median | Fastest | Per sample | Per triangle |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| `sample` | sphere | small | 74.4 µs | 72.7 µs | 2.07 ns | 4.2 ns |
| `sample` | sphere | medium | 546 µs | 537 µs | 1.99 ns | 7.6 ns |
| `sample` | sphere | large | 4.17 ms | 4.13 ms | 1.94 ns | 14.6 ns |
| `sample` | bracket | small | 3.66 ms | 3.61 ms | 101.82 ns | 178.9 ns |
| `sample` | bracket | medium | 28 ms | 27.7 ms | 101.99 ns | 341.8 ns |
| `sample` | bracket | large | 218 ms | 215 ms | 101.52 ns | 662.1 ns |
| `measure` | sphere | small | 904 µs | 883 µs | 25.14 ns | 50.7 ns |
| `measure` | sphere | medium | 4.72 ms | 4.63 ms | 17.19 ns | 66.1 ns |
| `measure` | sphere | large | 28.1 ms | 27.6 ms | 13.10 ns | 98.5 ns |
| `measure` | bracket | small | 948 µs | 922 µs | 26.39 ns | 46.4 ns |
| `measure` | bracket | medium | 5 ms | 4.82 ms | 18.19 ns | 60.9 ns |
| `measure` | bracket | large | 29.1 ms | 28.3 ms | 13.56 ns | 88.4 ns |
| `extract` | sphere | small | 1.8 ms | 1.76 ms | 50.01 ns | 100.9 ns |
| `extract` | sphere | medium | 9.41 ms | 9.19 ms | 34.26 ns | 131.8 ns |
| `extract` | sphere | large | 56.3 ms | 53.9 ms | 26.23 ns | 197.2 ns |
| `extract` | bracket | small | 1.89 ms | 1.85 ms | 52.71 ns | 92.6 ns |
| `extract` | bracket | medium | 9.95 ms | 9.54 ms | 36.24 ns | 121.4 ns |
| `extract` | bracket | large | 56.6 ms | 55.5 ms | 26.37 ns | 171.9 ns |
| `mesh.normals` | sphere | small | 783 µs | 755 µs | – | 43.9 ns |
| `mesh.normals` | sphere | medium | 3.25 ms | 3.2 ms | – | 45.5 ns |
| `mesh.normals` | sphere | large | 12.6 ms | 12.4 ms | – | 44.2 ns |
| `mesh.normals` | bracket | small | 733 µs | 718 µs | – | 35.8 ns |
| `mesh.normals` | bracket | medium | 3.05 ms | 2.97 ms | – | 37.2 ns |
| `mesh.normals` | bracket | large | 12.2 ms | 12 ms | – | 37.1 ns |

| Step | Unit | Sphere, large / small | Bracket, large / small |
| --- | --- | ---: | ---: |
| `sample` | sample | 0.94x (0.93 to 0.95) | 1.00x (0.99 to 1.00) |
| `measure` | sample | 0.52x (0.52 to 0.55) | 0.51x (0.50 to 0.52) |
| `extract` | sample | 0.52x (0.51 to 0.53) | 0.50x (0.49 to 0.53) |
| `mesh.normals` | triangle | 1.01x (1.00 to 1.02) | 1.03x (1.02 to 1.05) |

| Model | Grid | `extract` / `measure` |
| --- | --- | ---: |
| sphere | small | 2.00x (1.99 to 2.01) |
| sphere | medium | 1.98x (1.96 to 2.02) |
| sphere | large | 1.95x (1.93 to 2.00) |
| bracket | small | 2.00x (1.99 to 2.01) |
| bracket | medium | 1.98x (1.97 to 2.04) |
| bracket | large | 1.96x (1.90 to 2.00) |

Observations from the baseline run follow.

- **The model decides the cost of sampling.** The bracket takes about 50 times
  as long per sample as the sphere. On the large grid, sampling it takes
  218 ms, and `extract` and `normals` together 69 ms. For the sphere the
  order is reversed: 4 ms against 69 ms.
- **`measure` pays for every cell, and more for active ones.** About 8.7 ns a
  cell plus 210 ns an active cell fits the sphere, and 8.8 ns plus 223 ns the
  bracket. Both pairs were solved from the small and large medians, and
  predict the medium one within 1%. On the large grid, about two thirds of
  the time goes to walking the cells, though only 2.3% are active. That is
  also why the cost per sample halves from small to large.
- **`extract` costs two measurements.** Writing the mesh adds almost nothing
  to walking it a second time.
- **Normals cost the same per triangle** at every size, 36 to 46 ns.

## Limits

- There are two models, both closed, and the grids are cubes. Another model
  has another share of active cells, which changes `measure` and `extract`.
- No vertex on these grids was close enough to a sample to snap to it. Flat
  faces on the grid take that path, and it is not timed.
  [`isosurface_zeros`](../../tests/run/isosurface_zeros.kern) tests it.
- Every call repeats the same input with warm caches and mapped pages. A first
  call may be slower. The cost of allocating storage is not included.
- The fit above describes these six meshes. It was not tested on others.
- The machine was not idle. Processor time leaves out waiting, but not the
  effects of shared caches and clock speed. Compare medians across runs with
  care, and prefer ratios within a run.
- Release builds are split into LLVM modules, and what each can inline affects
  times. [The mesh benchmark](../mesh/README.md#how-compiler-partitioning-affects-the-results)
  shows how much. That was not studied here.
- The results cover the Go-built compiler on one arm64 Mac. The self-hosted
  compiler, x86-64 and Wasm were not measured.
