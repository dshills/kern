# Matrix uploads with an instanced WebGPU draw

Run from the repository root with desktop Chrome installed.

```sh
npm ci --prefix examples/web-graphics
node bench/scene/dirty-upload/webgpu.mjs --smoke
node bench/scene/dirty-upload/webgpu.mjs
```

The shared launcher honors CHROME_BIN and CHROME_CHANNEL. The isolated
page runs offline and prints the adapter information Chrome exposes,
including fallback status. Missing WebGPU or a missing adapter fails the run.
Smoke checks all 24 combinations without requesting timestamps.

## Workload and checks

The same four frozen plans as the WebGL2 draw benchmark drive three
persistent 4,096-matrix vertex buffers per workload. Full writes 262,144
bytes, cover writes from the first edit through the last, and eight writes
the eight planned intervals. The synthetic 16-edit sweep shifts interval
i and its edits by i × gap matrices, keeping the eight writes at 1,536 bytes
even where a live planner might choose a different strategy.

Each frame queues writeBuffer calls, clears a 192 × 64 RGBA8 texture and
draws 4,096 triangles using four per-instance matrix columns. A separate
submission per frame orders the draw before the next frame's writes.
Each instance owns three horizontal pixels. Edits alternate left and right,
while untouched instances stay centered. The shader flips clip-space Y
so texture readback starts with instance zero. Both phases and the last
frame of every batch must match an independently generated image byte
for byte and the complete matrix source word for word.

## Timing

Three warmup batches precede nine measured batches of 128 frames per
method, rotating method order. CPU submission covers writes, command
encoding and submission, including any backpressure. When timestamp-query
is available, the GPU interval runs from the first render pass start to
the last pass end. It excludes the first upload and can include later
uploads, queue stalls and idle time waiting for the CPU. This measures
batch throughput on the GPU timeline, not isolated draw or transfer cost.
The columns overlap and should never be added. Query resolution, copies,
mapping and verification happen outside both intervals. The runner prints
median, minimum and maximum in µs per frame, with n/a for missing timestamps.

## Local measurements

Apple M4 Pro, Chrome 159.0.8154.113, Node 26.15.1. Chrome reported
vendor apple, architecture metal-3 and isFallbackAdapter false. Both
timed runs passed all checks. These are the second run's medians in µs
per frame.

| Edits | Added gap | Cover B | Eight B | CPU full | CPU cover | CPU eight | GPU full | GPU cover | GPU eight |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 9 | 0 | 3520 | 640 | 83.789 | 4.766 | 4.102 | 82.944 | 38.912 | 36.352 |
| 12 | 0 | 3520 | 1024 | 80.742 | 4.531 | 4.375 | 79.872 | 37.888 | 37.888 |
| 16 | 0 | 3648 | 1536 | 82.539 | 4.375 | 4.688 | 81.920 | 38.912 | 39.424 |
| 32 | 0 | 4032 | 3584 | 83.711 | 4.883 | 5.234 | 82.432 | 37.376 | 39.936 |
| 16 | 32 | 17984 | 1536 | 82.695 | 10.156 | 4.336 | 81.920 | 37.888 | 38.912 |
| 16 | 128 | 60992 | 1536 | 83.359 | 23.789 | 4.609 | 82.432 | 39.936 | 38.912 |
| 16 | 256 | 118336 | 1536 | 81.641 | 40.391 | 4.258 | 81.408 | 44.032 | 37.888 |
| 16 | 512 | 233024 | 1536 | 82.031 | 74.453 | 4.102 | 81.920 | 73.728 | 39.936 |

The clustered cases give little reason to favor either partial strategy
on this adapter. For 16 edits, increasing the gap from zero to 512 raised
cover CPU time from 4.375 to 74.453 µs while eight stayed below 5 µs
throughout the sweep. At gap 32 the CPU difference was already clear,
but the GPU spans still overlapped. At gap 512 both clocks favored eight
in both runs. These points support keeping sparse writes available on
WebGPU. They do not establish a portable crossover threshold.
