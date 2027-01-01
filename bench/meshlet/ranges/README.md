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

## Production contiguous ranges

Use a reusable buffer with room for at least ceil(groups / 2) ranges.
That covers alternating visible and hidden clusters, so
`meshlet.visible_ranges` can validate the partition and bounds without
also testing visibility during preflight.

For 4×4 tiles at cap 128, the fused experimental policy took 4.371 µs
per frame and the production API took 4.714 µs (+7.8%). The standalone
validation scan took 0.315 µs. Giving the API exactly the space each
frame needed raised the time to 8.976 µs. That smaller buffer triggers
a visibility pass to check capacity before writing. The benchmark
already knows the required count, so this excludes finding that count
and allocating storage.

Run the same release binary with `"$d/ranges" production` for the
eight rows in [production.csv](production.csv). Both modes now require
std/meshlet from 621a13d1 or a compatible version. The original CSV
above remains the historical run. The production measurements used
the 3855a6dc compiler on macOS arm64 (M4 Pro) built with the 4a7bce50
meshlet module in a scratch copy.

Each build rotates four cases through one warmup and nine measured
flights. The CSV reports nanoseconds per 180-frame flight.

- `fused_ns` reruns experimental policy 1 with inline AABB tests.
- `production_ns` calls the public API with one slot per cluster.
- `exact_ns` calls the same API with the reference count for that frame.
- `validation_ns` times a standalone copy of the full-buffer frustum,
  partition and bounds checks. This estimates the cost of validation.
  Both API timings already include validation, and the difference from
  fused also includes changes in merging, calls and slice handling.

After each fused flight the independent partition checker verifies
the reference. After each API flight the benchmark compares every
frame's count and every ordered (first, count) pair with that reference,
ignoring unused slots. API errors and mismatches trap outside normal
reporting. Both buffer sizes matched across all 1,440 frames per run.

For the recorded table, repeat the command five times and take the
median of each timing column per build across the five run medians.
Individual runs showed substantial stalls. Even after aggregation the
row-order cap 32 exact case was 2.79× fused, while the other seven
builds ranged from 1.98× to 2.07×. Treat the timings as machine-specific.
