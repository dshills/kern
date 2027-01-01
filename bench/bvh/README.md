# Picking: std/bvh against testing every triangle

This measures [`std/bvh`](../../std/bvh.kern) finding the nearest triangle
along a ray. The comparison tests every triangle of the same mesh, for the
same rays, with the same triangle test. Meshes and rays are generated from
fixed seeds, so there is nothing to download and no data file.

The [City Block Study benchmark](block/README.md) uses geometry and camera
views from the wasm32 demo. It also rotates the city and its camera rays
together to measure how alignment with the tree's boxes affects picking.
The [wasm32 benchmark](wasm/README.md) builds the same city inside WebAssembly
and checks the tree and both front-only and two-sided picks byte for byte
against native Kern. The [worker benchmark](worker/README.md) measures how
building the tree off the main thread affects responsiveness, time to first
pick and query latency in Node. The [browser benchmark](browser/README.md)
runs those four arrangements in Chrome and measures animation frame gaps
while the tree is built, with drawing disabled. The [rendered City Block
benchmark](rendered/README.md) repeats the main-thread and worker builds
during flight on WebGPU and WebGL 2. The [startup benchmark](startup/README.md)
compares when to begin building the tree. The [clipping comparison](clipping/README.md)
checks which surface a click selects when a camera plane cuts through a building.

Run it from anywhere in a checkout, with Go, Clang and Python 3 installed:

```sh
python3 bench/bvh/run.py --smoke     # answers only, a few seconds
python3 bench/bvh/run.py             # 2,000 and 50,000 triangles
python3 bench/bvh/run.py --million   # and 1,000,000: a few minutes
python3 -m unittest discover bench/bvh
```

`-o FILE` keeps every sample as JSON, and `--show FILE` prints its tables
again. `--rounds` and `--builds` change the number of samples. `--kern PATH`
uses another compiler, whose standard library must include `std/bvh`. By
default the script builds `./cmd/kern` from the checkout in a temporary
directory.

## What is timed

| Mesh | Shape |
| --- | --- |
| torus | a rippled closed surface of even triangles |
| terrain | an open height field, nearly flat, with rough ground |
| stadium | a small detailed ball on a floor of two huge triangles |
| soup | loose triangles filling a cube |
| needles | long thin triangles in all directions, whose boxes overlap |

| Rays | Choice |
| --- | --- |
| coherent | a square of neighbouring pixels, as under a moving pointer |
| scattered | unrelated origins all round; half aim at a triangle, half anywhere in the mesh's box |
| miss | like scattered, but hit nothing although they enter the box |
| outside | never enter the box |

**Builds** are timed on their own, before any query, and include
allocating the tree. **Queries** run in pairs. A pair times one pass over the
rays by the scan and one by the tree, and the order alternates between rounds
and between ray sets. An untimed scan of one ray comes before each side, so
both start with the caches as a scan leaves them.

- **Tree** is that one pass. On a large mesh it mostly fetches memory.
- **Tree, repeated** is the mean of eight more passes straight after, with the
  nodes already in cache. Real picking is somewhere between the two.
- **Scan / tree** is the median of the ratios within each pair, and **range**
  is the smallest and largest. It uses the first pass, not the repeated ones.
- **Picks to repay it** is the median build divided by the time one scattered
  pick saves.

Times are processor time of the thread, not elapsed time. A first version used
elapsed time, and on a busy host it flattered the tree: a 300 ms scan was
interrupted many times and a 20 µs search hardly ever. Scans came out up to
six times slower than they were. Reading the clock costs under 0.1 µs, which
matters only in the `outside` rows, where a pass can be near 1 µs. Treat those
ratios as orders of magnitude.

## What is checked

The program compares the whole answer for every ray before timing: triangle,
`t`, weights and side, to the last bit. The scan reads its own copy of the
triangles, in mesh order, so a triangle lost by the build would show. Each
timed pass must then find the same number of hits and the same sums of
triangle numbers and `t`. Ray sets must live up to their names: `miss` and
`outside` hit nothing, and the other two hit something. Any failure stops the
run with exit status 1, and the script refuses incomplete output.

The scan shares the tree's triangle test, so this cannot find an error in that
test. The exact-integer comparison in
[`tests/bvh_test.go`](../../tests/bvh_test.go) covers it. No speed is ever a
failure here.

## Results

`run.py --million` on an Apple M4 Pro, macOS arm64, Homebrew Clang 23.1.8, at
`502f1161` plus this directory: 6 pairs for each row and 3 builds of each
mesh. The machine was very busy, with a one-minute load of 55 to 92 on 14 cores.
Processor time leaves out the waiting but not the effects of shared caches, so
expect better on a quiet machine.

Builds:

| Mesh | Triangles | Build, median | fastest | Picks to repay it |
| --- | ---: | ---: | ---: | ---: |
| torus | 1,980 | 630 µs | 619 µs | 52 |
| terrain | 1,922 | 538 µs | 534 µs | 36 |
| stadium | 1,938 | 618 µs | 615 µs | 60 |
| soup | 2,000 | 1.75 ms | 1.62 ms | 61 |
| needles | 2,000 | 751 µs | 717 µs | 36 |
| torus | 49,950 | 21.2 ms | 20.5 ms | 76 |
| terrain | 49,928 | 19.2 ms | 19.2 ms | 55 |
| stadium | 49,954 | 20.5 ms | 20.4 ms | 82 |
| soup | 50,000 | 29.3 ms | 29.1 ms | 42 |
| needles | 50,000 | 26.8 ms | 26.6 ms | 48 |
| torus | 1,000,000 | 540 ms | 538 ms | 120 |
| terrain | 999,698 | 464 ms | 457 ms | 72 |
| stadium | 998,002 | 503 ms | 486 ms | 110 |
| soup | 1,000,000 | 648 ms | 623 ms | 45 |
| needles | 1,000,000 | 675 ms | 669 ms | 65 |

Queries, per ray:

| Mesh | Triangles | Rays | Hit | Scan | Tree | Tree, repeated | Scan / tree | range |
| --- | ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| torus | 1,980 | coherent | 100% | 10.7 µs | 195 ns | 193 ns | 55x | 50 to 69 |
| torus | 1,980 | scattered | 89% | 12.6 µs | 408 ns | 240 ns | 30x | 27 to 38 |
| torus | 1,980 | miss | 0% | 12 µs | 288 ns | 179 ns | 42x | 40 to 50 |
| torus | 1,980 | outside | 0% | 11.7 µs | 13.9 ns | 13.4 ns | 850x | 830 to 880 |
| terrain | 1,922 | coherent | 94% | 9.62 µs | 174 ns | 171 ns | 55x | 54 to 56 |
| terrain | 1,922 | scattered | 94% | 15.1 µs | 359 ns | 218 ns | 42x | 41 to 50 |
| terrain | 1,922 | miss | 0% | 16.9 µs | 259 ns | 178 ns | 59x | 41 to 71 |
| terrain | 1,922 | outside | 0% | 13.9 µs | 13.8 ns | 13.3 ns | 950x | 420 to 1,100 |
| stadium | 1,938 | coherent | 100% | 10.2 µs | 304 ns | 291 ns | 34x | 32 to 45 |
| stadium | 1,938 | scattered | 99% | 10.4 µs | 168 ns | 107 ns | 63x | 60 to 69 |
| stadium | 1,938 | miss | 0% | 10.2 µs | 26.5 ns | 26 ns | 380x | 170 to 610 |
| stadium | 1,938 | outside | 0% | 10.8 µs | 13.8 ns | 13.2 ns | 760x | 320 to 800 |
| soup | 2,000 | coherent | 87% | 10.3 µs | 426 ns | 403 ns | 23x | 21 to 33 |
| soup | 2,000 | scattered | 80% | 29.7 µs | 809 ns | 669 ns | 37x | 35 to 40 |
| soup | 2,000 | miss | 0% | 28.2 µs | 986 ns | 845 ns | 29x | 27 to 33 |
| soup | 2,000 | outside | 0% | 28.4 µs | 14.3 ns | 13.7 ns | 2,000x | 1,700 to 2,100 |
| needles | 2,000 | coherent | 85% | 9.53 µs | 1.27 µs | 1.18 µs | 7.5x | 4.2 to 10 |
| needles | 2,000 | scattered | 71% | 22.5 µs | 1.83 µs | 1.67 µs | 12x | 12 to 14 |
| needles | 2,000 | miss | 0% | 24.3 µs | 2.26 µs | 2.01 µs | 11x | 8.1 to 14 |
| needles | 2,000 | outside | 0% | 22.1 µs | 14.5 ns | 13.6 ns | 1,500x | 860 to 2,100 |
| torus | 49,950 | coherent | 100% | 264 µs | 339 ns | 304 ns | 780x | 740 to 820 |
| torus | 49,950 | scattered | 91% | 279 µs | 986 ns | 348 ns | 280x | 220 to 330 |
| torus | 49,950 | miss | 0% | 263 µs | 423 ns | 166 ns | 640x | 540 to 880 |
| torus | 49,950 | outside | 0% | 263 µs | 16.3 ns | 13.9 ns | 17,000x | 15,000 to 19,000 |
| terrain | 49,928 | coherent | 100% | 290 µs | 350 ns | 303 ns | 820x | 800 to 1,000 |
| terrain | 49,928 | scattered | 95% | 349 µs | 890 ns | 318 ns | 390x | 320 to 450 |
| terrain | 49,928 | miss | 0% | 375 µs | 434 ns | 166 ns | 910x | 770 to 1,200 |
| terrain | 49,928 | outside | 0% | 316 µs | 15.5 ns | 13.6 ns | 20,000x | 17,000 to 22,000 |
| stadium | 49,954 | coherent | 100% | 243 µs | 291 ns | 251 ns | 840x | 800 to 900 |
| stadium | 49,954 | scattered | 99% | 251 µs | 461 ns | 164 ns | 530x | 520 to 560 |
| stadium | 49,954 | miss | 0% | 241 µs | 31.7 ns | 27.1 ns | 7,900x | 7,500 to 8,300 |
| stadium | 49,954 | outside | 0% | 242 µs | 16.9 ns | 14.1 ns | 15,000x | 14,000 to 16,000 |
| soup | 50,000 | coherent | 91% | 527 µs | 1.44 µs | 1.16 µs | 360x | 350 to 390 |
| soup | 50,000 | scattered | 86% | 705 µs | 2.88 µs | 1.29 µs | 240x | 110 to 290 |
| soup | 50,000 | miss | 0% | 714 µs | 3.77 µs | 2.09 µs | 190x | 180 to 200 |
| soup | 50,000 | outside | 0% | 699 µs | 16.4 ns | 13.8 ns | 44,000x | 41,000 to 46,000 |
| needles | 50,000 | coherent | 83% | 509 µs | 26.5 µs | 27.1 µs | 18x | 15 to 21 |
| needles | 50,000 | scattered | 71% | 585 µs | 31.5 µs | 35.5 µs | 18x | 14 to 21 |
| needles | 50,000 | miss | 0% | 591 µs | 32.5 µs | 33.1 µs | 19x | 15 to 19 |
| needles | 50,000 | outside | 0% | 601 µs | 15.7 ns | 13.4 ns | 37,000x | 36,000 to 46,000 |
| torus | 1,000,000 | coherent | 100% | 4.58 ms | 974 ns | 538 ns | 4,700x | 4,500 to 4,900 |
| torus | 1,000,000 | scattered | 89% | 4.57 ms | 1.98 µs | 395 ns | 2,300x | 2,300 to 2,400 |
| torus | 1,000,000 | miss | 0% | 4.63 ms | 876 ns | 188 ns | 5,300x | 4,600 to 5,900 |
| torus | 1,000,000 | outside | 0% | 4.51 ms | 24.4 ns | 12.8 ns | 180,000x | 170,000 to 280,000 |
| terrain | 999,698 | coherent | 52% | 6.28 ms | 326 ns | 247 ns | 19,000x | 18,000 to 21,000 |
| terrain | 999,698 | scattered | 94% | 6.49 ms | 2 µs | 396 ns | 3,300x | 3,000 to 3,700 |
| terrain | 999,698 | miss | 0% | 7.13 ms | 784 ns | 170 ns | 9,200x | 5,400 to 10,000 |
| terrain | 999,698 | outside | 0% | 6.06 ms | 24.7 ns | 14.4 ns | 240,000x | 200,000 to 270,000 |
| stadium | 998,002 | coherent | 100% | 4.59 ms | 1.44 µs | 786 ns | 3,200x | 3,100 to 3,500 |
| stadium | 998,002 | scattered | 100% | 4.55 ms | 972 ns | 210 ns | 4,700x | 4,500 to 4,900 |
| stadium | 998,002 | miss | 0% | 4.63 ms | 47.5 ns | 26 ns | 98,000x | 85,000 to 110,000 |
| stadium | 998,002 | outside | 0% | 4.63 ms | 24.1 ns | 13 ns | 200,000x | 160,000 to 240,000 |
| soup | 1,000,000 | coherent | 84% | 14.3 ms | 7.16 µs | 5.07 µs | 2,000x | 1,900 to 2,100 |
| soup | 1,000,000 | scattered | 88% | 14.5 ms | 9.63 µs | 2.7 µs | 1,500x | 800 to 1,600 |
| soup | 1,000,000 | miss | 0% | 14.3 ms | 14.4 µs | 4.58 µs | 990x | 970 to 1,000 |
| soup | 1,000,000 | outside | 0% | 14.1 ms | 29.3 ns | 13.2 ns | 480,000x | 280,000 to 810,000 |
| needles | 1,000,000 | coherent | 77% | 11 ms | 880 µs | 897 µs | 12x | 10 to 14 |
| needles | 1,000,000 | scattered | 75% | 11 ms | 646 µs | 664 µs | 17x | 15 to 18 |
| needles | 1,000,000 | miss | 0% | 11.1 ms | 607 µs | 613 µs | 18x | 17 to 20 |
| needles | 1,000,000 | outside | 0% | 11.1 ms | 29.9 ns | 13.5 ns | 380,000x | 310,000 to 450,000 |

[Every sample](m4-pro.json)

What stands out:

- On a surface of a million triangles a pick takes 0.3 to 2 µs, against
  5 to 7 ms for the scan. About a hundred picks repay the build.
- **Needles are the weak spot.** Their boxes overlap however they are grouped,
  so the tree is only 7 to 20 times faster than the scan, at every size, and a
  pick among a million takes over half a millisecond.
- Caches matter more than the search. Scattered rays on the million-triangle
  torus take 2 µs the first time and 0.4 µs when repeated.
- The scan is not a fixed cost either. On 2,000 loose triangles it takes three
  times as long for scattered rays as for coherent ones, with the same
  arithmetic. Mispredicted branches in the triangle test are the likely
  reason; that was not measured.

## Why needles are slow

`traversal.py` counts what a search does, for the same meshes and rays. It is
separate from the benchmark and times nothing, so the host's load does not
matter, and `picking.kern` is the same program with or without it.

```sh
python3 bench/bvh/traversal.py --smoke       # about a second once Kern is built
python3 bench/bvh/traversal.py --million --pieces 1 4 --times bench/bvh/m4-pro.json
```

Each number is a mean per ray, except **most**, the most triangles tested for
one ray.

- **Boxes tested** and **triangles tested** are the work of `Bvh.nearest`.
- **Needed** is the triangles the same tree would test if the search knew the
  distance of the answer from the start. The rest is the price of the order.
- **Own box entered** is the triangles whose own box the ray enters before its
  answer. However triangles are grouped, a tree over those boxes tests at
  least these.
- **Pieces** is 1 for `std/bvh` as it is. At 4, an experiment described below.
- **Time, repeated** is from the results above, and **per box** is that time
  over the boxes tested, with the triangle tests included in it.

| Mesh | Triangles | Pieces | Rays | Hit | Boxes tested | Triangles tested | most | Needed | Own box entered | Time, repeated | per box |
| --- | ---: | ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| terrain | 1,922 | 1 | coherent | 94% | 20.0 | 6.0 | 8 | 6.0 | 2.6 | 171 ns | 8.57 ns |
| terrain | 1,922 | 1 | scattered | 94% | 24.8 | 6.3 | 34 | 6.3 | 2.9 | 218 ns | 8.78 ns |
| terrain | 1,922 | 1 | miss | 0% | 22.3 | 2.9 | 40 | 2.9 | 1.1 | 178 ns | 8 ns |
| needles | 2,000 | 1 | coherent | 85% | 156.0 | 85.4 | 233 | 83.6 | 30.7 | 1.18 µs | 7.57 ns |
| needles | 2,000 | 1 | scattered | 71% | 109.0 | 54.5 | 207 | 52.8 | 16.9 | 1.67 µs | 15.3 ns |
| needles | 2,000 | 1 | miss | 0% | 118.6 | 60.0 | 219 | 60.0 | 19.4 | 2.01 µs | 17 ns |
| needles | 2,000 | 4 | coherent | 85% | 139.2 | 37.9 | 108 | 37.8 | 9.8 |  |  |
| needles | 2,000 | 4 | scattered | 71% | 98.1 | 24.2 | 86 | 24.1 | 5.1 |  |  |
| needles | 2,000 | 4 | miss | 0% | 113.8 | 27.4 | 134 | 27.4 | 5.3 |  |  |
| terrain | 49,928 | 1 | coherent | 100% | 40.8 | 9.0 | 40 | 9.0 | 4.9 | 303 ns | 7.42 ns |
| terrain | 49,928 | 1 | scattered | 95% | 40.0 | 5.6 | 28 | 5.6 | 2.9 | 318 ns | 7.94 ns |
| terrain | 49,928 | 1 | miss | 0% | 27.4 | 0.9 | 24 | 0.9 | 0.4 | 166 ns | 6.08 ns |
| needles | 50,000 | 1 | coherent | 83% | 2,498.4 | 1,812.5 | 3,611 | 1,780.7 | 818.1 | 27.1 µs | 10.8 ns |
| needles | 50,000 | 1 | scattered | 71% | 1,484.1 | 1,044.3 | 3,288 | 1,007.7 | 435.8 | 35.5 µs | 23.9 ns |
| needles | 50,000 | 1 | miss | 0% | 1,485.5 | 1,060.0 | 3,360 | 1,060.0 | 466.1 | 33.1 µs | 22.3 ns |
| needles | 50,000 | 4 | coherent | 83% | 1,136.0 | 586.1 | 1,233 | 583.6 | 210.6 |  |  |
| needles | 50,000 | 4 | scattered | 71% | 649.6 | 315.3 | 1,027 | 312.8 | 107.2 |  |  |
| needles | 50,000 | 4 | miss | 0% | 707.9 | 341.3 | 1,085 | 341.3 | 115.8 |  |  |
| terrain | 999,698 | 1 | coherent | 52% | 32.7 | 2.1 | 6 | 2.1 | 1.2 | 247 ns | 7.55 ns |
| terrain | 999,698 | 1 | scattered | 94% | 53.8 | 5.3 | 15 | 5.3 | 2.6 | 396 ns | 7.36 ns |
| terrain | 999,698 | 1 | miss | 0% | 29.0 | 0.3 | 14 | 0.3 | 0.1 | 170 ns | 5.84 ns |
| needles | 1,000,000 | 1 | coherent | 77% | 44,360.5 | 36,609.2 | 66,797 | 36,041.3 | 17,382.5 | 897 µs | 20.2 ns |
| needles | 1,000,000 | 1 | scattered | 75% | 24,898.8 | 19,784.4 | 45,541 | 18,865.0 | 8,891.6 | 664 µs | 26.7 ns |
| needles | 1,000,000 | 1 | miss | 0% | 23,393.5 | 18,765.5 | 59,582 | 18,765.5 | 8,970.2 | 613 µs | 26.2 ns |
| needles | 1,000,000 | 4 | coherent | 77% | 13,478.3 | 9,676.7 | 18,355 | 9,645.4 | 4,292.2 |  |  |
| needles | 1,000,000 | 4 | scattered | 75% | 6,984.8 | 4,899.8 | 12,502 | 4,869.4 | 2,158.0 |  |  |
| needles | 1,000,000 | 4 | miss | 0% | 7,144.0 | 5,022.5 | 16,163 | 5,022.5 | 2,242.3 |  |  |

[Every count](traversal.json), with the other meshes

- **It is the amount of work.** At 50,000 triangles a coherent ray tests 61
  times as many boxes on needles as on terrain, and 202 times as many
  triangles. It takes 89 times as long. Time per box differs far less: 1.5
  times for coherent rays and 3 times for scattered ones.
- **The boxes are empty.** That ray enters the own boxes of 818 needles, and
  of 5 triangles of terrain, to find one hit. A needle keeps its length as
  the mesh grows, so its box does not shrink, and the number entered grows
  with the mesh: 31, 818, 17,383. On terrain it stays below 5.
- **It is not the grouping.** On both meshes the tree tests two to three times
  the triangles whose own boxes are entered. A perfect grouping of whole
  triangles could save no more than that factor.
- **It is not the order.** Knowing the answer beforehand would save 2% of the
  triangle tests for coherent rays and 5% or less for scattered ones.
- **Coherence does not reduce the work.** The coherent rays on needles enter
  more boxes than the scattered ones, but each box costs about half as much at
  50,000 triangles. Why it costs less was not measured.

**The experiment.** With `--pieces N`, a triangle whose box is mostly empty is
clipped into up to N pieces, a power of two, by halving the longest side of
the box. The builder of `std/bvh` then groups the pieces' boxes, and leaves
hold the whole triangles, which may now be in several. Four pieces divide the
boxes entered by 3 to 4 and the triangle tests by 2 to 4. Terrain and torus
have no such triangles and keep the same tree. Four pieces also mean four
times the leaf entries and nodes for needles, and a slower build.

This is not a drop-in change. The proof in `std/bvh.kern` that answers are
exact relies on a hit lying within the box of its triangle, which a piece's
box does not promise. Here the answers are only compared, not proved.

The program checks every answer against the scan, `Bvh.nearest` and
`bvh.nearest_in`, to the last bit. It counts in its own copy of the search
behind `nearest_in`, without the test of a hit's side that `nearest_facing`
adds to it. The script stops if the two searches are otherwise no longer the
same line for line, or if `nearest_in` leaves a side out.
The counts are checked too: a plain loop over all nodes finds the boxes a
ray enters, and the search must visit each of those, and no others when the
ray hits nothing.
