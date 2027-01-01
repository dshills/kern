# When does rebuilding a deformed BVH pay off?

For these tiled meshes, **refit for a ripple or a small batch of picks**.
After tiles scatter, rebuilding starts winning most frames at about 4,000
vertical rays per update. The frame matters. Even at 16,384 rays one
permutation at each size still favored refitting.

From the checkout root on a 64-bit POSIX host with Python 3, Go and the
native Kern build prerequisites:

```sh
python3 -B bench/bvh/refit/test_refit.py
python3 -B bench/bvh/refit/refit.py --smoke
python3 -B bench/bvh/refit/refit.py --json /tmp/refit.json
for n in 1024 4096 8192; do python3 -B bench/bvh/refit/refit.py --rays "$n"; done
```

The runner builds the Go driver with the current checkout’s embedded
standard library and records the SHA-256 of `std/bvh.kern` in the JSON
report. The native benchmark uses release optimization.
Tests include both motions on 2,048 triangles and check the deterministic
hit count, output validation and paired arithmetic. No speed assertions.

## Measured on Apple M4 Pro

Checkout `5fc2ee1b` with the BVH integrated in `3855a6dc`, Go 1.27.5, macOS arm64.
Medians of 12 pairs with 16,384 rays per frame. Each query column is
the time per ray immediately after that update.

| Triangles | Motion | Refit ms | Build ms | After refit ns | After build ns | Estimated equal cost in rays |
| ---: | --- | ---: | ---: | ---: | ---: | ---: |
| 8,192 | mild | 0.094 | 2.339 | 223.4 | 223.3 | — |
| 8,192 | severe | 0.090 | 2.322 | 830.3 | 217.7 | 3,681 |
| 32,768 | mild | 0.379 | 10.838 | 269.3 | 291.6 | — |
| 32,768 | severe | 0.387 | 10.705 | 3,217.0 | 308.2 | 3,572 |

**Frames where rebuilding took less total time**, out of 12 for each
independently timed ray count. Each total adds the update and its query
batch within the same pair.

| Triangles | Motion | 1,024 rays | 4,096 rays | 8,192 rays | 16,384 rays |
| ---: | --- | ---: | ---: | ---: | ---: |
| 8,192 | mild | 0 | 0 | 0 | 0 |
| 8,192 | severe | 0 | 9 | 10 | 11 |
| 32,768 | mild | 0 | 0 | 0 | 0 |
| 32,768 | severe | 0 | 8 | 11 | 11 |

## What changes between frames

Each tile is a 4 × 4 grid of indexed quads, 0.9 units wide on a unit
pitch. Both trees start at the same rest pose. Mild frames advance a
sine wave in height. Severe frames also permute whole tiles among slots,
keeping the index buffer fixed. Height depends on the destination, so
both motions produce the **same visible surface** each frame. Only the
severe motion separates tiles that the original tree grouped together.
This is a stress case for disconnected parts. A connected skin or
coherent camera rays could give a very different threshold.

Each frame alternates which strategy goes first. Each strategy updates
its own persistent tree and immediately traces the same seeded batch of
uniformly scattered downward rays, including misses in the gaps.
Rebuilding replaces the old owning tree. Refitting retains the original
partition across every frame. Thread CPU time covers the update and
then the `nearest` loop including writes to preallocated answer buffers.
Pose and ray generation, output and checks are outside those intervals.
Two warm-up pairs are checked and discarded. A bounds mismatch or any
unequal complete optional hit fails the run. The fresh tree is the
reference, so this checks agreement between strategies and cannot detect
a shared intersection bug.

Raw JSON pairs are arrays of hit count, refit ns, rebuild ns, query batch
ns after refit, query batch ns after rebuild, in that order. Even-numbered
pairs (starting at zero) refit first. Use `--rounds` for an even sample size.
The estimated crossover divides the median paired extra update time by
the median paired saving per ray, assuming linear query cost. It is omitted
unless both are positive and rebuilt queries win at least 75% of pairs.
The measured win counts above are a better guide near the crossover.
