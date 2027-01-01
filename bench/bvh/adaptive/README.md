# Can internal box area tell us when to rebuild?

**Experimental.** For these tiled surfaces I would refit at 1,024 rays
per update and use the adaptive policy at 16,384. At 4,096 rays the
duration of the motion matters enough that I would keep the decision
in the application. The area scan is cheap. It cannot predict how long
a better partition will last.

## Held-out results

Apple M4 Pro, macOS arm64, Go 1.27.5, native Kern release build from
19ee3e28. Times are median thread CPU milliseconds for a **whole
16-frame sequence** over three runs. Each strategy includes updates and
queries. Scan time is already in adaptive, including its initial scan
and any baseline resets. The last column counts adaptive rebuilds out of 16.

| Triangles | Motion | Rays/frame | Refit | Rebuild | Adaptive | Scan | Builds |
| ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 8,192 | holds | 1,024 | 8.958 | 35.982 | 9.192 | 0.043 | 0 |
| 8,192 | holds | 4,096 | 33.218 | 46.900 | 27.135 | 0.054 | 2 |
| 8,192 | holds | 16,384 | 126.916 | 89.064 | 60.741 | 0.063 | 3 |
| 8,192 | bursts | 1,024 | 7.165 | 38.121 | 7.234 | 0.049 | 0 |
| 8,192 | bursts | 4,096 | 26.088 | 47.206 | 34.370 | 0.068 | 5 |
| 8,192 | bursts | 16,384 | 96.554 | 90.334 | 80.537 | 0.093 | 10 |
| 32,768 | holds | 1,024 | 31.146 | 166.324 | 31.718 | 0.168 | 0 |
| 32,768 | holds | 4,096 | 111.284 | 180.024 | 74.603 | 0.236 | 2 |
| 32,768 | holds | 16,384 | 412.908 | 236.397 | 110.208 | 0.210 | 3 |
| 32,768 | bursts | 1,024 | 23.502 | 163.471 | 24.591 | 0.167 | 0 |
| 32,768 | bursts | 4,096 | 83.864 | 180.822 | 122.933 | 0.293 | 8 |
| 32,768 | bursts | 16,384 | 290.741 | 233.063 | 187.038 | 0.315 | 11 |

On the large mesh at 4,096 rays, holding a permutation saved 33% over
always refitting. Bursts cost 47% extra. A single scrambled frame can
trigger two builds, one on departure and another on return. A useful
next experiment would require two consecutive bad frames near crossover.
That could also delay profitable rebuilds, so test on new sequences.

## Decision and calibration

After refitting, sum half the AABB surface area of all internal nodes.
Divide by the sum at the last build to obtain Q. Rebuild immediately
and reset the baseline when `(Q - 1) * rays > threshold`. No future
poses or measured query times enter the decision. This assumes a
nonzero baseline, fixed scene scale and known ray budget.

The pilot used the rest layout and permutations 1 through 8 with 4,096
rays and adaptive rebuilds disabled by a high threshold. Typical large
inflations were Q around 6–7 and 18–21 respectively. Using the rough
3,000–4,000 ray crossover from update cost divided by per-ray savings,
I chose round thresholds of 18,000 and 60,000 before timing the mixed
sequences. These are mesh-specific guesses. The pilot and evaluation
share geometry and seeded rays. Only the motion schedules and nonzero
permutation IDs are held out.

## Method and reproduction

Adapted from bench/bvh/refit at 4f85e217. Each disconnected tile has
32 triangles. A height wave advances every frame. Permutations move
whole tiles between slots while preserving the visible surface. Zero
restores the original layout. Holds keeps two scrambled layouts for
four and five frames. Bursts interleaves one to three scrambled frames
with returns to the original layout. Each run starts with three fresh
rest trees. All use preallocated slice storage and the checkout's
build_into, refit_in and nearest_in. Adaptive pays for both updates
on rebuild frames.

A separate two-frame warmup precedes each case. Execution order rotates
across frames and runs. Each update is followed immediately by the same
uniform downward rays, including misses, writing preallocated answers.
Pose generation, ray generation, output and validation are excluded.
All root bounds and complete optional hits matched the fresh build
exactly on every frame. Shared intersection bugs would escape this check.
Three repetitions support broad comparisons only, especially where
refit and adaptive take nearly equal time.

From the repository root on a 64-bit POSIX host with Python 3, Go and
native Kern build prerequisites, run any of the following.

```sh
python3 -B bench/bvh/adaptive/test_adaptive.py
python3 -B bench/bvh/adaptive/adaptive.py --smoke
python3 -B bench/bvh/adaptive/adaptive.py --calibrate --json pilot.json
python3 -B bench/bvh/adaptive/adaptive.py --json results.json
```

JSON stores frame timings in ns. Prefixes r, b and a mean refit, rebuild
and adaptive. Suffixes u and q mean update and query batch. Metric is
part of au. Initial is repeated for convenience and charged once per
sequence. ratio_ppm is Q before the decision, truncated at six decimals.
