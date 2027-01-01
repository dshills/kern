# Wildlife frame cadence in Chrome

Build the shared wildlife viewer with the clearing enabled. From the repository
root, with desktop Chrome installed (or set `CHROME_BIN` or `CHROME_CHANNEL`):

```sh
npm --prefix examples/web-graphics ci
env -u KERN node examples/web-graphics/build-scenes.mjs \
  --project examples/web-graphics/wildlife --out dist/web-graphics/wildlife --title Wildlife
node bench/skeletal-animation/browser/bench.mjs --smoke
node bench/skeletal-animation/browser/bench.mjs -o dist/wildlife-timed.json
```

The builder compiles the local compiler and release wasm32 scene. Rebuild
after scene changes. The runner reads the offline `scene-test.html` directly.
Append renderer names to select modes or change order, for example
`webgl2 webgpu auto`. Each uses fresh headless Chrome via the graphics test
launcher. Failures set a nonzero exit status and leave other modes running.
The optional JSON includes raw rAF timestamps in ms, host frame numbers,
device details and hashes of the page and adjacent module.

The reference run used the integrated clearing at ea04ba86. A bare deer
build fails the clearing check.

## What the numbers mean

The stage fills a 1280×720 viewport at DPR 1 via CSS so the canvas also
measures 1280×720. Motion runs normally, with the viewer's real clock.
After five blank-page warmup callbacks we measure 60 idle intervals.
The viewer gets 120 warmup callbacks followed by 1,000 intervals (1,001
timestamps). Smoke uses 12 idle intervals, 10 warmups and 20 intervals.
Readbacks before warmup and after sampling check for a varied, changing
image. We check the context against the header and host, five deer meshes,
clearing instances, continued geometry updates and one host render per
interval. A missed host render fails the run. Slow intervals remain in it.

FPS is host frame advancement divided by elapsed rAF time. The median
averages the middle pair and p95 uses nearest rank. A late interval exceeds
1.5 times the median idle interval. Estimated drops sum the nearest number
of idle periods per interval less one, floored at zero. One long interval
can cost several refresh opportunities even when the host drew every time.

These timestamps describe Chrome's animation cadence. Headless scheduling,
variable refresh and system load can change it. They cannot establish
physical scanout, compositor drops, GPU completion time or available
headroom. Treat software/fallback or masked adapter results separately.
The device label uses browser-reported identifiers and known software
markers. A missing marker alone cannot prove hardware acceleration.

This is a single live deer with terrain (29 joints, 6,510 vertices in the
original build). The controlled P5 64-joint, 20,000-vertex fixture, paired
candidate comparisons and CPU/GPU breakdowns are separate measurements.

## Local reference run

On Apple M4 Pro, macOS 27.2.1, Chrome 159.0.8154.113, the build above
produced wasm SHA-256
`1a0cfa2586b84027095688608379476f595de9455ec2be163398f185c34abaa5`.
Auto selected WebGPU. Auto and forced WebGPU reported Apple metal-3
(fallback false), and WebGL 2 reported ANGLE Metal on Apple M4 Pro.
All three passed smoke and each advanced 1,000 frames at 60.00 fps,
with 16.7 ms median, 16.7 ms p95 on WebGPU and 16.8 ms p95 on WebGL 2.
All runs had a 16.8 ms maximum and zero late intervals
or estimated drops. Idle cadence was 59.88 Hz by median interval.
At this cadence the run cannot rank the backends.
