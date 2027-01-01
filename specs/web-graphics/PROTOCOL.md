# Scene protocol v1

**Proposed normative appendix to [SPEC.md](SPEC.md) R2 and R6–R9.**
This protocol is for the stock 3D host. The geometry-only adapter has no
scene protocol dependency. Freeze v1 after testing both example applications.

## Calls and lifetime

The entry adapter defines exactly these functions in addition to exported
memory. The signatures below omit the required bodies. All use the
selected library ABI. No table or callbacks cross it.

```kern
module browser
extern "C" func scene_version() -> u32
extern "C" func scene_state_bytes() -> u32
extern "C" func scene_output_bytes() -> u32
extern "C" func scene_step(state: RawPtr[u8], input: RawPtr[u8], output: RawPtr[u8], capacity: u32) -> i32
```

An application may explicitly opt into one additional named control setter
on both sides of the v1 interface. The host must then require that exact
export with signature `(state: RawPtr[u8], value: u32) -> i32`. A control
update uses the same state allocation as the following `scene_step` and
runs immediately before it. Zero means success. A nonzero return rejects
the frame. The host may coalesce pending updates to the latest value,
including zero. The 80-byte input layout and pick semantics stay unchanged.
Without this opt-in, hosts still reject additional exports.

The first three scene functions are pure queries. Require version 1, state size at most
16 MiB and output size in [16, 16777216]. Allocate once in newly grown
memory, with distinct 16-byte-aligned ranges for zero-initialized state
(reserve at least 16 bytes), 80 input bytes and the requested output.
Pass capacity in bytes. Only pointer arguments change representation across
targets. The host never grows memory during a session after reserving it.
Reacquire views after allocation. Treat a later buffer change as fatal.

State belongs exclusively to the application for this instance. Pass the
same region each step. Store only initialized pointer-free values with
no ownership cleanup, such as counters, IDs and transforms. The starter
defines the application's state format and initialization. No JS reads
of application state, no retained accesses or pointers, no reentry.
The adapter contracts require initialized, aligned and non-overlapping
ranges. Input is read-only and output is exclusive until return.

The first step is setup. Subsequent steps are updates. A successful call
returns total output bytes including the header. Negative results mean
insufficient capacity (−1), invalid input (−2) or application error (−3).
Do not consume partial output. Zero, other negatives, invalid lengths and
malformed output are protocol failures. Stop the session on any failed
step. Do not retry with larger storage because state may have advanced.
A visible restart starts from setup. Exceptions follow R9.

## Input and coordinates

All wire values are little-endian 32-bit words. No implicit padding.
Use unsigned integers for counts, IDs, flags and sizes. All vector,
quaternion, matrix and color components are f32. Frames use right-handed world
coordinates, +Y up, camera forward −Z, units in meters, time in seconds,
angles in radians, linear RGB and column-vector transforms. Quaternions
are xyzw. Reject nonfinite inputs and outputs.

| Byte offset | Input |
|---|---|
| 0, 4, 8, 12 | Version 1, tick starting at 0 modulo 2³², flags, delta f32 clamped to [0, 0.1] |
| 16, 20 | Positive drawing-buffer width and height in pixels |
| 24, 28 | Pointer x and y f32 in normalized device coordinates, top left (−1, +1), zero if absent |
| 32, 36 | Picked node ID or 0, zero-based instance index or 0xffffffff for no instance |
| 40, 52 | Camera eye and orbit target, each three f32 in world space |
| 64–79 | Four reserved zero words |

Flag bits 0–3 mean setup, pointer present, pick event and resize respectively.
Other bits are zero. Setup has tick and delta zero, no pick, eye (0,0,5)
and target (0,0,0). Zero the first delta after resuming. A primary click
or tap within four CSS pixels of press triggers one pick. Suppress picks
during multi-touch. Coalesce to the latest pending pick per tick. Map
through the canvas CSS rect. Use the nearest visible triangle in the last
presented scene, breaking ties by smaller node then instance ID.
Include both camera planes. Compare depth along the camera axis with the
near and far limits, accounting for floating-point roundoff.
[Raycaster](https://threejs.org/docs/pages/Raycaster.html) supplies the
instance index. A miss has the pick flag and ID zero. Drop pending picks
on loss or teardown. When the pick flag is clear,
set the ID to zero and the instance index to 0xffffffff.

## Output records

The 16-byte header contains literal bytes `KSCN`, version 1, total bytes
and record count. An unchanged frame has just the header and count zero.
Each record begins with four u32 words for opcode, **total record bytes**
including its header, subject ID and reserved zero. Fields below are in
wire order. Counts and IDs are u32. A vec3 is three f32 values. Matrices
are 16 f32 values in [column-major order](https://threejs.org/docs/pages/Matrix4.html).
Payloads are inline. No offsets into a later frame or target-sized fields.

| Op | Subject | Payload following the record header |
|---|---|---|
| 1 | Group | parent ID |
| 2 | Geometry | vertex count V, index count I, V pairs of position and normal vec3, then I u32 indices |
| 3 | Standard material | RGB vec3, roughness and metalness f32, all components in [0,1] |
| 4 | Mesh | parent ID, geometry ID, material ID |
| 5 | Instanced mesh | parent ID, geometry ID, material ID, count N, N local matrices |
| 6 | Transform | translation vec3, rotation quaternion, scale vec3 |
| 7 | Ambient light | RGB vec3 and intensity f32 |
| 8 | Directional light | RGB vec3, intensity f32 and direction of light travel vec3 |
| 9 | Active camera | eye vec3, orbit target vec3, vertical field of view, near and far as f32 |
| 10 | Model placement | parent ID and manifest asset ID |
| 11 | Remove | empty |
| 12 | Instance transforms | count N, N replacement local matrices |
| 13 | Geometry with UVs | vertex count V, index count I, V triples of position vec3, normal vec3 and UV vec2, then I u32 indices |
| 14 | Geometry with UVs and tangents | vertex count V, index count I, V groups of position vec3, normal vec3, UV vec2 and tangent vec4, then I u32 indices |
| 15 | Normal texture | width, height, format 1, then a complete RGBA8 mip chain |
| 16 | Standard material with a normal map | RGB vec3, roughness and metalness f32, all components in [0,1], then normal texture ID |
| 17 | Environment lighting | width, height, format 1, then linear RGB f32 triples |

Use one namespace of nonzero u32 IDs for subjects. Zero denotes the implicit
root only in parent fields. Asset IDs have a separate namespace. Definitions
create fresh IDs. IDs cannot be reused after removal until a new session.
Ops 2, 13 and 14 define the same geometry kind and can replace each other.
Ops 3 and 16 likewise define the same material kind. Op 3 clears the map.
Only ops 2, 3, 7, 8, 9, 13, 14, 16 and 17 can also replace an existing definition of the
same kind. Replacing shared resources updates all users. Op 6 sets local
TRS on a group, mesh, instanced mesh or model, initially identity. Compose
as parent × translation × rotation × scale. Require positive scales,
unit quaternions and unit normals/directions within 0.001 in length.
Instance matrices must be affine TRS without reflection or shear, last
row (0,0,0,1), positive column lengths and normalized basis pairwise dot
products within 0.001 of zero. Op 12 preserves the original count.
Limit N to 1–65,535. Use f32-representable finite world transforms.

Parents must be root or earlier live groups. Lights and the sole active
camera attach to root. Require nonnegative intensities, light tints in [0,1],
distinct eye and target, view direction nonparallel to +Y, field of view
strictly between 0 and π and 0 < near < far. A camera record resets the
orbit pose. Camera ID remains fixed after setup. Op 11 requires a live
subject with no children or references and cannot remove the camera.

Geometry requires V ≥ 3, I positive and divisible by three, and all indices
below V. Triangles are counterclockwise from the front. On both targets op 2 has a
24-byte vertex stride, op 13 has a 32-byte stride and op 14 has a 48-byte
stride. Position, normal, optional UV and optional tangent start at offsets
0, 3, 6 and 8 in f32 components. UVs must be finite and may extend beyond
[0,1] for tiling. This describes vertex fetch only.
[WGSL storage alignment](https://www.w3.org/TR/WGSL/#alignment-and-size)
would pad a pair of vec3f members differently.

A tangent's xyz points along increasing u. Require unit length within 0.001
and a dot product with the vertex normal within 0.001 of zero. Its w is the
handedness, exactly 1, or −1 where the texture is mirrored, so increasing v
follows w × (normal cross tangent). No tolerance applies to w. A tangent
needs UVs, so there is no op for tangents alone. Older hosts reject the
optional ops 13 and 14 as unknown. Use op 2 for hosts without op 13, and
op 2 or 13 for hosts without op 14.

## Environment lighting

Op 17 sets indirect light and reflections without changing the background.
The width must be twice the height and the height must be in 1–128.
Format 1 stores a single equirectangular image in row order, with three
finite linear RGB radiance values in [0, 65504] per texel. The record is
`28 + 12 × width × height` bytes. Count the image bytes toward retained
payload. Values above 1 must survive upload.

For texel centers `u = (column + 0.5) / width` and `v = (row + 0.5) / height`,
let `a = 2π(u − 0.5)` and `b = π(0.5 − v)`. The direction toward the light is
`(cos(b) cos(a), sin(b), cos(b) sin(a))`. Row zero is nearest +Y, the
equator faces +X at u = 0.5 and +Z at u = 0.75. Wrap horizontally and
clamp vertically.

Only one environment can be live. Replace it with op 17 using the same ID
and dimensions. Remove it with op 11 before changing size and use a fresh
ID afterward. Older hosts reject op 17.

## Normal textures

An op 15 record is exactly 28 bytes plus its mip chain. Width and height are
positive texel counts of at most 8192 each. Format 1 is the only format: linear RGBA8, four bytes
per texel in R, G, B, A order, never decoded as sRGB. The chain holds every
level, from level 0 at the full size through 1 × 1, without gaps. Each
next dimension is max(1, floor(d / 2)), as in [`std/texture`](../../std/texture.kern).
Rows are tightly packed. The record must fit in the 16 MiB frame, so a
square map with power-of-two sides is at most 1024 × 1024. Validate the
chain length with nonwrapping arithmetic before reading it.

Row 0 is the top row, at the v = 1 edge. Columns run along increasing u.
Each of R, G and B decodes as 2c/255 − 1. Red points along increasing u,
green along increasing v, toward row 0, and blue along the vertex normal.
This is what `height_to_normal` writes. Ignore alpha. The normal scale is 1.
Repeat in both directions, and filter trilinearly through the supplied
levels. Hosts must preserve the supplied levels and channel values. If a
backend places the first uploaded row at v = 0, reverse the rows of each
level on upload so row 0 samples at v = 1. Keep the green channel unchanged.

A texture ID is immutable. Op 15 cannot redefine a live ID. To change a
map, define another texture, replace each material that uses the old one,
then remove it with op 11. As for other subjects, op 11 fails while a
material still refers to the texture, and a removed ID cannot be reused.

Op 16 is 40 bytes. Its texture ID is nonzero and names a texture that is
live at that record. At the end of each step, every mesh and instanced mesh
whose material has a map needs geometry with UVs, from op 13 or 14. Only
the final state counts, so records may replace geometry and material in
either order. Tangents are optional. Use those of op 14 when present, and
otherwise derive the frame from the UVs. Older hosts reject ops 15 and 16
as unknown.

## Validation and ownership

Before mutation, validate the complete header, exact sizes, alignment,
reserved bits, count products and cumulative lengths against both the
returned range and configured capacity using nonwrapping arithmetic.
Reject unknown commands, trailing data and invalid references. Simulate
records in order against a shadow of the live registry. Validate the final
camera invariant before committing. Limit depth to 64 edges, IDs issued per
session to 65,535, records per step to 65,535 and retained geometry,
instance, environment and texture payloads to 64 MiB in aggregate. Bound packaged assets separately
at build time and report counts and decoded sizes. Never use input counts
to allocate before validation.

Copy changed arrays into host-owned storage before the next call. Never
leave a retained Three.js attribute pointing at reusable Wasm output.
Commit at a frame boundary. Dispose replaced resources after their last
use. On validation failure keep the previous scene untouched and stop.
On failure during GPU submission, stop presentation and report the failure.
There is no promise of rollback of device commands. Renderer recovery
uses the last fully committed CPU scene.

## Scene v2 · MET1 application profile

[Metropolis](../metropolis/SPEC.md#r6--browser-integration) opts in with
`profile: 'MET1'` on `openScene` or `mountScene`. Require version 2 for
this profile and version 1 when the option is absent. Reject unknown
profiles. Both versions use the four functions and memory defined above.
The same ownership, alignment, failure and lifetime rules apply. Validate
the complete outer ranges before accessing either nested frame.

| Region | Layout in wire order |
|---|---|
| Input, 96 bytes | Literal `MET1`, sequence, opcode, argument, then a complete 80-byte v1 input |
| Output, 112 bytes to 16 MiB | 96-byte summary, then a complete v1 `KSCN` frame |
| Summary, 24 words | Literal `MET1`, acknowledged sequence, result, seed, tick, selected road, closed road, cars, queued cars, recent trips, reroutes, selected queue, selected flow, North flow, Central flow, South flow, speed, overlay, digest low word, digest high word, four reserved zeros |

All prefix and summary numbers are little-endian u32. Output capacity
and the successful return value include the summary. The inner length
counts only the v1 header and its records. A summary-only change still
requires the empty 16-byte v1 header. The summary tick counts completed
simulation ticks, independently of the v1 frame counter. The digest
describes the last tick boundary before interventions at that tick.

| Opcode | Argument |
|---|---|
| 0 · idle | 0, with sequence 0 |
| 1 · initialize | Seed (default 42), only on setup with sequence 1 |
| 2 · select | Road ID 1–347 or 0 to clear |
| 3 · close | Road ID 1–347 |
| 4 · reopen | Road ID 1–347 |
| 5 · speed | 1, 2 or 4 |
| 6 · overlay | 0 or 1 |
| 7 · step | 0, only while paused with zero frame delta |

Keep a FIFO of at most 16 explicit commands. Send one per frame and
increment the sequence by one for each. Send the most recent pending
pick on an idle frame. Reject malformed frames, unknown opcodes, skips,
repeats and wraparound. A domain rejection still consumes a sequence.
Results 0–3 mean applied, invalid argument, already closed and disconnected.
Retain the acknowledgment and result on idle frames. Restart before any
counter overflows.

Validate and stage both the copied summary and the nested scene before
committing either. Retire the session on failure. During renderer
recovery discard pending picks, preserve queued commands and redraw the
last committed scene without stepping. Resume with zero delta.

Run `node --test tests/web-graphics/metropolis/transport.test.mjs` for
wire tests and `node tests/web-graphics/metropolis/transport-browser.mjs`
for the mounted host with the Kern fixture.
