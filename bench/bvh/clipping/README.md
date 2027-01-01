# Picking what the camera shows

The web graphics host picks only what its camera can show: nothing before the
near plane or past the far plane, and no back faces. Does a Kern picker in
wasm32 give the same answers? This holds [`std/bvh`](../../../std/bvh.kern) to
the host of [City Block Study](../../../examples/web-graphics/block-study/README.md)
where that matters.

**The bounded Kern picker agrees with the host including the tested plane boundaries.**
All 7,524 sampled picks in loose
triangles and in the city name the same object and instance.
[`city_pick`](../wasm/pick.kern) of the wasm32 benchmark passes over backs, but
it searches from the eye on without limits, so it also finds what the planes
cut away. With the near plane through a wall, 9,566 of 51,840 pixels get
another answer. The scripted flight had no differences in the sampled pixels.

`std/bvh` needs no change: `nearest_facing_in` already takes limits.

```sh
python3 bench/bvh/clipping/clipping.py --three DIR           # about 10 seconds
python3 bench/bvh/clipping/clipping.py --three DIR --smoke   # without the city
THREE=DIR python3 -m unittest discover bench/bvh/clipping
```

It needs Go, Clang with a WebAssembly backend, `wasm-ld`, Python 3, Node
22.15 or newer, and the three package that the demo uses. `DIR` is its
directory, by default the one that `npm ci` puts in `examples/web-graphics`.
Without the package, the test of the answers is skipped. A wrong answer stops
the run with exit status 1.

## How to pick like the host

The planes are depths along the camera's axis. A hit's distance from the eye
is more than that everywhere but at the middle of the picture. The host divides
both planes by the cosine between ray and axis. [clip.kern](clip.kern) gets by
without: its directions measure 1 along the axis, so `t` is the depth, and the
same limits serve every ray.

```kern
limits := spatial.Interval { start: near, end: far }
bvh.nearest_facing_in(nodes, triangles, ray, limits, bvh.Facing.Front)
```

`camera_rays` there makes such rays from the eye, target and field of view of
`scene.Writer.camera`, the pointer, and the aspect of the canvas. The host also
zooms out by `min(1, aspect)` on a portrait canvas, which a picker must copy.

A caller that has only `city_pick` can start the rays on the near plane, at
`eye + near * direction`, and drop an answer with `t > far - near`. That is
right too: the nearest front after the near plane is the answer or too far.

These are wrong, and the cases show each one failing:

| Column | What it does | What goes wrong |
| --- | --- | --- |
| From the eye | `city_pick` as it is | finds what the planes cut away |
| Dropped after | the same, its answer dropped if outside the planes | a wall that is cut still hides what is behind it |
| By distance | takes near and far for distances | wrong away from the middle of the picture |
| Both sides | counts backs | picks the inside of a wall whose front is cut |

## Results

With three 0.188.0 and Node 26.15.1. Numbers are the meshes of a case, `#` an
instance, and `-` nothing. What each picker must answer was worked out by hand
in [cases.mjs](cases.mjs).

| Case | Host | clip_pick | Moved origin | From the eye | Dropped after | By distance | Both sides |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| before the near plane, a building behind | 2 | 2 | 2 | 1 | - | 2 | 2 |
| before the near plane, nothing behind | - | - | - | 1 | - | - | - |
| past the far plane | - | - | - | 1 | - | - | - |
| behind the eye | - | - | - | - | - | - | - |
| corner: depth 0.45, distance 0.53 | 2 | 2 | 2 | 1 | - | 1 | 2 |
| corner: depth 130, distance 154 | 1 | 1 | 1 | 1 | 1 | - | 1 |
| a wall through the near plane, where it is cut | 2 | 2 | 2 | 1 | - | 2 | 2 |
| the same wall, where it is left | 1 | 1 | 1 | 1 | 1 | 1 | 1 |
| on the near plane | 1 | 1 | 1 | 1 | 1 | 1 | 1 |
| on the far plane | 1 | 1 | 1 | 1 | 1 | - | 1 |
| a back, a building behind | 2 | 2 | 2 | 2 | 2 | 2 | 1 |
| a back, nothing behind | - | - | - | - | - | - | 1 |
| a back, and a front past the far plane | - | - | - | 2 | - | - | 1 |
| inside a building | 2 | 2 | 2 | 2 | 2 | 2 | 1 |
| against a wall: its front cut, its inside a back | 2 | 2 | 2 | 1 | - | 2 | 1 |
| two of a batch, the first cut | 1#1 | 1#1 | 1#1 | 1#0 | - | 1#1 | 1#1 |
| a portrait canvas, which zooms out | 1 | 1 | 1 | 1 | 1 | 1 | 1 |

| Square at depth | Picks | Host | clip_pick | Moved origin |
| --- | ---: | ---: | ---: | ---: |
| 0.5, one f32 less | 3,969 | 0 | 0 | 0 |
| 0.5, exactly | 3,969 | 3,969 | 3,969 | 3,969 |
| 0.5, one f32 more | 3,969 | 3,969 | 3,969 | 3,969 |
| 140, one f32 less | 3,969 | 3,969 | 3,969 | 3,969 |
| 140, exactly | 3,969 | 3,969 | 3,969 | 3,969 |
| 140, one f32 more | 3,969 | 0 | 0 | 0 |

| Other answer than the host | Picks | Host hit | clip_pick | Moved origin | From the eye | Dropped after | By distance |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| loose triangles | 3,000 | 892 | 0 | 0 | 671 | 34 | 126 |
| city, flight | 1,265 | 681 | 0 | 0 | 0 | 0 | 0 |
| city, against a wall | 1,535 | 1,005 | 0 | 0 | 500 | 533 | 56 |
| city, far away | 1,724 | 35 | 0 | 0 | 480 | 0 | 1 |

| City, every 20th pixel | Pixels | Changed by the planes |
| --- | ---: | ---: |
| flight | 51,840 | 0 |
| against a wall | 51,840 | 9,566 |
| far away | 51,840 | 670 |

Every small scene is a frame of the scene protocol, read by the host's decoder
and shown by its own `createSceneView`. In the city, *against a wall* puts the
eye 0.3 before the first wall on the way to the target, and *far away* puts it
140 from the target. There the host is asked for some of all pixels and more of
those that the planes change, so those columns are not rates. Other answers
mean another object or instance, not another triangle. Debug and release builds must agree on the synthetic cases. The city runs in release mode.

## Limits

- **Precision near the eye.** Both pickers include the camera planes. The host
  now keeps all 3,969 hits on each test square, up from 3,404 near and 2,776
  far. At extreme camera offsets, subtracting the eye can lose a whole f32
  step of depth. The host keeps strict ray limits there, so an exact boundary
  hit can still be lost. Oversized triangles can also magnify rounding errors.
- **Nothing was drawn.** The host's pick stands for the picture here. Whether
  the GPU shows a pixel on a plane was not looked at.
- **One `Facing` holds for a whole tree.** The scene protocol's materials all
  show fronts only. A model from a GLB file may have a double-sided material,
  and needs a tree of its own, searched with `Either`; the smaller `t` wins.
- **Mirroring turns triangles over.** The protocol refuses a mirrored instance
  or scale; the run checks the instance. A GLB file may hold one: swap two corners of
  each triangle when it is put in world space.
- **Ties are settled differently.** At equal distances the host takes the
  lowest ID, and the tree the lowest triangle. The
  [native comparison](../block/README.md) covers seams and overlaps.
- **The pose must be the one that was shown.** `scene.Frame` gives it in f32,
  while the host picks with its own f64 camera. Here both had the same pose.
- **`camera_rays` holds +Y up** and has no rays for a camera that looks
  straight up or down. The protocol refuses such a camera too.
- The demo and `city_pick` are unchanged. The demo still picks with Three.js.
