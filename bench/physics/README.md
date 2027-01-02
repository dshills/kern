# Physics kernels against handwritten controls

Does `std/fracture.forces_into` or `std/dynamics.kick`/`drift` cost more
than the same loop written by hand? This covers that part of
[P4](../../specs/kern-physics/PLAN.md); [what is missing](#not-covered) is
listed below.

## Current measurements

On Apple M4 Pro the self-hosted **native force loop still costs 8–18%
more CPU time** than the checked handwritten loop for intact and sparsely
broken models. The repeated run confirms the gap. On the largest intact
grid the library retires about 12% more instructions. The Go driver stayed
within 3% on these force workloads. Allocation-free does not imply equal
execution time.

The earlier 1.7–2.3× wasm32 slowdown did not recur. Both the force path
and the control changed, including the new extreme-value fallback, so
these ratios cannot isolate a single optimization. The largest self-hosted
Wasm case has a wide spread. Treat the timing as workload-specific.

Each cell gives median library/hand CPU time and the middle 50% of paired
ratios over five processes with 20 alternating pairs each. Below 1 favors
the library. All 44 checks passed before timing. The host was busy.

| Target | Kernel | Model | Damage | Go driver | Self-hosted | Repeat self-hosted |
| --- | --- | --- | --- | ---: | ---: | ---: |
| native | forces | ring64 | intact | 0.980 (0.948–1.055) | 1.078 (1.074–1.099) | 1.079 (1.076–1.096) |
| wasm32 | forces | ring64 | intact | 1.011 (0.976–1.042) | 0.727 (0.719–0.732) | 0.728 (0.717–0.737) |
| native | forces | ring64 | sparse | 0.989 (0.984–1.000) | 1.100 (1.093–1.109) | 1.094 (1.090–1.101) |
| wasm32 | forces | ring64 | sparse | 1.024 (1.019–1.029) | 0.735 (0.728–0.744) | 0.742 (0.725–0.755) |
| native | forces | ring64 | all | 0.933 (0.924–1.006) | 0.999 (0.958–1.009) | 0.993 (0.947–1.034) |
| wasm32 | forces | ring64 | all | 1.012 (0.998–1.074) | 1.000 (0.976–1.007) | 1.004 (0.997–1.019) |
| native | points | ring64 | - | 1.002 (1.002–1.003) | 1.002 (1.002–1.003) | 1.003 (1.002–1.003) |
| wasm32 | points | ring64 | - | 1.005 (0.931–1.050) | 0.957 (0.952–1.002) | 0.956 (0.953–0.977) |
| native | forces | grid4096 | intact | 1.023 (1.005–1.038) | 1.147 (1.117–1.175) | 1.166 (1.118–1.202) |
| wasm32 | forces | grid4096 | intact | 1.027 (1.024–1.030) | 0.702 (0.695–0.712) | 0.690 (0.687–0.697) |
| native | forces | grid4096 | sparse | 0.976 (0.903–0.978) | 1.118 (1.088–1.198) | 1.141 (1.117–1.143) |
| wasm32 | forces | grid4096 | sparse | 1.019 (1.003–1.023) | 0.712 (0.693–0.728) | 0.703 (0.693–0.719) |
| native | forces | grid4096 | all | 1.001 (0.927–1.070) | 1.001 (0.986–1.101) | 1.000 (0.966–1.072) |
| wasm32 | forces | grid4096 | all | 1.005 (1.003–1.023) | 0.998 (0.995–1.007) | 0.995 (0.921–1.002) |
| native | points | grid4096 | - | 1.006 (1.005–1.009) | 1.009 (1.005–1.011) | 1.005 (1.002–1.008) |
| wasm32 | points | grid4096 | - | 1.002 (0.990–1.013) | 0.999 (0.986–1.010) | 1.001 (0.995–1.008) |
| native | forces | grid65536 | intact | 1.030 (1.006–1.045) | 1.183 (1.177–1.203) | 1.179 (1.167–1.204) |
| wasm32 | forces | grid65536 | intact | 1.027 (0.992–1.034) | 1.012 (0.692–1.041) | 1.055 (1.038–1.073) |
| native | forces | grid65536 | sparse | 0.988 (0.965–1.015) | 1.152 (1.104–1.184) | 1.129 (1.119–1.131) |
| wasm32 | forces | grid65536 | sparse | 1.018 (1.016–1.021) | 1.029 (0.997–1.045) | 1.039 (1.019–1.053) |
| native | forces | grid65536 | all | 1.000 (0.994–1.075) | 0.946 (0.803–1.001) | 0.994 (0.862–1.000) |
| wasm32 | forces | grid65536 | all | 1.006 (0.998–1.015) | 1.003 (0.982–1.021) | 1.000 (0.979–1.017) |
| native | points | grid65536 | - | 1.018 (1.013–1.031) | 1.018 (1.012–1.025) | 1.017 (1.012–1.026) |
| wasm32 | points | grid65536 | - | 1.000 (0.994–1.006) | 0.992 (0.985–0.999) | 0.995 (0.989–1.008) |

Raw samples and source hashes for the [Go driver](after-go.json),
[self-hosted compiler](after-self.json) and [repeat](again-self.json)
are from benchmark revision `71dea16d`. The Go driver reported that
revision with a dirty suffix. The measured source paths were clean at
run time. The self-hosted compiler was rebuilt from archived `b4722b85`
and read the same library through `KERN_ROOT`. Both runs used release
optimization. The earlier baseline below remains for comparison.

### Linux x86-64

Two runs on Ubuntu 24.04.4, Ryzen 7 9800X3D, Clang 18.1.3 and Node
26.15.1 used the exact source tree at `37c47239`. Both drivers passed
the same 44 cases. On live links the native force overhead reproduces
with **both** compilers here. The Go driver generates the larger gap.
Use wall time across targets because the native Linux counter adapter
has no thread CPU reading. These are median paired ratios for intact
models, followed by the repeat. Each run includes 100 pairs per case.

| Target | Model | Go driver | Self-hosted |
| --- | --- | ---: | ---: |
| native | ring64 | 1.219, 1.219 | 1.111, 1.114 |
| wasm32 | ring64 | 1.000, 1.000 | 1.063, 1.060 |
| native | grid4096 | 1.229, 1.229 | 1.123, 1.121 |
| wasm32 | grid4096 | 1.002, 1.001 | 1.068, 1.067 |
| native | grid65536 | 1.227, 1.228 | 1.125, 1.125 |
| wasm32 | grid65536 | 1.002, 1.002 | 1.120, 1.122 |

See the raw [Go run](linux-go.json), [Go repeat](repeat-go.json),
[self-hosted run](linux-self.json) and [self-hosted repeat](repeat-self.json)
for all damage patterns, point integration, quartiles and host load.

## Run it

From the repository root, with Clang and Node (tested with 22.23.4; it needs
`process.threadCpuUsage`):

```sh
go build -o /tmp/kern-physics ./cmd/kern
KERN=/tmp/kern-physics node bench/physics/bench.mjs --check   # correctness and cost
KERN=/tmp/kern-physics node bench/physics/bench.mjs --full --out results.json
# self-hosted; copy dist/bootstrap first if something may rebuild it
KERN_ROOT=$PWD KERN=$PWD/dist/bootstrap/kern-self node bench/physics/bench.mjs \
  --full --gate self.gate.json --out results-self.json
```

Without either flag it does everything, with a short timing run. `--full`
took about 20 seconds. `KERN` must be a path for the compiler's hash to be
recorded. The Go driver embeds `std`, so the run refuses a compiler older
than the library files, and any run in which the compiler, the library or
the benchmark's own source changes.

## What is matched

[forces_hand.kern](forces_hand.kern) and [points_hand.kern](points_hand.kern)
call nothing in `std`. They match the library's layout, f64 expression
order, every check and its order, error payloads and partial writes. Both
sides sit behind the same exported batch loop.

- **forces** is one checked `forces_into` call. Times are per link,
  broken or not. They include validation, zeroing and the final check.
- **points** is a kick and then a drift of each point. Times are per point.

[fixture.mjs](fixture.mjs) makes a 64-point ring and grids of 4,096 and
65,536 points, with seeded jitter. Damage is `intact`, `sparse` (about 1%
broken) or `all`.

## Correctness

A separate JavaScript oracle follows the spec. On 44 cases both sides must
match its result code and every bit of its forces and motion, on native and
wasm32. Rescaled lengths and extreme forces allow relative error of 1e-12. The cases
cover every error kind, error order, untouched output after preflight
errors, guards past the output, and agreement of both sides after late
errors. Timed batches are checked against the oracle too. This tests those
cases; it does not prove the two sides equal on every input.

Faults planted by hand in the control (a wrong sign, a refused zero limit,
a lost endpoint check) and an extra bounds check in the library all failed
the run. Those trials are not part of the runner.

## Cost

`--check` holds the four kernels to a baseline: [kern.gate.json](kern.gate.json)
for the Go driver and [self.gate.json](self.gate.json) for the self-hosted
compiler, which proves fewer bounds checks. Current counts:

| Places in the source, release | Hand | Library |
| --- | ---: | ---: |
| Allocations, unsafe operations, foreign or indirect calls | 0 | 0 |
| Forces: runtime bounds checks, Go / self-hosted | 2 / 6 | 2 / 6 |
| Forces: copy sites, Go / self-hosted | 9 / 9 | 25 / 24 |
| Points: runtime bounds checks | 0 | 0 |
| Points: copy sites | 4 | 5 |

The extreme-value fallback adds one copy site to the control and six
to the Go library count (seven for self-hosted). These include passing
the vector to the fallback and normalizing it. The checks for allocations,
indirect calls and bounds checks are unchanged. The three added cases
exercise a subnormal diagonal, an overflowing scale and an overflowing
tension whose individual components still fit.

**The cost queries do not look inside `std`**, so a root that calls
`fracture.forces_into` reports 0 bounds checks. For this step the runner
merges the source of `geometry`, `fracture` and `dynamics` into the
program's own module, and refuses any other import. Geometry was left out
until after the historical runs, so their JSON shows 17 and 15 copies for the
library's forces. An extra copy planted in `Vec3.subtract` now fails the
gate with both compilers.

What the gate shows, and what it does not:

- It judges the merged copy, not the packages as shipped. Merging can change
  inlining and what the compiler proves. The correctness builds and the
  disassembly use the real packages.
- Its label `proven` means that no reached code makes a foreign or indirect
  call or uses an unsafe operation, so every counted place is visible. It is
  not a proof of speed, correctness or equal machine code.
- Counts are places, not how often they run. Traps other than bounds checks
  and the self-hosted compiler's stack tests are not counted.
- The roots are the `*_into` functions. The exported batch wrappers around
  them use raw pointers and are outside the gate.

Recorded with the Go driver, from the real packages:

| Go driver, release, historical | Hand | Library |
| --- | ---: | ---: |
| Forces: arm64 instructions in the kernel | 293 | 291 |
| Forces: arm64 stack frame, bytes | 64 | 96 |
| Forces: wasm32 module, bytes | 1,708 | 1,722 |
| Points: arm64 instructions in the kernel | 79 | 79 |
| Points: wasm32 module, bytes | 465 | 463 |

Every wasm32 module imports only `env.kern_trap`, and memory did not grow in
any case. Frames here are static sizes of single functions, not peak stack.

## Provenance

| Recorded run | Go driver | Self-hosted |
| --- | --- | --- |
| Raw file | [results.json](results.json) | [results-self.json](results-self.json) |
| Checkout (`revision`) | `a2f239d7` | `a2f239d7` |
| Compiler's own commit | `b88350a5`, **dirty** | not recorded (`devel`) |
| Compiler SHA-256 | `3d7bb0b22c93…` | `3585c3cfa5ba…` |

- **The Go compiler was not built from the checkout's commit.** The two
  commits have the same `std`, `compiler`, `runtime` and `cmd`, but what was
  uncommitted when it was built is unknown. Only its hash identifies it.
- **`dirty: []` in those files is not a clean bill.** That check looked only
  at `std`, `compiler` and `runtime`. This directory was untracked and its
  source was not hashed, so the files cannot show which version was timed.
- **The timed `std/fracture.kern` is not the current one.** Both files hash
  the version in `a2f239d7`. `191ee4da` later changed `forces_into` to reduce
  its stack checks, and that version has not been timed. The gate's copy and
  bounds-check counts are the same for both versions.

New runs also check `cmd`, `selfhost`, `go.mod`, `go.sum` and this directory,
hash the benchmark's source, and set `compiler_is_revision`. That field is
false for a dirty compiler or another commit, and null if the compiler
names no commit. It reports what the binary says of itself.

## Time (historical)

Apple M4 Pro, macOS 27.2, 100 pairs per row: 20 in each of 5 fresh
processes, after 5 unrecorded pairs, alternating which side goes first.
The ratio is library / hand in thread CPU time, as the median and quartiles
of the pairs. Instructions are retired instructions, native only.

These are the numbers as recorded; the raw files are unchanged.

**The host was busy**, with a load average of 72 to 80. Wall times are in
the JSON. Instruction ratios are the steadiest evidence here. Repeat this
on a quiet host before quoting any time difference of a few percent.

### Go driver ([raw samples](results.json))

| Kernel | Shape | Damage | Native ratio | Instructions | wasm32 ratio |
| --- | --- | --- | ---: | ---: | ---: |
| forces | ring64 | intact | 1.050 (1.023–1.107) | 0.986 | 1.002 (0.998–1.006) |
| forces | ring64 | sparse | 1.043 (1.031–1.152) | 0.987 | 1.006 (1.005–1.008) |
| forces | ring64 | all | 0.994 (0.960–1.048) | 1.002 | 1.000 (0.976–1.004) |
| points | ring64 | - | 1.003 (1.003–1.003) | 1.001 | 1.012 (0.996–1.124) |
| forces | grid4096 | intact | 0.951 (0.943–0.961) | 0.982 | 1.023 (1.018–1.028) |
| forces | grid4096 | sparse | 0.972 (0.968–0.994) | 0.982 | 1.017 (0.992–1.033) |
| forces | grid4096 | all | 1.030 (0.968–1.154) | 1.000 | 1.000 (0.997–1.003) |
| points | grid4096 | - | 1.005 (1.003–1.007) | 1.000 | 0.998 (0.977–1.017) |
| forces | grid65536 | intact | 0.940 (0.893–0.947) | 0.982 | 1.015 (0.992–1.035) |
| forces | grid65536 | sparse | 0.956 (0.949–0.960) | 0.982 | 1.020 (0.987–1.062) |
| forces | grid65536 | all | 1.010 (0.997–1.026) | 1.000 | 1.000 (0.989–1.028) |
| points | grid65536 | - | 1.018 (1.004–1.032) | 1.000 | 1.005 (0.982–1.018) |

No instruction ratio is above 1.002. Ring timings on native are
inconclusive: `sparse` had medians of 0.978, 1.061 and 1.043 in three runs
of an unchanged kernel. wasm32 shows a small cost, up to 2.3%, on the
4,096-point grid. It is under P4's 5% line and unexplained.

### Self-hosted compiler ([raw samples](results-self.json))

| Kernel | Shape | Damage | Native ratio | Instructions | wasm32 ratio |
| --- | --- | --- | ---: | ---: | ---: |
| forces | ring64 | intact | 1.140 (1.079–1.193) | 1.074 | 2.066 (2.025–2.099) |
| forces | ring64 | sparse | 1.178 (1.155–1.200) | 1.071 | 2.009 (1.987–2.035) |
| forces | ring64 | all | 1.014 (0.991–1.028) | 0.911 | 2.278 (2.244–2.326) |
| points | ring64 | - | 1.002 (1.002–1.003) | 1.000 | 1.004 (0.952–1.042) |
| forces | grid4096 | intact | 1.098 (1.044–1.126) | 1.133 | 1.711 (1.689–1.737) |
| forces | grid4096 | sparse | 1.107 (1.099–1.111) | 1.132 | 1.693 (1.687–1.711) |
| forces | grid4096 | all | 0.953 (0.944–1.000) | 0.952 | 1.906 (1.903–1.914) |
| points | grid4096 | - | 1.008 (1.005–1.010) | 1.000 | 1.025 (0.996–1.051) |
| forces | grid65536 | intact | 1.102 (1.092–1.146) | 1.133 | 1.683 (1.660–1.711) |
| forces | grid65536 | sparse | 1.107 (1.096–1.135) | 1.132 | 1.701 (1.688–1.736) |
| forces | grid65536 | all | 0.976 (0.946–1.151) | 0.953 | 1.909 (1.876–1.962) |
| points | grid65536 | - | 1.018 (1.005–1.023) | 1.000 | 1.016 (1.009–1.048) |

**The cause has not been established.** One suspect on wasm32 is stack
checks: this compiler starts every function with a test for stack
exhaustion, and the tests stay when helpers are inlined into the loop. A
one-off experiment removed those branches from the emitted LLVM IR and
rebuilt all versions with the same Clang. It noted these times on the
4,096-point grid (ns per link, median of 40):

| Historical, unsupported | Library | Library, no stack tests | Hand | Hand, no stack tests |
| --- | ---: | ---: | ---: | ---: |
| `intact` | 8.44 | 5.38 | 4.99 | 5.00 |
| `all` | 4.47 | 2.50 | 2.26 | 2.27 |

The edited IR, script and raw samples were not kept, so these numbers
cannot be checked here. Treat them as a lead. A reproducible ablation should
come before any compiler change that relies on them. The native gap was not
traced either.

## Not covered

- `damage_into`, components, the ordinary and instrumented steps, events.
- A reproducible stack-check ablation.
- A controlled idle host, wasm64, browsers, and measured (not static) stack use.
