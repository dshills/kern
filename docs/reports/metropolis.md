# Metropolis desktop results

**30 December 2026** · [Run it](../../examples/web-graphics/metropolis/README.md) ·
[Silent walkthrough](../images/metropolis.mp4) · [Specification](../../specs/metropolis/SPEC.md)

![Central Bridge at midnight with striped barriers at the two entrances and the clock tower on the left.](../images/metropolis-closure.jpg)

## One intervention, two runs

Seed 42 starts the same 2,048 cars in both runs of `river-v1`. Closing
Central at tick 600 immediately changed 14 planned exits. Three cars had
already entered or committed to the bridge. All three cleared it by tick
900. During the following 90 simulated seconds North and South together
carried five additional cars. Reopening at 1,800 restored traffic on Central.

| Completed exits | Control | Intervention |
| --- | ---: | ---: |
| North, ticks 900–1,799 | 19 | 20 |
| Central, same interval | 16 | 0 |
| South, same interval | 17 | 21 |
| Central, ticks 1,800–3,599 | 36 | 30 |

The differences describe this seed and window only. Cars change routes
during normal operation too. The [fixture](../../tests/web-graphics/metropolis/traffic.json)
records cumulative flow, recent flow and commands separately. See the
[generator and digest](../../examples/web-graphics/metropolis/replay/README.md)
for demand, costs, tie breaks and serialization. The native replay,
wasm32 and wasm64 produced identical digests at all sampled boundaries.
The display uses a rolling 60-second window, so it takes two readings of
cumulative counts to reconstruct the 90-second result above.

## Build and test history

| Phase | Evidence |
| --- | --- |
| P0 · 997a137 | Stock v1 host, native IDs, Wasm builds, two bridge picks and drag rejection |
| P1 · d003340 | 32-car [prototype](../../examples/web-graphics/metropolis/prototype/), 22 direct and 2 alternate entries in 60 ticks versus 0 and 24 with a closure |
| P2 · 0d5c455 | Native, wasm32 and wasm64 debug and release traces, other seeds, 18,000-tick release run and invariant checks. Nested manifests group multi-file modules in the corpus |
| P3 · a7dec20 | Opt-in MET1 input, acknowledgments and staged output. Protocol, writer, host and browser checks. P2 and P3 ran in parallel |
| P4 · 5803dc0 | Integrated skyline and dashboard. Offline keyboard and touch paths, camera picks, reset, recovery, invalid inputs, memory and replay |
| P5 · measured below | Art, diagnostic loads, closed-loop replay, silent capture and resource lifetime checks |

## Original desktop browser matrix

Chrome 159.0.8154.113 and Firefox 148.0.2 each passed auto (WebGPU),
forced WebGPU and forced WebGL 2 for **both widths**. Each combination
ran the instrumented keyboard page at 1440 × 900 and the public page
offline with touch emulation at 390 × 844. The checks include reduced
motion, control size and overlap, selection, stepping and reopening.
The desktop path additionally exercises drag, projection and picking,
resize, device recovery, pending commands at reset and a synthetic
visibility change. Each browser also rendered the complete wasm32 auto
control and intervention runs using fixed deltas. Ticks 0, 600, 900,
1,800 and 3,600 matched native state and counters. The production
scene export replay checks both widths with varied deltas and speeds.

Safari 27.2 passed the wasm32 loopback smoke in auto (WebGPU), forced
WebGPU and forced WebGL 2, including pixel diversity, a ray hit on
Central, paused closure, step and reopening. Safari WebDriver remote
automation was disabled. Safari wasm64 and the full Safari desktop
matrix remain unverified. No physical iPhone was connected. Touch
emulation does not qualify phone performance, orientation or recovery.

## Scene updates after the desktop runs

The timings and write counts below predate both changes. They describe
the builds measured and do not establish a speedup for either change.

- In `edb24a54`, setup and manual steps hold the displayed cars and river
  steady until the next tick. While time accumulates, Kern skips all six
  fleet batches and the river transform. During normal playback, a change
  in the interpolation fraction alone still triggers those writes.
- In `adf4b506`, after setup, a selection change updates the rails (batch
  93) and a closure change updates the gates and stripes (91 and 92).
  The focused test checks the emitted records, including a rejected
  second closure. On builds with this change, run
  `node tests/web-graphics/metropolis/highlight.mjs --target wasm32`
  from the repository root and repeat with `--target wasm64`.

## Cars and park planting

![An amber cab passes the apartments and park on the east bank.](../images/metropolis-traffic.jpg)

In `d71ee27`, each car carries its own curved glass, wheel openings and
roof profile. The four bodies share one trim batch and one lamp batch.
Each tree has matching instances of a trunk, inner crown and 56 leaf
clusters. Ground textures stay visible at all heights. Grass blades fade
out at 90 m and the renderer skips their batches above the park. The
shadow map follows the camera at street level and covers the entire
city from the overview.

The wasm32 release file was 1,327,195 bytes, SHA-256
`22e839493aa8b6d057b36709c297484e7aa06b05547817f0ea5cd7077b553643`.
Chrome 159.0.8154.113 on the M4 Pro ran the same 1440 × 900, DPR 1,
10-second warmup and 60-second experiment as the previous pass.

| Metric | WebGPU | WebGL 2 |
| --- | ---: | ---: |
| Median of five cold starts | 275.5 ms | 351.8 ms |
| Median frames/s | 59.88 | 59.88 |
| p95 interval | 16.7 ms | 16.8 ms |
| p95 Kern step | 0.5 ms | 0.5 ms |
| Intervals over 25 ms | 0 | 0 |
| Mean draw calls per frame | 293.98 | 293.98 |
| Three.js resource estimate | 39,315,473 B | 39,329,578 B |

This benchmark uses the opening camera. The closer park and road views
were checked visually. Both Wasm widths produced identical setup records
across 128 seeds and matched the 3,600-tick control and intervention
fixtures with all 2,048 cars. Chrome passed both widths in all three
renderer modes. The short recovery checks passed on both backends.
Firefox 148.0.2 passed the wasm32 auto checks after the pixel test
waited for GPU work and compositing before comparing paused frames.
Safari 27.2 passed the wasm32 smoke checks in all three modes.

## Earlier street and river detail

The scene in `0a354f3` retains 2,048 cars and six moving vehicle batches. The
four body batches use 128 KiB of transforms in total. Trim and lamps
each use 128 KiB. One 56-byte transform moves the river with Kern's
interpolated clock. A half-resolution reflection pass mirrors the scene
and a cached 2,048 × 2,048 shadow map covers the static city.

[Detail measurements](metropolis-detail.json) use the same M4 Pro,
Chrome version, resolution, 10-second warmup and 60-second closure
experiment as P5. The wasm32 release page is 1,300,679 bytes.
The 3,600-tick control and intervention replays matched the native
fixture on both widths, including the river phase wrap at tick 2,560.
The browser test compares two paused renders of the same reflection
and verifies that a single tick changes it.

| Metric | WebGPU | WebGL 2 |
| --- | ---: | ---: |
| Median of five cold starts | 201.8 ms | 228.5 ms |
| Median frames/s | 59.88 | 59.88 |
| p95 interval | 16.7 ms | 16.8 ms |
| p95 Kern step | 0.5 ms | 0.6 ms |
| Intervals over 25 ms | 0 | 15 |
| Mean draw calls per frame | 263.73 | 263.74 |
| Three.js resource estimate | 38,591,895 B | 38,600,058 B |

The reflection pass draws the city a second time. Together with added
geometry and shadows, this more than doubles the draw count and Three.js
resource estimate relative to P5. Wasm memory stays at 9 MiB. The desktop
result leaves mobile performance open.

Both backends completed 18,000 ticks with 20 close/reopen cycles,
device recovery and 25 mounts. Both recorded 214 objects, 45,120
instance writes, zero camera-only uploads, 5,200 observed disposals,
no tracked listeners, observers or callbacks left over, and a peak of
512,912 bytes per frame. The parallel Node processes stayed idle after
writing their results and closing Chrome. They were stopped manually.
A shorter rerun of both recovery and disposal checks in one foreground
process completed and exited normally.

## Original P5 desktop measurements

[Raw timing, diagnostic and resource measurements](metropolis-measurements.json)

Apple M4 Pro, Mac16,11, macOS 27.2.1 arm64, automatic power mode,
headless Chrome 159.0.8154.113, 1440 × 900 CSS and drawing-buffer pixels,
DPR 1, wasm32, 2,048 cars at 1×. Five fresh Chrome processes per backend
loaded the public file. The first interactive mark follows the first
committed render submission. The release HTML is 1,268,595 bytes
(SHA-256 `8cb992d49337c62744c1be07f25f914e87b81cede979cb0b8a9e1527957f3fb7`).
The instrumented timing build used the same release Wasm module
(`1ae29c95f6dd51b1095762a047ec7f30592766f836bf0ad3d107b85ca0701b90`).
The run followed 10 seconds of warmup and covered 60 seconds with a
closure and reopening. Frame intervals measure animation callbacks,
and submission time measures CPU work. Neither measures physical scanout.
Other test jobs were running on the Mac.

| Metric | WebGPU | WebGL 2 |
| --- | ---: | ---: |
| Median cold start | 134.7 ms | 125.4 ms |
| Median frames/s | 59.88 | 59.88 |
| p95 interval | 16.8 ms | 16.7 ms |
| p95 Kern step, including transforms | 0.3 ms | 0.3 ms |
| p95 validation | 0.8 ms | 0.7 ms |
| p95 CPU before submission | 2.1 ms | 1.8 ms |
| p95 renderer submission | 0.6 ms | 0.4 ms |
| Intervals over 25 ms | 0 | 0 |
| Draw calls per frame | 115 | 115 |
| Three.js resource estimate | 17,176,002 B | 17,177,013 B |

Both runs advanced 600 ticks in 3,601 sampled frames without clamping.
The intervals before, during and after closing were 16.7 / 16.7 / 16.6 ms
on WebGPU and 16.6 / 16.6 / 16.8 ms on WebGL 2. The closing frame
spent 0.3 ms in Kern on each. No slow frame crossed the 25 ms threshold.
Kern owns routing, movement and pose generation. The separate traffic
diagnostics below isolate the simulation from scene emission. The browser
step timer covers both together.

### Diagnostic fleet sizes

Apple M4 Pro, Node 26.15.1, release wasm32, milliseconds. Each cell is
median / p95. Ordinary ticks exclude the periodic cost update. After
600 warmup ticks, 2,700 ordinary and 300 periodic ticks were measured.
Closing at 600 and reopening at 1,800 each used 100 warm-cache samples
from identical snapshots. The measurements include the JS/Wasm call.
Snapshot restoration and rendering are outside the measurement.

| Cars | Ordinary tick | Periodic tick | Close | Reopen |
| ---: | ---: | ---: | ---: | ---: |
| 600 | 0.0469 / 0.0663 | 0.1302 / 0.2299 | 0.0474 / 0.0478 | 0.0444 / 0.0507 |
| 1,200 | 0.0491 / 0.0555 | 0.1308 / 0.1453 | 0.0411 / 0.0439 | 0.0384 / 0.0410 |
| 2,048 | 0.0557 / 0.0620 | 0.1463 / 0.1613 | 0.0485 / 0.0507 | 0.0484 / 0.0594 |

### Memory and stability

The recorded results use a separate process for each backend. In one
combined repeat the Node harness stayed alive after emitting both rows
and closing the browsers. That idle process was stopped. Both separate
runs completed and exited normally.

Each backend ran 18,000 simulation ticks at four ticks per display
frame with queue bars enabled and 20 close/reopen cycles. All 182
scene objects retained stable IDs. Memory remained 9 MiB. Each
camera-only check caused zero instance writes. Each soak saw 45,120
writes for 45,120 batch changes, no static geometry replacements,
a maximum frame of 512,856 bytes and all 2,048 cars throughout.
Forced device/context loss preserved the parked simulation. Each
backend then completed 25 mount/dispose cycles with 4,425 observed
resource disposals and no outstanding tracked listeners, observers
or animation callbacks. These are application resource checks, not
a measurement of the driver's private allocations.

The body transforms take 128 KiB per moving frame. The paired head
and tail lamp meshes together take another 256 KiB. Updating all
signals adds 72 KiB and both directions of every queue add 44,416
bytes. The 512 KiB limit leaves about 11 KiB for growth in the
heaviest observed frame. Another full matrix stream would exceed it.

## Reproduce

Use the [build prerequisites](../../examples/web-graphics/README.md)
and a Memory64-capable Node. Run from the repository root. The
graphics qualification script also needs the pinned Firefox and Python
with wasmtime 51.0.0. Set `PYTHON` when using a separate environment.

```sh
npm --prefix examples/web-graphics ci
mkdir -p dist
go build -o dist/metro-kern ./cmd/kern
export KERN="$PWD/dist/metro-kern"
m=tests/web-graphics/metropolis
"$m/prototype.sh"
node "$m/traffic.mjs"
node --test examples/web-graphics/test/*.test.mjs "$m"/*.test.mjs
node "$m/transport-browser.mjs"
npm --prefix examples/web-graphics run metropolis
npm --prefix examples/web-graphics run metropolis -- --target wasm64
node "$m/replay.mjs"
node "$m/browser.mjs"
FIREFOX=$(cd examples/web-graphics && node -p 'require("playwright").firefox.executablePath()') node "$m/browser.mjs"
node examples/web-graphics/test/local-smoke.mjs --metropolis
node "$m/load.mjs"
node "$m/perf.mjs" --timing webgpu webgl2
node "$m/perf.mjs" --stability webgpu
node "$m/perf.mjs" --stability webgl2
node "$m/capture.mjs"
```

The [capture](../../tests/web-graphics/metropolis/capture.mjs) uses a
fixed test clock, pauses at landmarks, and writes stills and a silent
WebM under `dist/web-graphics/metropolis/capture/`. The walkthrough
is an H.264 conversion. Playback speed in the recording is illustrative.

## Packaging and verification

The P5 art, dashboard regression tests and measurements landed in
`1af2b37`. The P6 build produces release and test HTML, Wasm and a
SHA-256 manifest per width. The graphics job includes both widths in
the artifact inventory. It checks a short fixed-clock intervention on
both, runs the keyboard path in Chrome and Firefox and saves screenshots.
Building the example does not deploy it.

The local run used a fresh clone with the phase files applied and
`npm ci`. Both the build and reuse runs verified 31 graphics artifacts.
The existing box, sculpture and knot demos were included. The Wasm
qualification script passed its debug and release checks. The full
Go run exposed two failures. The skyline's inline array comments were
merged by formatting, fixed in P5. The self-hosted driver sorted equal-site
invalid roots by message instead of request order, fixed separately in
`558dc29`. Both failures passed on targeted reruns, along with related
reach, gate and ownership tests. The full suite was not repeated after
those fixes. Go lint reported zero issues.

```sh
go test ./... -timeout 20m
go test -count=1 ./compiler/analysis ./compiler/format ./compiler/diag ./cmd/kern ./tests \
  -run '^(TestCorpus|TestHostedOnlyInventory|TestSelfhost(Reach|Flow|Gate|DevFlow).*|TestShowReach.*|TestSort.*)$'
golangci-lint run ./...
scripts/test-wasm64.sh
scripts/test-web-graphics.sh --ci
scripts/test-web-graphics.sh --ci --reuse
```

Use the same Git revision for both graphics commands. The phone phase
requires an actual iPhone with the release served via HTTPS. The generic
iOS graphics script exercises earlier demo pages. It does not qualify
Metropolis. Record the first-minute touch workflow, portrait and landscape
layouts, background and foreground recovery, reduced motion, device and
browser versions, renderer, buffer dimensions, memory and 60-second
frame intervals on that device before claiming a mobile pass.
