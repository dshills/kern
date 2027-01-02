# Kern Render packet v1

[Specification](SPEC.md) · [Plan](PLAN.md)

This is the compact, fixed-pass encoding of R4. A packet and a read-only
view of the same generation's retained arena constitute a submission.
Commands are implicit in the template. Each draw binds the named mesh,
material parameters and optional instance stream, then draws indexed
triangles. All draws participate in the optional depth pass followed by
the main pass, resolve and presentation. A resource first seen in this
generation is created and uploaded. A changed revision replaces its
contents. Unreferenced resources retire after submission. This avoids a
second copy of the mesh data and arbitrary shader or device calls.

All offsets are bytes, little endian, four-byte aligned. Scalars are u32
except for floating-point arrays and lighting values (f32). Matrices are
column-major. Zero reserved words are required.

| Offset | Contents |
| ---: | --- |
| 0 | ASCII KRF1 |
| 4 | Total bytes, 256 + draw count × 160 + optional 80 |
| 8, 12 | Device generation and frame serial, both start at 1 |
| 16, 20 | Physical width and height |
| 24 | Flags, bit 0 photographic, bit 1 shadow, bit 2 WebGL 2 |
| 28 | Exposure multiplier |
| 32, 44, 92 | Ambient RGB, four directions toward lights, four RGB irradiances divided by π |
| 140 | Arena offset of KSCN environment header, zero if absent |
| 144 | Draw count |
| 148, 212, 224 | View-projection matrix, eye and target vectors |
| 236 | Environment revision |
| 240–255 | Reserved |

Each draw starts at 256 + 160 × index.

| Relative offset | Contents |
| ---: | --- |
| 0, 4 | Node and geometry IDs |
| 8, 12 | KSCN geometry header offset in arena and revision |
| 16, 20, 24 | Instance count, first matrix offset in arena (zero for ordinary mesh), node revision |
| 28 | Reserved |
| 32, 96 | World matrix and 3 × 3 normal matrix |
| 132, 144, 148 | Linear RGB, metalness, roughness |
| 152–159 | Reserved |

The optional trailer holds a light-space matrix at 0, depth offset and
scale at 64 and 68, light slot at 72 and map side at 76. Use half a
texel of bias. The shader computes depth as offset minus scale times Z.

The application and renderer have distinct memories. Limit active and
retired IDs together to 4096, scene input to 16 MiB and the retained arena
to 32 MiB. Reserve 655696 bytes for the largest packet. The adapter
must reject an invalid length, out-of-range reference or generation
before device submission. Never use a pointer after the next mutation.
The device cache owns snapshots of mutable upload sources. Successful
synchronous submission acknowledges the serial. On failure discard the
device cache and reconstruct from CPU state. Serial rollover starts a fresh
device generation and resets the serial to one. Stop before generation wrap.
