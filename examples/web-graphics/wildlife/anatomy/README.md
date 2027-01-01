# Adult doe bind mesh

Import `"anatomy"` from wildlife. Keep one zero-initialized `anatomy.Mesh`
in caller-owned state and call `anatomy.Build(m)` at setup. All positions
are model-space metres, right handed, +Y up, forward −Z, soles at Y = 0.
The bind silhouette is 0.974 m at the withers and 1.371 m to the ear tips.

`Mesh.Vertices` holds 16,000 scene.Vertex slots. `Mesh.Regions` gives one
u8 per vertex. Use the first `VertexCount` elements of both and the first
`IndexCount` of 96,000 u32 `Indices`. The current mesh uses 6,510 vertices
and 37,920 indices. The complete reserved wasm32 Mesh occupies 784,148
bytes. No heap allocation or per-frame rebuilding is needed.

Each of the five `Parts` has usize offsets and counts. Indices are **local
to the part**. Use the same vertex ranges for the deformed buffer.

```kern
p := m.Parts[i]
s.indexed(id, m.Vertices[p.FirstVertex:p.FirstVertex+p.VertexCount],
    m.Indices[p.FirstIndex:p.FirstIndex+p.IndexCount])?
```

`Part.Color` is suggested linear RGB for scene.standard. In order the
parts are brown coat, cream markings, dark hoof and muzzle details,
eyes and nostril recesses, and ear lining. Lower roughness on the eyes
helps catch a highlight.

## Binding

`anatomy.Joint(i: usize)` for 0 ≤ i < `anatomy.JointCount` (29) returns
a `Landmark` with i32 `Parent` and scene.Vec3 `Position`. For identity
bind rotations, subtract the parent's position to obtain local translation.
The root uses its absolute position. In paired entries −X comes first.

| Joint IDs | Meaning | Vertex region |
| --- | --- | --- |
| 0, 1, 2 | Pelvis, spine, chest | 1 for whole trunk |
| 3 | Neck | 3 |
| 4, 5 | Poll and muzzle | 4 including eyes, nose and jaw |
| 6, 7 | Ear bases | 6, 7 |
| 8 | Tail base | 8 |
| 9–13, 14–18 | Shoulder, elbow, carpus, fetlock, toe | 9, 14 |
| 19–23, 24–28 | Hip, stifle, hock, fetlock, toe | 19, 24 |

Region tags identify anatomical groups for weight generation. Each leg
includes both digits. Toe landmarks lie between the leading tips at sole
height. Use the same weights at equal positions within a region across
material boundaries. The coat and bib have coincident seam vertices.
The body, limbs, neck and facial details are overlapping closed shells.
Blend the upper legs toward the trunk and the neck ends toward chest
and head to keep the attachments together during movement.

Fore shoulder sections curve around the ribs, so their front and rear edges
sink in at a shallow angle. At the elbow the front of the skin lies about
55 mm ahead of the joint and four rings share the bend. Keep both when
reshaping the leg: a deeper fold cannot fit in the 140 mm weight blend and
creases flat in mid swing.

Run `tests/skeletal-animation/anatomy/run.sh` from the repository root
with Kern, the wasm32 toolchain and Node installed. It builds a disposable
wasm32 consumer and checks the actual buffers including winding, closed
edges, region membership, joint hierarchy, foot contacts and repeatability.
