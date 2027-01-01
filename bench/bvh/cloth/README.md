# BVH updates on a connected folding sheet

**Refit this sheet, even for deep folds.** The roughly 4,000-ray crossover
for [scattered tiles](../refit/README.md) did not carry over. At 4,096
picks per update, refitting won all 144 paired frames. Even at 65,536
picks, rebuilding won only 15 of 144. There was no consistent saving
per pick to amortize the extra build time.

The distinction worth testing in an application is how far triangles
grouped together at rest spread apart. Here, even at 165°, neighboring
triangles stay close and the creases align with subdivisions of the
flat grid. Several layers overlap in projection, but a fresh tree also
has to deal with that overlap. This experiment cannot isolate connectivity
from motion, alignment or ray distribution. Twisted skins, diagonal
creases and oblique rays could behave differently.

## Measurements

Apple M4 Pro, macOS arm64, Go 1.27.5, release Kern from c418bedb.
Medians over three independent 12-frame cycles at 16,384 rays per frame.
Query times include misses. All 12,533,760 measured ray comparisons
across the four batch sizes matched exactly.

| Triangles | Peak | Refit ms | Rebuild ms | Pick after refit ns | Pick after rebuild ns |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 8,192 | 30° | 0.083 | 1.976 | 185.0 | 194.9 |
| 8,192 | 165° | 0.082 | 2.112 | 187.8 | 191.6 |
| 32,768 | 30° | 0.366 | 9.162 | 240.6 | 262.6 |
| 32,768 | 165° | 0.349 | 9.273 | 229.3 | 255.0 |

Frames where rebuilding took less total time (update plus immediately
following query batch), out of 36 per cell. Each batch size was timed
separately.

| Triangles | Peak | 1,024 rays | 4,096 rays | 16,384 rays | 65,536 rays |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 8,192 | 30° | 0 | 0 | 1 | 6 |
| 8,192 | 165° | 0 | 0 | 0 | 7 |
| 32,768 | 30° | 0 | 0 | 0 | 1 |
| 32,768 | 165° | 0 | 0 | 0 | 1 |

## Reproduce

From the checkout root with Python 3, Go and native Kern prerequisites
on a 64-bit POSIX host with a thread CPU clock:

```sh
python3 -B bench/bvh/cloth/test_cloth.py
python3 -B bench/bvh/cloth/cloth.py --smoke
for n in 1024 4096 16384 65536; do
  python3 -B bench/bvh/cloth/cloth.py --rays "$n" --repeat 3 --json "/tmp/cloth-$n.json"
done
```

The runner builds the checkout's Go driver with its embedded standard
library and compiles the native benchmark in release mode. Each repeat
starts a new process. JSON includes the BVH source digest, per-frame
sums of hit triangle IDs for one cycle and all pairs in cycle order.
Pair fields are hit count, refit ns, rebuild ns, refitted batch ns and
rebuilt batch ns. The runner uses the tiled benchmark's paired summary
and reports an estimated crossover only for a positive build premium
and positive median query saving with faster rebuilt queries in at least
75% of pairs. Tests check six-frame fingerprints on 2,048 triangles,
output validation and paired totals without speed assertions.

## What moves and what is timed

A single fixed index buffer joins a square grid of unit quads, two
triangles per quad. Eight equal strips share vertices along seven
hinges. Alternate strips stay horizontal while the others tilt together
from flat to the peak angle and back along a cosine curve. Each strip
retains its edge lengths. Beyond 90° the tilted strips double back
over earlier strips while continuing to rise.

Seed 42 gives the same scattered downward rays in normalized coordinates
each frame. The sampling rectangle tracks the projected sheet with 10%
padding on each side. This keeps 11,333 of 16,384 rays hitting even
when the folded sheet occupies a narrow band. A fixed viewport would
make the deepest folds mostly misses.

Both trees start flat. One keeps the original partition throughout,
the other replaces its owning tree each frame. Two checked warm-ups
at peak and rest precede each cycle. The first measured frame refits
first, then order alternates. Thread CPU timing separates each update
from its nearest-hit loop with preallocated result storage. Pose and
ray generation, comparisons and output are excluded. Unequal root
bounds or any unequal optional hit abort the process. This compares
the complete answers directly, including triangle, distance, barycentric
weights and facing. A shared intersection bug could pass both paths.
