# Native closest-point queries

How much does a BVH save over projecting a point onto every mesh triangle?
Run from the repository root with Git, tar, Go, Clang and Python 3 on a
64-bit host with CLOCK_THREAD_CPUTIME_ID.

```sh
python3 bench/bvh/closest/run.py --smoke
python3 bench/bvh/closest/run.py -o /tmp/closest.json
python3 bench/bvh/closest/run.py --show bench/bvh/closest/m4-pro.json
python3 -B -m unittest discover bench/bvh/closest
```

The runner exports the compiler, runtime and standard library from the current
Git `HEAD` into a temporary directory and compiles [closest.kern](closest.kern)
from the working tree there with `--opt=release`. The report records the commit
and benchmark source digest. The original M4 Pro run used the implementation
from `c2d4713a`, integrated on main in `2e6c05a2`.

## Workload and checks

The unit square is sampled on a regular grid with height
`z = (x(1-x) + y(1-y))/2`. Each cell has two triangles sharing the same
diagonal orientation. The three grids have 16, 64 and 256 cells per side.
Each point set uses 512, 256 and 64 queries respectively to bound scan time.
Seed 42 gives the same sequence of x,y coordinates in both sets. Near points
are 0.001 above the analytic dome and far points are 2 units above it.
These are vertical offsets. The closest point can lie elsewhere on the
piecewise planar mesh.

The scan constructs its own triangles from the original buffers and calls
`Triangle.closest` once per triangle in descending index order. Equal squared
distances replace the incumbent so the lowest original index wins. Before
timing queries the program checks the entire `SurfacePoint` for exact equality
on every query, including squared distance, position, index and barycentric
weights. A separate six-way tie at the center vertex must yield zero distance
and the analytically known lowest index. The shared projection kernel means
this comparison tests traversal and selection, with limited coverage of
projection math itself.

## Apple M4 Pro measurements

[Raw samples](m4-pro.json) record thread CPU nanoseconds. Each size runs in
one process with six independent builds including allocation, excluding mesh
generation, scan preparation and destruction. The final tree serves both sets.
Each set gets six paired passes with alternating order and opposite starting
orders for near and far. Both timed loops accumulate squared distances and
triangle indices, checked against the untimed pass after stopping the clock.
Caches are left warm. Each JSON pair holds the first method followed by scan
and tree batch durations in that fixed order.

Build is the median per build, repeated for both rows. Query columns are
median batch time divided by point count. Speedup is the median of the six
within-pair ratios.

| Triangles | Build ms | Points | Scan µs | BVH µs | Scan/BVH |
| ---: | ---: | :--- | ---: | ---: | ---: |
| 512 | 0.092 | near | 17.602 | 0.252 | 69.9× |
| 512 | 0.092 | far | 19.438 | 1.508 | 12.8× |
| 8,192 | 2.213 | near | 275.432 | 0.491 | 610.1× |
| 8,192 | 2.213 | far | 279.593 | 6.251 | 44.8× |
| 131,072 | 43.501 | near | 4090.946 | 1.155 | 4782.3× |
| 131,072 | 43.501 | far | 4122.090 | 25.882 | 159.8× |

At the largest size the far queries took about 22 times as long in the tree
as the near ones. A distant point can leave many boxes within the current
best distance, even on this smooth surface. The scan cost barely changed.
At these medians, roughly 11 queries repay the 43.5 ms build for either set,
assuming scan triangles are already available. Other mesh shapes and query
distributions can change that crossover.
