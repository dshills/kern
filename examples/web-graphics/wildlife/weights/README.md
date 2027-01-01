# Inspect a joint on the posed doe

The [pose inspector](../README.md#inspect-a-pose) stores `weights.Scratch`
in its own state (992,000 bytes on wasm32). After `rig.Animate`, it calls
`weights.Draw` in place of `rig.Surface`. See [the entry](../inspect/main.kern).

`selected` is a zero-based usize in 0..28. Start with 3 (neck) to see
a blend. The muzzle (5) and toe tips (13, 18, 23, 28) have no direct
weights in the current binding. Their surfaces follow the head or fetlock,
so those five selections show an entirely gray animal.

Pass the original `anatomy.Build` mesh, posed vertices and corresponding
influences in original vertex order. The mesh topology is trusted. An
invalid joint, slice length or influence returns `scene.Error.Invalid`.
Keep actor group 1 and its transform. Draw writes geometry 10–14 and
material 20–24 on each call, creating nodes 30–34 only at setup. Picking
still identifies the doe. A node now identifies a weight band.

On leaving inspection, run the ordinary part loop and reissue all five
`s.standard` calls with the original colors and roughness. Keep `s.mesh`
setup-only. Redraw on selection or mode changes even when delta is zero.

## Reading the colors

Scene v1 has one material per mesh. Each triangle gets the mean of its
three normalized vertex shares, equivalent to sampling at its centroid.
Repeated slots for the selected joint add together. The view is discrete
and can hide variation within a triangle.

| Mean weight | Color |
| --- | --- |
| 0 | Slate gray |
| Above 0 to below 25% | Blue |
| 25% to below 50% | Turquoise |
| 50% to below 75% | Yellow |
| 75% through 100% | Red |

Each band reindexes only the vertices it uses, preserving winding and
posed normals across the original five local index ranges. Empty bands
replace stale geometry with one invisible zero-area triangle because v1
requires a nonempty index list. Triangle counters include these fillers.

Run `tests/skeletal-animation/weights/run.sh` from the repository root
with Go and Node. Set KERN to an absolute driver path to reuse a build.
The probe checks wasm32 scene records against the actual deformed doe for
all selections, then tests duplicate slots, normalization and bad input.
