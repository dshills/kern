<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/kern-logo-dark.svg">
    <img src="docs/brand/kern-logo.svg" width="300" alt="Kern">
  </picture>
</h1>

<p align="center">
  <strong>From algorithms to worlds.</strong><br>
  A human-readable systems language designed for fast iteration with AI coding agents.<br>
  Build geometry, simulations and native tools with explicit ownership and no garbage collector.
</p>

<p align="center">
  <a href="#try-kern">Quick start</a> ·
  <a href="#geometry-and-simulation">Geometry</a> ·
  <a href="#built-with-kern">Applications</a> ·
  <a href="docs/ai-coding.md">Coding with AI</a> ·
  <a href="#kern-builds-kern">Self-hosting</a> ·
  <a href="#measurements">Benchmarks</a> ·
  <a href="docs/INDEX.md">Documentation</a>
</p>

<p align="center">
  <a href="https://kernlang.org/freefall.html">
    <picture>
      <source media="(prefers-reduced-motion: reduce)" srcset="docs/images/freefall.jpg">
      <img src="docs/images/freefall.webp" width="100%" alt="Freefall. Dive past 801 Grand, race through downtown Des Moines and skim the river before the Iowa State Capitol comes into view.">
    </picture>
  </a>
  <br>
  <strong>Freefall · Des Moines, Iowa</strong> · Kern on WebAssembly · Three.js<br>
  <a href="https://kernlang.org/freefall.html">Fly the full 60 seconds with music</a> ·
  <a href="examples/web-graphics/des-moines/README.md">How the city was built</a> ·
  <a href="examples/web-graphics/des-moines/main.kern">Read the Kern source</a>
</p>

**[18.72 ms to check an edit](#kern-builds-kern)** in the self-hosted compiler on an M4 Pro ·
**[241.1 ms to build 20,304 lines](#compile-times)** in debug with the reference compiler on an M1 Pro ·
[Runtime comparisons](#runtime-benchmarks)

## Why Kern?

A small change to a mesh generator can put an allocation inside a loop
that runs for every vertex. The picture still looks right. The tests
still pass. Kern lets you ask the compiler where memory is allocated,
save the answer as a budget and check it after every edit.

Read the ownership rules in the code. Give your editor or coding agent
the same evidence in JSON. The [compiler itself](#kern-builds-kern) is
written in Kern and can rebuild itself without Go.

## Try Kern

**With an agent** · [Read the Kern skill](skills/kern/SKILL.md) or paste this request.

> Use the self-hosted Kern compiler from https://github.com/dshills/kern.
> Read skills/kern/SKILL.md. Create a fresh starter project, test and run
> it, then show me the compiler evidence for its allocation budget.

**In a terminal** · With a [native kit](docs/getting-started.md#install-a-release)
on macOS arm64 or Linux x86-64, put its `bin` directory on your PATH.
Try [the starter without Go or Clang](docs/getting-started.md#start-from-a-working-example).

**From source** · For a fresh [checkout](https://github.com/dshills/kern)
on macOS or Linux, install Go 1.25+, Clang, system headers,
a linker and `shasum`. From the repository root, run

```sh
scripts/bootstrap.sh && scripts/selfhost-rebuild.sh
export PATH="$PWD/dist/bootstrap:$PATH"
kern --version
```

Look for `self-hosted`. Go builds the initial compiler. You can also
[start from a trusted native seed](docs/self-hosting.md#choose-a-starting-compiler)
without Go, or [build the Go reference CLI](docs/getting-started.md#go-reference-compiler)
for a quick start without Clang.

With either compiler on your PATH, try these from the checkout root.
The self-hosted driver uses Clang for these runs.

```sh
kern run examples/hello/hello.kern
(cd examples/gate && kern run && kern gate --human)
```

The first program prints `hello, kern`. The checksum program prints
`checksums 16 2` and `kept 2`. The gate reports **one allocation site
and one runtime bounds check** for `gate.checksum`. Where are they?

## Read the code, then ask the compiler

```kern
func checksum(xs: view[]u64, idx: view[]usize, sums: edit[Vec[u64]]) -> u64 {
    s := fold(xs, idx)
    sums.push(s)
    return s
}
```

The signature tells you which arguments the function can change. It reads
the samples and indices through `view`, then appends to the caller's vector
through `edit`. The caller keeps ownership of all three.

```sh
kern show-reach --opt=release --root=gate.checksum examples/gate/gate.kern
```

An agent can read the [JSON response](tools/agent-api/schema.md#reachentry)
directly. Here are the two sites it finds.

| Kind | Function | Expression |
| --- | --- | --- |
| `allocations` | `gate.checksum` | `sums.push(s)` |
| `bounds_checks` | `gate.fold` | `xs[idx[i]]` |

The vector may need to grow. The bounds check is one call deeper.
[The loop](examples/gate/gate.kern) proves that `i` fits inside `idx`.
It can't promise that the **value** it finds there fits inside `xs`.
Ask `kern show-bounds-checks examples/gate/gate.kern` and the compiler
explains which guard is missing.

Now suppose an agent tries to avoid repeated growth.

```diff
     s := fold(xs, idx)
+    sums.reserve(8usize)
     sums.push(s)
```

The answers are still 16 and 2. [The gate](examples/gate/README.md) exits
with status 2 and names the new site.

```text
root `gate.checksum` has 2 allocation sites, baseline 1: gate.checksum 36:5 `sums.reserve(8usize)`
```

**Would you accept the patch?** Reserving space could actually reduce
allocations at runtime. Kern counts source sites. Benchmark the change
before deciding whether to update the [baseline](examples/gate/kern.gate.json).

## Geometry and simulation

[![Exploded cutaway of a splined shaft, flange, gasket and fasteners, rendered by Kern’s experimental direct viewer](docs/images/flange.png)](https://kernlang.org/flange.html)

**[Take the assembly apart](https://kernlang.org/flange.html)** · [Read the geometry](examples/web-graphics/technical/parts.kern) · [Follow a click](examples/web-graphics/README.md#trace-a-click-from-the-browser-to-kern)

**[Open the geometry lab](https://kernlang.org/#surface)** and sweep an
ellipse around a circle. Add three twists, raise a wave and switch from
the shaded surface to its triangles. Double the ring count and watch the
position buffer grow. The **Kern source** tab shows the function running
in your browser.

Change a surface, cut through it, then find the triangle under the cursor.
Kern ships the math for all three operations. The same geometry code can
run in a native tool or a browser through WebAssembly.

| Build | Explore the implementation |
| --- | --- |
| [Flange Assembly](examples/web-graphics/technical/README.md) | Turn a section plane through a machined part. [Follow the cut](bench/section/flange/README.md) from intersection segments to a closed surface. |
| [City Block Study](examples/web-graphics/block-study/README.md) | [Search a tree of bounding boxes](bench/bvh/block/README.md) to pick a building under the cursor. |
| [Metropolis](#metropolis) | Close a bridge, watch 2,048 cars reroute and compare the simulation with a native replay. |

[Mesh processing](docs/mesh.md) works in buffers you supply. The
[standard browser host](examples/web-graphics/README.md) uses Three.js.
An [experimental direct renderer](examples/web-graphics/direct/README.md)
draws the Flange Assembly with WebGPU or WebGL 2 without Three.js.

### What does one click cost?

[Pick a building](https://kernlang.org/block-study.html) in the City Block
Study. The benchmark expands the scene into **211,774 triangles** and
tests 1,024 rays across 16 views. A bounding volume hierarchy (BVH)
lets the search skip whole groups of triangles.

Rotate the camera and the block together. The image stays the same,
but the axis-aligned boxes around the buildings now enclose more empty
space. The average search goes from **7.56 to 116.20 triangle tests**
per ray across the image. Both searches matched a full scan exactly.

<details>
<summary>Triangle tests per ray · recorded Apple M4 Pro study</summary>

| Ray sample | Original mean | Tilted mean | Original p95 | Tilted p95 |
| --- | ---: | ---: | ---: | ---: |
| Across the image | 7.561 | 116.203 | 34 | 293 |
| Near the center | 7.806 | 249.209 | 19 | 470 |
| Aimed at thin triangles | 18.486 | 186.521 | 82 | 375 |

These are counts of triangle tests. The benchmark measures time separately.
[Method and reproduction](bench/bvh/block/README.md) · [Raw samples](bench/bvh/block/m4-pro.json)

</details>

### From a path to a pose

[Fly through 36 arches](https://kernlang.org/spline-flight.html) along
a [spline](examples/web-graphics/spline-flight/README.md). The camera
moves at a steady speed even when the waypoints are spaced unevenly.

[Try the elbow preview](https://kernlang.org/elbow.html) and tap the
sleeve three times. At 135°, the inside of the bend pinches. The rigid
silver copy shows how much volume the blend loses. The
[articulation tests](docs/reports/skeletal-animation.md#p2--skinning-and-articulation)
check all 1,634 vertices against independent calculations. This is
post-RC2 work. [Build the scene from source](examples/web-graphics/articulation/README.md).

[![A procedurally modeled doe in the Kern skeletal animation viewer](docs/images/wildlife.jpg)](https://kernlang.org/wildlife.html)

**[Watch the doe listen](https://kernlang.org/wildlife.html)** · [Build the scene](examples/web-graphics/wildlife/README.md) · [Read the validation report](docs/reports/skeletal-animation.md)

Watch the ears move before the head turns. A 29-joint skeleton drives
6,510 vertices. The gait and listening gesture share a clock, so the doe
can stop, look around and resume walking. In a 10,000-update test the
Wasm memory stayed at 4,259,840 bytes. The scene is a post-RC2 preview.

## Built with Kern

[Forge](tools/forge/README.md) reads a build graph, runs independent
commands in parallel and remembers which outputs need rebuilding. Kern
implements its planner, scheduler and on-disk state.

**[Insert the ninth key](https://kernlang.org/#kdb)** into a B+ tree. Eight
records fit on a 4,096-byte page. The ninth needs 494 bytes and only 124
remain. Step through the split, then select a leaf to see how its keys
are laid out on disk. Page 4 comes before page 3 in key order.

[![kdb at eight, nine and twenty records. Page 2 becomes the root of two leaves, then four.](docs/images/kdb-split.svg)](https://kernlang.org/#kdb)

The website builds six native executables and checks their results.
Each interactive replay pairs a small experiment with the Kern source
and the compiler’s report on allocation sites and bounds checks.

| Interactive demo | Try this | Kern source |
| --- | --- | --- |
| [kdb · Storage](https://kernlang.org/#kdb) | Follow 20 writes and inspect page space after each split. | [B+ tree](examples/kdb/kdb.kern) |
| [krg · Search](https://kernlang.org/#krg) | Compare 12 workloads with Rust’s ripgrep. Switch patterns, worker counts and individual rounds. | [Scanner](tools/krg/literal.kern) · [Search study](bench/apps/krg.md) |
| [klisp · Garbage collection](https://kernlang.org/#klisp) | Close a list into a ring. Drop its last external reference and count the surviving cells. | [Mark and sweep](examples/klisp/lisp/heap.kern) |
| [kawk · Interpreter](https://kernlang.org/#kawk) | Filter or sum records and compare stdout with the system `awk` after each row. | [Record reader](examples/kawk/lang/io.kern) · [562 reference cases](examples/kawk/corpus/README.md) |
| [kzip · Compression](https://kernlang.org/#kzip) | Swap repeated text for random bytes. Flip a checksum bit and see how both `kzip` and `gzip` respond. | [DEFLATE and gzip](examples/kzip/kzip.kern) |
| [kvm · Bytecode](https://kernlang.org/#kvm) | Step through `6 + 4 * 3`. Add parentheses to get 30 instead of 18 and see which instruction moves. | [Compiler and stack VM](examples/kvm/kvm.kern) |

**How fast are the native tools?** We used the self-hosted compiler
to build five [command-line programs](#real-applications) in release mode.
On an M4 Pro, `kawk` summed 100,000 rows in **11.23 ms** against
**55.77 ms** for macOS `awk`. [`ksort`](examples/ksort/ksort.kern) sorted
the log in **18.52 ms** against **21.89 ms** for macOS `sort`.
System `gzip` decompressed faster. Every pair produced identical output.

<details>
<summary>Run the six native programs locally</summary>

From the repository root with Kern and Clang on your path, build the
examples in a temporary directory. Search the Kern implementation with
`krg`, then run the other five tools without arguments for their built-in demos.

```sh
work=$(mktemp -d)
(cd tools/krg && kern build --opt=release -o "$work/krg")
"$work/krg" -n -t kern '^func (scan|visit)' tools/krg
for app in kdb klisp kawk kzip kvm; do
  kern build --opt=release -o "$work/$app" "examples/$app/$app.kern" &&
    (cd "$work" && "./$app")
done
```

Compare the instructions with the result on your own machine.

```sh
printf 'print((6 + 4) * 3)\n' > "$work/math"
"$work/kvm" dis "$work/math"
"$work/kvm" run "$work/math"
```

</details>

[Forge](tools/forge/README.md) builds two Kern applications in parallel,
runs their input fixtures and combines the results. Its sample build shows
how deleting one intermediate file changes which commands run.

## What changed when the tests stayed green?

[**Review a patch in the compiler lab**](https://kernlang.org/#lab) ·
[Inspect your own code](https://kernlang.org/#playground)

The lab replays real compiler responses. The playground checks your
edits locally. Choose **Inspect a vector** and switch from **Ownership**
to **Costs** to see what the compiler can prove about an index.

Ask an AI coding agent to change a checksum routine without adding
allocation sites. The tests still pass. The answers are identical.
**How do you check the allocation claim?**

Commit a [cost baseline](examples/gate/kern.gate.json) alongside the code.
Kern follows calls and compares allocation sites against that baseline. If the count
grows, `kern gate` points to the new code.

That same compiler can [stay open between edits](docs/ai-coding.md),
rerun just the tests that reach a changed function and explain its
choices in JSON. You can read who owns what right in the source.

Kern is an experimental systems language with Go-inspired syntax,
deterministic destruction, no garbage collector and no lifetime annotations.
The compiler runs locally. No AI model is required.

## Keep the compiler in the coding loop

Run `kern dev` in a project to test on save. For an agent or editor, keep
one process open, save an edit, then send a command on stdin. Each reply
is one line of JSON. Try a complete session without installing a client.

```sh
(cd examples/testing && printf 'check\ntest\nrun\n' | kern dev --stdio --affected --explain)
```

Look for two checked modules, four passing tests and `"stdout":"12\n"`.
In the [next experiment](docs/ai-coding.md#run-an-edit-a-failure-and-a-repair),
break the stack's `Len` method. Kern reruns just one test and reports the
path `stack.test_push_pop → stack.Stack.Len`. The session stays open for
the repair.

- [Preview a suggested fix](docs/ai-coding.md#preview-a-fix-in-memory) with byte ranges and a fresh check before writing a file.
- [Generate and shrink failing inputs](docs/dev.md#property-tests), then save the smallest case Kern found for future runs.
- [Set an absolute budget](docs/cost-gate.md#how-it-differs-from-a-budget) on a function, as the [gzip codec](examples/kzip/kzip.kern) does with `budget { allocations 0 }`.

## Kern builds Kern

The [compiler](selfhost/main.kern) is now one of the programs you can
build, edit and test in Kern. Give it its own source, then ask the new
compiler to do the same. On macOS arm64 and Linux x86-64, the two
generations produced [identical LLVM and identical binaries on each host](docs/self-hosting.md).
The rebuild runs with Go blocked.

What happens when an AI coding agent changes the compiler itself?
We edited the [watch delay](selfhost/resolve/dev.kern) 16 times on an
M4 Pro. Keeping `kern dev` open cut the median check from **120.43 ms
to 18.72 ms**. Each edit reused 246 syntax trees.

![Kern checking its own source. Median check time fell from 120.43 ms to 18.72 ms in a persistent session.](docs/images/bench-selfhost.svg)

[Reproduce the measurements](docs/reports/selfhost-benchmarks.md) ·
[Compare the two compilers](#comparing-the-compilers) ·
[See what passed on each platform](docs/reports/selfhost-correctness.md#native-release-candidate-assessment)

## Build something you can see

### Orbital

[![KRN 07 closing in on the station above the clouds. Launch Orbital.](docs/images/orbital.jpg)](https://kernlang.org/orbital.html)

**[Launch Orbital](https://kernlang.org/orbital.html)** ·
[Flight guide](examples/web-graphics/orbital/README.md) ·
[Read the flight model](examples/web-graphics/orbital/flight.kern)

Fly the final 38 meters to the docking port. Press **G** for automatic
guidance, then **2** for the docking scope. A manual burn hands control
back to you. Can you reach the port within 25 centimeters of center
at a closing speed of 0.20 m/s or less?

For a longer flight, choose **Free drift** and press **Space**. Watch a
full orbit at 120×, then tap **E** and see how a short burn changes the
predicted path.

### Metropolis

[![Central Bridge arches over the river beside the clock tower in Metropolis. Launch the traffic simulation.](docs/images/metropolis-waterfront.jpg)](https://kernlang.org/metropolis.html)

**[Launch Metropolis](https://kernlang.org/metropolis.html)** ·
[Watch the 24-second walkthrough](https://kernlang.org/metropolis.mp4) ·
[Run it locally](examples/web-graphics/metropolis/README.md) ·
[Read the Kern source](examples/web-graphics/metropolis/main.kern)

Three bridges, 2,048 cars. What happens when you close the middle crossing?
Choose **Close road** with Central Bridge selected, then turn on **Congestion**.
The orange bars show where cars are waiting. Watch the counts on North and
South as drivers find other routes.

The [traffic simulation](examples/web-graphics/metropolis/traffic/) runs
in WebAssembly in your browser. You can replay the same trips natively.
In the [seed 42 experiment](docs/reports/metropolis.md#one-intervention-two-runs),
closing Central sent five extra cars across the other two bridges over
90 simulated seconds. The native, wasm32 and wasm64 runs agreed at every
recorded checkpoint.

### Nightline

[Drive through the neon city](https://kernlang.org/nightline.html) and tap
the coupe to change its finish, or watch the original short below.

<p align="center">
  <a href="docs/images/nightline.mp4">
    <picture>
      <source media="(prefers-reduced-motion: reduce)" srcset="docs/images/nightline.jpg">
      <img src="docs/images/nightline.webp" width="100%" alt="Nightline. A silver coupe with neon wheels races down a rain-slick expressway toward a striped sunset.">
    </picture>
  </a>
  <br>
  <a href="docs/images/nightline.mp4">Watch the 8-second film</a> ·
  <a href="examples/web-graphics/nightline/README.md">Run it locally</a> ·
  <a href="examples/web-graphics/nightline/main.kern">Read the Kern source</a>
</p>

### Ray tracing with kray

[**kray**](examples/kray/kray.kern) traces reflections with SIMD vector math.
Worker threads claim rows from an atomic counter. With Clang installed,
render the scene below. Linux builds also need glibc 2.34 or newer.

```sh
kern build --opt=release -o kray examples/kray/kray.kern
./kray -w 1080 -h 432 -s 3 scene.ppm
```

[![Three reflective spheres above a checkerboard, rendered by kray](docs/images/kray.png)](examples/kray/kray.kern)

Run `./kray` without arguments to compare one thread with four and see
a small render in the terminal.

| Try next | What to look for |
| --- | --- |
| [Kinetic knot](examples/web-graphics/README.md) | Orbit a sculpture and lift one of 1,024 pins. Kern handles interaction in wasm32. Three.js renders through WebGPU or WebGL 2. |
| [Packet parser](examples/wasm64/README.md) | Pass nine bytes from JavaScript into the same Kern parser on wasm32 and wasm64. |
| [Kern compiling Kern](docs/self-hosting.md) | Rebuild a hosted compiler, compare two generations and use it to inspect its own code. |
| [Inside the runtime](docs/runtime.md#runtime-changes-since-rc1) | Follow a short socket write, a mutex handoff or a cold native build. |
| [Bare metal](docs/freestanding-porting.md) | Bring up a freestanding image on QEMU's AArch64 `virt` or x86-64 `q35` board. |

## Measurements

### Comparing the compilers

**Which part of the build are you waiting for?** On the same 20,304
lines of Kern, a fresh self-hosted process checked the program in
**33.16 ms** against **45.97 ms** for the Go-built reference compiler.
The reference compiler built executables much faster. A clean release
build took **410 ms** with the reference compiler and **17.45 s**
with the self-hosted compiler.

For an agent making repeated edits, keep the compiler open for checks
and run a full build when you need the executable. Use the same compiler
for both sides of a cost comparison.

<details>
<summary>Self-hosted edits and paired compiler timings · M4 Pro, median milliseconds</summary>

| Project | Edits | Fresh CLI | Persistent session | Unchanged request |
| --- | ---: | ---: | ---: | ---: |
| Compiler | 16 | 120.43 | 18.72 | 5.70 |
| Stack tests | 16 | 6.21 | 0.64 | 0.21 |

These are **self-hosted checks**. Each edit changes one numeric literal.
The stack check includes the modified assertion without running it.

| 20,304-line stress program | Self-hosted | Go-built reference |
| --- | ---: | ---: |
| Check | **33.16** | 45.97 |
| Debug build | 1,447.85 | **222.00** |
| Release build | 17,452.85 | **409.87** |

Six pairs per task after one warmup pair. Every measured build printed
`checksum=12749891652333117353`. Both compilers came from `b6e2464`.

[Method and reproduction](docs/reports/selfhost-benchmarks.md) ·
[Edit samples](docs/reports/dev/m4pro-selfhost-rc1.csv) ·
[Compiler samples](docs/reports/dev/m4pro-drivers.csv)

</details>

### Iterating with an AI coding agent

The following edit, six-language build and throughput studies used the
**Go-built reference compiler**. The [self-hosted study](#comparing-the-compilers)
uses different hardware and a newer revision.

A coding agent can keep [`kern dev`](docs/dev.md) running between edits.
When one function changed in a 20,304-line program, the session checked
just that body. On Linux the median check time fell from **35.89 ms to 11.66 ms**.
Rebuilding the executable saved about 6 ms.

![Checking an edit took 3.08 times as long with a fresh Kern process as with a persistent session.](docs/images/bench-edit.svg)

<details>
<summary>View the raw edit times for Linux and macOS</summary>

Median milliseconds from request to reply on the same 20,304-line program.
Each pair checked or built the same edit in alternating order. The timer
includes CLI startup or the session round trip and excludes the source
write and warmup. Both build paths had a warm LLVM object cache.

| Host | Task | Pairs | Fresh CLI (ms) | Persistent session (ms) |
| --- | --- | ---: | ---: | ---: |
| Ryzen 7 9800X3D · Linux | Check | 16 | 35.89 | 11.66 |
| Ryzen 7 9800X3D · Linux | Rebuild | 12 | 120.20 | 114.31 |
| M1 Pro · macOS | Check | 16 | 53.31 | 16.47 |
| M1 Pro · macOS | Rebuild | 12 | 210.52 | 205.01 |

[Method](docs/reports/dev.md#original-agent-requests) ·
[Linux samples](docs/reports/dev/linux.csv) · [macOS samples](docs/reports/dev/m1-pro.csv)

</details>

### Compile times

On an Apple M1 Pro, **the Go-built Kern compiler led debug builds at 241.1 ms**. Go led
release builds at 630.2 ms, followed by Kern at 778.0 ms. All six
programs printed the same checksum. Each chart has its own time scale.

![Median clean build times for six languages, ranked separately for debug and release. Shorter bars are faster.](docs/images/bench-compile.svg)

<details>
<summary>View raw compile times, source sizes and build settings</summary>

| Language | Source lines | Debug (ms) ↓ | Release (ms) ↓ |
| --- | ---: | ---: | ---: |
| Kern | 20,304 | **241.1** | 778.0 |
| C | 16,185 | 283.6 | 17,241 |
| Go | 12,792 | 340.3 | **630.2** |
| C++ | 16,554 | 703.5 | 17,703 |
| Blood | 20,485 | 805.2 | 3,110 |
| Rust | 20,279 | 915.7 | 8,916 |

The [M1 Pro study](docs/reports/m1-pro-2026-12-29/README.md) used Kern
`00f6ab0` on December 29, 2026. Times are medians of three clean
application builds. Compilers could reuse runtime or standard library
artifacts. The [compile report](docs/reports/m1-pro-2026-12-29/COMPILE_SPEED.md)
also records a 6,996 ms Rust release build with one code generation unit.

Only Kern and Blood had a check-only measurement. Without code generation,
Kern took **64.5 ms** and Blood took **237.0 ms**.

</details>

In a [later M1 Pro experiment](docs/reports/llvm-switch.md#clean-release-builds),
Kern built the same release workload in **497.1 ms** after compiler
optimizations. The smaller `kdb` example saw little change on Linux.

### Runtime benchmarks

On the same M1 Pro, programs built by the Go reference compiler had the
highest mean throughput on **5 of 13 workloads**, including
the ring buffer and packet parser. C led on the vector test and C++ led on
the lock-free queue. Each row below sets its fastest implementation to
100%. Small differences can fall within measurement noise.

![Release throughput relative to the fastest language on each workload. Kern led on B-tree, ring buffer, packet parser, intrusive run queue and lock-protected map.](docs/images/bench-runtime.svg)

<details>
<summary>View all 78 throughput measurements in millions of operations per second</summary>

The M1 Pro ran ten interleaved rounds. These are arithmetic means
for each language’s main release program. Bold marks the highest mean
in each row. The chart uses the rounded rates in this table.

| Workload | Kern | C | C++ | Rust | Go | Blood |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Vector | 768.5 | **972.2** | 710.2 | 520.1 | 420.4 | 652.4 |
| Hash table | 13.0 | 14.5 | **14.6** | 13.3 | 11.2 | 13.6 |
| B-tree | **4.1** | 3.9 | 3.8 | 3.9 | 3.4 | 3.6 |
| Arena AST | 110.1 | 96.7 | 82.3 | **112.4** | 50.6 | 97.1 |
| Ring buffer | **787.6** | 390.6 | 742.6 | 752.0 | 234.7 | 407.9 |
| Write-ahead log | 4.9 | 3.7 | 3.6 | **5.2** | 3.6 | 4.9 |
| Packet parser | **60.6** | 56.8 | 55.7 | 54.9 | 22.0 | 60.2 |
| Buffer pool | 18.3 | 18.1 | 18.2 | 18.7 | **22.7** | 17.3 |
| Page frame allocator | 128.6 | 125.2 | 127.0 | **136.2** | 100.5 | 124.5 |
| Intrusive run queue | **53.7** | 52.8 | 53.0 | 53.2 | 46.7 | 25.8 |
| Thread pool | 24.1 | **25.5** | 22.4 | 14.6 | 9.2 | 11.8 |
| Lock-protected map | **33.6** | 30.1 | 27.8 | 24.9 | 10.2 | 18.4 |
| Lock-free queue | 382.3 | 561.9 | **570.5** | 371.3 | 279.2 | 475.8 |

[Full results with 95% confidence intervals, latency and memory use](docs/reports/m1-pro-2026-12-29/REPORT.md) ·
[Reproduce the study](docs/reports/m1-pro-2026-12-29/README.md#reproduction)

</details>

Kern met the [throughput target](bench/PROTOCOL.md) on **9 of 13**
workloads. The target is 90% of the faster C or Rust implementation,
accounting for uncertainty across rounds. Vector and lock-free queue
missed. Hash table and arena AST were inconclusive.

### Real applications

The **self-hosted compiler** built each Kern tool below. On this M4 Pro,
four of the five finished sooner than their counterparts. Every timed
pair produced identical stdout. The timer includes process startup and
hashing the output.

<details>
<summary>Five application comparisons · median of ten runs, lower is better</summary>

| Task | Self-hosted build | Comparison |
| --- | ---: | ---: |
| Sum a column in 100,000 rows | kawk 11.23 ms | awk 55.77 ms |
| Filter 50,000 JSON records | kq 10.45 ms | jq 35.80 ms |
| Print 885 numbered timeout lines | krg 2.79 ms | ripgrep 3.37 ms |
| Sort 100,000 log lines | ksort 18.52 ms | sort 21.89 ms |
| Decompress gzip | kzip 13.21 ms | gzip 8.21 ms |

[Raw samples](bench/apps/m4-pro-selfhost.json) ·
[Earlier reference builds](bench/apps/m4-pro.json) ·
[Reproduce with `kern bench`](bench/apps/README.md#reproduce)

</details>

[Explore a finite model](docs/stateful-testing.md#explore-every-reachable-state) ·
[Test with a virtual clock](docs/stdlib.md#deterministic-time-in-tests)

### Sorting and gzip

[**Compare 11 workloads**](https://kernlang.org/#sort-gzip) ·
[Sorting study](bench/apps/README.md#sorting-study) ·
[Gzip study](bench/apps/README.md#gzip-study)

How much did the optimizations save? In separate 12-round M4 Pro studies
using the Go reference compiler,
`ksort` cut the median time to sort the log from **38.78 to 13.68 ms**.
It beat macOS `sort` on four of five inputs. Only `ksort` had a 256 KiB
budget in the fifth test, where writing temporary files put it behind.

`kzip` cut log compression from **36.91 to 16.83 ms** and decompression
from **14.75 to 8.70 ms**. Both Kern versions produced identical archives.
System `gzip` decompressed all three inputs faster.

<details>
<summary>Compare the previous and optimized builds with macOS tools · median milliseconds</summary>

| Workload | Previous Kern | Updated Kern | macOS |
| --- | ---: | ---: | ---: |
| Sort 100,000 log lines | 38.78 | 13.68 | 19.24 |
| Sort random keys | 27.73 | 12.32 | 17.97 |
| Sort ordered keys | 17.61 | 6.70 | 12.49 |
| Sort keys with a shared 96-byte prefix | 29.11 | 7.28 | 12.85 |
| Sort log with a 256 KiB limit on ksort | 49.02 | 33.37 | 19.40 |
| Compress log | 36.91 | 16.83 | 17.26 |
| Decompress log | 14.75 | 8.70 | 4.13 |
| Compress random bytes | 23.31 | 20.84 | 17.95 |
| Decompress random bytes | 8.53 | 4.55 | 3.09 |
| Compress repeated text | 17.03 | 12.45 | 11.98 |
| Decompress repeated text | 13.69 | 7.15 | 4.41 |

The [driver](bench/apps/compare.py) rotates launch order after two warmups.
Times include startup and stdout capture. It checks output after timing.
The log compressed to 389,712 bytes with `kzip` and 392,955 with `gzip`.
Repeated text compressed to 7,035 and 2,944 bytes respectively.

[Sort samples](bench/apps/ksort-m4-pro.json) · [Gzip samples](bench/apps/kzip-m4-pro.json)

</details>

### krg and ripgrep

[**Explore all 12 searches**](https://kernlang.org/#krg) ·
[Reproduce the study](bench/apps/krg.md) ·
[Raw samples](bench/apps/krg-phases/5-three-way.json)

The pattern changes the result. In a separate 21-round M4 Pro study
using the Go reference compiler,
`krg` matched a full-line regex on all 100,000 rows in **7.39 ms**,
down from **24.09 ms** before Kern’s [anchored regex optimization](std/regex.kern).
Rust’s `rg` took **10.09 ms**. For a sparse regex on 1.6 million rows,
`rg` led at **9.89 ms** against **12.01 ms** for `krg`.

<details>
<summary>Search medians in milliseconds · 21 rounds, lower is better</summary>

| Workload | Previous krg | krg | rg 16.0.0 |
| --- | ---: | ---: | ---: |
| Print numbered matches | 4.11 | 4.08 | 4.71 |
| Rare literal | 10.07 | 10.17 | 9.28 |
| Missing literal | 9.55 | 9.74 | 9.12 |
| Common literal | 36.54 | 36.71 | 35.96 |
| Ignore ASCII case | 11.11 | 11.05 | 13.34 |
| Sparse regex | 11.91 | 12.01 | 9.89 |
| Full-line regex | 24.09 | 7.39 | 10.09 |
| List files | 14.22 | 14.23 | 14.23 |
| Source literal, 1 worker | 49.29 | 47.14 | 38.06 |
| Source literal, 8 workers | 27.57 | 25.52 | 28.18 |
| Source regex, 1 worker | 48.58 | 47.73 | 38.80 |
| Source regex, 8 workers | 25.48 | 27.32 | 28.81 |

The harness rotated launch order after two warmups. Times include startup
and stdout capture. It checked output and exit status after timing, sorting
recursive output by line. Count queries compare counts only. Small gaps
can reflect host load.

</details>

### Kern and Rattle on Linux

[Rattle](bench/rattle/README.md) targets x86-64 Linux. On a Ryzen 7
9800X3D, it built the stress program faster than Kern's Go reference
compiler in both modes. In the
[seven-language Linux runtime study](docs/reports/mutex-contention.md#scaling-and-verification),
Kern averaged **0.991× Rattle's throughput** across 13 workloads by
geometric mean. Rattle led on eight. Kern reached 71.7% of Rattle's
throughput on the thread pool and 69.2% on the lock-protected map.

<details>
<summary>View the Linux compile times for Kern and Rattle</summary>

| Language | Debug (ms) ↓ | Release (ms) ↓ |
| --- | ---: | ---: |
| Kern | 126.0 | 295.2 |
| Rattle | **22.1** | **166.4** |

These are [medians of 21 builds](docs/reports/llvm-switch/linux-21.md)
with a later Kern compiler. Rattle used `--unproved` to skip proof checking.
Kern ran ownership checks and validated its intermediate representation.

</details>

### Compiler queries and AI agents

**When do compiler queries help agents?** The biggest gains came when
a task depended on knowing which checks the compiler could prove.
In a [bounds-check study](docs/reports/agent-four-arms.md),
three models passed **120 of 150** trials with structured diagnostics
and queries, versus **16 of 150** with text diagnostics alone. Two models
also tried a tailored written guide without queries. Both matched or
beat their results with structured tools. In a
[broader experiment](bench/agent/REPORT.md), structured tools won only **1 of 10** tasks under the study's scoring rule.

## Versioning and stability

The [self-hosted compiler](selfhost/PLAN.md) is experimental in
[v0.4.0-rc.2](CHANGELOG.md#v040-rc2---2027-01-01). The
[Go implementation](cmd/kern/) remains the reference. Check `kern --version`
when sharing results. Keep [cost baselines](docs/cost-gate.md) separate
because the two optimizers can prove different bounds checks.
The [changelog](CHANGELOG.md) separates checkout features from tagged releases.

Kern follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html)
in the 0.x series. Minor releases may change the language, library, CLI
or machine API. Patches aim to preserve compatibility. [Diagnostic codes](spec/rules.lock)
stay tied to their rules. Use `kern version` to discover supported API schemas.

[First project](docs/getting-started.md) · [Editor setup](docs/editors.md) ·
[Language reference](docs/INDEX.md) · [Release guide](docs/releasing.md) ·
[MIT license](LICENSE)
