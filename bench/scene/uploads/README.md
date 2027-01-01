# What the direct renderers upload

Counts the bytes and upload calls with which the
[direct renderers](../../../examples/web-graphics/direct/README.md) send meshes
to the GPU: when nothing changes, when something moves as a rigid body, and when
a small part of a mesh changes. No times are measured, so the results are the
same in every run and on a busy machine.

```sh
node bench/scene/uploads/bench.mjs                      # print the table, a few seconds
node bench/scene/uploads/bench.mjs -o bench/scene/uploads/results.json
node --test bench/scene/uploads/uploads.test.mjs

npm --prefix examples/web-graphics ci                   # once, for Chrome
node bench/scene/uploads/bench.mjs --chrome             # compare with real Chrome
```

This needs Node, Go and the tools for `--target=wasm32`, and builds the compiler
of this checkout. Set `KERN` to use another one. It must come with the same
`std/scene`, as an older version rounds matrices differently, which changes the
count of changed bytes for moved vertices.

## Results

Means of the 60 frames after the first one. Geometry is vertices and indices.
The mesh has 4,225 vertices and 8,192 triangles, or 199,704 bytes.

| | Each frame | Geometry bytes | Instance bytes | Upload calls | Bytes that changed | Uniform bytes, WebGL 2 / WebGPU |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Static | Nothing changes | 0 | 0 | 0 | 0 | 284 / 512 |
|  | Only the camera moves | 0 | 0 | 0 | 0 | 284 / 512 |
|  | Scene sends the same mesh again | 199,704 | 0 | 2 | 0 | 284 / 512 |
| Rigid | Mesh, new node transform | 0 | 0 | 0 | 0 | 284 / 512 |
|  | Mesh, moved vertices sent | 199,704 | 0 | 2 | 67,594.5 | 284 / 512 |
|  | 256 instances, new node transform | 0 | 0 | 0 | 0 | 284 / 512 |
|  | 256 instances, all matrices change | 0 | 16,384 | 1 | 6,144 | 284 / 512 |
|  | 256 instances, one matrix changes | 0 | 16,384 | 1 | 24 | 284 / 512 |
| Partial | Bump moves, one mesh | 199,704 | 0 | 2 | 423.1 | 284 / 512 |
|  | Bump moves, 64 patches | 9,280 | 0 | 5.3 | 526.9 | 7,340 / 16,640 |
|  | Hole moves, only indices change | 199,704 | 0 | 2 | 47.9 | 284 / 512 |

WebGL 2 and WebGPU made the same buffer uploads in every workload.
[`results.json`](results.json) has the totals for each, and the first frames.

- **Reuse works for static frames and for rigid movement by node transform.**
  Neither sends any geometry or instance matrices. A whole batch can move
  this way too.
- **Sending a mesh again always uploads all of it.** The renderers compare
  records or arrays by identity, not by content. An identical mesh costs as much
  as a new one, and indices go along when only vertices changed. In `std/scene`
  one record holds both.
- **Patches cut geometry uploads by 95%** for the moving bump, from 199,704 to
  9,280 bytes a frame, and at most 13,920. The first frame sends 11.5% more,
  since patches repeat the vertices along their edges.
- **Patches are not free when nothing moves.** Each is a draw with its own
  uniforms, which both renderers send in every frame. With 64 patches, WebGPU
  sends 16,640 bytes of them, more than the changed patches. The total for the
  bump still drops by 87% there and by 92% in WebGL 2.
- **One moved instance sends the whole batch,** 16,384 bytes for 24 that changed.
- **WebGL 2 allocates new storage** for both buffers of each mesh that is sent
  again, where WebGPU writes into the old ones. Both reuse the storage of
  instance matrices. Look for `storage` in the results.

To upload less, move things with node transforms, send only meshes that did
change, and split a mesh if edits stay local. If renderer work is considered,
then the largest waste here is the indices: 98,304 bytes a frame that are the
same as before in three of the four workloads that send the whole mesh.

## Method

[`main.kern`](main.kern) makes the scenes with `std/scene`. Each frame passes
through the normal scene host and `directFrame` to an unmodified renderer.
[`meter.mjs`](meter.mjs) wraps the WebGL 2 context or the WebGPU device:

- **Bytes and calls** are those of `bufferData`, `bufferSubData` and
  `queue.writeBuffer`. Uniforms are counted apart, in WebGL 2 as four bytes for
  each number passed. What the driver does after that is not visible here.
- **Bytes that changed** are 32-bit words that differ from what the buffer, or
  the one of equal size it replaces, held before. This is a lower bound for any
  renderer, not a target: separate words would need many small calls.
- **The first frame** and the identity matrix, 64 bytes that a renderer uploads
  when it starts, are only in `results.json`.

In Node, [`stub.mjs`](stub.mjs) stands in for the graphics APIs. With `--chrome`
the same code and meter run on the real ones, and every count must be equal.
Chrome 159 on an M4 Pro gave the same counts with both backends.

There are no shadows, PBR shading or texture coordinates in these scenes, and
meshes keep their size.

## Checks

Every run compares the vertices, indices and matrices that each draw reads with
the scene, bit for bit. So reuse cannot look good by showing old data. Drawing
the last frame again must upload nothing.

The test also works out the expected bytes and calls from the mesh sizes, checks
that the patches and the single mesh show the same surface in each frame, that no
unchanged patch is sent, and that moved vertices end up where the node transform
puts them. It changes data behind the renderers' backs, which the run must
refuse. It fails if the results or the table above are out of date.
