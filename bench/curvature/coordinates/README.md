# World-space `f32` precision and recentering for `std/curvature`

This experiment follows up the torus `f32` quantization floor observed in
`9d7cf0ff` (`bench/curvature`). It compares **local-space** and **world-space**
`f32` vertex positions for identical curved geometry at increasing world
offsets $D$, tests whether **recentering in `f64` before narrowing to `f32`**
preserves discrete Gaussian curvature, quantifies lost precision and degenerate
faces, and derives actionable offset thresholds for scene authors.

Everything is deterministic native Kern: mesh generation, coordinate encoding,
degeneracy classification, threshold scanning, and unit tests.

## Method

For exact `f64` local vertices $p_i$ and a non-axis-aligned unit direction
$\hat{d} \propto (0.618034, 0.517638, 0.592023)$ (so the axes have
comparable magnitudes), let $O = D\,\hat{d}$ and exact `f64` world positions
be $P_i = O + p_i$. Four pipelines feed [`std/curvature`](../../../std/curvature.kern):

1. **`local-f32`** — narrow $p_i$ directly to `scene.Vertex` (`f32`); keep $O$
   in `scene.Transform`.
2. **`world-f32`** — narrow $P_i = O + p_i$ directly to `scene.Vertex` (`f32`).
3. **`recenter-before`** — compute the `f64` AABB midpoint $C$ of $P_i$ alone,
   subtract $C$ in `f64`, then narrow $P_i - C$ to `f32`.
4. **`recenter-after`** (negative control) — narrow $P_i$ to `f32` first, then
   subtract the AABB midpoint in `f64` and re-narrow to `f32`.

Primary geometry is the smooth torus ($R = 2, r = 1$) from `9d7cf0ff` rotated
off-axis ($R_x(0.7)\,R_z(0.5)$) so no ring lies on an exact `f32` coordinate
plane, across resolutions $32\times 16$ through $512\times 256$ (1,024 to
262,144 triangles). A scaled torus ($0.1\times$) and rotated level-3 geodesic
spheres (`std/icosphere`, $r = 1.0$ and $r = 0.1$) cross-check scale and shape
invariance.

## Reproduce

From a checkout containing `std/curvature.kern`:

```sh
go build -o /tmp/kern ./cmd/kern
/tmp/kern build --opt=release -o /tmp/coordinates_bench bench/curvature/coordinates/coordinates.kern
/tmp/coordinates_bench smoke     # fast subset (N=16, 32 + icospheres)
/tmp/coordinates_bench           # full sweep (N=16..256 + cross-checks)
(cd bench/curvature/coordinates && /tmp/kern test --human)
```

Output is 100% deterministic (verified byte-identical across runs). Full
recorded output on Apple M4 Pro (Homebrew Clang 23.1.8, compiler `bc86e5c8`) is
in [`m4-pro.txt`](m4-pro.txt).

## Measured results

### 1. Local vs world vs recentered (`128×64` sweet spot & `256×128` floor)

**Torus `128×64`** (16,384 tris, $h_{\min} = 0.0491$, local $L_2 = 4.01\times 10^{-4}$):

| Offset $D$ | `ulp_f32` | `ulp` / $h_{\min}$ | World $L_2$ | World / Local | Crown max $\|K\|$ | Sign errs | Skipped (coll/thin) | Dup verts | Lost int | $\|\text{GB drift}\|$ | Recenter $L_2$ | Rec / Loc |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 0 | 2.38e-7 | 4.86e-6 | 4.01e-4 | 1.00x | 2.42e-5 | 0 | 0 (0/0) | 0 | 0 | 9.66e-15 | 4.01e-4 | 1.00x |
| 10 | 4.77e-7 | 9.72e-6 | 4.04e-4 | 1.01x | 1.53e-4 | 0 | 0 (0/0) | 0 | 0 | 2.11e-15 | 4.01e-4 | 1.00x |
| 100 | 3.81e-6 | 7.77e-5 | 5.65e-4 | 1.41x | 9.47e-4 | 0 | 0 (0/0) | 0 | 0 | 5.55e-15 | 4.01e-4 | 1.00x |
| 1,000 | 6.10e-5 | 1.24e-3 | 6.35e-3 | 15.8x | 1.36e-2 | 0 | 0 (0/0) | 0 | 0 | 1.39e-14 | 4.01e-4 | 1.00x |
| 10,000 | 4.88e-4 | 9.95e-3 | 5.05e-2 | 126x | 1.10e-1 | 45 | 0 (0/0) | 0 | 0 | 3.28e-15 | 4.01e-4 | 1.00x |
| 100,000 | 3.91e-3 | 7.96e-2 | 4.29e-1 | 1.07e3x | 1.15e0 | 1,418 | 0 (0/0) | 0 | 0 | 3.11e-15 | 4.01e-4 | 1.00x |
| 1,000,000 | 6.25e-2 | 1.27e0 | 1.81e1 | 4.51e4x | 3.65e1 | 3,893 | 254 (202/52) | 101 | 449 | 5.78e2 | 4.01e-4 | 1.00x |
| 10,000,000 | 5.00e-1 | 1.02e1 | 8.05e0 | 2.01e4x | n/a | 0 | 15,458 (15,458/0) | 7,746 | 8,191 | 2.85e3 | 4.01e-4 | 1.00x |

**Torus `256×128`** (65,536 tris, $h_{\min} = 0.0245$, local $L_2 = 1.08\times 10^{-4}$):

| Offset $D$ | `ulp_f32` | `ulp` / $h_{\min}$ | World $L_2$ | World / Local | Crown max $\|K\|$ | Sign errs | Skipped (coll/thin) | Dup verts | Lost int | $\|\text{GB drift}\|$ | Recenter $L_2$ | Rec / Loc |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 0 | 2.38e-7 | 9.71e-6 | 1.08e-4 | 1.00x | 9.95e-5 | 0 | 0 (0/0) | 0 | 0 | 3.08e-14 | 1.08e-4 | 1.00x |
| 10 | 4.77e-7 | 1.94e-5 | 2.25e-4 | 2.08x | 4.40e-4 | 0 | 0 (0/0) | 0 | 0 | 4.44e-14 | 1.08e-4 | 1.00x |
| 100 | 3.81e-6 | 1.55e-4 | 1.60e-3 | 14.7x | 3.23e-3 | 0 | 0 (0/0) | 0 | 0 | 2.54e-14 | 1.08e-4 | 1.00x |
| 1,000 | 6.10e-5 | 2.49e-3 | 2.51e-2 | 232x | 5.92e-2 | 86 | 0 (0/0) | 0 | 0 | 6.16e-15 | 1.08e-4 | 1.00x |
| 10,000 | 4.88e-4 | 1.99e-2 | 2.02e-1 | 1.86e3x | 4.61e-1 | 2,560 | 0 (0/0) | 0 | 0 | 2.02e-14 | 1.08e-4 | 1.00x |
| 100,000 | 3.91e-3 | 1.59e-1 | 2.34e0 | 2.16e4x | 7.63e0 | 14,100 | 0 (0/0) | 0 | 0 | 8.33e-16 | 1.08e-4 | 1.00x |
| 1,000,000 | 6.25e-2 | 2.55e0 | 1.17e2 | 1.08e6x | 5.23e2 | 6,729 | 15,248 (12,722/2,526) | 6,585 | 19,902 | 1.33e4 | 1.08e-4 | 1.00x |
| 10,000,000 | 5.00e-1 | 2.04e1 | n/a | n/a | n/a | 0 | 64,542 (64,542/0) | 32,295 | 32,768 | 3.42e3 | 1.08e-4 | 1.00x |

### 2. Recentering before vs after narrowing (and the `f64` ceiling)

On torus `128×64` (16,384 tris, local $L_2 = 4.01\times 10^{-4}$):

| Offset $D$ | World-f32 $L_2$ | World skip | Recenter-after $L_2$ | After skip | Recenter-before $L_2$ | Before / Local | Before skip | Before sign err |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1,000 | 6.35e-3 | 0 | 6.35e-3 | 0 | 4.01e-4 | 1.00x | 0 | 0 |
| 100,000 | 4.29e-1 | 0 | 4.29e-1 | 0 | 4.01e-4 | 1.00x | 0 | 0 |
| 10,000,000 | 8.05e0 | 15,458 | 8.05e0 | 15,458 | 4.01e-4 | 1.00x | 0 | 0 |
| 1.00e9 | n/a | 16,384 | n/a | 16,384 | 4.02e-4 | 1.00x | 0 | 0 |
| 1.00e11 | n/a | 16,384 | n/a | 16,384 | 8.84e-4 | 2.20x | 0 | 0 |
| 1.00e13 | n/a | 16,384 | n/a | 16,384 | 1.00e-1 | 249x | 0 | 176 |

### 3. Failure-onset thresholds across resolutions, scales and shapes

| Shape / Grid | $r$ | Tris | $h_{\min}$ | Local $L_2$ | $D$ (2× $L_2$) | `ulp`/($h^2/r$) | $D$ (10% $K$) | `ulp`/($h^2/r$) | $D$ (sign flip) | `ulp`/($h^2/r$) | $D$ (1st degen) | `ulp`/$h_{\min}$ |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Torus `32×16` | 1.00 | 1,024 | 0.1960 | 6.40e-3 | 32,000 | 5.08e-2 | 320,000 | 4.07e-1 | 250,000 | 4.07e-1 | 4,000,000 | 1.28 |
| Torus `64×32` | 1.00 | 4,096 | 0.0981 | 1.61e-3 | 2,000 | 1.27e-2 | 64,000 | 4.06e-1 | 32,000 | 2.03e-1 | 2,000,000 | 1.27 |
| Torus `128×64` | 1.00 | 16,384 | 0.0491 | 4.01e-4 | 125 | 3.17e-3 | 20,000 | 4.05e-1 | 4,000 | 1.01e-1 | 1,000,000 | 1.27 |
| Torus `256×128` | 1.00 | 65,536 | 0.0245 | 1.08e-4 | 10 | 7.92e-4 | 4,000 | 4.05e-1 | 500 | 5.07e-2 | 500,000 | 1.27 |
| Torus `512×256` | 1.00 | 262,144 | 0.0123 | 1.64e-4 | 4 | 1.58e-3 | 1,000 | 4.05e-1 | 64 | 2.53e-2 | 250,000 | 1.27 |
| Torus `64×32` (0.1×) | 0.10 | 4,096 | 0.0098 | 1.61e-1 | 250 | 1.58e-2 | 8,000 | 5.07e-1 | 4,000 | 2.54e-1 | 160,000 | 0.80 |
| Icosphere L3 | 1.00 | 1,280 | 0.1383 | 4.80e-3 | 4,000 | 1.28e-2 | 32,000 | 1.02e-1 | 250,000 | 8.17e-1 | 2,000,000 | 0.90 |
| Icosphere L3 | 0.10 | 1,280 | 0.0138 | 4.80e-1 | 250 | 7.98e-3 | 4,000 | 1.28e-1 | 16,000 | 5.11e-1 | 250,000 | 1.13 |

## Findings

- **Narrowing world coordinates to `f32` dominates the error in the tested range through 10⁷.**
  `std/curvature` widens `scene.Vertex` to `f64` and subtracts nearby coordinates
  exactly (Sterbenz's lemma). `recenter-after` matches `world-f32` identically in
  every metric (`L2`, sign errors, skipped faces): once world offsets are baked
  into `f32`, the lost mantissa bits are gone permanently.
- **Pointwise curvature fails orders of magnitude before faces degenerate.**
  Quantization error $\delta x \sim \text{ulp}_{f32}(D)$ perturbs vertex angle
  defects by $O(\kappa\,\delta x)$ and divides by Voronoi dual area $O(h^2)$,
  producing four distinct onset laws across resolutions:
  1. **Doubling local $L_2$ error ($D \propto h^4$ before the origin floor):**
     drops $16\times$ per mesh doubling (`32,000 -> 2,000 -> 125 -> 10 -> 4`).
     At `256×128`, moving just **10 units** from the origin already doubles the
     error; at `512×256`, **4 units** doubles it.
  2. **Sign flips near parabolic zero crossings ($D \propto h^3$):** drops $8\times$
     per doubling (`250,000 -> 32,000 -> 4,000 -> 500 -> 64`) because the ring
     adjacent to $K = 0$ has $|K| \propto h$ while noise grows as $\text{ulp}/h^2$.
  3. **10% macroscopic curvature error ($D \propto h^2/r$):** drops $4\times$ per
     doubling at a constant ratio $\text{ulp}/(h_{\min}^2/r) \approx 0.41$ on the
     torus ($\approx 0.10\, h_{\text{avg}}^2/r$, matching the icosphere's
     $0.10\text{–}0.13\, h_{\min}^2/r$).
  4. **First degenerate face (`Report.skipped > 0`, $D \propto h_{\min}$):** drops
     $2\times$ per doubling at a universal ratio $\text{ulp} \approx 0.8\text{–}1.3\, h_{\min}$
     across every resolution, scale, and shape. Once crossed, both vertex
     collisions (`a == b`) and thin/collinear quantized triangles
     (`height <= 2^-20 * longest`) fire together (e.g. `12,722` collapsed +
     `2,526` thin at `256×128`, $D = 10^6$), collapsing `mesh.weld` groups,
     stripping `Interior` status, and destroying discrete Gauss–Bonnet
     (`10^2–10^4` rad drift).
- **Gauss–Bonnet survives quantization until the first face drops.** Even when
  world-space pointwise $K$ is off by $20{,}000\times$ with 14,100 sign flips
  (`256×128` at $D = 10^5$), `|total_defect|` stays below $10^{-14}$ rad because
  summed angle defects never divide by $h^2$—until a skipped face cracks the
  manifold.
- **Recentering in `f64` before narrowing completely preserves curvature.**
  Subtracting the `f64` AABB midpoint before narrowing keeps `1.00×` local-space
  $L_2$, 0 sign errors, 0 skipped faces, and exact Gauss–Bonnet through
  $D = 10^9$ (150× Earth's radius in meters), where `world-f32` is 100%
  degenerate. Degradation only begins once `f64` world-space itself drops toward
  24 fractional bits ($D \gtrsim 10^{11}$ for unit-scale meshes).

## Actionable thresholds for scene authors

1. **Keep curved meshes in local space (default).** Build or store curved
   `scene.Vertex` buffers centered near `(0, 0, 0)` and place them in the world
   with `scene.Transform`. Run `std/curvature` and `std/mesh` on the local mesh.
2. **If authoring or importing world-space `f64` meshes, recenter before
   narrowing.** Subtract the mesh's `f64` AABB midpoint (or centroid) in `f64`
   before converting to `scene.Vertex`, and store that midpoint on the node
   transform. Do **not** narrow to `f32` first and recenter afterward—that
   recovers zero bits. Beyond $D \sim 10^9$ times local scale, keep geometry in
   local-origin sectors in `f64` as well.
3. **If world-space `f32` positions are unavoidable**, bound world distance $D$
   using the mesh's smallest edge $h_{\min}$ and tightest curvature radius $r$
   (using worst-case $\text{ulp}_{f32}(D) \approx 1.2\times 10^{-7}\, D$):

| Requirement | Dimensionless bound | Practical world-offset limit $D_{\max}$ | Example: $r = 1\text{ m},\; h_{\min} = 0.05\text{ m}$ | Example: $r = 0.1\text{ m},\; h_{\min} = 0.01\text{ m}$ |
| --- | --- | --- | ---: | ---: |
| Keep local precision & clean signs near $K = 0$ | $\text{ulp}_{f32}(D) \le 0.01\, h_{\min}^2 / r$ | $D \lesssim 8\times 10^4\, h_{\min}^2 / r$ | $\lesssim 200\text{ m}$ | $\lesssim 80\text{ m}$ |
| Quantitative curvature ($L_2 \lesssim 10\%$ of $1/r^2$) | $\text{ulp}_{f32}(D) \le 0.1\, h_{\min}^2 / r$ | $D \lesssim 8\times 10^5\, h_{\min}^2 / r$ | $\lesssim 2\text{ km}$ | $\lesssim 800\text{ m}$ |
| No degenerate faces / intact topology & Gauss–Bonnet | $\text{ulp}_{f32}(D) \le 0.5\, h_{\min}$ | $D \lesssim 4\times 10^6\, h_{\min}$ | $\lesssim 200\text{ km}$ | $\lesssim 40\text{ km}$ |

For fine meshes already near the origin `f32` floor ($h_{\min}/r \lesssim 0.025$,
such as torus `256×128` or finer), **any** world-space `f32` bake past a few
object radii degrades pointwise curvature—recenter before narrowing unconditionally.
