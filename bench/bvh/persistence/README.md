# Does a second poor frame justify a BVH rebuild?

**Experimental only.** This is a standalone adaptation of the adaptive
[benchmark](../adaptive/README.md) at `8ec9bff9`. The parent experiment isn't required to run it.

## Findings

I would keep the immediate rule for sustained displacements and use
fixed refit for short, rapidly changing bursts at 4,096 rays. **Waiting
two frames did not win a single crossover row by median time.** It did
beat immediate on both original burst schedules in every paired run,
saving 33% and 21% by median time, but refit was still cheaper. The
small-mesh gap to refit there was under 1%, too close to call.

* One-frame excursions avoided all four builds with the delay. For
  two-frame holds it paid to rebuild just as the excursion ended.
  Immediate beat delayed in all four pairs at every held length from
  two through eight on both meshes. At three frames and longer,
  immediate also beat refit by median time on these held layouts.
* For changing layouts, refit had the lowest median at every tested
  length. Two bad frames don't tell us whether the next layout will
  benefit from the new partition. On the large mesh at length eight,
  waiting reduced builds from nine to four yet cost 9% more time
  than immediate.
* Waiting can even **add** a build. In the large held-2 case the final
  return to rest had ratios near 15.646 for immediate and 15.690 for
  delayed, straddling the 15.6484375 cutoff. Building one wave frame
  later changed the partition and baseline.
* At 1,024 rays neither heuristic triggered in the controls. At 16,384
  immediate won all four controls. I would avoid a universal delay.

## Measurements

Apple M4 Pro, macOS arm64, Go 1.27.5, native release build at
`ad6ece2a`. Median thread CPU milliseconds per whole sequence over
four paired repetitions after a separate three-frame warmup. Execution
order rotates by frame and repetition so each policy occupies every
position for each frame. Includes updates, scans, baseline initialization
and queries with preallocated storage. Excludes initial tree construction,
pose and ray generation, validation and output. Builds count immediate
and delayed rebuilds respectively.

All root bounds and complete optional nearest hits matched a fresh build
exactly across 2,136 measured frames and 11,108,352 rays per policy.
Hit counts, area ratios at reported precision and decisions repeated
across runs. Shared traversal bugs could escape this comparison.
Four repeats on one host support broad differences only. These thresholds
are specific to this tiled surface and ray distribution.

| Triangles | Motion | Rays/frame | Refit | Rebuild | Immediate | Delayed | Builds I/D |
| ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 8192 | holds | 1024 | 9.709 | 44.131 | 10.112 | 9.800 | 0/0 |
| 8192 | holds | 4096 | 36.549 | 55.527 | 31.054 | 35.138 | 2/2 |
| 8192 | holds | 16384 | 143.962 | 103.461 | 69.668 | 96.021 | 3/3 |
| 8192 | bursts | 1024 | 7.980 | 47.743 | 7.977 | 7.856 | 0/0 |
| 8192 | bursts | 4096 | 27.147 | 57.141 | 40.792 | 27.347 | 5/0 |
| 8192 | bursts | 16384 | 107.185 | 104.089 | 91.608 | 108.839 | 10/0 |
| 8192 | held-1 | 4096 | 13.599 | 31.428 | 18.949 | 13.769 | 4/0 |
| 8192 | held-2 | 4096 | 20.536 | 40.760 | 22.562 | 32.205 | 4/4 |
| 8192 | changing-2 | 4096 | 19.242 | 38.261 | 26.681 | 24.939 | 6/2 |
| 8192 | held-3 | 4096 | 26.504 | 44.445 | 22.869 | 32.640 | 4/4 |
| 8192 | changing-3 | 4096 | 25.169 | 46.563 | 30.056 | 30.635 | 6/2 |
| 8192 | held-4 | 4096 | 35.634 | 52.673 | 26.608 | 35.760 | 4/4 |
| 8192 | changing-4 | 4096 | 32.124 | 53.364 | 36.223 | 34.112 | 7/2 |
| 8192 | held-6 | 4096 | 47.501 | 67.955 | 29.729 | 39.023 | 4/4 |
| 8192 | changing-6 | 4096 | 44.390 | 71.255 | 50.653 | 49.906 | 8/4 |
| 8192 | held-8 | 4096 | 63.316 | 82.436 | 34.129 | 42.735 | 4/4 |
| 8192 | changing-8 | 4096 | 53.384 | 86.359 | 61.560 | 65.297 | 8/4 |
| 32768 | holds | 1024 | 33.949 | 203.038 | 37.280 | 34.842 | 0/0 |
| 32768 | holds | 4096 | 113.629 | 203.520 | 76.027 | 92.589 | 2/2 |
| 32768 | holds | 16384 | 416.967 | 248.066 | 109.293 | 192.342 | 3/3 |
| 32768 | bursts | 1024 | 23.110 | 177.679 | 23.952 | 23.170 | 0/0 |
| 32768 | bursts | 4096 | 81.479 | 205.317 | 132.288 | 105.007 | 8/2 |
| 32768 | bursts | 16384 | 328.646 | 275.578 | 217.520 | 347.985 | 11/2 |
| 32768 | held-1 | 4096 | 40.822 | 128.279 | 67.676 | 41.196 | 4/0 |
| 32768 | held-2 | 4096 | 64.676 | 146.035 | 88.940 | 110.092 | 3/4 |
| 32768 | changing-2 | 4096 | 59.624 | 150.354 | 103.251 | 109.931 | 5/3 |
| 32768 | held-3 | 4096 | 87.861 | 173.196 | 68.491 | 108.986 | 4/4 |
| 32768 | changing-3 | 4096 | 81.556 | 172.270 | 106.833 | 111.043 | 5/3 |
| 32768 | held-4 | 4096 | 115.505 | 199.193 | 72.542 | 114.280 | 4/4 |
| 32768 | changing-4 | 4096 | 107.040 | 202.585 | 122.665 | 130.159 | 5/3 |
| 32768 | held-6 | 4096 | 177.722 | 265.361 | 77.619 | 127.557 | 4/4 |
| 32768 | changing-6 | 4096 | 147.444 | 252.602 | 149.555 | 165.776 | 7/3 |
| 32768 | held-8 | 4096 | 200.378 | 279.064 | 76.329 | 121.182 | 4/3 |
| 32768 | changing-8 | 4096 | 176.051 | 290.567 | 184.877 | 202.357 | 9/4 |

## Design

Each policy starts from its own fresh rest tree. Refit and rebuild always
do the named update. Immediate and delayed first refit, then divide the sum
of internal half-box surface areas by the sum at their own last build.
A frame is poor when `(ratio - 1) * rays > threshold`. Thresholds stay at
18,000 for 8,192 triangles and 60,000 for 32,768. Immediate builds on any
poor frame. Delayed builds on the second consecutive poor frame, even if
the layout changed. A good frame or a build clears its streak. Both scan
again after building to reset the baseline.

The original 16-frame holds and bursts schedules are controls. New trials
start at rest, move away for L frames, return for three frames and repeat
the excursion and recovery once, for 2L + 7 frames total. Held repeats
permutation 43 on the first excursion and 67 on the second. Changing
starts at those same IDs and increments each frame. The one-frame cases
coincide. Lengths 6 and 8 exceed even the original five-frame hold.
Only schedules and permutation IDs are new. Geometry, advancing height
wave and seed-42 downward rays are shared with the earlier experiment.
Compare strategies within rows because sequence lengths vary.

## Reproduction

From the repository root with Go, Python 3 and native Kern prerequisites
on a 64-bit POSIX host with thread CPU timing, run

```sh
python3 -B bench/bvh/persistence/test_persistence.py
python3 -B bench/bvh/persistence/persistence.py --smoke
python3 -B bench/bvh/persistence/persistence.py --json /tmp/persistence.json
```

The JSON contains per-frame nanoseconds. Prefixes r, b, a and d stand for
refit, rebuild, immediate and delayed. Update (u) includes metric scans and
any rebuild. Query (q) covers the ray batch. Charge initial once per
sequence. The pre-decision ratio is truncated to parts per million.
