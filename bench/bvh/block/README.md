# Picking in a real scene: std/bvh on City Block Study

The [synthetic benchmark](../README.md) found that long thin triangles are the
weak spot of [`std/bvh`](../../../std/bvh.kern): among generated needles a pick
is only 7 to 20 times faster than testing every triangle. This asks whether
that matters in a real scene, using the
[City Block Study](../../../examples/web-graphics/block-study/README.md).

**It does not, as the city stands.** One triangle in five there is long and
thin, but a pick tests about 8 triangles on average, 18 when aimed at the thin
ones, and takes 0.4 to 2 µs. Needles cost thousands of tests and about 100 µs.
Most of the city's thin triangles run along the axes, so their boxes are thin
too. That depends on orientation: the same city turned askew costs 10 to 32
times as many tests.

Run it from anywhere in a checkout, with Go, Clang with a WebAssembly backend,
`wasm-ld`, Node and Python 3 installed. It needs no npm packages and no network:

```sh
python3 bench/bvh/block/block.py --smoke   # answers only, about 20 seconds
python3 bench/bvh/block/block.py           # about a minute
python3 -m unittest discover bench/bvh/block
```

`-o FILE` keeps the samples as JSON, and `--show FILE` prints its tables again.
`--rounds` and `--builds` change the number of samples. `--kern PATH` uses
another compiler, whose standard library must include `std/bvh`.

## What is measured

[block.py](block.py) builds the demo for wasm32 as its own build does.
[extract.mjs](extract.mjs) runs the module in Node through the web graphics
host's own session code, and takes the triangles and the camera from the scene
records. Trees are instances there and are written out one by one here, which
makes 211,774 triangles of the 206,574 that the demo sends. They form one mesh
in world space.

| Mesh | Shape |
| --- | --- |
| block | the city as it is |
| tilted | the city and its rays turned together so that no wall or street is square to an axis |
| torus | the even triangles of the synthetic benchmark, as many, stretched over the city's box |
| needles | its needles, likewise |

| Rays | Choice |
| --- | --- |
| picture | 8 x 8 places all over a 1440 x 900 picture, in 16 views spaced evenly along the demo's flight |
| pointer | 8 x 8 neighbouring pixels in the middle of the same pictures |
| aimed | from the same eyes at long thin triangles drawn at random; at any triangle of the torus, which has none |

The first two sets are the same rays for every mesh, apart from the turn. Each
set has 1,024 rays.

The module is built as one with [`picking.kern`](../picking.kern), so the
scan, the exact comparison, the clock and the alternating pairs are those of
the synthetic benchmark, and its README explains them. Scans take milliseconds
a ray, so a timed pair uses 256 of the rays: four whole views, or the first
quarter of the aimed ones.

Work is counted by a copy of `nearest_in` that counts box and triangle tests.
Counting is never timed.

**Shape.** A triangle is *10:1* when its longest edge is at least 10 times its
height above that edge. It is *long* when that edge is at least 1% of the
diagonal of the mesh's box. It is *askew* when half the surface of its own box
is at least 10 times twice its area. That ratio is 1 for half a rectangle
square to the axes, and is what hurts a tree: rays enter such a box and miss
the triangle.

## What is checked

Before any timing, all 1,024 rays of each set must get the same answer from
the tree and from the scan: triangle, `t`, weights and side, to the last bit.
The counting search must agree with both. Hits of camera rays must lie between
the camera's near and far planes. Each timed pass must find the same sums as
its partner. The script refuses output in which a ray, a class or a triangle
is missing. Any failure stops the run with exit status 1.

The scan shares the tree's triangle test, so this cannot find an error in that
test; [`tests/bvh_test.go`](../../../tests/bvh_test.go) does. The rays follow
the formula of Three.js' `Raycaster`. The optional comparison
[below](#the-same-picks-in-threejs) holds both to Three.js itself.

## Results

On an Apple M4 Pro, macOS arm64, Homebrew Clang 23.1.8, Node 22.23.4, at
`72c94aee` plus this directory: 6 pairs for each row and 3 builds of each
mesh. The machine was busy, with a one-minute load of 40 to 45 on 14 cores.
Times are processor time of the thread, which leaves out the waiting but not
the effects of shared caches. The counts do not depend on the machine's load.

Shares of each mesh's triangles, and the median build:

| Mesh | Triangles | 10:1 | 100:1 | 1000:1 | Long, thin | Long, thin, askew | Build |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| block | 211,774 | 29% | 2.7% | 0.22% | 20% | 4.8% | 97.1 ms |
| tilted | 211,774 | 29% | 2.7% | 0.22% | 18% | 11% | 111 ms |
| torus | 211,600 | 0 | 0 | 0 | 0 | 0 | 98.6 ms |
| needles | 211,774 | 100% | 100% | 100% | 100% | 100% | 125 ms |

Work for each ray. *95%* and *most* are triangle tests that 95% of the rays do
not exceed, and the largest number. The last two columns are the shares of the
tests spent on such triangles:

| Mesh | Rays | Hit | Boxes | Tests | 95% | most | Long, thin | Long, thin, askew |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| block | picture | 54% | 51 | 7.6 | 34 | 180 | 50% | 20% |
| block | pointer | 100% | 80 | 7.8 | 19 | 43 | 41% | 6.1% |
| block | aimed | 100% | 89 | 18 | 82 | 275 | 51% | 22% |
| tilted | picture | 54% | 220 | 120 | 293 | 734 | 80% | 77% |
| tilted | pointer | 100% | 460 | 250 | 470 | 583 | 83% | 80% |
| tilted | aimed | 100% | 360 | 190 | 375 | 665 | 76% | 72% |
| torus | picture | 75% | 38 | 4.7 | 12 | 63 | 0 | 0 |
| torus | pointer | 100% | 35 | 4.2 | 8 | 11 | 0 | 0 |
| torus | aimed | 100% | 45 | 6.4 | 14 | 81 | 0 | 0 |
| needles | picture | 35% | 4,600 | 3,500 | 9,747 | 14,239 | 100% | 100% |
| needles | pointer | 64% | 8,700 | 6,700 | 11,218 | 12,811 | 100% | 100% |
| needles | aimed | 100% | 5,600 | 4,200 | 9,445 | 12,946 | 100% | 100% |

Times for each ray. *Tree* is one pass after a scan, and *repeated* the mean of
eight more with the nodes in cache:

| Mesh | Rays | Scan | Tree | Tree, repeated | Scan / tree | range |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| block | picture | 1.67 ms | 1.13 µs | 366 ns | 1,500x | 1,300 to 1,600 |
| block | pointer | 1.63 ms | 603 ns | 482 ns | 2,700x | 1,500 to 2,800 |
| block | aimed | 1.78 ms | 1.91 µs | 644 ns | 930x | 920 to 980 |
| tilted | picture | 1.74 ms | 4.05 µs | 2.25 µs | 430x | 390 to 460 |
| tilted | pointer | 1.61 ms | 3.5 µs | 3.07 µs | 460x | 440 to 470 |
| tilted | aimed | 1.8 ms | 7.83 µs | 5.4 µs | 230x | 230 to 250 |
| torus | picture | 1.03 ms | 844 ns | 273 ns | 1,200x | 1,100 to 1,500 |
| torus | pointer | 1.02 ms | 282 ns | 235 ns | 3,600x | 2,000 to 3,900 |
| torus | aimed | 1.04 ms | 1.15 µs | 366 ns | 900x | 560 to 950 |
| needles | picture | 2.24 ms | 94.8 µs | 93.2 µs | 23x | 22 to 25 |
| needles | pointer | 2.17 ms | 103 µs | 103 µs | 21x | 20 to 23 |
| needles | aimed | 2.23 ms | 129 µs | 126 µs | 17x | 17 to 18 |

[Every timed sample](m4-pro.json)

What stands out:

- **Long thin triangles are common.** 29% of the city is 10:1 or worse, and
  20% is also long. Only 4.8% is long, thin and askew.
- **They cost something, not much.** They are 20% of the triangles and take 41
  to 51% of the tests. The city needs 1.6 to 2.9 times the tests of an even
  mesh of its size, and 1.3 to 2.1 times its time with warm caches.
- **The needles' cost does not occur.** Needles take 230 to 860 times the
  city's tests, and the worst of 3,072 rays in the city took 275. These
  needles are also an extreme: all are beyond 1000:1, as 0.2% of the city is.
- **Orientation is what saves the city.** Turning it leaves every triangle's
  proportions alone, but tests rise 10 to 32 times and warm times 6 to 8
  times. 72 to 80% of those tests go to long thin triangles that lie askew, of
  which the turn makes twice as many. Even then a pick takes 2 to 8 µs, 230 times or more faster than the
  scan.
- **The build pays back at once.** It takes about 0.1 s, as long as some 60
  scans.

So nothing here calls for changing `std/bvh` for scenes like this one. A model
full of thin parts at odd angles would be slower, by tens of times rather than
hundreds on this evidence. Splitting long triangles before the build would be
the thing to try then.

## Limits

- This is one scene, drawn mostly along the axes, and one processor.
- The tree runs as native code. Picking inside the wasm32 module was not timed.
- Turning the city lengthens the diagonal of its box, so slightly fewer
  triangles count as long there, and its aimed rays are another draw.
- The demo itself does not use `std/bvh`. Its host picks with Three.js.

## The same picks in Three.js

[raycaster.py](raycaster.py) asks whether `std/bvh` picks what the demo's host
picks. It is optional and separate: nothing above needs it. It needs the
`three` package that the web graphics host uses, in the same version:

```sh
npm --prefix examples/web-graphics ci
python3 bench/bvh/block/raycaster.py              # under a minute
python3 bench/bvh/block/raycaster.py --three DIR  # a package elsewhere
```

It opens no browser or server. `-o`, `--show` and `--kern` work as above.

**The host ignores back faces, while `Bvh.nearest` accepts both sides.**
After matching that rule, the two implementations picked different objects
on 3 of 2,253 hits at random flight pixels. All three involved overlapping
surfaces. Across all 12,800 picks, every difference fell into one of the
categories below. Where both hit the same triangle, depths agreed within
2e-12 scene units.

[raycaster.mjs](raycaster.mjs) runs the demo in the host's own
[view](../../../examples/web-graphics/scene-view.mjs), so the geometry, the
instance matrices and the camera are those of the page. For each place in the
picture it takes the answer of the view's `pick`, and repeats the query with a
`Raycaster` to learn the triangle and its depth, with backs ignored as in the
host and again with both sides. [raycaster.kern](raycaster.kern) answers with
`std/bvh`, on the mesh of the benchmark, whose corners must equal the scene's
to the last bit. Every query runs twice: with the very ray of the `Raycaster`,
and with the ray of the benchmark's formula.

| Picks | Choice |
| --- | --- |
| picture, pointer | the benchmark's own rays, in the 16 views of the flight |
| pixels | 256 whole pixels at random in each of those views |
| seams | 256 corners and middles of edges of triangles seen there, the places most likely to differ |
| below ground | all four kinds, 640 picks, looking up from under the streets |
| inside a wall, deep inside | likewise from 0.5 and 2 beyond a wall |
| against a wall | likewise from 0.3 before one, which the near plane at 0.5 cuts away |

The run checks all four sample counts in each view. It also fails if a
difference falls outside these categories:

- **Seam.** Equal depth, and the ray is on an edge of both triangles.
- **Overlap.** Equal depth on two surfaces that coincide.
- **Edge.** Only one of the two hit the nearer triangle, and the ray is on its
  edge. The other saw past it.
- **Clip.** The nearer hit is at the near or the far plane.

*Equal* and *on* mean within 1e-9. The largest distances found were 4e-14 from
an edge and 3e-13 in depth on overlaps. A pixel covers about 0.02.

With three 0.188.0, Node 26.15.1 and `std/bvh` at `8c2cab97`:

| Two-sided, the same ray | Picks | Hit | Same triangle | Seam | Overlap | Edge | Clip | Unexplained |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| picture | 1,024 | 554 | 528 | 0 | 26 | 0 | 0 | 0 |
| pointer | 1,024 | 1,024 | 976 | 0 | 48 | 0 | 0 | 0 |
| pixels | 4,096 | 2,253 | 2,118 | 0 | 135 | 0 | 0 | 0 |
| seams | 4,096 | 4,066 | 3,762 | 45 | 254 | 5 | 0 | 0 |
| below ground | 640 | 640 | 640 | 0 | 0 | 0 | 0 | 0 |
| inside a wall | 640 | 640 | 640 | 0 | 0 | 0 | 0 | 0 |
| deep inside | 640 | 640 | 579 | 6 | 55 | 0 | 0 | 0 |
| against a wall | 640 | 631 | 623 | 1 | 7 | 0 | 0 | 0 |

| Two-sided, each its own ray | Picks | Hit | Same triangle | Seam | Overlap | Edge | Clip | Unexplained |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| picture | 1,024 | 554 | 519 | 0 | 35 | 0 | 0 | 0 |
| pointer | 1,024 | 1,024 | 967 | 0 | 57 | 0 | 0 | 0 |
| pixels | 4,096 | 2,253 | 2,099 | 0 | 154 | 0 | 0 | 0 |
| seams | 4,096 | 4,066 | 2,764 | 741 | 320 | 257 | 0 | 0 |
| below ground | 640 | 640 | 640 | 0 | 0 | 0 | 0 | 0 |
| inside a wall | 640 | 640 | 640 | 0 | 0 | 0 | 0 | 0 |
| deep inside | 640 | 640 | 514 | 58 | 64 | 4 | 0 | 0 |
| against a wall | 640 | 631 | 614 | 3 | 14 | 2 | 0 | 0 |

| Against the host | Picks | Host hit | Back first | and a front behind | Same triangle | Seam | Overlap | Edge | Clip | Unexplained | Other object |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| picture | 1,024 | 554 | 0 | 0 | 519 | 0 | 35 | 0 | 0 | 0 | 0 |
| pointer | 1,024 | 1,024 | 0 | 0 | 967 | 0 | 57 | 0 | 0 | 0 | 0 |
| pixels | 4,096 | 2,253 | 4 | 4 | 2,099 | 0 | 154 | 0 | 0 | 0 | 3 |
| seams | 4,096 | 4,064 | 24 | 22 | 2,768 | 737 | 322 | 255 | 0 | 0 | 285 |
| below ground | 640 | 544 | 640 | 544 | 415 | 79 | 17 | 35 | 0 | 0 | 30 |
| inside a wall | 640 | 604 | 509 | 473 | 549 | 29 | 16 | 10 | 0 | 0 | 12 |
| deep inside | 640 | 640 | 70 | 70 | 521 | 58 | 57 | 4 | 0 | 0 | 0 |
| against a wall | 640 | 615 | 442 | 426 | 579 | 11 | 20 | 7 | 0 | 0 | 10 |

*Hit* is Three.js' count. The last table uses the benchmark's rays. *Back
first* counts picks where `Bvh.nearest` answers with a back, and the columns
after it compare the nearest front instead. *Other object* is where the object
or the instance then differs. [Every count](raycaster.json)

What stands out:

- **Seams and edges need aiming.** No pick at a pixel of the flight met
  one. Where the rays were aimed at them, two rays that differ by 2e-15
  radians fall on different sides. With the very same ray only 5 of 4,096
  disagree about being on the nearer triangle. Exact arithmetic sides with
  `std/bvh` in three of these and with Three.js in two, so neither is the
  better judge.
- **Overlaps are the city's.** In about 1 hit in 15 two surfaces of the city
  coincide, mostly within one object, and rounding picks one. At pixels it
  changed the object in 3 of 2,253 hits. The host would pick the lower ID, but only when
  its distances are equal to the last bit.
- **Backs are rare from outside.** They came first in 4 of 2,253 hits at
  pixels. All four are shadows, which the demo draws 0.005 in front of a wall,
  seen from behind past the wall's corner. From inside a building, below
  ground or with the near plane through a wall they are common, and there the
  host looks through the wall.
- **Use `tree.nearest_facing(ray, limits, bvh.Facing.Front)` to match the
  host.** The tree ignores backs while searching, so a front at the same
  depth still counts. This benchmark also needs the two-sided answer. It
  reuses that result unless it hits a back, then queries the same tree
  for the nearest front.

Both programs use the triangle test of Woop, Benthin and Wald, written
separately. Three.js runs it on each instance in its own space, after tests
of a sphere and a box. So this checks the code, the rays and the transforms
independently, but not that method. All objects here are opaque and have one
material, and no instance is mirrored. Other scenes and the browser's own
events were not tried.
