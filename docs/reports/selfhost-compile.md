# Self-hosted compile speed after RC1

Our first target is a median clean release build under **500 ms** on
the M4 Pro for the 20,304-line compile stress program. Compare the two
Kern compilers on identical source. Measure the Go language separately
using the equivalent generated Go program. Keep fresh checks, debug
builds and persistent edits separate from release builds.

## Paired results

31 December 2026. Each row compares the released self-hosted RC1 kit
(`081a466`) with the stage 3 self-hosted compiler at `120c007`. Both
drivers used the same standard library, runtime sources and native
toolchain on each machine. Times are medians in milliseconds.

| Host | Task | RC1 | After | Change in time |
| --- | --- | ---: | ---: | ---: |
| [M4 Pro](dev/m4pro-selfhost-compile.csv) | Check | 36.36 | 36.20 | −0.4% |
| macOS arm64, Clang 23.1.8 | Debug build | 1,548.16 | 468.72 | −69.7% |
| | Release build | 17,258.85 | 4,613.80 | −73.3% |
| | Execute 512 iterations | 36.48 | 36.61 | +0.4% |
| [Ryzen 7 9800X3D](dev/linux-selfhost-compile.csv) | Check | 32.93 | 32.59 | −1.0% |
| Linux x86-64, Clang 18.1.3 | Debug build | 1,372.24 | 586.58 | −57.3% |
| | Release build | 7,658.20 | 6,390.20 | −16.6% |
| | Execute 512 iterations | 33.41 | 33.52 | +0.3% |

The raw CSVs use `reference_ns` for RC1 and `selfhost_ns` for the new
compiler. Each build mode improved in all six measured pairs per host.
The new executable took longer in 17 of 24 runtime pairs on each host.
The small median slowdown deserves another look as we tune inlining.
Both hosts produced identical stage 2 and stage 3 compilers locally
and passed all 133 compiler tests with zero live allocations.

These are local measurements on one generated workload. The CPU, OS
and Clang version all differ across hosts. The [Go-built Kern driver](selfhost-benchmarks.md#build-the-same-20304-lines)
previously took about 410 ms on the M4 Pro. There is still a substantial
gap on clean release builds.

## What changed

1. **Bound repeated LLVM inlining in loop setup.** A Clang 23 time trace
   on the M4 Pro showed LLVM spending most of its optimization time in
   the SLP vectorizer, which tries to combine scalar instructions. In
   one diagnostic pair, disabling SLP reduced object compilation from
   15.64 s to 2.82 s and produced an identical object. Other programs
   can benefit from SLP, so it stays enabled.

   The [emitter](../../selfhost/ir/inline.kern) limits inlining only in
   the entry block of large functions with a back edge, at least 1,024
   instructions and at least 32 labels. When all calls there target
   the same integer-returning function and there are at least eight,
   LLVM may inline the first four. The remaining setup calls carry
   `noinline`. Calls inside subsequent blocks keep their original policy.
   Debug, profiling, freestanding and Wasm emission are unchanged.

2. **Prove fixed accesses before propagating bounds.** Sampling the
   59,764-line program identified repeated intersections of bounds at
   control-flow joins. When every access passes the existing literal
   and layout proof, the [solver](../../selfhost/ir/bounds.kern) can
   return those results directly. A single unresolved access sends the
   entire function through dataflow analysis. Detailed proof reports
   still use the full solver. On the M4 Pro, one release LLVM emission
   for this larger program went from 3.34 s to 0.21 s. The before and
   after LLVM matched byte for byte in both debug and release.

## Where the time went

We separately compiled each emitted release module once with
`clang -O2 -fno-omit-frame-pointer -c -ftime-report`. The wall times
below are individual LLVM passes. Object sizes exclude the C runtime.

| Host | SLP vectorization | Instruction combining | Object bytes |
| --- | ---: | ---: | ---: |
| M4 Pro | 12.600 → 1.320 s | 0.657 → 0.587 s | 634,064 → 667,888 |
| Ryzen 7 | 0.934 → 0.590 s | 1.305 → 1.239 s | 995,296 → 979,416 |

The Mac saved over 11 seconds in one pass, at the cost of a 5.3% larger
object. Linux spent less than a second in that pass to begin with.
Instruction combining remains a bigger cost there.

## Next experiments

1. **Group related functions for parallel code generation.** The current
   [cache partitioner](../../selfhost/ir/units.kern) distributes functions
   by ID. In an exploratory test the split executable took longer to
   run on both hosts. Keep that path opt-in. Try keeping private helpers
   with their callers, balance units by instruction count, and compare
   runtime, build time, peak memory and output size at several worker
   counts. Preserve stable symbol and source-location numbering.
2. **Overlap the C runtime build with program compilation.** The ordinary
   hosted driver passes both inputs to Clang. Compiling the runtime alone
   took about 290 ms at `-O2` in one Mac run. Measure concurrent builds
   with cold and warm runtime objects separately. Reuse the validation
   checks from the [explicit cache](../../selfhost/resolve/object_cache.kern).
3. **Measure the remaining cost on real projects.** Repeat on the compiler
   itself, a small CLI and a vector-heavy application. Include a one-body
   edit with `kern dev` open. Check generated code, trap locations, bounds
   reports and execution speed before accepting a faster build.

## Reproduce

Use two native compilers on the same host. Set `RC1` to the absolute
path of the extracted [RC1 kit](https://github.com/dshills/kern/releases/tag/v0.4.0-rc.1)
executable. Run from the repository root. Go generates the workload
outside the timer. The two timed compilers are self-hosted.

```sh
work=$(mktemp -d)
KERN_FRONT="$RC1" scripts/selfhost-rebuild.sh --trim-paths
go run ./bench/compile_stress -langs kern -runs 1 -keep "$work/generated"
KERN_ROOT="$PWD" python3 bench/dev/compile_drivers.py \
  "$work/generated/kern/stress.kern" --reference "$RC1" \
  --selfhost "$PWD/dist/bootstrap/kern-self" --runtime > "$work/pairs.csv"
```

The [paired driver](../../bench/dev/compile_drivers.py) discards one
warmup pair per task and alternates launch order. Each timed build uses
a new output path without an application object cache. The driver runs
every executable outside the build timer and requires
`checksum=12749891652333117353`. The optional runtime control separately
builds a version that feeds the result of each iteration into the next
for 512 iterations. Timing includes process startup and output capture.
Every run must print `checksum=7807622276071176027`.
