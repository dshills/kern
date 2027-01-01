# WebGL2 matrix upload cost

With the web graphics dependencies installed (`npm ci --prefix examples/web-graphics`)
and desktop Chrome available, run from the repository root:

```sh
node bench/scene/dirty-upload/bench.mjs --smoke
node bench/scene/dirty-upload/bench.mjs
```

The shared headless launcher honors CHROME_BIN or CHROME_CHANNEL. The page
runs offline. Smoke checks contents only. The default also measures uploads.

Each method owns a persistent DYNAMIC_DRAW array buffer of 4,096 identity
matrices. Two prepared frames alternate the translation word at the same
indices as dirty-budget (458747fa). Full sends all 262,144 bytes. Eight
replays the eight successful ranges at budgets 1, 4, 8 and 24 respectively.
Cover sends one interval from the first edited matrix through the last,
including unchanged gaps. The 32-edit case would fall back to full with
budget 8. Scattered and alternating already fell back under every tested
budget, so they offer no distinct partial plan to replay.

Both phases are read back separately with getBufferSubData and checked
word for word against the complete source, including untouched matrices.
Each timed batch also ends with a checked readback outside the timer.

## Local result

Apple M4 Pro, Chrome 159.0.8154.113, ANGLE Metal, Node 26.15.1.
Median CPU submission µs per logical frame from one run.

| Clustered edits | Full | Eight | Cover | Eight bytes | Cover bytes |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 9 | 7.813 | 0.989 | 0.171 | 640 | 3,520 |
| 12 | 8.203 | 1.062 | 0.183 | 1,024 | 3,520 |
| 16 | 8.203 | 1.074 | 0.183 | 1,536 | 3,648 |
| 32 | 7.813 | 1.062 | 0.183 | 3,584 | 4,032 |

For these tight clusters I'd try one covering interval first. Sending up
to 2,880 extra bytes cost less CPU time than submitting seven more calls
in both local runs. These cases don't locate a crossover for wider gaps.

Three warmups precede 15 measured rounds with rotating order. The runner
prints median, minimum and maximum batch averages. Each performance.now()
interval includes the JS loop and WebGL2 bufferSubData calls, including any
driver stalls. Full uses 256 frames per batch (64 MiB). Partial uses 8,192
to clear Chrome's clock granularity. Batch sizes can affect queue pressure.

**GPU time is unmeasured.** There is no draw, GPU timer query, animation
pacing, planning or renderer work. Repeated writes without consumers may be
coalesced or staged. The byte counts describe API payloads. Readback checks
observable buffer contents and does not establish device bandwidth or
predict rendered frame times. Other browsers and backends remain untested.

See [instanced draw measurements](draw.md) for CPU and GPU timing with a draw after each update.

Compare the same workloads with [WebGPU instanced draws](webgpu.md).
