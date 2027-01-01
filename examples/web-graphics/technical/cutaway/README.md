# Cutaway

Cuts a closed mesh with a plane, keeps the part below it and closes that with
a flat cap. [cutaway.kern](cutaway.kern) is geometry alone, in fixed storage
without a heap, so a wasm32 scene can hold it in its state. The [demo](../README.md) uses it
for the flange and gasket.

It gives the same results, to the bit, as the native
[half section benchmark](../../../../bench/section/flange/README.md), which
explains the method.

## Use

Put a `cutaway.Half` in the scene's state and `import "cutaway"`. Zeros are a
valid, empty one.

```kern
match st.half.Slice(vertices, indices, plane) {
    Ok(r) => {
        if r.Body > 0usize { s.indexed(BODY, st.half.Body(), sequence[0usize:r.Body])? }
        if r.Cap > 0usize { s.indexed(CAP, st.half.Cap(), st.half.CapIndices())? }
    }
    Err(e) => report(e)
}
```

The body is loose triangles, so its indices are 0, 1, 2 and so on. `Solids`
already has that sequence in `index`. The cap is a mesh of its own, for a
material of its own.

For one closed mesh, take `Vertices()` and have `Indices` write the indices to
a slice of yours. The report gives the ranges:

| | Vertices | Indices |
| --- | --- | --- |
| Body | `0` to `Body` | `0` to `Body` |
| Cap | `Body` to `Body + Cap` | `Body` to `Body + CapIndices` |

A plane beside the mesh is not an error. It leaves the whole body or nothing,
and no cap. `std/scene` refuses an empty mesh, hence the two tests above.

After an error the result is empty, and the one before it is gone.

| Error | Meaning |
| --- | --- |
| `Section` | The mesh or the plane is not valid |
| `Open` | The mesh is not closed, or the outline meets itself |
| `Hole` | The cap would have a hole |
| `Merged`, `Triangulate` | The outline is too thin to fill |
| `Contour` | The outline could not be joined |
| `Capacity` | The result has more vertices or segments than `Half` has room for, or the slice given to `Indices` is too short |

## Memory

A `Half` takes 380,416 bytes on wasm32, and a cut allocates nothing. One is
enough for both parts if each result is sent before the next cut.

| Storage | Room | Bytes |
| --- | ---: | ---: |
| Vertices of body and cap | 13,824 | 331,776 |
| Indices of the cap | 954 | 3,816 |
| Segments, loops and work | 320 segments | 44,800 |

Both limits come from the flange. In 240,000 cuts at random parallel to its
axis, the most was 13,430 vertices and 262 segments. That is a measurement and
not a proof, so a cut beyond the limits returns `Capacity`. The gasket needs
about 4,300 vertices.

## Limits

- The room is for planes parallel to the axis. A slanted plane through the
  flange can need more than 320 segments and returns `Capacity`, as 308 of
  2,048 did.
- The cap can have several outlines but no holes, so a cut across the axis
  is refused.
- Corners within 1e-6 of the plane count as on it. That suits parts a few
  units across. Scale a much larger or smaller mesh first.
- Closed does not mean manifold. Where the plane just touches the wall of the
  gasket's bore, body and cap meet along a line. `Segments` is then more than
  `Cap`, though not only then. `WallContact` in the benchmark tells for sure.
- Only the flange and gasket were tested.

## Verify

With Go, Clang with a WebAssembly backend, `wasm-ld` and Node, from the
repository root:

```sh
node --test tests/web-graphics/technical/cutaway.test.mjs
```

Set `KERN` to the absolute path of a compiler to skip building one. The test
needs no npm packages and no browser. `scripts/test-web-graphics.sh` also
runs it.

- Cubes show the ranges, empty cuts, tolerance, refusals, and both limits
  exactly reached and exceeded.
- A native build compares 18,664 cuts of each part with the benchmark: a grid
  of angles and offsets, random planes and all 360 whole-degree viewer angles. No cut parallel to the axis may
  be refused.
- A wasm32 build with a 64 KB stack makes the same cuts. Its digest of every
  bit must equal the native one, and its memory must not grow.
