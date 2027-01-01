# Moving terrain edits

Use subset refit for local edits when the animation already knows which
vertices it writes. For a broad edit, choose full refit **before** walking
the reverse index. At 112×112, updating the selected clusters alone beat
full refit, but discovery cost more than the savings. These samples bracket
a crossover without locating a universal threshold.

Median CPU µs per frame on Apple M4 Pro, macOS arm64, release build at
`b9156016` with std/meshlet from `9124de53`. [Raw samples](results.csv).

| Patch side | Clusters updated / 256 | Rebuild | Full | Find | Gather + refit + scatter | Subset incl. find |
|---:|---:|---:|---:|---:|---:|---:|
| 4 | 2.80 | 321.33 | 81.26 | 0.24 | 1.07 | 1.31 |
| 16 | 10.49 | 320.20 | 80.97 | 1.02 | 3.73 | 4.74 |
| 64 | 84.66 | 320.42 | 82.12 | 10.25 | 28.12 | 38.39 |
| 112 | 226.50 | 324.47 | 84.18 | 25.67 | 74.60 | 100.16 |

## Adaptive refit

Before discovery, use full refit if either square spans at least 3/4 of
the grid side (96 here). Otherwise discover and refit the subset. This
cutoff sits between the measured 64 and 112 cases. It is a heuristic for
this layout. A 112 → 4 transition still restores the 112 square.

Mixed flights (CSV side 0) repeat 4, 16, 64, 112, holding each side for
either 15 frames or one frame (dwell). Each strategy keeps its own bounds.
The two subset paths share scratch but repeat discovery independently,
including the intermediate clock read. Adaptive timing includes the choice.
Four rotations balance position and immediate predecessor within each
frame across four successive rounds.

Median CPU µs/frame over 18 flights on Apple M4 Pro, release build
at `33e42dba` plus this benchmark. The [first run](adaptive.csv) had
large timing spikes during rapid changes, so the table pools it with
a [repeat](repeat.csv). Wins count paired flights where adaptive beat
find_ns + subset_ns. Compare methods within a workload, especially for
dwell 1 where absolute timings were noisy.

| Side | Dwell | Adaptive full frames / 180 | Always full | Always subset incl. find | Adaptive | Wins |
|---|---:|---:|---:|---:|---:|---:|
| 4 | 1 | 0 | 81.74 | 1.21 | 1.23 | 5/18 |
| 16 | 1 | 0 | 84.15 | 4.51 | 4.56 | 3/18 |
| 64 | 1 | 0 | 84.03 | 38.18 | 38.31 | 4/18 |
| 112 | 1 | 180 | 81.90 | 99.53 | 83.35 | 18/18 |
| Mixed | 15 | 47 | 86.41 | 37.93 | 34.15 | 18/18 |
| Mixed | 1 | 89 | 108.69 | 75.64 | 64.05 | 15/18 |

## Reproduce from the checkout root

```sh
bench/meshlet/refit/run.sh > /tmp/refit.csv
```

The script runs the focused Kern tests then builds and runs the native
benchmark using the checkout’s embedded standard library.

## Workload and checks

The [original flight](../README.md) supplies the terrain and camera design.
The 128×128 cells use 4×4 tiles, 128 triangles and up to 256 vertices per
cluster. A square of vertices travels one circle in 180 frames. Its top
left follows a circle of radius (128 − side)/2 centered at that same
coordinate on both axes. Each frame restores the previous patch and lifts
the new one by 9 through 15 units cyclically. Both writes enter the edit
list even where patches overlap. Frame zero starts on undeformed terrain.

Each method has independent cluster storage. Rebuild repacks unchanged
indices into preallocated buffers. Full refit uses the original mapping.
Subset discovery walks a compressed vertex-to-cluster index for every
write, deduplicates owners and clears the marks. It gathers those clusters
into one contiguous batch, calls refit once with the full original remap,
then scatters the results. Inverting the remap costs 52–55 µs once per
topology (medians), outside frame totals. The index uses 16,642 offsets
and 21,760 owner IDs, about 300 KiB with 64-bit usize.

After every frame all three refit paths must exactly match all six bounds coordinates
of every rebuilt cluster and the length and ordered (first, count) pairs
from visible_ranges. A mismatch traps. Tests also exercise shared vertices,
duplicate edits, mark reuse, stale bounds and shifted ranges.

Each size has one warmup flight and nine recorded flights. Method order
rotates by frame and round. CSV touched and ranges are flight totals.
Timing columns are nanoseconds per flight except invert_ns, a single
index construction. Divide medians by 180,000 for µs/frame. The original subset total above uses the median of paired find_ns + subset_ns sums. Cluster counts
are means per frame. Timers exclude allocation, animation and write logging,
visibility checks and rendering. Clock overhead is included and matters
most for small patches. No topology changes or GPU uploads are modeled.
