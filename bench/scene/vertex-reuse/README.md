# Keeping vertex buffers when only indices change

The [direct renderers](../../../examples/web-graphics/direct/README.md)
keep an index buffer if a mesh is sent again with equal indices. This
tries the opposite case: indices change, as when cells are hidden, clipped or
drawn in another order, and the vertices stay the same.

**Do not add this to the renderers now.** It halves the traffic of such frames
on both backends. But in WebGL 2 each of them gets slower, as comparing
the vertices costs more than sending them. WebGPU gains about 17 µs a frame
with 4,225 vertices. [Porcelain](../../../examples/web-graphics/porcelain/README.md),
the demo with direct renderers, would not use it: it sends its floor again
while the vessels move, and then only vertices change.

**Production compares indices using four `u32` words at a time.**
The original `sameIndices` reads `BigUint64Array`, which takes about 0.2 ms for
24,576 indices in Safari's engine, and 9 µs in Chrome.
[`sameWords`](words.mjs), which also compares four 32-bit words at a time, takes
6 and 13 µs. This experiment keeps the original as its reference.

```sh
npm --prefix examples/web-graphics ci                    # once, for esbuild and Chrome
node bench/scene/vertex-reuse/bench.mjs                  # traffic, a few seconds
node bench/scene/vertex-reuse/bench.mjs --chrome -o bench/scene/vertex-reuse/results.json
node bench/scene/vertex-reuse/bench.mjs --report bench/scene/vertex-reuse/results.json
node --test bench/scene/vertex-reuse/vertex-reuse.test.mjs
```

The Chrome run takes under a minute, headless and without a network. This needs
what [uploads](../uploads/README.md) needs. `KERN` names a compiler, and
`WEB_DEPS` a web-graphics directory with dependencies.

The reference is frozen: all files of the direct renderers come from Git at
6148ad1e, a commit of main, not from the checkout. So changes to production do
not change what is compared here. A shallow clone must fetch that commit first.

## What is compared

| | Vertices of a mesh that is sent again |
| --- | --- |
| 6148ad1e | Always uploaded |
| Always compare | Uploaded if they differ from the last ones |
| Compare if indices changed | The same, but compared only if the indices differ. With equal indices, the scene most likely sent the mesh for its vertices |

[`bench.mjs`](bench.mjs) patches the renderers while it bundles them. Nothing
outside this directory changes. The last policy is called "gated" below.

## Traffic

Mean geometry bytes a frame, over 60 frames after the first. Both backends send
the same. The grid has 64 by 64 cells: 101,400 bytes of vertices and 98,304 of
indices. [`main.kern`](main.kern) has the workloads, and the last five come from
[uploads](../uploads/README.md).

| Workload | 6148ad1e | Always compare | Compare if indices changed |
| --- | ---: | ---: | ---: |
| hole | 199,704 | 98,304 | 98,304 |
| clip | 173,643.2 | 72,243.2 | 72,243.2 |
| sort | 199,704 | 98,304 | 98,304 |
| bend | 101,400 | 101,400 | 101,400 |
| tail | 101,400 | 101,400 | 101,400 |
| both | 199,704 | 199,704 | 199,704 |
| tail-hole | 199,704 | 199,704 | 199,704 |
| remesh | 125,208 | 125,208 | 125,208 |
| resend | 101,400 | 0 | 101,400 |
| resend (uploads) | 101,400 | 0 | 101,400 |
| rebake (uploads) | 101,400 | 101,400 | 101,400 |
| bump-whole (uploads) | 101,400 | 101,400 | 101,400 |
| bump-patches (uploads) | 5,184 | 5,184 | 5,184 |
| hole (uploads) | 199,704 | 98,304 | 98,304 |

- `hole`, `clip` and `sort` change only indices. `clip` changes their number too.
- `bend` changes nearly all vertices, and `tail` only the last one, which is
  the worst case for comparing. `both` is `bend` with `hole`, and `tail-hole`
  is the worst case for the gated policy.
- `remesh` changes the size, which ends a comparison at once. `resend` changes
  nothing.

## Time in draw()

Change against 6148ad1e in µs a frame, as always / gated, for grids of 16, 64
and 128 cells along a side. Negative is faster. Each number is the median of 16
differences within a round. "Same again" is an unchanged second copy, and shows
the noise.

| Workload | WebGL 2, 16 | WebGL 2, 64 | WebGL 2, 128 | WebGPU, 16 | WebGPU, 64 | WebGPU, 128 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| hole | +1 / +3 | +8 / +9 | +29 / +26 | −2 / −2 | −19 / −16 | −56 / −57 |
| clip | +1 / +3 | +9 / +8 | +28 / +27 | −1 / −2 | −18 / −19 | −63 / −62 |
| bend | +3 / 0 | +1 / +1 | −1 / 0 | 0 / 0 | +1 / 0 | +1 / −3 |
| tail | +1 / +1 | +13 / 0 | +39 / +1 | +2 / +1 | +11 / 0 | +51 / +3 |
| both | 0 / 0 | −1 / −4 | +4 / −1 | 0 / 0 | +1 / −2 | 0 / +2 |
| tail-hole | +3 / +2 | +14 / +13 | +39 / +38 | +1 / +1 | +12 / +11 | +49 / +51 |
| resend | −42 / +2 | −34 / 0 | −14 / +4 | −1 / +1 | −17 / 0 | −75 / −1 |
| Same again, at most | ±2 | ±3 | ±2 | ±1 | ±1 | ±4 |

Until the GPU has finished, which includes copies in Chrome's GPU process:

| Workload | WebGL 2, 16 | WebGL 2, 64 | WebGL 2, 128 | WebGPU, 16 | WebGPU, 64 | WebGPU, 128 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| hole | +4 / +4 | +8 / +11 | +26 / +25 | −1 / −1 | +1 / −12 | −59 / −59 |
| clip | +2 / +3 | +9 / +6 | +27 / +27 | 0 / −1 | −8 / −7 | −62 / −58 |
| bend | +2 / 0 | +2 / 0 | +3 / +7 | 0 / +1 | −1 / 0 | 0 / −3 |
| tail | −1 / +2 | +10 / −3 | +38 / −5 | −2 / 0 | +3 / +2 | +52 / +4 |
| both | −2 / −2 | −5 / −1 | +3 / −2 | +1 / +1 | +7 / +5 | +1 / +2 |
| tail-hole | +2 / −1 | +13 / +13 | +44 / +42 | −3 / −2 | +13 / +7 | +50 / +49 |
| resend | −48 / +3 | −38 / +3 | −19 / 0 | −2 / +1 | −13 / −4 | −69 / −2 |
| Same again, at most | ±4 | ±5 | ±10 | ±2 | ±23 | ±4 |

- **WebGL 2 loses in every index-only case of 64 cells or more.** The upload of
  the vertices takes less of the main thread than the comparison. Waiting for
  the GPU does not change this. `tail` shows the cost of the comparison alone.
- **WebGPU wins** about 17 µs with 64 cells and 60 with 128, and about 1 µs with
  16. If the comparison finds a late difference, it loses 12 and 50.
  The second table is too noisy to show the gain with 64 cells.
- **The gated policy costs nothing while vertices alone change.** It has all the
  gains for changed indices. Always comparing only adds `resend`, and pays for
  it in `tail`.
- **`resend` gains in WebGL 2 for another reason.** Without any upload the
  renderer skips `getError`, which waits for the GPU process. That probably
  explains most of it, since skipping the same upload in `hole` does not pay.
  A scene that sends nothing for an unchanged mesh gets this for free.

## Share of a whole frame

Medians for 64 cells, drawn one frame at a time as a host does, with the
GPU idle before each. The quartiles are in brackets. The clock has steps of 5 µs.

| Workload | Backend | Kern scene and checks, µs | Draw, µs | Same again | Always compare | Compare if indices changed |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| hole | webgl2 | 225 | 90 | +10.0 (+0.0 to +25.0) | +5.0 (+0.0 to +20.0) | +5.0 (+0.0 to +10.0) |
| hole | webgpu | 215 | 75 | +5.0 (+0.0 to +5.0) | −15.0 (−20.0 to −10.0) | −15.0 (−20.0 to −10.0) |
| clip | webgl2 | 205 | 95 | +5.0 (−5.0 to +15.0) | +10.0 (+0.0 to +20.0) | +10.0 (+0.0 to +15.0) |
| clip | webgpu | 210 | 70 | +0.0 (−5.0 to +5.0) | −15.0 (−20.0 to −10.0) | −15.0 (−20.0 to −10.0) |
| bend | webgl2 | 215 | 65 | +5.0 (−5.0 to +10.0) | +0.0 (−10.0 to +5.0) | +0.0 (−10.0 to +5.0) |
| bend | webgpu | 225 | 55 | +0.0 (−5.0 to +5.0) | +0.0 (−5.0 to +5.0) | +0.0 (−5.0 to +5.0) |
| tail | webgl2 | 260 | 85 | +5.0 (−5.0 to +15.0) | +10.0 (+0.0 to +20.0) | +0.0 (−5.0 to +10.0) |
| tail | webgpu | 215 | 50 | +0.0 (+0.0 to +5.0) | +10.0 (+10.0 to +15.0) | +0.0 (−5.0 to +5.0) |
| both | webgl2 | 265 | 115 | +5.0 (−5.0 to +15.0) | +0.0 (−10.0 to +10.0) | +5.0 (−5.0 to +15.0) |
| both | webgpu | 215 | 70 | +5.0 (+0.0 to +5.0) | +5.0 (+0.0 to +5.0) | +5.0 (+0.0 to +5.0) |
| tail-hole | webgl2 | 235 | 95 | +0.0 (−5.0 to +15.0) | +15.0 (+5.0 to +30.0) | +15.0 (+5.0 to +25.0) |
| tail-hole | webgpu | 215 | 70 | +5.0 (−5.0 to +5.0) | +10.0 (+5.0 to +15.0) | +10.0 (+5.0 to +15.0) |
| resend | webgl2 | 225 | 70 | +0.0 (−5.0 to +10.0) | −45.0 (−50.0 to −40.0) | +0.0 (−5.0 to +10.0) |
| resend | webgpu | 205 | 45 | +0.0 (−5.0 to +5.0) | −15.0 (−20.0 to −15.0) | +0.0 (−5.0 to +5.0) |

Kern making the mesh and the host checking it take about three times as long as
the draw. So a saved vertex upload is a small part of an index-only frame. The
scene still makes, sends and checks all of its vertices.

## Comparing two arrays

Equal arrays as large as those of 64 cells, µs a call after warming up. Every
number comes from a new page or process, as an engine compiles for the data that
it has seen. JavaScriptCore is the `jsc` of macOS, not Safari itself.

| Comparison, µs | Chrome, indices | Chrome, vertices | JavaScriptCore, indices | JavaScriptCore, vertices |
| --- | ---: | ---: | ---: | ---: |
| BigUint64, as sameIndices | 9.1 | 55.1 | 213.6 | 205.6 |
| BigInt64 | 7.7 | 11.1 | 203.0 | 223.9 |
| Uint32 | 13.8 | 15.8 | 15.8 | 8.6 |
| sameWords | 13.1 | 14.3 | 5.8 | 5.3 |

- **64-bit views are slow in Safari's engine** for any data. The original
  comparison was timed only in Chrome.
- **`BigUint64Array` is slow in Chrome for vertices.** A pair of floats with a
  negative second one is above 2⁶³. Signed views do not have this problem, so V8
  seems to lose its fast path for numbers that do not fit an int64. With this
  loop the first prototype was slower in WebGPU too.
- `sameWords` compares four 32-bit words at a time. It is the only one that is
  fast everywhere, and it can serve both buffers.

## Recommendation

1. Compare indices by four `u32` words, as production does. In
   Safari the original comparison probably costs far more than the upload it
   saves. That would show in the floor of Porcelain, which sends 46,464 equal
   indices in each frame of a move. Chrome loses a few µs at most. Time whole
   frames in Safari to confirm.
2. Leave vertices alone. If a scene with direct renderers changes only indices
   in many frames, add the gated policy to WebGPU only. WebGL 2 should keep
   uploading, unless a device with slow uploads shows otherwise.
3. For such scenes, a record with only the indices of a mesh looks better than
   any comparison. It would save the upload on both backends, and also most of
   the work in Kern and in the host, which is the larger part. This is not
   measured here. Until then, separate geometries for the parts that are hidden
   avoid sending anything.

## Method

Apple M4 Pro, macOS 27.2.1, headless Chrome 159.0.8154.113. **The machine was busy**,
with a one-minute load of about 23. The variants take turns in changing order, and
one earlier run gave the same signs and similar sizes.

- `draw()` tables: 12 frames of a scene, drawn three times in a row for each
  sample. Then the page waits for the GPU.
- The renderers compare indices with the original `sameIndices` in all variants,
  and vertices with `sameWords`. So differences come from the vertices alone.
- Other machines may differ most in the cost of an upload. Firefox, Safari and
  phones are untested.

Each draw must read exactly the vertices and indices that the scene holds, bit
for bit, in Node and in Chrome. Chrome must count the same traffic as Node. All
variants must show the same pixels on both backends. The tests also work out the
traffic from the mesh sizes, break the comparison to see that the run refuses
it, give equal vertices another stride, and take a mesh away and back.
The original index comparison and `sameWords` must agree on every changed bit.

[`results.json`](results.json) has the totals of the traffic, and the medians and
quartiles of the times, from which `--report` prints these tables and more. It
does not have the single samples. Traffic is the same in every run, and the test
measures it again. Times are not: they come from one run with the same renderer
files as in 6148ad1e. Another Chrome run from the frozen reference, with a load
of over 50, had the same traffic and equal pictures, and led to the same
conclusions. Its single numbers differ by up to about 20 µs.
