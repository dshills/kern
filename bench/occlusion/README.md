# Occlusion baked into the Porcelain gallery

This bakes [`std/occlusion`](../../docs/occlusion.md) into the real meshes of
the [Porcelain gallery](../../examples/web-graphics/porcelain/README.md). It
asks which settings the meshes need, what a bake costs, whether it stays right
while the plinths move, and how it compares with the gallery's own shading.

**A bake is worth having, one for each exhibit, with true normals.** With
64 levels it packs into 89 KB. Drawn from vertices it is within 0.6 of 255 of
occlusion gathered at every pixel. It stays right through every glide. It
does not replace shadows: most of the difference that is left comes from the
three lamps that cast none.

Run it from anywhere in a checkout, with Go, Clang with a WebAssembly backend,
`wasm-ld`, Node and Python 3 installed:

```sh
python3 bench/occlusion/baking.py --smoke       # every check, thinly
python3 bench/occlusion/baking.py               # about a minute
python3 bench/occlusion/baking.py --captures    # and pictures, in dist/occlusion
python3 -m unittest discover bench/occlusion
```

`--captures DIR` chooses another directory, where `index.html` shows all
pictures side by side. `--renderer` also compares them with the real renderer.
It needs desktop Chrome and `npm --prefix examples/web-graphics ci`. `--size`,
`--grid`, `--samples` and `--jobs` set the cost. `-o FILE` keeps every record
as JSON and `--show FILE` prints its tables again.

## How to use it in the gallery

The gallery has no place for occlusion, so it turns normals toward the ground
until the lamps miss them. With physically based shading this is wrong in two
ways. It dims the lamps and leaves ambient light alone, while occlusion should
do the opposite. And it moves highlights and the line between light and dark:
normals turn by 86° on average in the hollows and by up to 90° on the plinths.

1. **Keep true normals.** Remove `dim` and `level_normal`. The floor's fade
   into the background is also made of turned normals and needs a new home,
   such as a factor on its lamp light. The pictures here do that, and a faint
   horizon remains.
2. **Bake each exhibit alone, offline:** its vessel, its plinth and a wide floor,
   with distance 2, bias 0.002 and 256 samples. The best of these distances for
   the hollows is 2, where the bake agrees with the depth shading that the
   gallery has there now (r = 0.82). At 0.5 it does not (r = 0.06).
3. **Turn the plinth with its vessel.** The bake holds the vessel's contact on top
   of the plinth, and three of the four vessels are not round. Left in place, the
   contact under Oculus is wrong by up to 0.23. A plinth is round, so nobody
   sees it turn, and the whole exhibit becomes one rigid body with one
   bake. Hang its node under the turntable, lowered by the plinth's height. Its ID,
   and so its picks, can stay as they are.
4. **Shade the floor from a profile.** Around each plinth, occlusion depends
   only on the distance to its axis. A table of 65 values for each exhibit
   replaces the contact part of `daylight`. Add the four and stop at 1. The floor is
   already sent again in every frame of a glide. Inside the plinth, keep the value
   at its side, since a bake there leaks light through the open bottom.
5. **Send it as texture coordinates.** `indexed_uv` exists, and the direct
   renderer already accepts such vertices and ignores the coordinates. Put the
   openness in `u` and add an option to the renderer that multiplies **ambient
   light only**, both diffuse and reflected. The wire format stays the same. Eight
   bytes for each exhibit vertex take the setup frame from 12.07 MB to 14.04 MB,
   of 16.78 MB allowed. The floor adds 63 KB there and to each frame of a glide.
6. **Then give the other lamps shadows.** That is the larger gain. They need
   soft edges: sharp ones print the outline of the vessel around its plinth.

Multiplying those lamps by the openness too is tempting until they have shadows.
On the whole it brings the wide views closer to both references, but it makes the
vessel up close worse against one of them (8.6 against 6.0). Treat it as a matter of taste.

Baking at startup is no alternative. Even 16 samples take 2.5 s of native
processor time, and the whole setup now takes about 0.4 s. The stored bytes must
match the vertices one for one, so a build should bake from the same module that
it ships, and fail if the number or positions of vertices differ.

## What is measured

[scene.mjs](scene.mjs) runs the gallery's own module and takes the meshes, lamps
and camera of its first frame, and the stands in 400 frames of three glides. Three
patched copies of the source give the true normals, the occlusion that the gallery
works out for itself, and the floor's fade. Each patch must fit exactly once, and
each copy must make the same positions and triangles to the last bit.

[baking.kern](baking.kern) does the rest in Kern. Unless a table says otherwise,
distance is 0.5 and bias 0.002. Studies use a thinned set of vertices that leaves
out those hidden under a foot; the whole bake uses all 245,918. Occlusion is from
0 to 1, and one step of a byte is 0.0039. Times are processor time of one thread.

The run fails unless:

- `std/occlusion` agrees at 41 vertices, within 5 standard errors plus 0.004, with
  random rays that are tested against every triangle without a tree. The
  largest difference was 0.021, which is 2.3 standard errors.
- At distance 0.5, baking an exhibit without its neighbors changes no bit, and at 2
  less than half a step of a byte.
- At 0.5, no two exhibits are within reach of each other, no two plinths
  shade the same point of the floor, and all four have the same floor profile.

## Results

Measured on an Apple M4 Pro running macOS arm64 with Homebrew Clang 23.1.8 at
`945687ad`, with `std/occlusion` from `eb415f99`. Other work was running: the
one-minute load was 15.7 on 14 cores. See [the records](m4-pro.json).

### Meshes

| Exhibit | Vertices | Triangles | Tree | Build |
| --- | ---: | ---: | ---: | ---: |
| 0 | 54,259 | 106,242 | 14.4 MB | 49.9 ms |
| 1 | 89,936 | 177,298 | 24.1 MB | 80.2 ms |
| 2 | 59,256 | 115,849 | 15.8 MB | 58.2 ms |
| 3 | 42,467 | 83,101 | 11.3 MB | 34.5 ms |

How far the gallery turns its normals:

| Surface | Mean turn | 95% | Largest | Turned over 90° |
| --- | ---: | ---: | ---: | ---: |
| skin | 6.4° | 20.1° | 68.0° | 0 of 137,215 |
| hollow | 85.7° | 114.6° | 114.6° | 31,061 of 57,954 |
| lip | 14.5° | 49.0° | 78.1° | 0 of 40,509 |
| plinth | 45.1° | 90.0° | 90.0° | 0 of 10,240 |
| floor | 74.5° | 96.7° | 96.7° | 4,151 of 7,921 |

### Bias

"Near hits" are rays that meet something within 0.01. On most of the surface that
can only be the surface itself. "Changed" vertices differ by more than 0.05 from
the bake at 0.002.

| Bias | skin: near hits | skin: changed | hollow: near hits | hollow: changed | lip: near hits | lip: changed |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 1e-06 | 0.7% | 0.4% | 1.5% | 1.1% | 5.1% | 5.0% |
| 1e-05 | 0.6% | 0.4% | 1.5% | 1.1% | 5.1% | 5.0% |
| 0.0001 | 0.5% | 0.3% | 0.9% | 0.5% | 4.7% | 4.7% |
| 0.0003 | 0.2% | 0.0% | 0.4% | 0.1% | 3.3% | 3.2% |
| 0.0005 | 0.1% | 0.0% | 0.3% | 0.0% | 2.4% | 2.3% |
| 0.001 | 0.1% | 0.0% | 0.2% | 0.0% | 2.0% | 1.8% |
| 0.002 | 0.1% | 0.0% | 0.1% | 0.0% | 0.3% | 0.0% |
| 0.004 | 0.2% | 0.0% | 0.0% | 0.0% | 0.0% | 0.3% |
| 0.01 | 0.4% | 0.4% | 0.0% | 0.5% | 0.0% | 0.5% |

The lip needs the most. It is a mesh of its own that overlaps the skin and the
hollow. Judging by the hits, the surfaces are mostly within 0.002 of each other. The guide's rule
of thumb, a thousandth of the distance, would be 0.0005 here and leave 2.3%
of the lip wrong. **Choose the bias from the mesh, and not from the
distance, wherever pieces overlap.** At 0.01, real detail begins to go.

### Contact

Each vessel stands exactly on its plinth. The bias then starts most rays
from the underside below the top of the plinth, where they see its empty inside:

| Exhibit | Vertices under the foot | Rays start below the top | Mean openness | Raised |
| --- | ---: | ---: | ---: | ---: |
| 0 | 558 | 316 | 0.566 | 0.012 |
| 1 | 938 | 564 | 0.592 | 0.011 |
| 2 | 602 | 420 | 0.686 | 0.011 |
| 3 | 1116 | 805 | 0.697 | 0.0077 |

The mean openness should be 0. Raising the vessel by twice the bias for the bake
mends it. The whole bake does the equivalent, and stores 0 for the underside. The
top of a plinth has a hole under the middle of the foot; vertices above it are not counted
here, and nobody sees them.

### Samples

Errors are against 4,096 samples:

| Samples | Mean error | 95% | 99% | Largest | One vertex | All vertices |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 16 | 0.019 | 0.053 | 0.074 | 0.094 | 10.1 µs | 2.49 s |
| 32 | 0.011 | 0.029 | 0.042 | 0.059 | 19.3 µs | 4.74 s |
| 64 | 0.0062 | 0.018 | 0.025 | 0.038 | 36.1 µs | 8.87 s |
| 128 | 0.0035 | 0.011 | 0.014 | 0.022 | 69.1 µs | 17 s |
| 256 | 0.0020 | 0.0063 | 0.0088 | 0.014 | 131 µs | 32.2 s |
| 512 | 0.0011 | 0.0034 | 0.0050 | 0.0076 | 251 µs | 61.7 s |
| 1,024 | 0.0007 | 0.0020 | 0.0030 | 0.0063 | 480 µs | 118 s |

256 samples bring the mean error to about half a step of a byte, and 99% of
vertices within 2.3 steps.

### Distance

Mean occlusion at 256 samples, and its correlation r with the gallery's own:

| Distance | One vertex | skin: bake | skin: r | hollow: bake | hollow: r | lip: bake | lip: r | plinth: bake | plinth: r |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 0.25 | 115 µs | 0.06 | 0.87 | 0.09 | -0.07 | 0.04 | 0.55 | 0.27 | 0.88 |
| 0.5 | 142 µs | 0.09 | 0.85 | 0.24 | 0.06 | 0.08 | 0.64 | 0.38 | 0.86 |
| 1 | 170 µs | 0.16 | 0.40 | 0.53 | 0.45 | 0.13 | 0.57 | 0.46 | 0.83 |
| 2 | 168 µs | 0.20 | 0.23 | 0.81 | 0.82 | 0.18 | 0.71 | 0.51 | 0.83 |
| gallery |  | 0.06 |  | 0.95 |  | 0.12 |  | 0.38 |  |

On the skin, the gallery looks only 0.29 far and so agrees with the short bakes.

### Motion

Stands never come closer than 3.644 from axis to axis, and no vertex is farther than
0.991 from its axis. Exhibits are thus always at least 1.66 apart, and at any
shorter distance their bakes are independent of each other. Here the vessels turn by
four angles that do not match the 128 sides of a plinth. "Turned with the vessel"
differs only in the pattern of rays, and shows the noise of the measurement:

| Exhibit | What | Mean change | 95% | 99% | Largest |
| --- | ---: | ---: | ---: | ---: | ---: |
| 0 | plinth top, left in place | 0.0007 | 0.0029 | 0.0049 | 0.0069 |
| 0 | plinth top, turned with the vessel | 0.0009 | 0.0031 | 0.0042 | 0.0051 |
| 0 | vessel, over a plinth that stays | 0.0006 | 0.0016 | 0.0023 | 0.0029 |
| 1 | plinth top, left in place | 0.0082 | 0.0022 | 0.232 | 0.234 |
| 1 | plinth top, turned with the vessel | 0.0009 | 0.0028 | 0.0041 | 0.0051 |
| 1 | vessel, over a plinth that stays | 0.0007 | 0.0024 | 0.0035 | 0.0049 |
| 2 | plinth top, left in place | 0.0013 | 0.0032 | 0.023 | 0.031 |
| 2 | plinth top, turned with the vessel | 0.0009 | 0.0029 | 0.0039 | 0.0062 |
| 2 | vessel, over a plinth that stays | 0.0008 | 0.0021 | 0.0030 | 0.0058 |
| 3 | plinth top, left in place | 0.011 | 0.038 | 0.046 | 0.049 |
| 3 | plinth top, turned with the vessel | 0.0009 | 0.0029 | 0.0039 | 0.0059 |
| 3 | vessel, over a plinth that stays | 0.0008 | 0.0023 | 0.0033 | 0.0045 |

Worst of three frames, among them the one with two stands nearest to each other:

| Distance | What | Mean error | 95% | 99% | Largest |
| --- | ---: | ---: | ---: | ---: | ---: |
| 0.5 | exhibit, without its neighbors | 0 | 0 | 0 | 0 |
| 0.5 | floor, at vertices | 0.0017 | 0.0051 | 0.0069 | 0.0073 |
| 0.5 | floor, between vertices | 0.016 | 0.050 | 0.074 | 0.097 |
| 0.5 | floor, grid twice as fine | 0.0045 | 0.017 | 0.023 | 0.074 |
| 0.5 | floor, grid four times as fine | 0.0013 | 0.0038 | 0.010 | 0.030 |
| 1 | exhibit, without its neighbors | 0 | 0 | 0 | 0 |
| 1 | floor, at vertices | 0.0008 | 0.0027 | 0.0050 | 0.0074 |
| 1 | floor, between vertices | 0.0045 | 0.017 | 0.040 | 0.073 |
| 1 | floor, grid twice as fine | 0.0013 | 0.0039 | 0.015 | 0.059 |
| 1 | floor, grid four times as fine | 0.0006 | 0.0020 | 0.0053 | 0.023 |
| 2 | exhibit, without its neighbors | 0 | 0 | 0 | 0.0001 |
| 2 | floor, at vertices | 0.0008 | 0.0028 | 0.0043 | 0.0068 |
| 2 | floor, between vertices | 0.0017 | 0.0065 | 0.021 | 0.048 |
| 2 | floor, grid twice as fine | 0.0009 | 0.0031 | 0.0079 | 0.024 |
| 2 | floor, grid four times as fine | 0.0007 | 0.0026 | 0.0045 | 0.0077 |

The profile itself is good. At distance 0.5 the floor's grid is too coarse to draw
it and would need to be twice as fine. At distance 2 the grid will do. Shading all
7,921 vertices from the profiles at 0.5 takes 51 µs a frame, where a step of a
glide takes 1.3 to 1.6 ms.

### Storage

| Distance | One byte each | Packed | 64 levels, packed | Wall time |
| --- | ---: | ---: | ---: | ---: |
| 0.5 | 245,918 B | 153,226 B | 84,543 B | 8.7 s |
| 2 | 245,918 B | 163,078 B | 88,562 B | 13.2 s |

"64 levels" stores differences between neighbors in 6 bits, with a rounding error
of up to 0.008 and not 0.002. Both are packed with
zlib at level 9. The gallery's module is 59,377 bytes, so a bake is its largest
part. Wall time is for 4 threads on this busy machine, with the trees and files.

### Pictures

Each picture is ray traced in Kern with the formulas of the direct renderer.
Shadows are sharp, where the gallery's are soft. Only the key lamp casts one, as in the
gallery, unless the table says that every lamp does. Each entry is the root mean
square difference from a reference in steps of 255, with the mean in brackets.
Positive is too bright. "And on the lamps" adds to the line above it.

Against occlusion to 2, gathered at every pixel, with every lamp casting:

| rest, against pixel-far | skin | lip | plinth | floor |
| --- | ---: | ---: | ---: | ---: |
| gallery: tilted normals | 16.2 (+1.7) | 12.6 (-0.9) | 22.8 (-8.1) | 8.3 (+5.2) |
| true normals, no occlusion | 14.2 (+7.1) | 9.9 (+4.6) | 16.8 (+10.0) | 6.7 (+3.0) |
| bake to 0.5, on ambient light | 13.2 (+5.6) | 9.2 (+4.0) | 15.4 (+8.9) | 6.4 (+2.9) |
| and on the lamps without shadows | 12.5 (+3.6) | 7.9 (+2.9) | 13.2 (+6.6) | 5.8 (+2.7) |
| bake to 2, on ambient light | 11.2 (+4.4) | 8.5 (+2.7) | 14.4 (+7.1) | 6.1 (+2.6) |
| and on the lamps without shadows | 9.3 (+1.1) | 7.5 (-0.3) | 10.7 (+1.2) | 5.1 (+1.7) |
| bake to 2, every lamp casts | 0.4 (-0.0) | 0.3 (-0.0) | 0.6 (-0.2) | 0.4 (+0.0) |

| glide, against pixel-far | skin | lip | plinth | floor |
| --- | ---: | ---: | ---: | ---: |
| true normals, no occlusion | 10.0 (+4.4) | 6.0 (+3.0) | 10.1 (+6.0) | 6.4 (+3.2) |
| bake to 0.5, on ambient light | 8.9 (+2.9) | 5.3 (+2.3) | 8.5 (+4.7) | 6.1 (+3.1) |
| and on the lamps without shadows | 8.7 (+1.0) | 4.2 (+1.4) | 6.5 (+2.2) | 5.6 (+2.8) |
| bake to 2, on ambient light | 6.5 (+1.8) | 4.6 (+1.2) | 7.7 (+2.9) | 5.9 (+2.8) |
| and on the lamps without shadows | 5.1 (-1.2) | 4.6 (-1.5) | 7.1 (-3.0) | 5.2 (+2.0) |
| bake to 2, every lamp casts | 0.4 (-0.0) | 0.3 (-0.0) | 0.5 (-0.1) | 0.4 (+0.0) |

| close, against pixel-far | skin | plinth | floor |
| --- | ---: | ---: | ---: |
| gallery: tilted normals | 12.3 (-2.5) | 20.7 (-10.8) | 8.9 (+4.6) |
| true normals, no occlusion | 8.3 (+5.2) | 10.7 (+6.7) | 7.2 (+4.1) |
| bake to 0.5, on ambient light | 6.5 (+2.7) | 9.5 (+5.6) | 6.9 (+4.0) |
| and on the lamps without shadows | 7.4 (-1.1) | 7.9 (+3.2) | 6.5 (+3.6) |
| bake to 2, on ambient light | 6.0 (+1.5) | 8.5 (+3.6) | 6.6 (+3.6) |
| and on the lamps without shadows | 8.6 (-4.4) | 8.2 (-3.2) | 5.9 (+2.5) |
| bake to 2, every lamp casts | 0.5 (-0.0) | 0.5 (-0.1) | 0.6 (+0.0) |

The last line is the error of baking into vertices: next to nothing. The lines above
it differ mostly by the missing lamp shadows.

Against the open sky, where any triangle at any distance hides the light behind it:

| rest, against reference | skin | lip | plinth | floor |
| --- | ---: | ---: | ---: | ---: |
| gallery: tilted normals | 21.2 (+9.1) | 19.0 (+6.4) | 23.1 (-4.8) | 9.0 (+6.2) |
| true normals, no occlusion | 21.4 (+14.5) | 18.1 (+11.9) | 19.6 (+13.3) | 7.4 (+3.9) |
| bake to 0.5, on ambient light | 20.1 (+13.0) | 17.4 (+11.2) | 18.3 (+12.2) | 7.0 (+3.8) |
| and on the lamps without shadows | 18.9 (+11.0) | 16.5 (+10.2) | 16.3 (+9.9) | 6.5 (+3.6) |
| bake to 2, on ambient light | 18.0 (+11.8) | 16.4 (+10.0) | 17.0 (+10.4) | 6.7 (+3.6) |
| and on the lamps without shadows | 15.4 (+8.5) | 14.9 (+6.9) | 12.9 (+4.5) | 5.7 (+2.7) |
| bake to 2, every lamp casts | 9.8 (+7.3) | 10.8 (+7.3) | 4.0 (+3.1) | 1.4 (+1.0) |
| occlusion to 2 at each pixel, every lamp casts | 9.8 (+7.4) | 10.8 (+7.3) | 4.2 (+3.3) | 1.3 (+1.0) |

| glide, against reference | skin | lip | plinth | floor |
| --- | ---: | ---: | ---: | ---: |
| true normals, no occlusion | 15.8 (+11.1) | 12.6 (+9.5) | 11.4 (+8.6) | 7.0 (+4.1) |
| bake to 0.5, on ambient light | 14.3 (+9.6) | 11.9 (+8.9) | 9.8 (+7.3) | 6.7 (+4.0) |
| and on the lamps without shadows | 13.2 (+7.7) | 11.1 (+8.0) | 7.9 (+4.8) | 6.3 (+3.7) |
| bake to 2, on ambient light | 12.0 (+8.5) | 10.8 (+7.7) | 8.5 (+5.4) | 6.5 (+3.7) |
| and on the lamps without shadows | 9.2 (+5.5) | 9.4 (+5.1) | 6.5 (-0.4) | 5.7 (+2.9) |
| bake to 2, every lamp casts | 8.7 (+6.7) | 9.3 (+6.6) | 3.0 (+2.4) | 1.3 (+0.9) |
| occlusion to 2 at each pixel, every lamp casts | 8.7 (+6.7) | 9.3 (+6.6) | 3.1 (+2.6) | 1.2 (+0.9) |

| close, against reference | skin | plinth | floor |
| --- | ---: | ---: | ---: |
| gallery: tilted normals | 18.7 (+9.7) | 19.8 (-8.2) | 9.5 (+5.5) |
| true normals, no occlusion | 19.8 (+17.4) | 12.1 (+9.3) | 7.9 (+5.0) |
| bake to 0.5, on ambient light | 17.7 (+14.9) | 10.8 (+8.2) | 7.6 (+4.9) |
| and on the lamps without shadows | 16.0 (+11.1) | 9.2 (+5.9) | 7.2 (+4.5) |
| bake to 2, on ambient light | 16.6 (+13.7) | 9.4 (+6.3) | 7.3 (+4.5) |
| and on the lamps without shadows | 14.0 (+7.8) | 7.4 (-0.5) | 6.5 (+3.4) |
| bake to 2, every lamp casts | 13.5 (+12.2) | 3.0 (+2.5) | 1.3 (+1.0) |
| occlusion to 2 at each pixel, every lamp casts | 13.5 (+12.2) | 3.2 (+2.6) | 1.2 (+0.9) |

This reference is darker than a real room, because its floor and walls reflect
nothing. Prefer the first one for choosing between the methods. No pixel
in these views shows a hollow, so they have no entry.

Without any shadow, the traced picture of the gallery matches the real renderer.
Outlines make up the rest, since the two smooth them differently:

| Backend | Median | Mean | 95% | Within 3 levels |
| --- | ---: | ---: | ---: | ---: |
| webgl2 | 0 | 0.30 | 1 | 98.4% |
| webgpu | 0 | 0.30 | 1 | 98.3% |

## Limits

- One machine and one scene. Times of a bake in WebAssembly, and the cost of the
  option in the renderer, are not measured. The renderer has no such option yet.
- Occlusion treats clay as opaque and black. A white hollow would be lighter in life.
- The bake cannot follow a change of a vessel's shape. Glazes do not matter.
