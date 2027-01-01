# Pointwise signed Gaussian curvature on a torus (`std/curvature`)

This benchmark evaluates [`std/curvature`](../../std/curvature.kern) on a smooth
torus of revolution ($R = 2$, $r = 1$) against its closed-form signed Gaussian
curvature,

$$K(v) = \frac{\cos v}{r (R + r \cos v)},$$

covering the positive outer rim ($v = 0$, $K = +1/3$), the negative inner saddle
($v = \pi$, $K = -1$), the parabolic zero crossings ($v = \pi/2, 3\pi/2$,
$K = 0$) and their sign transition, Gauss–Bonnet integrated angle defects
($2\pi\chi = 0$, split into $\pm 4\pi$ halves), `f32` vertex quantization
limits, triangulation sensitivity, welded UV seams, working memory and CPU time
from 256 to 262,144 triangles.

Everything is native Kern: mesh generation, independent law-of-cosines / Heron
discrete curvature oracle, analytic comparison, timing harness, tables and unit
tests.

## Reproduce

Build the compiler from the checkout root to embed the current
`std/curvature` module.

```sh
go build -o /tmp/kern ./cmd/kern
/tmp/kern build --opt=release -o /tmp/torus_bench bench/curvature/torus.kern
/tmp/torus_bench smoke          # N = 8, 16, 32: all checks and storage, no times
/tmp/torus_bench                # N = 8..256 (256..262,144 tris), 21 timed rounds
/tmp/torus_bench 5              # full sizes, 5 timed rounds (0 skips timing)
(cd bench/curvature && /tmp/kern test --human)
```

Everything except the timing columns is deterministic and identical across runs.

## Geometry and analytic reference

For poloidal resolution $N \in \{8, 16, 32, 64, 128, 256\}$ and toroidal
resolution $M = 2N$ (matching $R/r = 2$ so quads are 1:1 squares on the crowns,
3:2 on the outer rim and 1:2 on the inner saddle):

- Vertices: $V = M N = 2 N^2$; triangles: $T = 2 M N = 4 N^2$; indices:
  $3T = 12 N^2$.
- Because $4 \mid N$, every resolution places rings directly on the outer rim
  ($j = 0$, $K = +1/3$), both parabolic zero crossings ($j = N/4, 3N/4$,
  $K = 0$), and the inner saddle ($j = N/2$, $K = -1$).
- Exact surface area: $A = 4\pi^2 R r = 8\pi^2 \approx 78.956835$.
- Exact Gauss–Bonnet integral: $\int_{T^2} K\,dA = 2\pi\chi = 0$, decomposing
  into $\int_{\cos v > 0} K\,dA = +4\pi \approx +12.566371$ on the outer half
  and $\int_{\cos v < 0} K\,dA = -4\pi \approx -12.566371$ on the inner half.

## Results

Measured on an Apple M4 Pro (14 cores) with Homebrew Clang 23.1.8 and the
Go-built release compiler at `b73bf632` with the `std/curvature` implementation integrated in `5fc2ee1b`.
The host had background load (one-minute load average 46.4 before and 43.5
after). [`m4-pro.txt`](m4-pro.txt) holds the full recorded output.

### Pointwise signed Gaussian curvature and convergence ($R = 2, r = 1$)

| Grid ($M\times N$) | Verts | Tris | Outer rim err ($+1/3$) | Inner saddle err ($-1$) | Zero cross max $\|K\|$ | Global max err | Global $L_2$ err | $L_2$ order | `f64`-pos $L_2$ err | `f64` order |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 16×8 | 128 | 256 | 1.95e-2 | 7.69e-2 | 4.34e-9 | 7.69e-2 | 2.50e-2 | – | 2.50e-2 | – |
| 32×16 | 512 | 1,024 | 4.63e-3 | 2.10e-2 | 3.05e-8 | 2.10e-2 | 6.40e-3 | 1.97 | 6.40e-3 | 1.97 |
| 64×32 | 2,048 | 4,096 | 1.15e-3 | 5.39e-3 | 2.85e-8 | 5.39e-3 | 1.61e-3 | 1.99 | 1.61e-3 | 1.99 |
| 128×64 | 8,192 | 16,384 | 3.05e-4 | 1.38e-3 | 2.11e-8 | 1.38e-3 | 4.01e-4 | 2.00 | 4.01e-4 | 2.00 |
| 256×128 | 32,768 | 65,536 | 1.63e-4 | 4.90e-4 | 2.92e-8 | 5.68e-4 | 1.07e-4 | 1.90 | 1.00e-4 | 2.00 |
| 512×256 | 131,072 | 262,144 | 4.53e-4 | 5.86e-4 | 2.11e-8 | 1.30e-3 | 1.60e-4 | -0.58 | 2.50e-5 | 2.00 |

### Zero crossing ($v = \pi/2$) and sign transition

| Grid ($M\times N$) | Outer rim mean $K$ | Inner saddle mean $K$ | $K(\pi/2 - \Delta v)$ meas (exact) | Crown max $\|K\|$ (aligned) | Crown max $\|K\|$ (rotated) | $K(\pi/2 + \Delta v)$ meas (exact) | Sign errors |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 16×8 | +0.352823 | -0.923052 | +0.27463 (+0.26120) | 4.34e-9 | 3.60e-7 | -0.52358 (-0.54692) | 0 |
| 32×16 | +0.337964 | -0.978986 | +0.16213 (+0.16061) | 3.05e-8 | 9.65e-7 | -0.23601 (-0.23662) | 0 |
| 64×32 | +0.334476 | -0.994622 | +0.08904 (+0.08888) | 2.85e-8 | 6.01e-6 | -0.10813 (-0.10809) | 0 |
| 128×64 | +0.333620 | -0.998647 | +0.04674 (+0.04672) | 2.11e-8 | 2.42e-5 | -0.05154 (-0.05153) | 0 |
| 256×128 | +0.333409 | -0.999660 | +0.02395 (+0.02395) | 2.92e-8 | 9.95e-5 | -0.02515 (-0.02515) | 0 |
| 512×256 | +0.333356 | -0.999910 | +0.01212 (+0.01212) | 2.11e-8 | 3.96e-4 | -0.01242 (-0.01242) | 0 |

### Integrated defect (Gauss–Bonnet) and surface area

| Grid ($M\times N$) | Total defect (rad) | Outer half ($+4\pi$) | Inner half ($-4\pi$) | Half rel err | Half order | Area ($8\pi^2 = 78.9568$) | Area rel err |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 16×8 | 4.11e-15 | +11.598745 | -11.598745 | 7.70e-2 | – | 75.716923 | 4.10e-2 |
| 32×16 | -1.13e-14 | +12.324155 | -12.324155 | 1.93e-2 | 2.00 | 78.136050 | 1.04e-2 |
| 64×32 | 1.40e-14 | +12.505812 | -12.505812 | 4.82e-3 | 2.00 | 78.750956 | 2.61e-3 |
| 128×64 | -8.95e-14 | +12.551231 | -12.551231 | 1.20e-3 | 2.00 | 78.905323 | 6.52e-4 |
| 256×128 | -4.95e-14 | +12.562586 | -12.562586 | 3.01e-4 | 2.00 | 78.943954 | 1.63e-4 |
| 512×256 | -1.98e-13 | +12.565424 | -12.565424 | 7.53e-5 | 2.00 | 78.953615 | 4.08e-5 |

### Triangulation diagonal sensitivity and welded UV seams

| Grid ($M\times N$) | Valence-6 $L_2$ err | Checkerboard $L_2$ err | Checkerboard order | Alt / Uni | Unwelded seam bnd | Unwelded total defect | Welded max diff |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 16×8 | 2.50e-2 | 3.90e-2 | – | 1.56x | 48 | 2.000000 $\pi$ | 0.00e0 |
| 32×16 | 6.40e-3 | 1.36e-2 | 1.52 | 2.12x | 96 | 2.000000 $\pi$ | 0.00e0 |
| 64×32 | 1.61e-3 | 5.68e-3 | 1.26 | 3.54x | 192 | 2.000000 $\pi$ | 0.00e0 |
| 128×64 | 4.01e-4 | 2.65e-3 | 1.10 | 6.61x | 384 | 2.000000 $\pi$ | 0.00e0 |
| 256×128 | 1.07e-4 | 1.29e-3 | 1.04 | 12.07x | 768 | 2.000000 $\pi$ | 0.00e0 |
| 512×256 | 1.60e-4 | 6.62e-4 | 0.97 | 4.13x | 1,536 | 2.000000 $\pi$ | 0.00e0 |

### Storage and computation cost

Element sizes from `size_of`: `scene.Vertex` = 24 B, `u32` = 4 B,
`curvature.Vertex` = 48 B, `curvature.Sum` = 56 B, `curvature.Side` = 12 B. For
a closed torus ($T = 2V$), caller-owned output + scratch is $176V$ bytes
($88T$ bytes, $3.67\times$ the input mesh) with zero library allocations.

| Grid ($M\times N$) | Tris | Input | Output + Scratch | `measure` (med) | `measure` (min) | ns / tri (med) | `measure_welded` (med) | `weld` + `measure_welded` (med) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 16×8 | 256 | 6.0 KiB | 22.0 KiB | 19.2 µs | 18.1 µs | 75.1 ns | 19.2 µs | 21.1 µs |
| 32×16 | 1,024 | 24.0 KiB | 88.0 KiB | 80.4 µs | 75.5 µs | 78.5 ns | 82.6 µs | 90.3 µs |
| 64×32 | 4,096 | 96.0 KiB | 352.0 KiB | 353.7 µs | 326.8 µs | 86.4 ns | 359.0 µs | 461.1 µs |
| 128×64 | 16,384 | 384.0 KiB | 1.38 MiB | 2.07 ms | 1.89 ms | 126.4 ns | 1.95 ms | 2.28 ms |
| 256×128 | 65,536 | 1.50 MiB | 5.50 MiB | 8.54 ms | 7.97 ms | 130.4 ns | 8.42 ms | 9.92 ms |
| 512×256 | 262,144 | 6.00 MiB | 22.00 MiB | 36.48 ms | 33.10 ms | 139.2 ns | 36.67 ms | 43.60 ms |

## Findings

- **Textbook $O(h^2)$ pointwise convergence up to the `f32` vertex precision floor.**
  On the uniform valence-6 torus, `std/curvature` achieves order 1.97–2.00
  through $128\times 64$ and hits its best pointwise accuracy at $256\times 128$
  ($L_2 = 1.07\times 10^{-4}$, max err $= 5.68\times 10^{-4}$). Beyond that,
  `512×256` *increases* pointwise error ($L_2 = 1.60\times 10^{-4}$, max err
  $= 1.30\times 10^{-3}$), while the identical formula on unquantized `f64`
  coordinates continues cleanly at order 2.00 ($L_2 = 2.50\times 10^{-5}$).
  Rounding `scene.Vertex` positions to `f32` ($\epsilon \approx 10^{-7}$)
  introduces $O(\epsilon / h^2) \propto N^2$ noise when dividing angle defects
  by Voronoi areas $A_i \propto h^2$, setting the optimal pointwise resolution
  near $h \sim \epsilon^{1/4}$ ($N \approx 128$ here).
- **Exact sign separation across the parabolic zero crossing, with orientation-dependent crown noise.**
  Every vertex outside the parabolic rings gets the right sign (0 sign errors
  across all resolutions), and the rings at $v = \pi/2 \mp \Delta v$ straddle
  zero symmetrically. On the axis-aligned torus, $y = \pm 1.0\text{f32}$ is
  exact in `f32`, keeping crown $|K| \le 3.1\times 10^{-8}$. Rotating the torus
  off-axis removes that exact plane alignment and exposes the $4\times$-per-doubling
  $O(\epsilon_{f32}/h^2)$ noise directly at $v = \pi/2$ ($3.60\times 10^{-7}$ at
  $N=8$ up to $3.96\times 10^{-4}$ at $N=256$).
- **Gauss–Bonnet and integrated half-defects are immune to the `f32` pointwise floor.**
  `Report.total_defect` stays within $2\times 10^{-13}$ rad of $0$ across all
  resolutions, and the outer/inner half-defect integrals converge to $\pm 4\pi$
  at exact order 2.00 all the way to $512\times 256$ ($7.53\times 10^{-5}$ rel
  err) because summing defects never divides by small dual areas.
- **Triangulation regularity matters enormously for pointwise $K$.**
  Flipping alternating quad diagonals (checkerboard valence-4 / valence-8)
  degrades global $L_2$ convergence from $O(h^2)$ to $O(h)$ — **12.1× worse**
  than valence-6 at $256\times 128$ ($1.29\times 10^{-3}$ vs $1.07\times 10^{-4}$)
  on the exact same vertex positions.
- **Weld UV seams before calling `std/curvature`, and expect negligible `measure_welded` overhead.**
  Running `curvature.measure` on an unwelded $(M+1)\times(N+1)$ UV-seamed torus
  marks all $2(M+N)$ seam vertices as `Boundary` (`gaussian = None`) and shifts
  `total_defect` from $0$ ($\chi = 0$) to $2\pi$ ($\chi = 1$, a cut rectangle).
  Welding with `mesh.weld` + `curvature.measure_welded` restores $\chi = 0$ and
  matches the seamless mesh with `0.00e0` difference; `measure_welded` costs
  virtually the same as `measure`, and running `mesh.weld` + `measure_welded`
  together adds ~15–20%.
- **Computation scales smoothly with $O(m \log m)$ edge sorting.**
  Cost grows from 75 ns/tri at 256 triangles (`19.2 µs`) to 139 ns/tri at
  262,144 triangles (`36.5 ms` median, `33.1 ms` min), with a cache-footprint
  step between 4,096 triangles (352 KiB working set) and 16,384 triangles
  (1.38 MiB).

## Independent checks

Before any timing runs (and on every `smoke` run), `torus.kern` verifies:

1. **Topology & Gauss–Bonnet.** Every vertex is `Interior`, zero skipped/flipped/boundary/non-manifold
   edges, `boundary_defect == 0`, `|total_defect| < 1e-11`, and `Report.area`
   matches [`std/mass`](../../std/mass.kern) within $10^{-10}$ relative error
   with positive outward signed volume.
2. **Independent discrete oracle.** A separate law-of-cosines (`acos_clamped`) +
   Pythagorean obtuseness + Heron's formula implementation checks every vertex's
   `defect`, `area`, and `gaussian` against `std/curvature` on the exact same
   `f32` vertex positions (max difference $< 10^{-8}$ even at $N=256$), and runs
   a second pass on exact `f64` coordinates to isolate `f32` quantization.
3. **Tight slice capacities.** Shortening `results`, `work`, or `sides` by one
   element must fail with `mesh.Error.Length` or `mesh.Error.Capacity`.
4. **Landmarks, signs, seams and timed digests.** Outer rim ($+1/3$), inner
   saddle ($-1$), zero-crossing bracket rings, zero sign errors across the full
   torus, unwelded $\chi=1$ vs welded $\chi=0$ seam parity, and FNV-1a output
   digests after poisoning result sentinels outside each timed batch.

[`torus_test.kern`](torus_test.kern) runs under `kern test --human` (comparing
interpreter and native execution) and covers analytic landmarks, $O(h^2)$
convergence, Gauss–Bonnet, alternating-diagonal degradation, welded seams vs
unwelded cuts, tight capacity bounds and fault-injection checks proving the
verifier catches perturbed curvature, wrong signs, bad total defect and flipped
edges.

## Method and limits

- **Timing.** Single-threaded monotonic clock (`now_ns()`), 21 rounds after one
  warmup pass, rotating resolution order and operation order (`measure`,
  `measure_welded`, `weld` + `measure_welded`) each round. Batch counts are
  128 / 32 / 8 / 2 / 1 / 1 for $N = 8..256$; setup, allocation and verification
  are excluded from the clock.
- **Warm caches & host load.** Buffers are reused across repetitions and rounds.
  Background host load on the M4 Pro affects absolute wall times; refer to `min`
  times and scaling ratios alongside medians.
- **Scope.** Smooth closed torus ($R = 2, r = 1$) on one arm64 macOS host; open
  boundaries, degenerate/sliver triangles, non-manifold edges, x86-64 and
  WebAssembly timings are not covered here.
