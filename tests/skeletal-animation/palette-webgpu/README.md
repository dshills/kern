# PAL1 WebGPU compute probe

From the repository root with Chrome installed and the web graphics
Playwright dependency available, run

```sh
node --test tests/skeletal-animation/palette-webgpu/probe.mjs
```

The runner resolves Playwright from [web graphics](../../../examples/web-graphics/package.json)
or an existing installation via NODE_PATH. Chrome runs headless with no
GPU overrides. Missing WebGPU or a fallback adapter fails the test.

Node commits golden frames through SceneRegistry. Each distinct skin gets
one 64-byte-per-vertex storage input. Each palette revision gets one
unmodified 3,072-byte row buffer shared by its leaves. One 64-thread
workgroup per triangle writes three pairs of padded vectors. Chrome copies
each result to a separate range before reusing the output. The CPU oracle
blends coefficients in double precision directly from registry objects.
The test bounds Euclidean position error in metres, Euclidean normal
error and absolute normal length error individually at 1e-4.

## Local measurement

Chrome 159.0.8154.113 reported apple / metal-3, fallback false, with
empty device and description strings. The probe requested default limits.

| Limit | Adapter | Device |
| --- | ---: | ---: |
| Storage buffers per shader stage | 10 | 8 |
| Storage binding bytes | 4294967292 | 134217728 |
| Buffer bytes | 4294967292 | 268435456 |
| Workgroup X size | 1024 | 256 |
| Invocations per workgroup | 1024 | 256 |
| Workgroups per dimension | 65535 | 65535 |

Across 15 triangle dispatches (45 vertices), maxima were 2.3842e-7 m
for position, 6.0786e-8 for normal and 5.9605e-8 for unit length.
Setup, share, single and swap matched exactly. The lit series includes
two additional op 21 variants with the second joint set to identity
or rotated to cancel the first normal, exercising normalization and
first-lane fallback.

This measures model-space compute parity only. Vertex-stage rendering,
world transforms, tangents, shadows, picking and performance remain
outside this probe.
