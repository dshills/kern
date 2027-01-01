# Matrix uploads with an instanced WebGL2 draw

With desktop Chrome installed, run from the repository root.

```sh
npm ci --prefix examples/web-graphics
node bench/scene/dirty-upload/draw.mjs --smoke
node bench/scene/dirty-upload/draw.mjs
```

The launcher accepts CHROME_BIN or CHROME_CHANNEL. Playwright fulfills
the isolated page offline so Chrome can use a finer performance clock.
Smoke checks both phases of all 24 cases without timing.

## What the draw consumes

Each method owns a persistent DYNAMIC_DRAW buffer of 4,096 matrices.
Every frame uploads the chosen slices, clears a 192 × 64 target and draws
4,096 triangles in one drawArraysInstanced call. Four divisor-one columns
transform each triangle. Each instance lights one of three pixels. Clean
instances stay centered and edits alternate left and right. Before timing,
both phases must match an independently constructed RGBA image byte for
byte and the complete source buffer word for word. The same checks drain
the last frame of every batch outside both timers.

Both benchmarks use the same four frozen plans from `plans.mjs`. Full sends 262,144 B,
cover sends the interval from first to last edit, and eight sends the
planned slices. For wider gaps, shift slice i and its edits by i × gap
matrices, counting from zero. This adds seven gaps while preserving the
16 edits and 1,536 B across eight calls. These synthetic plans bypass
planner fallback so we can compare even very wide covers.

## Local measurements

Apple M4 Pro, ANGLE Metal, Chrome 159.0.8154.113, Node 26.15.1. Two runs
took 4.5 and 4.8 seconds. The table shows the second run's median µs per
frame. Each method gets three warmup batches and nine measured batches of
128 frames, rotating submission order. The runner also prints min and max.

| Edits | Added gap | Cover B | Eight B | CPU full | CPU cover | CPU eight | GPU full | GPU cover | GPU eight |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 9 | 0 | 3,520 | 640 | 11.172 | 0.273 | 0.820 | 20.783 | 23.925 | 51.762 |
| 12 | 0 | 3,520 | 1,024 | 11.406 | 0.273 | 0.898 | 48.416 | 55.656 | 134.878 |
| 16 | 0 | 3,648 | 1,536 | 11.016 | 0.273 | 0.859 | 48.908 | 55.918 | 133.502 |
| 32 | 0 | 4,032 | 3,584 | 11.406 | 0.273 | 0.898 | 48.329 | 55.394 | 136.849 |
| 16 | 32 | 17,984 | 1,536 | 11.602 | 0.391 | 0.820 | 48.618 | 55.329 | 134.642 |
| 16 | 128 | 60,992 | 1,536 | 11.445 | 0.898 | 0.898 | 48.384 | 55.117 | 134.855 |
| 16 | 256 | 118,336 | 1,536 | 11.953 | 1.875 | 0.898 | 48.435 | 55.109 | 130.465 |
| 16 | 512 | 233,024 | 1,536 | 12.773 | 13.320 | 1.016 | 48.881 | 55.507 | 126.202 |

I'd start with cover for tight clusters. In both runs cover and eight
tied on CPU at 60,992 B, and eight submitted faster at 118,336 B and
233,024 B. **Full had the lowest GPU median in every row**, followed by
cover, then eight. GPU times varied substantially between runs. For
example, at gap 128 full measured 20.758 µs in the first run. Compare
methods within a row and retest in a representative scene before picking
a fallback threshold.

CPU measures the JS submission loop with performance.now(), including
driver stalls. EXT_disjoint_timer_query_webgl2 measures elapsed GPU time
around the same batch, including clears and draws. Missing, disjoint or
timed-out queries leave GPU results unavailable. These intervals can
overlap and should never be added. Neither isolates transfer bandwidth.
This small offscreen workload excludes planning, presentation and other
renderer work. Other backends and browsers remain untested.
