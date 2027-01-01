# `std/skin` paired benchmark

Compares `std/skin` in this checkout with the one in another commit. Both
sides use this checkout's compiler, runtime and the rest of `std`. Run from
the repository root with Node 22+, Clang, `wasm-ld` and a self-hosted `kern`
on PATH (or set `KERN` to its absolute path).

```sh
node bench/skeletal-animation/skin/bench.mjs --base=c034e5f4
node bench/skeletal-animation/skin/bench.mjs --base=c034e5f4 --full > skin.json
```

The mesh has 20,000 vertices and 64 joints. `one` binds each vertex to one
joint, `four` to four with weights that add up to exactly 1, and `mixed` to
one to four with the rounded weights of `skin.prepare`. Each stage is timed
by itself: `palette_into`, `deform_into`, `deform_tangents_into`.

A pair runs both sides in fresh processes or Wasm instances, and the side
that goes first alternates. Each side gives the median of its frames, and a
pair gives the ratio of the two. Every pair must also produce the same
bytes: palette, vertices and tangents. Smoke mode runs 2 pairs of 8 frames.
`--full` runs 15 pairs of 90 frames after 30 warm-up frames.

## Results

Apple M4 Pro, Darwin 27.2.0, Node v22.23.4, Kern v0.4.0-rc.2, base c034e5f4.
The host was busy (load average 20 to 26 on 14 cores), so trust the ratios
more than the times. Cells are median milliseconds before and after, then
the median ratio with the lowest and highest of 15 pairs.

| Target | Mesh | Vertices | Ratio | Tangents | Ratio |
|---|---|---:|---:|---:|---:|
| native | one | 0.291 → 0.248 | 0.85 (0.82–0.88) | 0.262 → 0.262 | 1.00 (0.97–1.04) |
| native | four | 0.401 → 0.249 | 0.62 (0.60–0.64) | 0.394 → 0.264 | 0.67 (0.65–0.69) |
| native | mixed | 0.364 → 0.242 | 0.67 (0.65–0.70) | 0.355 → 0.253 | 0.73 (0.70–0.76) |
| wasm32 | one | 1.275 → 0.760 | 0.63 (0.59–0.65) | 1.371 → 0.622 | 0.47 (0.45–0.51) |
| wasm32 | four | 1.403 → 0.841 | 0.60 (0.58–0.61) | 1.444 → 0.686 | 0.47 (0.45–0.49) |
| wasm32 | mixed | 1.317 → 0.768 | 0.59 (0.56–0.61) | 1.335 → 0.631 | 0.47 (0.45–0.49) |

`palette_into` did not change. It takes about 0.002 ms native and 0.008 ms
on wasm32.
