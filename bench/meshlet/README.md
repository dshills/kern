# Meshlet culling over terrain

For this flight I'd start with **4×4 tiles and a 128-triangle cap**.
That saves 74.6% of whole-mesh submissions for about 4.15 µs of CPU
culling per frame. Halving the cap saves another 1,109 triangles per
frame, roughly doubles scan time and increases vertex duplication.
Whether that's worthwhile depends on the renderer. This benchmark
counts triangles and times CPU work only.

## Reproduce

With std/meshlet available, run from the checkout root.

```sh
go build -o ./kern ./cmd/kern
./kern build --opt=release -o /tmp/fly bench/meshlet/fly.kern
/tmp/fly
(cd bench/meshlet && ../../kern test --human)
```

The [recorded run](m4-pro.csv) used an Apple M4 Pro (macOS arm64)
with base `9b342295` and the meshlet implementation integrated in `2e6c05a2`.

## Measurements

| Order | Triangle cap | Groups | Triangles/frame | Saved | Extra vertex slots | Build µs | Scan µs/frame |
|---|---:|---:|---:|---:|---:|---:|---:|
| Whole | — | 1 | 32,768 | 0% | 0% | — | 0.019 |
| Rows | 32 | 1,024 | 7,828 | 76.1% | 109.2% | 390 | 15.468 |
| Rows | 64 | 512 | 10,035 | 69.4% | 103.1% | 366 | 7.311 |
| Rows | 128 | 256 | 12,713 | 61.2% | 100.0% | 361 | 3.748 |
| Rows | 256 | 130 | 21,092 | 35.6% | 100.0% | 300 | 2.066 |
| Tiles | 32 | 1,024 | 6,598 | 79.9% | 53.8% | 336 | 15.014 |
| Tiles | 64 | 512 | 7,217 | 78.0% | 38.5% | 319 | 8.175 |
| Tiles | 128 | 256 | 8,326 | 74.6% | 30.8% | 329 | 4.147 |
| Tiles | 256 | 128 | 10,526 | 67.9% | 26.9% | 310 | 1.906 |

The terrain has 128×128 unit cells with sinusoidal heights, two triangles
per cell and 16,641 shared vertices. The camera makes a 180-frame circle
of radius 42 at heights 13–23, aimed down and along the tangent. It uses
a 60° vertical field of view, 16:9 aspect, near/far 0.25/58 and WebGPU
depth. Its frustum always intersects the whole terrain AABB.

The packer consumes contiguous triangles. A row spans the terrain,
so wide clusters can survive culling even when little of the row is
in view. Tiling visits cells in row order within each 4×4 block.
All builds cap local vertices at 256. A full row needs 258 vertices,
which explains the extra groups at the largest row cap. Extra slots
measure total remap entries divided by source vertices minus one.
They quantify repeated references across groups, not copies of vertex
attributes or measured shader invocations.

Each CSV row reports medians of nine runs after one warmup per operation.
Build covers one meshlet.build with preallocated buffers. Scan covers
180 frames of std/frustum AABB tests and triangle accumulation, using
one group for the whole mesh (CSV cap zero). Divide flight_ns by 180 for
ns/frame. Setup, validation, rendering and draw command generation are
excluded. Rows run sequentially, so small timing differences can reflect
machine load.

## Correctness

For every frame, mark each vertex with the planes it lies strictly
outside. A triangle can be safely rejected if its three masks share
a bit. Every other triangle must belong to a retained group, including
triangles crossing the view with all vertices outside. This conservative
reference can overcount near corners and ignores occlusion and facing.
All eight builds retained all 1,000,299 candidate triangle-frame pairs.

The program also checks contiguous triangle coverage, reconstructs every
source index through the local remap, and checks timed totals against
validation. Tests cover a small flight, equivalent face sets, boundary
contact and a deliberately incorrect box that drops a crossing triangle.
