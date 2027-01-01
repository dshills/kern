# Geodesic spheres by level

This benchmark measures `build` from
[`std/icosphere`](../../std/icosphere.kern) at levels 0 to 8: how long it
takes, how much storage it needs, and how far the mesh is from a true sphere.
It then turns the error into pixels, to answer the practical question of
[which level to draw](#choosing-a-level).

Run these commands from the checkout root with Go, Clang and Python 3.11 or
later installed.

```sh
python3 bench/icosphere/sphere.py --smoke    # answers only, a few seconds
python3 bench/icosphere/sphere.py            # under a minute
python3 -m unittest discover bench/icosphere
```

`-o FILE` keeps every sample as JSON, and `--show FILE` prints its tables
again. `--rounds` changes the number of samples. By default the script builds
`./cmd/kern` from the checkout. `--kern PATH` uses another compiler, with its
own standard library.

## Choosing a level

Draw level 4 for a sphere up to about 440 pixels in radius, level 3 up to 110
and level 5 up to 1,750. Each level reaches four times the size of the one
before. The table has the largest image radius, in pixels, that keeps a
distant sphere's outline within a tolerance.

| Level | Triangles | 0.25 px | 0.5 px | 1 px | Longest edge at 0.5 px |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 0 | 20 | 1.2 | 2.4 | 4.9 | 3 px |
| 1 | 80 | 3.8 | 7.6 | 15.1 | 5 px |
| 2 | 320 | 14.0 | 28.1 | 56.3 | 9 px |
| 3 | 1,280 | 55.2 | 110 | 220 | 18 px |
| 4 | 5,120 | 219 | 439 | 878 | 36 px |
| 5 | 20,480 | 877 | 1,750 | 3,510 | 73 px |
| 6 | 81,920 | 3,500 | 7,010 | 14,000 | 145 px |
| 7 | 327,680 | 14,000 | 28,000 | 56,100 | 290 px |
| 8 | 1,310,720 | 55,800 | 111,000 | 223,000 | 578 px |

Half a pixel is a good default. Use 0.25 if the edge is antialiased and stands
out against its background, and 1 for spheres that move or are in a crowd.

The outline is what to judge by. With smooth shading the inside of the image
gives little away at any level. A vertex's normal has the direction of its
position, so the interpolated normal, once normalized, points straight out at
every pixel. Flat shading is different: it shows facets that are many pixels
wide, and these limits do not apply to it.

This function chooses for a sphere in the middle of a perspective view.
[`sphere.kern`](sphere.kern) contains it and tests it on the measured depths.

```kern
// outline is the radius of a sphere's image at focal length 1, for a sphere in
// the middle of the view. s is its radius over its distance, below 1.
func outline(s: f64) -> f64 { return s / sqrt(1.0f64 - s * s) }

// choose returns the lowest level, up to most, whose outline is within
// tolerance pixels of a true sphere's. focal is half the image's height in
// pixels over the tangent of half the vertical field of view.
func choose(radius: f64, distance: f64, focal: f64, tolerance: f64, most: u32) -> u32 {
    s := radius / distance
    if !(s < 1.0f64) { return most }
    // no triangle of level n is deeper than 0.3 / 4^n of the radius
    depth := 0.3f64
    level := 0u32
    while level < most && focal * (outline(s) - outline(s * (1.0f64 - depth))) > tolerance {
        depth = depth * 0.25f64
        level = level + 1u32
    }
    return level
}
```

For a distant sphere with an image `P` pixels in radius, the error is at most
`0.3 * P / 4^level` pixels.

**Why it works.** The mesh is convex. It lies inside the true sphere, and
around a smaller one that touches its deepest triangle. So its outline lies
between the outlines of those two. The bound is tight: a view along the
deepest triangle reaches it. `depth` starts at 0.3 because no measured level
is deeper than `0.3 / 4^level` of the radius.

**Close up**, the error grows faster than the image, and `choose` allows for
that. Away from the middle of the view, perspective stretches the image by up
to `1 / cos²(angle)`, where `angle` is from the view's axis to the far edge of
the sphere. Divide `tolerance` by that factor. It is 2 at 45°, which costs
half a level.

In practice:

- **Build once, and share.** Build each level you need with radius 1 when the
  program starts, and give each object its own transform. Levels 0 to 5
  together take 0.6 ms and 640 KiB. One scratch buffer of 300 KiB serves all
  six, and can be freed afterwards. Draw spheres of one level as instances.
- **Stop at level 5 or 6** unless a sphere fills several screens. A
  sphere that fills the height of a 4K display has a radius of 1,080 pixels,
  and level 5 is within half a pixel up to 1,750. For a planet seen from its surface, use a mesh that is finer near
  the viewer.
- **Switching levels does not show** at these tolerances. The finer level has
  all the vertices of the coarser one, and its outline moves by no more than
  the tolerance. To stop an object at a limit from flickering between levels,
  go back down only when it is 10 or 20% below the limit.
- **Triangles stay large.** At half a pixel of error the longest edge is 9
  pixels or more from level 2 on. A higher level than needed costs four times
  the triangles for a difference nobody can see.
- **16-bit indices reach level 6**, which has 40,962 vertices. The library
  writes `u32`, so a renderer has to convert them.

If the mesh itself must be accurate, for physics or 3D printing, use the next
table instead.

## Results

Measured on an Apple M4 Pro with Homebrew Clang 23.1.8 and the Go-built release
compiler. The one-minute load was 24.3 before and 20.9 after, on
14 cores. See [the raw samples](m4-pro.json). They were taken with
`std/icosphere` from `d64940ac` on top of `47beb023`, which did not
have it yet. The file has a checksum of each library module.

### Error

| Level | Farthest inside | × 4^level | Area missing | Volume missing | Longest edge | Shortest edge |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 0 | 20.5% | 0.205 | 23.8% | 39.5% | 1.05 | 1.05 |
| 1 | 6.58% | 0.263 | 7.17% | 12.7% | 0.618 | 0.547 |
| 2 | 1.78% | 0.284 | 1.88% | 3.38% | 0.325 | 0.276 |
| 3 | 0.453% | 0.290 | 0.476% | 0.861% | 0.165 | 0.138 |
| 4 | 0.114% | 0.291 | 0.119% | 0.216% | 0.0826 | 0.0692 |
| 5 | 0.0285% | 0.292 | 0.0299% | 0.0541% | 0.0413 | 0.0346 |
| 6 | 0.00713% | 0.292 | 0.00748% | 0.0135% | 0.0207 | 0.0173 |
| 7 | 0.00178% | 0.292 | 0.00187% | 0.00338% | 0.0103 | 0.00865 |
| 8 | 0.00045% | 0.293 | 0.00047% | 0.00085% | 0.00517 | 0.00432 |

"Farthest inside" is the depth of the deepest point of a triangle, as a part
of the radius. Edges are for radius 1. From level 2 on, each level leaves about
a quarter of each error. Vertices are on the sphere to within 4.5e-8 of the
radius, which is the rounding of `f32`. At level 8 that is already 1% of the
depth, so further levels gain less and less.

### Storage

| Level | Vertices | Triangles | Output | Scratch | Both |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 0 | 12 | 20 | 528 B | 0 B | 528 B |
| 1 | 42 | 80 | 1.92 KiB | 1.22 KiB | 3.14 KiB |
| 2 | 162 | 320 | 7.55 KiB | 4.73 KiB | 12.3 KiB |
| 3 | 642 | 1,280 | 30 KiB | 18.8 KiB | 48.8 KiB |
| 4 | 2,562 | 5,120 | 120 KiB | 75 KiB | 195 KiB |
| 5 | 10,242 | 20,480 | 480 KiB | 300 KiB | 780 KiB |
| 6 | 40,962 | 81,920 | 1.88 MiB | 1.17 MiB | 3.05 MiB |
| 7 | 163,842 | 327,680 | 7.5 MiB | 4.69 MiB | 12.2 MiB |
| 8 | 655,362 | 1,310,720 | 30 MiB | 18.8 MiB | 48.8 MiB |

Output is `vertices` and `indices`, at 24 and 4 bytes an element. Scratch is
`coarse`, `coarse_indices` and `work`, at 24, 4 and 12. Scratch is 62.5% of
the output from level 3 on, and has no use after the call.

### Time

| Level | Triangles | Median | Fastest | Per triangle | Over the level before |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 0 | 20 | 20 ns | 19.6 ns | 1.0 ns | – |
| 1 | 80 | 713 ns | 687 ns | 8.9 ns | 35.62x (35.03 to 36.21) |
| 2 | 320 | 3.86 µs | 3.78 µs | 12.1 ns | 5.41x (5.33 to 5.47) |
| 3 | 1,280 | 18.2 µs | 17.6 µs | 14.2 ns | 4.70x (4.66 to 4.83) |
| 4 | 5,120 | 82.1 µs | 79.6 µs | 16.0 ns | 4.52x (4.43 to 4.65) |
| 5 | 20,480 | 475 µs | 385 µs | 23.2 ns | 5.66x (5.35 to 6.00) |
| 6 | 81,920 | 2.57 ms | 2.39 ms | 31.4 ns | 5.48x (5.06 to 5.77) |
| 7 | 327,680 | 11.1 ms | 10.9 ms | 34.0 ns | 4.34x (4.30 to 4.41) |
| 8 | 1,310,720 | 47.2 ms | 46 ms | 36.0 ns | 4.22x (4.19 to 4.26) |

- **Level 0 is a copy** of two small tables. All others divide.
- **The cost of a triangle rises with the level**, from 9 ns to 36 ns. Sorting
  the edges is O(n log n), but that alone would give steps of little more than
  4x. Levels 5 and 6 cost about 5.5x the level before. Why was not studied.
- **Building is cheap enough to do at startup**, but level 6 takes
  a sixth of a frame at 60 Hz. Do not rebuild a sphere to change its radius.

## What is measured

A timing sample is the processor time of the thread for a fixed number of
calls, from 65,536 at level 0 to 1 at levels 7 and 8. One call before it is
not timed. There are 54 rounds. In each, all levels run one after the other,
and the order changes so that each takes every place equally often. Ratios are
taken within a round, and the table gives their median and quartiles.
Allocation and checks run outside the timer, except that each timed call
checks its result and reads two output values. All spheres have radius 1.

## What is checked

Before any timing, at each level:

- The numbers of vertices and triangles are those of the formula. `build`
  refuses every slice that is one element shorter, so the storage reported is
  the least it takes.
- Every edge has exactly two triangles, which run along it in opposite
  directions. Every triangle faces out. Seen from the center, their solid
  angles add up to 4π, so the mesh goes around exactly once.
- Every vertex is on the sphere, and its normal equals its position.
- Every triangle is deepest inside its edges, which makes the mesh convex.
- [`std/mass`](../../std/mass.kern) and a separate sum agree on the area and
  the volume. Both are between those of the sphere and of the smaller one that
  touches the deepest triangle. The centroid is the center.
- `choose` picks a level within tolerance at all sizes and distances tried,
  and the level two below it is not.

The script then checks that the depth, the missing area and the missing volume
all fall about fourfold with each level from 1 on. The unit tests make the
first five levels again in Python, in f64 and from the golden ratio alone, and
compare the depth, area, volume and edges. They also project those meshes from
different sides and distances. No outline is further in than the bound, and
the worst view reaches it.

The answer is erased before each timing sample, and must equal the checked
one after it. Any failure stops the run with exit status 1. No speed is ever a
failure.

Nine faults put into a copy of `std/icosphere` were each caught: one reversed
triangle, all reversed, a missing triangle, a wrong corner, vertices left on
the edges, a squashed sphere, a mixed-up buffer, a missing capacity check, and
a `measure` that asks for too much.

## Limits

- Every call repeats the same input with warm caches and mapped pages. A first
  call may be slower. The cost of allocating storage is not included.
- The machine was busy with other work. Processor time leaves out waiting, but
  not the effects of shared caches and clock speed. Two runs beside another
  benchmark gave medians 6 to 14% higher. Prefer ratios within a run.
- Nothing was drawn. The pixel limits are geometry, and the tolerances are
  advice, not the result of a test with viewers. The cost of a level on a GPU
  was not measured.
- Levels 9 to 13 are not in the tables. `choose` was not tested there, and
  rounding uses up more of its margin with each level.
- The results cover the Go-built compiler on one arm64 Mac. The self-hosted
  compiler, x86-64 and Wasm were not measured.
