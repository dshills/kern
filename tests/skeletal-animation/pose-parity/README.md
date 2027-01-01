# Wildlife pose parity

Automated parity suite comparing fixed seeks in the pose inspector
(`examples/web-graphics/wildlife/inspect/main.kern`) against live playback
(`examples/web-graphics/wildlife/main.kern`) on `wasm32`.

## Run

From the repository root (needs Go, Node, `clang`, and `wasm-ld`):

```sh
node --test tests/skeletal-animation/pose-parity/pose-parity.test.mjs
```

Set `KERN` to test a specific compiler binary (Go is then not needed). Set both
`WILDLIFE_WASM` and `INSPECT_WASM` to check prebuilt `wasm32` modules directly,
for example:

```sh
WILDLIFE_WASM=dist/web-graphics/wildlife/scene.wasm \
INSPECT_WASM=dist/web-graphics/inspect/scene.wasm \
node --test tests/skeletal-animation/pose-parity/pose-parity.test.mjs
```

## What is checked

- **Natural coat geometry & materials**: all 5 coat parts (geometries `10..14`,
  6,510 vertices / 39,060 position+normal floats, 37,920 indices), materials
  `20..24`, and mesh bindings `30..34`.
- **Actor transforms**: node `1` translation, rotation, and scale on the 8%
  grade, plus combined world-space vertex positions (`actor + local`).
- **Phases**: rest/setup (`0`), walk (`90`, `150`, `210`), stop (`279`, `280`,
  `459`), listen (`300`, `340`, `390`), restart (`460`, `480`, `600`), settled
  end (`750`), plus a full `0..780` tick (13 s) sweep and live pick-to-replay
  restart (`pick: {id: 30}` / `34`).
- **Pose-match discrimination**: each live checkpoint matches its own inspector
  tick orders of magnitude better than neighboring ticks (`T ± 1`) and every
  other checkpoint.
- **Out-of-order seeks**: non-monotonic jumps across every phase, idle-frame
  stability, single-seek fresh sessions, and interleaved `Skeleton` /
  `Contacts` / `Grid` overlays and joint weight heatmaps returning cleanly to
  Natural coat with zero memory growth.
- **Build parity**: `wasm32` release vs debug builds match bit-for-bit.

## Justified numeric tolerances

Both variants share `rig.Bind`, `rig.Pose`, `rig.Surface`, `gait.Walk`,
`carriage.Apply`, and `attention.Apply`. Any numeric difference between inspector seeks and live
playback comes strictly from how the scene v1 protocol encodes live `delta` as
IEEE-754 `f32`:

| Mode | Clock error `Δt` | Actor translation | Local vertex | World vertex | Vertex normal | Rotation / scale / indices / materials |
| --- | --- | --- | --- | --- | --- | --- |
| Exact dyadic (`Δ = 0.0625 s`) & out-of-order inspector | `0` | `0` | `0` | `0` | `0` | `0` |
| 60 Hz live (`Δ = f32(1/60)`) over 780 ticks | `≤ 6.78e-7 s` | `≤ 1e-6 m` | `≤ 2e-6 m` | `≤ 3e-6 m` | `≤ 8e-6` | `0` |
| Variable-delta live (`|t_live - t_seek| ≤ 1e-7 s`) | `≤ 1e-7 s` | `≤ 6e-7 m` | `≤ 5e-7 m` | `≤ 1e-6 m` | `≤ 2e-6` | `0` |

Peak physical rates on the 8% grade (`Period = 1.14 s`, `Stride = 0.8496 m`)
are `0.7453 m/s` (actor), `~2.25 m/s` (swinging toe vertex), and `~8.12 rad/s`
(fastest vertex normal). Multiplying by `Δt` and adding 1 `f32` ULP (`4.77e-7 m`
at `|z| ≤ 5.6 m` for actor, `1.19e-7` at `~1 m` for local vertices and normals)
yields each bound above. At `t = 0`, live `0.0f32 + (-0.0f32)` produces `+0`
while inspector `f32(-0.0f64)` preserves `-0`; numeric `|a - b| === 0` treats
both zeros as equal.
