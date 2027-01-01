# Indexed ranges for the terrain flight

I'd use contiguous merging with 4×4 tiles. At a 128-triangle cap it
eliminated 8,245 of 11,709 ranges over the flight (70.4%) without
adding a triangle. Allowing gaps of up to 128 triangles removed only
78 more ranges at a cost of 9,984 triangles. Doubling that limit cost
58,880 triangles for 269 fewer ranges than contiguous merging.

## Per frame, 4×4 tiles and a 128-triangle cap

| Policy | Ranges | Retained triangles | Extra triangles | Replay µs | Fused µs |
|---|---:|---:|---:|---:|---:|
| Separate | 65.05 | 8,326.4 | 0 | 0.264 | 4.585 |
| Contiguous | 19.24 | 8,326.4 | 0 | 0.288 | 4.553 |
| Gap ≤128 | 18.81 | 8,326.4 | 55.5 | 0.288 | 4.545 |
| Gap ≤256 | 17.75 | 8,326.4 | 327.1 | 0.288 | 4.545 |

With contiguous merging, tiled caps 32, 64, 128 and 256 averaged
18.74, 18.96, 19.24 and 19.08 ranges respectively. Smaller clusters
still cost more to scan, but their boundaries largely disappear when
building ranges. Order matters too. At cap 128, rows averaged 59.91
contiguous ranges. Bridging 128 triangles collapsed those to one
per frame while adding 7,541 triangles per frame.

## Reproduce

From the checkout root with the repository compiler and std/meshlet
(recorded on macOS arm64 at acbf9371):

```sh
d=$(mktemp -d)
go build -o "$d/kern" ./cmd/kern
(cd bench/meshlet/ranges && "$d/kern" test --human)
"$d/kern" build --opt=release -o "$d/ranges" bench/meshlet/ranges/ranges.kern
"$d/ranges" > "$d/results.csv"
```

The terrain, index ordering and camera functions come from
[the terrain benchmark](../fly.kern). The 180-frame orbit sees a
128×128 grid with 32,768 triangles. The packer allows 256 vertices
and the indicated triangle cap. In [results.csv](results.csv), tile
128 means row order and tile 4 means 4×4 blocks. All 32 rows matched
the cluster counts and retained triangle totals for their respective
builds in [the original measurements](../m4-pro.csv).

## What the timings cover

Each policy emits (first index, index count) pairs into preallocated
per-frame storage for the original global index buffer. Policy 0 emits
one per retained cluster. Policy 1 joins touching spans. Policies 2
and 3 also bridge up to one or two triangle caps **per gap**, measured
in actual triangles, including partial clusters. Total triangles
covered equal retained plus extra. All counts and nanoseconds in the
CSV cover the full flight. Divide by 180 for frame averages.

Replay scans a precomputed visibility flag per cluster and writes
ranges and counts. Fused performs the frustum AABB tests inline
instead of reading flags. These are alternative CPU measurements.
Do not add them. Neither includes packing, allocation, verification,
graphics API calls or rendering. The separate case also just writes
records. Actual submission cost is unknown.

Each build rotates the eight policy/path combinations across one
warmup and nine measured flights, reporting the median for each.
Treat small timing differences cautiously. The 32-cap fused timings
for policy 2 in particular varied across runs.

After every flight, an independent walk checks that clusters partition
the index buffer and compares every retained half-open index interval
against the emitted ranges. Each required span must fit entirely, with
exact starts and ends at retained cluster boundaries, no overlap,
no leading or trailing extras, and only allowed interior gaps. The
checker sums skipped triangles between joined spans. Tests include
empty frames, unequal lengths, repeated gaps, exact thresholds,
truncation, forbidden extras and missing draws. Visibility itself
uses the original AABB criterion.
