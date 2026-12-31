# latency-buckets

Reports p50, p95 and p99 of weighted latencies from fixed buckets, counted by
two threads with `std/histogram`.

- **Count.** Each worker records its own batch into its own histogram with
  `record_count`, so the workers share no counters and need no lock.
- **Merge.** `merge` adds one histogram's counts to the other's. It returns an
  error if the total would pass u64 max.
- **Rank.** The nearest rank of percentile p among n observations is
  `ceil(p * n / 100)`, counting from 1.
- **Look up.** `Histogram.bucket_at_rank` counts from 0, so it is given the
  rank minus 1. It returns the bucket that holds that observation.

A histogram does not keep its observations. Each percentile falls in
an interval. For example, `in (500, 1000] us` means more than 500 and at
most 1000 microseconds. Neither edge need have been observed. A percentile in the
overflow bucket has no upper bound, and an empty histogram has no percentiles.

`p * n` can overflow a `u64`. With n = 100q + r, the program computes
`p * q + ceil(p * r / 100)` instead. This is the same number, and no step
exceeds u64 max for any n.

## Checks

A failed check makes the program exit with status 1.

- `check_ranks` compares the rank with its definition, the smallest r with
  100r >= pn, for every p from 1 to 100 and n from 1 to 201.
- `agrees` finds the exact percentile in the raw samples, without the
  histogram. The reported bucket must contain it and have the right count. This
  runs on the three reports below and on 1280 small merges, which split four
  samples between the workers at every point.

In the `u64 max` report, the p50 rank is the last in its bucket and the p95 and
p99 ranks are the first in theirs, so a rank that is off by one in the wrong
direction changes the output.

## Run

From the repository root, with `kern` on `PATH`:

```sh
kern run examples/latency-buckets/main.kern
mkdir -p dist
kern build --opt=release -o dist/latency-buckets examples/latency-buckets/main.kern
dist/latency-buckets
```

## Expected output

```text
empty: 0 observations
  p50 none
  p95 none
  p99 none
mixed: 100 observations
  p50 rank 50 at most 100 us
  p95 rank 95 in (500, 1000] us
  p99 rank 99 above 1000 us, no upper bound
u64 max: 18446744073709551615 observations
  p50 rank 9223372036854775808 at most 100 us
  p95 rank 17524406870024074035 in (500, 1000] us
  p99 rank 18262276632972456099 above 1000 us, no upper bound
rank definition agrees on 20100 cases
raw samples agree on 1280 merges
```
