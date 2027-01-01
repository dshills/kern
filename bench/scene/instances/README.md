# Partial instance uploads

Experiment against c92448c2. The benchmark bundles two copies of the direct
renderers in memory. One is unchanged. In the other, only same-size instance
writes call [upload](partial.mjs). The source substitutions in [bench.mjs](bench.mjs)
must match exactly once. No renderer files are generated or modified.

```sh
npm --prefix examples/web-graphics ci
node --test bench/scene/instances/instances.test.mjs
node bench/scene/instances/bench.mjs                     # counts with Node stubs
node bench/scene/instances/bench.mjs --chrome -o /tmp/instances.json
```

Use recent Node (tested on 26.15.1), the [uploads](../uploads/README.md)
wasm32 prerequisites and installed Chrome with both APIs. WEB_DEPS can point
to an absolute web-graphics directory with the dependencies installed.
The Chrome run requires both backends and prints median times to stderr.
[results.json](results.json) contains a run on an Apple M4 Pro, macOS 27.2.1,
Chrome 159.0.8154.113.

## What reached the graphics APIs

The existing uploads meter checks buffer words and draw counts on every draw,
including a repeat of the last frame. Each variant must agree between Node
and Chrome. The variants must match on the first frame, wire traffic,
storage, uniforms, geometry and changed words. This checks submitted data,
without pixel readback. The first three rows use the Kern workloads directly.
The rest replace the batch-node registry array after each commit.

| Per frame after initial draw (60 frames, both APIs) | Full bytes / calls | Prototype bytes / calls |
| --- | ---: | ---: |
| Node transform alone | 0 / 0 | 0 / 0 |
| One moving matrix | 16,384 / 1 | 64 / 1 |
| All moving | 16,384 / 1 | 16,384 / 1 |
| Identical fresh array | 16,384 / 1 | 0 / 0 |
| Four separated translations | 16,384 / 1 | 256 / 4 |
| Alternate 128 and 256 matrices | 12,288 / 1 | 12,288 / 1 |

Like the direct caches, the prototype assumes immutable arrays. It compares
32-bit words and groups adjacent changed matrices into runs. A matrix costs
64 bytes even when only one word changes. At 128 changed matrices or a
ninth run it abandons the scan and sends one full write. No ranges are
issued until the decision is final. Allocation and resize stay on the
original paths.

## CPU cost

[timing.mjs](timing.mjs) isolates the decision and graphics calls on an
already allocated 16 KiB buffer in Chrome, without the meter or draws.
Alternate two hot arrays, changing one translation word in each selected
matrix. Scatter singletons evenly or center one contiguous block. Reverse
method order on alternate rounds. After two warmups, take nine samples of
512 updates each. Drain outside each timed batch. The measurements include
any in-call stalls and JS allocation, exclude frame construction and explicit
synchronization, and cannot predict GPU time or frame rate. One 0.1 ms clock
tick is about 0.20 µs per update here.

Full writes bypass comparison. Known ranges simulate a producer that already
knows what changed. Scan runs the uncapped planner with a byte counter.
Uncapped writes every run. Policy includes the prototype's fallback.

| Median µs/update | Pattern | Full | Known | Scan | Uncapped | Policy |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| webgl2 | same | 0.39 | 0.00 | 2.54 | 2.15 | 2.15 |
| webgl2 | one | 0.20 | 0.20 | 2.34 | 2.54 | 2.34 |
| webgl2 | four | 0.39 | 0.59 | 2.54 | 2.73 | 3.32 |
| webgl2 | eight | 0.39 | 0.98 | 2.54 | 3.32 | 3.13 |
| webgl2 | nine | 0.39 | 0.98 | 2.73 | 3.52 | 2.34 |
| webgl2 | twelve | 0.39 | 1.37 | 2.93 | 3.91 | 1.95 |
| webgl2 | sixteen | 0.39 | 2.15 | 2.54 | 4.30 | 1.56 |
| webgl2 | quarter | 0.39 | 0.20 | 2.54 | 2.34 | 2.73 |
| webgl2 | half | 0.39 | 0.39 | 2.54 | 2.73 | 1.95 |
| webgl2 | all | 0.39 | 0.39 | 2.34 | 2.54 | 1.37 |
| webgpu | same | 4.49 | 0.00 | 2.34 | 2.34 | 2.54 |
| webgpu | one | 4.49 | 0.20 | 2.73 | 2.54 | 2.54 |
| webgpu | four | 4.69 | 0.78 | 2.73 | 2.93 | 3.13 |
| webgpu | eight | 4.69 | 1.37 | 2.93 | 3.71 | 3.71 |
| webgpu | nine | 4.69 | 1.56 | 2.93 | 3.71 | 7.03 |
| webgpu | twelve | 4.69 | 1.95 | 2.93 | 4.49 | 6.45 |
| webgpu | sixteen | 4.69 | 2.54 | 3.13 | 4.88 | 6.05 |
| webgpu | quarter | 4.69 | 1.37 | 2.54 | 3.71 | 3.71 |
| webgpu | half | 4.69 | 2.54 | 2.15 | 5.08 | 6.45 |
| webgpu | all | 4.88 | 4.88 | 2.54 | 7.42 | 6.05 |

## Recommendation for 256 matrices

- **WebGL 2** — keep full writes for fresh arrays. Even one change costs
  more to find than sending the whole batch. A single known range can save
  bandwidth cheaply. Four known calls already cost at least as much as full.
- **WebGPU** — use comparison only for batches expected to change sparsely.
  Start with a full write at **12 runs or 50% changed**, and bypass the scan
  entirely for known dense animation. Nine uncapped runs still won in two
  runs of the benchmark. Twelve were close to full and sixteen lost.
  A quarter in one block won and half lost. These are approximate crossover
  points from the uncapped sweep. The measured eight-run cap is too eager.
  At nine runs it took 7.03 µs versus 3.71 uncapped and 4.69 full. Even a
  better cap still pays for detection before falling back.
- Prefer dirty ranges from the producer if available. The known column
  excludes the cost of generating them. For unknown workloads I'd keep the
  current full path pending a representative frame-time test with draws.
  Recheck thresholds on other devices and batch sizes before generalizing.
