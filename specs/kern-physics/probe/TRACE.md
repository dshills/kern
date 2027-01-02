# P0 Full-State Trace Layout and Comparison Harness

Companion tooling for the untouched original scalar control
([ring.kern](ring.kern), [check.mjs](check.mjs), [README.md](README.md)).
Nothing in those three original files is modified.

## Files in `specs/kern-physics/probe/`

| File | Role |
| --- | --- |
| `ring.kern`, `check.mjs`, `README.md` | Original scalar control (preserved unchanged; 194-double `simulate` intact) |
| `ring_trace.kern` | Freestanding `module ring_probe` encoder calling `start()` / `step()` from `ring.kern` and emitting `KPHYSTR1` |
| `ring_trace_wasm.kern` | Wasm32 entry exporting `trace_bytes_needed` and `simulate_trace` alongside original `simulate` |
| `ring_trace_native.kern` | Native CLI runner writing `KPHYSTR1` files (single case or `--batch`) |
| `trace_compare.mjs` | Reusable `KPHYSTR1` parser, validator, comparator library, and CLI |
| `p0_verify.mjs` | Full P0 driver: builds native + wasm32, runs all 18 cases, checks repeatability and injected differences |

## Binary Trace Layout: `KPHYSTR1` (v1)

All multi-byte integers and IEEE-754 `f64` values are **little-endian**.
The header is 64 bytes and every frame is 8-byte aligned so all `u64` and `f64`
fields sit on natural 8-byte boundaries.

Let:
- `N = node_count` (`u32`)
- `M = link_count` (`u32`)
- `F = frame_count` (`u32`, `steps + 1` for dense `0..=steps` traces)
- `align8(M) = (M + 7) & ~7`
- `frame_bytes = 56 + 48 * N + align8(M)`

Total file size must be **exact**: `64 + F * frame_bytes` bytes.
For the 64-node, 64-link ring: `frame_bytes = 56 + 3072 + 64 = 3192` bytes.
For the 12-node, 23-link panel: `frame_bytes = 56 + 576 + 24 = 656` bytes (1 zero pad byte).

### Header (64 bytes, offset `0..64`)

| Offset | Size | Type | Field | Contract |
| ---: | ---: | --- | --- | --- |
| `0` | `8` | `[8]u8` | `magic` | ASCII `"KPHYSTR1"` (`4b 50 48 59 53 54 52 31`) |
| `8` | `4` | `u32` LE | `version` | `1` |
| `12` | `4` | `u32` LE | `flags` | Bit `0` (`1`): `HAS_DIAGNOSTICS`. Bits `1..31` must be `0`. |
| `16` | `4` | `u32` LE | `node_count` | Number of nodes `N` |
| `20` | `4` | `u32` LE | `link_count` | Number of links `M` |
| `24` | `4` | `u32` LE | `frame_count` | Number of frames `F` (`>= 1`; a zero-frame trace fails validation) |
| `28` | `4` | `u32` LE | `reserved` | Must be `0` |
| `32` | `8` | `f64` LE | `dt` | Fixed step duration `h` in SI seconds (`> 0`, finite) |
| `40` | `8` | `f64` LE | `strength` | Fixture strength scale (finite; `0.0` if not applicable) |
| `48` | `8` | `u64` LE | `seed` | Fixture RNG seed (`0` if not applicable) |
| `56` | `8` | `u64` LE | `frame_bytes` | Must equal `56 + 48 * N + align8(M)` |

### Frame (`frame_bytes` bytes, starting at `64 + frame_index * frame_bytes`)

| Rel. Offset | Size | Type | Field | Contract |
| ---: | ---: | --- | --- | --- |
| `0` | `8` | `u64` LE | `tick` | Simulation tick (strictly increasing; `0..=steps` for dense traces) |
| `8` | `8` | `f64` LE | `lost` | Cumulative dissipated elastic energy `D` (J, finite) |
| `16` | `8` | `f64` LE | `stored` | Live elastic energy `U` (J, finite; must be `0.0` if `HAS_DIAGNOSTICS` clear) |
| `24` | `8` | `f64` LE | `kinetic` | Kinetic energy `K` (J, finite; must be `0.0` if `HAS_DIAGNOSTICS` clear) |
| `32` | `24` | `[3]f64` LE | `momentum` | Total momentum `(px, py, pz)` (kg·m/s, finite; `0.0` if `HAS_DIAGNOSTICS` clear) |
| `56` | `24 * N` | `[N][3]f64` LE | `p` | Node positions `p[i].(x, y, z)` in metres, ascending `i = 0..N-1` |
| `56 + 24 * N` | `24 * N` | `[N][3]f64` LE | `v` | Node velocities `v[i].(x, y, z)` in m/s, ascending `i = 0..N-1` |
| `56 + 48 * N` | `M` | `[M]u8` | `broken` | Link damage flags `0` (intact) or `1` (broken), ascending `j = 0..M-1` |
| `56 + 48 * N + M` | `align8(M) - M` | `[pad]u8` | `pad` | Zero padding bytes (`0x00`) |

### Uninstrumented Lab Traces

A Physics Lab run that does not compute `stored`, `kinetic`, or `momentum` can
set `flags = 0` (`HAS_DIAGNOSTICS` clear), write `0.0` into those five `f64`
slots, and populate `tick`, `lost`, `p`, `v`, and `broken`. In default `auto`
mode `trace_compare.mjs` compares diagnostics only when both traces set
`HAS_DIAGNOSTICS`, while always comparing full committed state (`p`, `v`,
`broken`, `lost`).

## Comparison Policy

- **Validation (both traces):** exact file length, valid header/flags/reserved,
  strictly increasing ticks, finite continuous fields, `broken[j] ∈ {0, 1}`,
  monotonic damage (`1 -> 0` healing rejected unless `--allow-monotonic-off`),
  zero padding bytes.
- **Continuous fields (`p`, `v`, `lost`, and optional `stored`/`kinetic`/`momentum`):**
  pass iff `|a - b| <= absTol + relTol * max(|a|, |b|)` with defaults
  `absTol = 1e-10`, `relTol = 1e-9` (SI units).
- **Discrete fields (`broken[0..M-1]`):** exact match per link on every tick in
  default `exact` mode. Never averaged away.
  `report` mode excuses these differences only: a continuous mismatch still fails,
  including one that follows from a differing break. On intentionally threshold-sensitive
  fixtures (`strength = 1.75`), cross-target / refinement checks may pass
  `--discrete-mode=report` to record exact first differing tick/link/values
  without making fragment count a universal golden.
- **Header `dt` (and `strength` with `--check-header-meta`):** relative tolerance
  `1e-12` with no absolute floor, so small time steps are told apart.
- **Common ticks:** `--common-ticks` needs at least one shared tick after tick 0;
  the shared initial condition alone is not evidence of agreement.
- **Options:** `compareTraces` throws `TypeError` on unknown keys, unknown modes,
  non-boolean switches, and tolerances that are not finite and `>= 0`.
- **Ring summary:** `summarizeRingTrace` returns `peakEnergyRel = null` when the
  trace has no diagnostics or no positive initial energy. Check for `null` before
  comparing it with a bound, because `null < 0.005` is true in JavaScript.
- **Diagnostics on failure:** reports the first differing `{ tick, field, id,
  component, expected, actual, absDiff, limit }`, separate `firstBrokenDiff`
  and `firstContinuousDiff`, peak per-field errors, and final damage masks.

## Running

```sh
# 1. Build temporary Kern driver
mkdir -p dist/physics-study
go build -o dist/physics-study/kern ./cmd/kern

# 2. Run full P0 verification (builds native + wasm32, runs all 18 cases,
#    verifies legacy check.mjs parity, repeatability, and 20 comparator tests)
node specs/kern-physics/probe/p0_verify.mjs --kern=dist/physics-study/kern --out-dir=dist/physics-study/p0

# 3. Compare a Physics Lab trace against a generated reference trace
node specs/kern-physics/probe/trace_compare.mjs \
  dist/physics-study/p0/traces/native_s1_n1600.ktr \
  /path/to/lab_s1_n1600.ktr

# Common-tick replay comparison (e.g. P4 irregular frame cadence)
node specs/kern-physics/probe/trace_compare.mjs \
  dist/physics-study/p0/traces/native_s1_n1600.ktr \
  /path/to/lab_replay.ktr \
  --common-ticks
```

Programmatic import in Node:

```js
import { parseTrace, validateTrace, compareTraces } from './specs/kern-physics/probe/trace_compare.mjs';
const result = compareTraces(refBytes, labBytes, { absTol: 1e-10, relTol: 1e-9 });
```
