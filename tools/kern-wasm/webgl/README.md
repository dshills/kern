# WebGL 2 from Kern

I recommend keeping WebGL 2 in a browser host and shipping a Kern example
alongside the [wasm64 library target](../../../specs/wasm64/SPEC.md).
Kern can already compute a complete mesh in one call. A browser application
can render it without adding a compiler target or expanding the import list.

## Run the experiment

From the repository root, with the [Kern compiler tools](../../../examples/wasm64/README.md)
and Node with Memory64, run

```sh
node tools/kern-wasm/webgl/build.mjs
```

Open **dist/wasm/webgl/index.html** in Chrome or Firefox. It works offline.
Switch winding or change the radius to run Kern again. Drag the knot or
focus the canvas and use the arrow keys to rotate it.

[build.mjs](build.mjs) compiles [knot.kern](knot.kern), checks the module
imports, verifies positions and normals against direct trigonometry for all
three knots at both radius limits, and checks guard bytes and invalid inputs.
It then embeds the tested wasm64 module and [raw renderer](raw-renderer.mjs)
into [index.html.in](index.html.in). It also writes the checked wasm32
artifact to `dist/wasm/webgl/knot32.wasm`.
This comparison now builds with the Go reference CLI. Use trusted code only.
See the [Three.js example](../../../examples/web-graphics/README.md) for the checked host.

## Compare knot rendering paths

After the build above, install the Three.js example dependencies and run
the benchmark with Chrome.

```sh
npm ci --prefix examples/web-graphics
node examples/web-graphics/test/knot-bench.mjs > knot.jsonl
```

Select paths with `raw`, `webgl2` or `webgpu` arguments. Set `CHROME_BIN` to
override the Chrome executable. Use `--quick` for a short smoke test. Each
path uses the same wasm32 bytes, orthographic framing, orbit and edit
sequence at 1200 × 780 and DPR 1. The raw path uses this demo's shader.
Three uses a standard material, lighting and its own output pass.

Each JSON line reports 600 frames following 120 warmup frames. The
`ms` percentiles cover animation callback intervals and host CPU times.
Generation includes the checked Wasm call, copy covers the host-owned
vertex array, and validation includes bounds recomputation. Submission
includes issuing upload and draw commands. GPU completion and presentation
are outside these measurements. A separate replay observes vertex and
index uploads at the graphics API, excluding uniforms. Resource counts
come from the raw renderer's buffer and program allocations or Three's
`renderer.info.memory`, which includes internal resources.

## What crosses the boundary

1. JavaScript compiles the actual module and calls `mesh_bytes()`. It reserves
   five new 64 KiB pages in the exported memory. The byte offset and capacity
   are BigInts. Create the view **after** [growing memory](https://developer.mozilla.org/en-US/docs/WebAssembly/Reference/JavaScript_interface/Memory/grow).
   This host never grows it again.
2. `knot_mesh(pointer, capacity, turns, radius)` fills an exclusive slice of
   12,288 vertices, each six consecutive f32 values (position and normal).
   The host guarantees the aligned range. Kern checks capacity and parameters,
   returns zero on rejection, and retains no pointer. Fixed-angle rotations
   and `sqrt` avoid a math library import.
3. A Float32Array views those 288 KiB directly. WebGL
   [bufferSubData](https://developer.mozilla.org/en-US/docs/Web/API/WebGLRenderingContext/bufferSubData)
   copies the contents to the vertex buffer. The host builds a static index
   buffer and submits 24,576 triangles in one indexed draw. Camera movement
   changes uniforms only. The host rebuilds GPU resources on
   [context restoration](https://developer.mozilla.org/en-US/docs/Web/API/HTMLCanvasElement/webglcontextrestored_event).

The host owns input, frame scheduling, shaders and all WebGL objects.
Kern never calls a browser API. This fits the proposed R5–R8 boundary.
Direct GL calls from Kern would need a new host import policy, resource
handles, lifetime rules and recovery after context loss. If applications need
to select draws dynamically, test a batch of draw records in host-provided
linear memory before designing hundreds of bindings.

## Browser evidence

Local macOS arm64, Clang/LLD 23.1.8, Node 26.15.1. The original experimental module was
1,088 bytes with no imports. GPU throughput was not measured.

| Engine | Observed result |
| --- | --- |
| Headless Chrome 159 | Rendered. First frame had 112,982 nontransparent pixels. |
| Headless Firefox 148 | Rendered. First frame had 112,983 nontransparent pixels. |
| Playwright WebKit 26.4 | Rejected the module with “Memory64 is not enabled”. |
| System WKWebView on macOS 27.2.1 | WebGL 2 worked. The same Memory64 rejection occurred even for a minimal memory-only module. |

For the pixel check, use a 1200 × 780 viewport at 1× with reduced motion
and read the alpha channel immediately after the first draw. In both working
engines, switching windings and adjusting radius uploaded new geometry.
Dragging, keyboard rotation and spinning reused the buffer. Resizing to
390 × 844 and forcing loss and restoration with `WEBGL_lose_context` recovered
the selected mesh with one fresh upload. Physical mobile devices and the
Safari application were not tested.

The system WebKit probe successfully constructed a JavaScript i64 memory
and grew it, yet module compilation failed. Test the actual binary and the
[WebGL 2 context](https://developer.mozilla.org/en-US/docs/Web/API/WebGL2RenderingContext)
separately. A broad browser release needs a decision on Memory64 coverage.
The [portable geometry plan](../../../specs/web-graphics/PLAN.md) addresses
32-bit pointer layout and Safari qualification.
