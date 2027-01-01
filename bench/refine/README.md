# Uniform indexed subdivision (`std/refine`)

This benchmark measures [`std/refine`](../../std/refine.kern) (`measure`,
`subdivide`, and `subdivide_uvs`) across representative open and closed indexed
triangle meshes, with and without texture coordinates where supported. Before
any timing runs, it independently checks shared edge midpoint reuse, topology,
tight slice capacities, geometry, winding, surface area, closed volume, seam
coincidence and texture coordinates.

All of it is native Kern: mesh builders, independent verifier, timing harness,
tables and tests. From the checkout root:

```sh
go build -o /tmp/kern ./cmd/kern
/tmp/kern build --opt=release -o /tmp/refine_bench bench/refine/subdivide.kern
/tmp/refine_bench smoke         # 320-triangle meshes, checks and storage only
/tmp/refine_bench               # 1,280 / 5,120 / 20,480 tris, 21 timed rounds
/tmp/refine_bench 5             # full sizes, 5 timed rounds (0 gives no times)
(cd bench/refine && /tmp/kern test --human)
```

Everything except the timing numbers is deterministic and identical across
runs. `std/refine` must be in the compiler's library.

## Meshes compared

Four deterministic mesh families are built at equal input triangle counts
(1,280, 5,120 and 20,480 input triangles -> 5,120, 20,480 and 81,920 output
triangles; 320 input triangles in `smoke`; 80 in unit tests):

| Mesh | Kind | Source | UVs | Edge structure |
| --- | --- | --- | --- | --- |
| `icosphere` | closed | [`std/icosphere`](../../std/icosphere.kern) (levels 3–5) | no | Seamless closed 2-manifold; every edge shared by 2 triangles ($E = 1.5T$). |
| `revolve solid` | closed | [`std/revolve`](../../std/revolve.kern) (10-corner closed spool, `ring: true`) | yes | Watertight solid with band creases and a UV wrap seam ($E \approx 2.0T$). |
| `wave patch` | open | Smooth curved heightfield grid ($20\times 32$ to $80\times 128$ quads) | yes | Open manifold disk with smooth interior sharing and an open perimeter ($E \approx 1.51T\text{–}1.54T$). |
| `revolve bowl` | open | [`std/revolve`](../../std/revolve.kern) (9-corner open vessel, `ring: false`) | yes | Open shell with open top/bottom rims, band creases and a UV wrap seam ($E \approx 2.0T$). |

`std/icosphere` has no seam and produces no texture coordinates, so it runs
`measure` and `subdivide` only. The other three support UVs and are timed both
without UVs (`subdivide`) and with UVs (`subdivide` + `subdivide_uvs`, plus
standalone `subdivide_uvs`).

## Results

Measured on an Apple M4 Pro (14 cores) with Homebrew Clang 23.1.8 and the
Go-built release compiler at `7b4f7a54` (`std/refine` from `1e2c8e2a`). The
machine had background load (one-minute load average 28.5 before and after).
[`m4-pro.txt`](m4-pro.txt) holds the full run output.

### Topology and shared edge reuse

| Mesh | Kind | UVs | In tris | Out tris | In verts | Out verts | Distinct edges | Shared (2-tri) | Open/seam (1-tri) | Edges / in tri |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| icosphere | closed | no | 1,280 | 5,120 | 642 | 2,562 | 1,920 | 1,920 | 0 | 1.500 |
| icosphere | closed | no | 5,120 | 20,480 | 2,562 | 10,242 | 7,680 | 7,680 | 0 | 1.500 |
| icosphere | closed | no | 20,480 | 81,920 | 10,242 | 40,962 | 30,720 | 30,720 | 0 | 1.500 |
| revolve solid | closed | yes | 1,280 | 5,120 | 1,300 | 3,870 | 2,570 | 1,270 | 1,300 | 2.008 |
| revolve solid | closed | yes | 5,120 | 20,480 | 5,140 | 15,390 | 10,250 | 5,110 | 5,140 | 2.002 |
| revolve solid | closed | yes | 20,480 | 81,920 | 20,500 | 61,470 | 40,970 | 20,470 | 20,500 | 2.000 |
| wave patch | open | yes | 1,280 | 5,120 | 693 | 2,665 | 1,972 | 1,868 | 104 | 1.541 |
| wave patch | open | yes | 5,120 | 20,480 | 2,665 | 10,449 | 7,784 | 7,576 | 208 | 1.520 |
| wave patch | open | yes | 20,480 | 81,920 | 10,449 | 41,377 | 30,928 | 30,512 | 416 | 1.510 |
| revolve bowl | open | yes | 1,280 | 5,120 | 1,296 | 3,864 | 2,568 | 1,272 | 1,296 | 2.006 |
| revolve bowl | open | yes | 5,120 | 20,480 | 5,136 | 15,384 | 10,248 | 5,112 | 5,136 | 2.002 |
| revolve bowl | open | yes | 20,480 | 81,920 | 20,496 | 61,464 | 40,968 | 20,472 | 20,496 | 2.000 |

### Scratch and output memory

Storage is caller-owned slices with zero library allocations: `scene.Vertex` is
24 bytes, `scene.Vec2` (UV) is 8 bytes, `u32` (index) is 4 bytes, and
`refine.Side` (scratch `work`) is 12 bytes. Every exact size below is proven
tight before timing by checking that shortening any slice by one element fails
with `mesh.Error.Capacity`.

| Mesh | In tris | Input | Scratch (`work`) | Exact output (no UV) | Exact output (+ UV) | Upper bound (no `measure`) | `measure` saves |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| icosphere | 1,280 | 30.0 KiB | 45.0 KiB | 120.0 KiB | – | 165.0 KiB | 45.0 KiB |
| icosphere | 5,120 | 120.0 KiB | 180.0 KiB | 480.0 KiB | – | 660.0 KiB | 180.0 KiB |
| icosphere | 20,480 | 480.0 KiB | 720.0 KiB | 1.88 MiB | – | 2.58 MiB | 720.0 KiB |
| revolve solid | 1,280 | 55.6 KiB | 45.0 KiB | 150.7 KiB | 180.9 KiB | 220.6 KiB | 39.7 KiB |
| revolve solid | 5,120 | 220.6 KiB | 180.0 KiB | 600.7 KiB | 720.9 KiB | 880.6 KiB | 159.7 KiB |
| revolve solid | 20,480 | 880.6 KiB | 720.0 KiB | 2.34 MiB | 2.81 MiB | 3.44 MiB | 639.7 KiB |
| wave patch | 1,280 | 36.7 KiB | 45.0 KiB | 122.5 KiB | 143.3 KiB | 201.7 KiB | 58.4 KiB |
| wave patch | 5,120 | 143.3 KiB | 180.0 KiB | 484.9 KiB | 566.5 KiB | 803.3 KiB | 236.8 KiB |
| wave patch | 20,480 | 566.5 KiB | 720.0 KiB | 1.88 MiB | 2.20 MiB | 3.13 MiB | 953.5 KiB |
| revolve bowl | 1,280 | 55.5 KiB | 45.0 KiB | 150.6 KiB | 180.8 KiB | 220.5 KiB | 39.8 KiB |
| revolve bowl | 5,120 | 220.5 KiB | 180.0 KiB | 600.6 KiB | 720.8 KiB | 880.5 KiB | 159.8 KiB |
| revolve bowl | 20,480 | 880.5 KiB | 720.0 KiB | 2.34 MiB | 2.81 MiB | 3.44 MiB | 639.8 KiB |

- **Scratch depends only on triangle count**: `work` is always $36T$ bytes
  (`45 KiB` / `180 KiB` / `720 KiB`), regardless of whether the mesh is open or
  closed, and `subdivide_uvs` reuses `work[0:midpoints]` with zero extra
  scratch.
- **Seams and creases cost +25% output memory**: `revolve solid` and
  `revolve bowl` emit per-band crease vertices and a wrap seam ($E \approx 2.0T$
  vs $1.50T\text{–}1.51T$ for `icosphere` and `wave patch`), adding 33% more
  midpoints and ~25% more exact geometry output (`2.34 MiB` vs `1.88 MiB` at
  20,480 input triangles).
- **UVs add 8 bytes per output vertex**: `+16.7%` to `+20.0%` on exact output
  (`+323 KiB` on `wave patch`, `+480 KiB` on `revolve` at 20,480 triangles).

### Time (median and fastest per call)

| Mesh | In tris | `measure` (med) | `subdivide` (med) | `subdivide` (min) | `subdivide + uvs` (med) | `subdivide_uvs` (med) | `uvs` / midpoint | `subdivide` / in tri | `measure` / `subdivide` |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| icosphere | 1,280 | 46.9 µs | 63.8 µs | 61.0 µs | – | – | – | 49.8 ns | 0.74x |
| icosphere | 5,120 | 254.7 µs | 392.7 µs | 360.1 µs | – | – | – | 76.7 ns | 0.65x |
| icosphere | 20,480 | 1.73 ms | 2.01 ms | 1.90 ms | – | – | – | 98.0 ns | 0.86x |
| revolve solid | 1,280 | 30.0 µs | 52.7 µs | 50.0 µs | 55.7 µs | 2.6 µs | 1.01 ns | 41.2 ns | 0.57x |
| revolve solid | 5,120 | 135.4 µs | 225.6 µs | 220.2 µs | 236.6 µs | 10.6 µs | 1.03 ns | 44.1 ns | 0.60x |
| revolve solid | 20,480 | 600.9 µs | 966.8 µs | 929.4 µs | 1.01 ms | 42.9 µs | 1.05 ns | 47.2 ns | 0.62x |
| wave patch | 1,280 | 41.1 µs | 60.4 µs | 58.4 µs | 63.0 µs | 1.8 µs | 0.94 ns | 47.2 ns | 0.68x |
| wave patch | 5,120 | 200.7 µs | 261.2 µs | 245.5 µs | 265.1 µs | 7.5 µs | 0.96 ns | 51.0 ns | 0.77x |
| wave patch | 20,480 | 1.21 ms | 1.40 ms | 1.31 ms | 1.48 ms | 29.5 µs | 0.96 ns | 68.3 ns | 0.87x |
| revolve bowl | 1,280 | 29.8 µs | 53.5 µs | 50.9 µs | 55.8 µs | 2.6 µs | 1.00 ns | 41.8 ns | 0.56x |
| revolve bowl | 5,120 | 135.7 µs | 222.4 µs | 214.3 µs | 233.0 µs | 10.5 µs | 1.02 ns | 43.4 ns | 0.61x |
| revolve bowl | 20,480 | 597.9 µs | 966.4 µs | 916.6 µs | 1.01 ms | 41.1 µs | 1.00 ns | 47.2 ns | 0.62x |

### Findings

- **UV subdivision is cheap (~1.0 ns per midpoint, 2–4% of `subdivide`).**
  Because `subdivide` compacts the deduplicated edges into `work[0:midpoints]`,
  `subdivide_uvs` is a linear pass with no sort and no extra scratch.
- **Vertex-index locality matters more than open vs. closed.** At 20,480
  triangles, closed `revolve solid` (`966.8 µs`) and open `revolve bowl`
  (`966.4 µs`) run at the same speed, and both are **2.08× faster** than
  closed `icosphere` (`2.01 ms`) despite creating 33% more midpoints.
  Both operations sort all $3T$ sides. The revolved meshes visit vertices
  band by band, while the sphere mixes coarse vertices with midpoints from
  later levels. The timings suggest index order matters, though the benchmark
  does not isolate it from differences in topology.
- **Skip `refine.measure` when the upper bound (`V + 3T` vertices) is
  acceptable.** `measure` runs the same edge sort as `subdivide`, costing
  **0.56× to 0.87×** of a full `subdivide` call in exchange for saving 18–30%
  of the upper-bound output allocation (`640–954 KiB` at 20,480 triangles). When topology
  is known ahead of time or temporary over-allocation is acceptable, skipping
  `measure` would save about 36–47% of combined measurement and subdivision time, excluding allocation.

## Independent checks

Before timing begins, every mesh (including `smoke`) is verified independently
without sharing code with `std/refine`:

1. **Input topology & edge incidence.** An independent open-addressing hash
   table over canonical undirected edges `(min(a,b), max(a,b))` counts distinct
   edges, shared 2-triangle edges, and 1-triangle open/seam edges, checking
   them against closed-form formulas and verifying zero non-manifold edges.
2. **Exact counts and tight capacity bounds.** `refine.measure` and
   `refine.subdivide` must match the independent edge and triangle counts
   ($4T$ triangles, $V + E$ vertices). Shortening `work`, `results`, `refined`,
   or `result_uvs` by one element must fail with `mesh.Error.Capacity`.
3. **Shared edge midpoint reuse directly from `refined[]`.** Scanning every
   output child triangle $4t..4t+3$, the verifier checks that corner indices
   stay in place, that every midpoint vertex lies at the exact `f64`-averaged
   position of its endpoints, and that whenever two adjacent triangles traverse
   the same undirected edge (in either direction) they reference the **same**
   midpoint vertex index. Every midpoint in `[V, V + E)` must be referenced
   with no orphans.
4. **Output edge topology.** A second independent hash table over `refined[]`
   verifies the exact subdivision invariants:
   $E' = 2E + 3T$, $E'_{\text{shared}} = 2E_{\text{shared}} + 3T$, and
   $E'_{\text{boundary}} = 2E_{\text{boundary}}$.
5. **Geometry, normals, winding, area, volume, seams and UVs.** Every original
   vertex and UV is checked bit-for-bit; every midpoint normal is checked to be
   unit length matching the normalized sum of its endpoints; every child
   triangle is checked for preserved winding and $1/4$ area; `std/mass` checks
   global surface area preservation (all meshes) and signed volume preservation
   (closed meshes) within $10^{-5}$; `revolve` meshes verify that every wrap
   seam and band crease produces distinct midpoint indices at identical 3D
   positions; and UV meshes verify `f64`-averaged midpoint UVs and $1/4$
   signed 2D UV triangle areas.
6. **Timed run integrity.** Before every timed sample (outside the clock),
   sentinel entries in the output buffers are overwritten; after the timer
   stops, the returned counts and an FNV-1a digest over all output indices,
   positions, normals (and UVs) must match the verified output.

[`subdivide_test.kern`](subdivide_test.kern) runs under `kern test --human`
(comparing interpreter and native execution) and includes fault-injection tests
proving the independent verifier rejects duplicated midpoints on shared edges,
flipped winding, perturbed positions/normals/UVs, and wrong triangle counts,
plus opposite-normal fallback behavior and storage accounting.

## Method and limits

- **Timing.** Single-threaded monotonic clock (`now_ns()`), 21 rounds after one
  warmup pass, rotating both mesh order and operation order (`measure`,
  `subdivide`, `subdivide + uvs`, `subdivide_uvs`) each round. Batches repeat
  32× at 1,280 triangles, 8× at 5,120, and 2× at 20,480 (8× more for standalone
  `subdivide_uvs`) so each sample spans multiple milliseconds.
- **Warm caches.** Inputs and buffers are reused across repetitions and rounds,
  and allocation cost is excluded. Cold-cache first calls will be slower.
- **Host load.** Background load on the M4 Pro affects absolute wall times;
  prefer within-run ratios and fastest (`min`) times when comparing closely.
- **Scope.** Only single-level uniform subdivision on one arm64 macOS host with
  the Go-built reference compiler was timed; multi-level ping-pong chains,
  degenerate/thin triangles, x86-64 and WebAssembly timings are not included
  here.
