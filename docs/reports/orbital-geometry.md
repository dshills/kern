# Orbital geometry baseline

The first experiment asks how much work the browser repeats when only
the vehicle moves. The release wasm32 scene on this run supplied 1,248
instances at setup. A normal frame sent 844 bytes for telemetry, camera
and transforms. No instance array crossed the interface again.

The registry can reuse a previous validation result because a staged
scene shares its unchanged records with the previous committed frame.
Group IDs precede their children. A changed group therefore marks all its
descendants during the same traversal. A newly allocated leaf record,
including one with a replacement instance array, is checked even under a
static parent. Failed frames never publish these decisions.

## CPU measurement

Node 26.15.1, Apple Silicon, release wasm32. Each host ran the same Wasm
module at a fixed 1/60 s step. For each mission and host, discard one
1,000-frame flight, then measure ten 1,000-frame flights per round.
Alternate host order over four rounds and compare the final telemetry.
The table gives the median of the four frame medians in microseconds.
The reference host was archived from fba715cb. The measured build
predates the migration of Orbital's UV and HUD work to Kern.

| Flight | Host | Kern step | Telemetry and validation | Whole CPU step |
|---|---|---:|---:|---:|
| Automatic docking | Reference | 0.44 | 67.71 | 68.77 |
| Automatic docking | Changed branches | 0.44 | 21.00 | 22.10 |
| Free drift at 1× | Reference | 14.92 | 66.19 | 81.69 |
| Free drift at 1× | Changed branches | 14.92 | 21.12 | 36.62 |

The whole CPU step includes input encoding, the Wasm call, decoding,
validation and commit. It excludes Three.js and the HUD. Re-run from
the repository root with a reference host compatible with the scene's
wire format. The older fba715cb decoder cannot consume op 13. Use
9000b46 for a reference with UV support.

```sh
npm --prefix examples/web-graphics run orbital
mkdir -p dist/orbital-reference
git archive 9000b46 examples/web-graphics examples/wasm64 | tar -xf - -C dist/orbital-reference
node examples/web-graphics/test/orbital-bench.mjs dist/orbital-reference/examples/web-graphics/scene-session.mjs
node examples/web-graphics/test/orbital-browser-bench.mjs
```

## Browser measurement

Chrome 159.0.8154.113, 1440 × 900 CSS pixels, DPR 1. The test bundle
runs automatic docking at fixed simulation time. Exclude setup and 120
warmup frames. Sample 600 consecutive frames per backend. Submission
measures the CPU time inside renderer.render. GPU completion and the
subsequent HUD callback are outside this timer.

| Backend | Median CPU before submission | Median submission | p95 submission | Median frame interval | Vertex/index uploads |
|---|---:|---:|---:|---:|---:|
| WebGL 2 | 0.1 ms | 0.6 ms | 0.7 ms | 16.7 ms | 0 |
| WebGPU | 0.1 ms | 0.6 ms | 0.8 ms | 16.7 ms | 0 |

The browser results are a baseline for the optimized host. They do not
establish an FPS improvement. The static validation saving is approximately
0.05 ms per frame. A replacement renderer should justify its complexity
by measuring startup, CPU submission, GPU time and visual fidelity on
identical flight data, including the shadows and materials.

## Moving texture coordinates into Kern

Previously the material setup reconstructed UVs from the vertex number
and assumed four unique vertices per quad. Scene opcode 13 now carries
interleaved position, normal and UV values. This freed the Kern lathe to
share the two vertices at each angular boundary inside a profile band.
The two ends of a turn remain distinct because their U values differ.
Adjacent profile bands also remain separate to preserve hard edges.

| Mesh layout | Vertices including box | Setup bytes |
|---|---:|---:|
| Original, UVs inferred by the host | 6,552 | 279,680 |
| Explicit UVs, four vertices per quad | 6,552 | 332,096 |
| Explicit UVs, shared pairs | 3,356 | 229,824 |

Expanding each index into all eight attributes produced identical triangle
streams before and after vertex sharing in the release wasm32 build.
The UV tests check the original mapping in draw order and compare the
wasm32 and wasm64 geometry. These counts refer to the mesh library,
before instancing. The rendered triangle count is unchanged.
