# Welding, smooth normals and edge preparation

This benchmark times three steps that prepare an indexed mesh for drawing. It measures
`weld` and `smooth_normals` from [`std/mesh`](../../std/mesh.kern), and
`prepare_welded` from [`std/edges`](../../std/edges.kern). It asks what each
costs, and how the cost per triangle changes on a mesh 16 times as large.

Run these commands from the checkout root with Go, Clang and Python 3 installed.

```sh
python3 bench/mesh/welding.py --smoke    # answers only, a few seconds
python3 bench/mesh/welding.py            # about ten seconds
python3 -m unittest discover bench/mesh
```

`-o FILE` keeps every sample as JSON, and `--show FILE` prints its tables
again. `--rounds` changes the number of samples. By default the script builds
`./cmd/kern` from the checkout. `--kern PATH` uses another compiler, with its
own standard library.

## What is measured

The surface is a torus with radii 3 and 1, made from its formula. The last
ring and the last side repeat the vertices of the first, as texture seams do.
Welding joins those two seams, and the corner where they cross has four
vertices at one position.

Torus construction, allocation and full result checks run outside the timer.
Each timed call checks its result count and samples one output value. `smooth_normals` and `prepare_welded` get groups worked out from the
grid, so no step times another.

A sample is the processor time of the thread for 64 calls on the small mesh or
4 on the large one. One call before it is not timed. There are 60 rounds. In
each, the three steps on both meshes run one after the other, and the order
changes so that each takes every place equally often. Ratios are taken within
a round. The tables give their median and quartiles.

## What is checked

Before any timing, for each mesh:

- `weld` finds rings x sides positions, and every group is the one that the
  grid gives.
- Every smooth normal is a unit vector, equal across the seams, and close to the
  torus's exact normal. The error must fall about 16 times on the large mesh,
  which is 4 times finer.
- Without welding, the seams show: normals are more than 4 times further off,
  and 2 x (rings + sides) edges are boundaries.
- Once welded there are 3 x rings x sides edges and no boundaries. Each edge has
  two different triangles that contain it and agree on the winding. The
  edges are in order, and every face points outward.

The answer is erased before each sample, and must equal the checked one after
it. Any failure stops the run with exit status 1. No speed is ever a failure.

## Results

Measured on an Apple M4 Pro with Homebrew Clang 23.1.8 at `3292ecdc`, with
a one-minute load of 4.5 on 14 cores. See [the raw samples](m4-pro.json).

| Mesh | Rings x sides | Vertices | Triangles | Positions | Edges | Normal error | Without welding |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| small | 64 x 32 | 2,145 | 4,096 | 2,048 | 6,144 | 0.0031 | 0.11 |
| large | 256 x 128 | 33,153 | 65,536 | 32,768 | 98,304 | 0.00019 | 0.027 |

The errors are distances between unit vectors, the largest on each mesh.

| Step | Mesh | Median | Fastest | Median per triangle |
| --- | --- | ---: | ---: | ---: |
| `mesh.weld` | small | 46.1 µs | 45.3 µs | 11.3 ns |
| `mesh.weld` | large | 1.3 ms | 1.25 ms | 19.8 ns |
| `mesh.smooth_normals` | small | 149 µs | 148 µs | 36.4 ns |
| `mesh.smooth_normals` | large | 2.35 ms | 2.33 ms | 35.8 ns |
| `edges.prepare_welded` | small | 485 µs | 467 µs | 118.3 ns |
| `edges.prepare_welded` | large | 10.4 ms | 10.3 ms | 159.4 ns |

| Step | Time per triangle, large / small |
| --- | ---: |
| `mesh.weld` | 1.76x (1.74 to 1.78) |
| `mesh.smooth_normals` | 0.99x (0.98 to 0.99) |
| `edges.prepare_welded` | 1.35x (1.34 to 1.37) |

The cost of smoothing grows in proportion to the mesh. The other two steps
sort, so they cost more per triangle on the large one.

## How compiler partitioning affects the results

On the M4 Pro, the Go-built release compiler at `8670e863` split the
benchmark across three LLVM modules. The sort inside `mesh.weld` could
see only a declaration of `mesh.before`. Its machine code contained 28
direct call sites for that comparator. The same happened to
`edges.link_before` inside `edges.grouped_links`.

To reproduce the sensitivity, change the odd-round expression in `turn`
from `(round + n - i) % n` to `(round + n - i % n) % n`. The caller
always supplies `i < n`, and the timer excludes `turn`. This change put
`mesh.before` in the same module as its sort. All 28 call sites disappeared.
The edge comparator stayed separate. Module placement can vary by host.

The table shows medians of nine interleaved release runs per build, each
with six rounds and the usual 64 small and four large calls per sample.
The visibility experiments supplied comparator bodies as
`available_externally` in the calling LLVM module before compilation.

| Build | Small weld | Large weld | Large edge preparation |
| --- | ---: | ---: | ---: |
| Original | 46.3 µs | 1.308 ms | 10.40 ms |
| Original with both bodies visible | 31.1 µs | 1.167 ms | 8.60 ms |
| Equivalent expression | 30.6 µs | 1.169 ms | 10.41 ms |
| Equivalent expression with comparator inlining disabled for welding | 44.0 µs | 1.276 ms | 10.39 ms |

Changing object link order moved welding times by less than 1%. All
builds produced identical check records. Check comparator placement before
attributing a timing change to a library edit.

The Go-built compiler began exposing short library callbacks across release
units in `3ba66034`. A [60-round rerun](m4-pro-callbacks.json) on the M4 Pro
measured 31.3 µs for small welds, 1.18 ms for large welds and 8.66 ms for
large edge preparation. These separate runs agree with the controlled
visibility experiment above. Large smoothing remained at 2.35 ms.

### Self-hosted comparison

At `5d10338b`, both default self-hosted release builds inlined the
comparators behind a callback identity check. An indirect call handles
other callbacks. The equivalent edit to `turn` left both sorts unchanged.
The Go-built compiler still moved the welding comparator between units.

These are medians from eight interleaved blocks of six rounds per binary
on the same M4 Pro with Clang 23.1.8. Each block used a fresh process.

| Release compiler | Small weld, original | Small weld, edited | Large normals, original | Large edge preparation, original |
| --- | ---: | ---: | ---: | ---: |
| Go-built | 46.6 µs | 30.9 µs | 2.352 ms | 10.461 ms |
| Self-hosted | 35.8 µs | 35.8 µs | 2.759 ms | 9.167 ms |

For this revision, inspect the default release binary with `objdump -d`.
Requesting `--emit-llvm` disabled splitting in both compilers and hid the
placement difference. In single-module builds, large-mesh smoothing took
2.306 ms with the Go-built compiler and 2.307 ms with the self-hosted one.

### Isolating the smoothing difference

At the same revision, the self-hosted compiler stored floating-point
literal text in each function's string table. Its sharing rule excluded
functions with any string entries. That prevented five small math helpers
from being inlined across modules in this benchmark.

A separate test rebuilt just the LLVM unit containing smoothing, exposing
the helper bodies with `available_externally` and keeping every other
object fixed. Each build ran eight interleaved blocks of six rounds.

| Bodies visible to the smoothing unit | Large smoothing median |
| --- | ---: |
| Original relinked build | 2.824 ms |
| Add `math.is_finite` and `math.abs` | 2.473 ms |
| Also add `Vec3.length`, `geometry.finite` and `Vec3.largest` | 2.318 ms |
| Single-module control | 2.325 ms |

Both meshes produced identical vertex buffers across the variants.
The five-body result measures the effect of visibility in captured LLVM
units. A compiler implementation may also change how it groups functions.

## Limits

- Both meshes are regular grids with their vertices in order. Scanned or
  shuffled meshes give the sorts other work.
- Every call repeats the same input, so the processor can learn the small
  mesh's branches. Its first calls may be slower.
- A regular grid cannot tell weighting by angle from equal weights. Replacing
  one by the other passes here. [`mesh_normals`](../../tests/run/mesh_normals.kern)
  tests the weights.
- The saved 60-round report uses the Go-built compiler. The separate
  compiler comparison covers one arm64 machine. Wasm was not measured.
