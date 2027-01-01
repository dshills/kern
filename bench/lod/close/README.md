# Spheres next to the camera

The [camera flight](../README.md) reports an error of 246 pixels at the finest
level, and spheres "cut by the near plane" that have no bound at all. This
experiment asks where those come from, how much of them is in the image, and
what less error would cost in triangles.

**The 246 pixels are not in the image.** That sphere is off by at most 0.102
pixels there, and by 0.046 when measured. `lod.error` is right about the whole
outline, but the bad part of it is far outside the image.

```sh
go build -o ./kern ./cmd/kern
./kern build --opt=release -o /tmp/close bench/lod/close/close.kern
/tmp/close smoke      # a little of everything
/tmp/close rules      # the four parts of a full run: each under a minute,
/tmp/close images     # and they can run at the same time
/tmp/close clear
/tmp/close hole
(cd bench/lod/close && ../../../kern test --human)
```

Every run prints the same numbers. [`results.txt`](results.txt) has all of them.

## Recommendations

The first recommendation is now implemented in `std/lod`. See the
[image benchmark](../image/README.md) for results across six viewports.

1. **Give `std/lod` the size of the image**, and bound only the error that it
   can show. With levels up to 6, close spheres then take 47% fewer triangles and
   the whole flight 6.8% fewer, with the same largest error in the image. Keep
   today's bound for callers that do not know the size.
2. **Only then allow level 7.** It brings the last 3 spheres within half a pixel,
   for 615 more triangles a frame. With today's bound level 7 costs 42,803 more,
   nearly all for errors that nobody sees.
3. **Do not fix holes of the near plane with triangles.** Keep the camera at
   least `near / cos(corner)` from the surface, here 0.155, where `corner` is the
   angle from the axis to a corner of the image. Then there is no hole. If the
   camera must go closer, make `near` smaller.
4. **For a fixed budget, raise the tolerance until the frame fits**, and use the
   bound for the image. With today's bound a few close spheres keep most of
   the budget, and the others pay for it.
5. **Draw close spheres in parts** if the largest frame matters. This needs no
   new mesh, only ranges of the index buffer.

Before 1 goes into `std/lod`, `update` needs slack where a hole appears, as it
has now at the near plane. This experiment does not test flicker.

## Where the error comes from

`lod.error` measures at the edge of the sphere that is farthest from the view's
axis. Near 90° the image is stretched without limit, but the image ends at 49.7°,
in its corners.

| Frame | Sphere | Gap | Far edge at | `lod.error` | Bound for the image | Measured | Wrong pixels |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1046 | 6717 | 4.26 | 89.2° | 245.820 px | 0.102 px | 0.046 px | 26 |
| 277 | 6499 | 8.61 | 89.0° | 92.882 px | 0.069 px | 0.035 px | 7 |
| 423 | 9955 | 1.84 | 88.3° | 64.928 px | 0.138 px | 0.054 px | 50 |
| 433 | 9955 | 0.14 | 171.4° | ∞ | 0.569 px | 0.214 px | 193 |
| 432 | 9955 | 0.14 | 164.5° | ∞ | 0.552 px | 0.172 px | 178 |
| 434 | 9955 | 0.17 | 175.7° | ∞ | 0.505 px | 0.251 px | 154 |

All at level 6. The gap is from the camera to the surface. The first three have
the largest finite `lod.error`, and the last three the largest error in the image.

The flight has 209 close spheres, counted once for each frame: those that
`lod.error` finds not good enough at level 6. The near plane cuts 114 of them,
but always beside the image. None has a hole that can be seen.

| Level | Triangles | `lod.error` above 0.5 px | Bound for the image above 0.5 px | Largest bound | Largest measured |
| --- | ---: | ---: | ---: | ---: | ---: |
| 4 | 5,120 | 209 | 209 | 9.08 px | 5.02 px |
| 5 | 20,480 | 209 | 77 | 2.27 px | 1.19 px |
| 6 | 81,920 | 209 | 3 | 0.57 px | 0.25 px |
| 7 | 327,680 | 151 | 0 | 0.14 px | 0.06 px |
| 8 | 1,310,720 | 130 | 0 | 0.04 px | 0.02 px |

So level 5 is enough for 132 of the 209, and only 3 need level 7.

## Error against triangles

Each rule chooses levels for the whole flight. Errors are bounds for the image,
whatever the rule itself used. There are 2,178,569 visible spheres in 1,200 frames.

| Bound | Finest level | Triangles a frame | Most in a frame | For close spheres | Above 0.5 px | Largest error |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `lod.error` | 5 | 260,607 | 393,440 | 3,567 | 77 | 2.27 px |
| `lod.error`, as in the flight | 6 | 279,704 | 489,280 | 14,268 | 3 | 0.57 px |
| `lod.error` | 7 | 322,507 | 932,120 | 57,071 | 0 | 0.50 px |
| `lod.error` | 8 | 446,207 | 2,874,060 | 180,770 | 0 | 0.50 px |
| for the image | 5 | 256,753 | 348,020 | 3,567 | 77 | 2.27 px |
| for the image | 6 | 260,695 | 416,460 | 7,509 | 3 | 0.57 px |
| for the image | 7 | 261,310 | 586,640 | 8,124 | 0 | 0.50 px |
| `lod.error`, in parts | 6 | 246,986 | 343,180 | 1,165 | 3 | 0.57 px |
| for the image, in parts | 7 | 245,095 | 343,180 | 511 | 0 | 0.50 px |

Level 7 has a price in the worst frame: 586,640 triangles against 416,460. In
parts that is gone.

**In parts** means that spheres of level 5 and up are divided into 320 patches,
and those that face away or are outside the view are left out. Each patch is a run
of the index buffer, because `std/icosphere` keeps the triangles that came from
one together. That takes about 11 draws a frame with the bound for the image.

### With a budget

If a frame is over the budget, its tolerance goes up in steps of 19% until it fits.

| Budget | Bound | Finest level | Triangles a frame | Frames affected | Above 0.5 px | Largest error |
| ---: | --- | ---: | ---: | ---: | ---: | ---: |
| 400,000 | `lod.error` | 6 | 277,126 | 58 | 13,246 | 0.84 px |
| 400,000 | for the image | 7 | 260,145 | 10 | 2,234 | 0.59 px |
| 300,000 | `lod.error` | 6 | 254,733 | 403 | 128,120 | 1.19 px |
| 300,000 | for the image | 7 | 249,641 | 223 | 56,563 | 0.84 px |
| 200,000 | `lod.error` | 6 | 182,214 | 1,063 | 546,056 | 75.72 px |
| 200,000 | for the image | 7 | 180,956 | 1,028 | 450,426 | 1.68 px |
| 100,000 | for the image | 7 | 93,134 | 1,200 | 1,014,798 | 4.00 px |

At 200,000, `lod.error` fails badly. Raising the tolerance does nothing for
a sphere with no bound, so it keeps its 81,920 triangles while the others become
coarse. In 6 frames even a tolerance of 64 pixels was not enough.

## Closer than the flight comes

Spheres with radii of 0.5, 2 and 6 approach from many directions. Without a hole
in the image the bound holds, and grows slowly. These are the largest bounds:

| Gap | Level 4 | Level 5 | Level 6 | Level 7 | Level 8 |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 1.000 | 4.36 px | 1.09 px | 0.27 px | 0.07 px | 0.02 px |
| 0.300 | 8.16 px | 2.04 px | 0.51 px | 0.13 px | 0.03 px |
| 0.160 | 11.20 px | 2.81 px | 0.70 px | 0.18 px | 0.05 px |
| 0.101 | 14.07 px | 3.54 px | 0.89 px | 0.22 px | 0.06 px |
| 0.050 | 19.77 px | 5.03 px | 1.26 px | 0.32 px | 0.08 px |
| 0.010 | 40.15 px | 10.93 px | 2.81 px | 0.71 px | 0.18 px |

So from a gap of 0.155 on, level 7 is enough for every sphere of this scene.

With a hole in the image it is different. The near plane is only 0.1 away, so
a unit of length there is 9,353 pixels. These are measured:

| Gap | Level 4 | Level 6 | Level 8 | Most wrong pixels at level 6 |
| ---: | ---: | ---: | ---: | ---: |
| 0.150 | 44 px | 4 px | 1 px | 677 |
| 0.120 | 193 px | 12 px | 1 px | 8,994 |
| 0.101 | 173 px | 14 px | 1 px | 12,250 |
| 0.050 | 85 px | 7 px | 1 px | 5,204 |
| 0.010 | no match | no match | 1 px | 4,616 |

"No match" is a place where the mesh shows something that the true sphere has
nowhere within 300 pixels. It happens where the edge of the hole meets the
outline. A first attempt at a bound for holes, from the two circles in the near
plane, failed exactly there. So the experiment gives none.

## The bound for the image

Let `a` and `b` be the angular radii of the sphere and of the largest sphere
inside the mesh, `c` the angle from the axis to the center, and `h` the one to
the image's corner. Two matching points of the outlines are at most `d = a - b`
apart. If one of them is in the image, it is at most at `h`, and the other at most
at `h + d`. So with

```text
larger  = min(c + a, h + d)
smaller = min(c + b, h)
error  <= focal * sin(d) / (cos(larger) * cos(smaller))
```

If the whole outline is in the image, this is `lod.error`. The code needs only
square roots. It holds also if the near plane cuts the sphere, as long as the part
of the plane that the image shows is outside the sphere. If that part is inside the
mesh, nothing of the sphere is drawn and the error is 0. Otherwise a hole may be
in the image, and there is no bound.

## Method and checks

- **Flight.** Scene, camera and frames are copied from `../flight.kern`, as it
  has its own `main`. The triangles at level 6, the 245.820 pixels and, in the
  tests, the totals of `../flight_test.kern` are the same.
- **Wrong pixels.** Real meshes are drawn at 1920 × 1080, clipped at the near plane
  and without triangles that face away. Each pixel's center is compared with a ray
  to the true sphere.
- **Measured** is without rounding to pixels: planes through the eye and the center
  cut the edges of the mesh, in up to 32 directions. No error may be above its
  bound. The true worst case may lie between the directions.
  All three edges of each triangle are tested. An earlier version tested two and
  missed the edges that come third in both of their triangles: at level 2, 20 of
  480. That made two numbers in `results.txt` too large, both at a gap of 1.000:
  3.92 instead of 2.79 px at level 4, and 0.18 instead of 0.16 px at level 6.
- **Patches.** No triangle that is in the view may be in a patch left out.
- All close spheres are drawn at levels 4 to 8. Of the 584 others that get
  a coarser level than today, every tenth is drawn.

Three broken versions were each caught by `smoke`: a bound that is too small,
patches left out too early, and a hole treated as if it had a bound.

## Limits

- This is about outlines, as `std/lod` is. A close sphere that fills the image
  has no outline there, so its error can be 0 at any level. Keep a least level
  for its shading, and for textures or displacement.
- Meshes have one orientation. The bound holds for all, the measurements do not.
- The image is centered on the axis. Otherwise use its farthest corner.
- A shadow map or a mirror is another image and needs its own bound.
- No times were measured, as the machine was busy. The cost of the new bound and of
  testing patches is open.
