# From algorithms to worlds

[Geometry](#geometry-and-simulation) · [Applications](#built-with-kern) · [Films and interactive scenes](#build-something-you-can-see)

## Two experiments to build from source

These projects require a checkout newer than v0.4.0-rc.2 that includes the examples.
Run the commands in each guide from the repository root.

- **[Pavilion](../render/README.md)** — Orbit the building and tap the metal ribbon
  to change its finish. Kern Render is an opt-in renderer for a subset of wasm32
  scenes. It uses WebGPU or WebGL 2 without Three.js.
- **[Physics Lab](../examples/physics-lab/README.md)** — Pull a panel apart or
  watch a ring of 64 points burst. The [spring solver](physics.md) tracks which
  points remain connected as links break. The Three.js viewer stretches 400 ms
  of simulated motion over eight seconds. You can run the same solver headless.

## Geometry and simulation

[![Exploded cutaway of a splined shaft, flange, gasket and fasteners, rendered by Kern’s experimental direct viewer](images/flange.png)](https://kernlang.org/flange.html)

**[Take the assembly apart](https://kernlang.org/flange.html)** · [Read the geometry](../examples/web-graphics/technical/parts.kern) · [Follow a click](../examples/web-graphics/README.md#trace-a-click-from-the-browser-to-kern)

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
| [Flange Assembly](../examples/web-graphics/technical/README.md) | Turn a section plane through a machined part. [Follow the cut](../bench/section/flange/README.md) from intersection segments to a closed surface. |
| [City Block Study](../examples/web-graphics/block-study/README.md) | [Search a tree of bounding boxes](../bench/bvh/block/README.md) to pick a building under the cursor. |
| [Metropolis](#metropolis) | Close a bridge, watch 2,048 cars reroute and compare the simulation with a native replay. |

[Mesh processing](mesh.md) works in buffers you supply. The
[standard browser host](../examples/web-graphics/README.md) uses Three.js.
An [experimental direct renderer](../examples/web-graphics/direct/README.md)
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
[Method and reproduction](../bench/bvh/block/README.md) · [Raw samples](../bench/bvh/block/m4-pro.json)

</details>

### From a path to a pose

[Fly through 36 arches](https://kernlang.org/spline-flight.html) along
a [spline](../examples/web-graphics/spline-flight/README.md). The camera
moves at a steady speed even when the waypoints are spaced unevenly.

[Try the elbow preview](https://kernlang.org/elbow.html) and tap the
sleeve three times. At 135°, the inside of the bend pinches. The rigid
silver copy shows how much volume the blend loses. The
[articulation tests](reports/skeletal-animation.md#p2--skinning-and-articulation)
check all 1,634 vertices against independent calculations. This is
post-RC2 work. [Build the scene from source](../examples/web-graphics/articulation/README.md).

[![A procedurally modeled doe in the Kern skeletal animation viewer](images/wildlife.jpg)](https://kernlang.org/wildlife.html)

**[Watch the doe listen](https://kernlang.org/wildlife.html)** · [Build the scene](../examples/web-graphics/wildlife/README.md) · [Read the validation report](reports/skeletal-animation.md)

Watch the ears move before the head turns. A 29-joint skeleton drives
6,510 vertices. The gait and listening gesture share a clock, so the doe
can stop, look around and resume walking. In a 10,000-update test the
Wasm memory stayed at 4,259,840 bytes. The scene is a post-RC2 preview.

## Built with Kern

[Forge](../tools/forge/README.md) builds two Kern applications in parallel,
runs their input fixtures and combines the results. Its sample build shows
how deleting one intermediate file changes which commands run.

**[Insert the ninth key](https://kernlang.org/#kdb)** into a B+ tree. Eight
records fit on a 4,096-byte page. The ninth needs 494 bytes and only 124
remain. Step through the split, then select a leaf to see how its keys
are laid out on disk. Page 4 comes before page 3 in key order.

[![kdb at eight, nine and twenty records. Page 2 becomes the root of two leaves, then four.](images/kdb-split.svg)](https://kernlang.org/#kdb)

The website builds six native executables and checks their results.
Each interactive replay pairs a small experiment with the Kern source
and the compiler’s report on allocation sites and bounds checks.

| Interactive demo | Try this | Kern source |
| --- | --- | --- |
| [kdb · Storage](https://kernlang.org/#kdb) | Follow 20 writes and inspect page space after each split. | [B+ tree](../examples/kdb/kdb.kern) |
| [krg · Search](https://kernlang.org/#krg) | Compare 12 workloads with Rust’s ripgrep. Switch patterns, worker counts and individual rounds. | [Scanner](../tools/krg/literal.kern) · [Search study](../bench/apps/krg.md) |
| [klisp · Garbage collection](https://kernlang.org/#klisp) | Close a list into a ring. Drop its last external reference and count the surviving cells. | [Mark and sweep](../examples/klisp/lisp/heap.kern) |
| [kawk · Interpreter](https://kernlang.org/#kawk) | Filter or sum records and compare stdout with the system `awk` after each row. | [Record reader](../examples/kawk/lang/io.kern) · [562 reference cases](../examples/kawk/corpus/README.md) |
| [kzip · Compression](https://kernlang.org/#kzip) | Swap repeated text for random bytes. Flip a checksum bit and see how both `kzip` and `gzip` respond. | [DEFLATE and gzip](../examples/kzip/kzip.kern) |
| [kvm · Bytecode](https://kernlang.org/#kvm) | Step through `6 + 4 * 3`. Add parentheses to get 30 instead of 18 and see which instruction moves. | [Compiler and stack VM](../examples/kvm/kvm.kern) |

**How fast are the native tools?** We used the self-hosted compiler
to build five [command-line programs](benchmarks.md#real-applications) in release mode.
On an M4 Pro, `kawk` summed 100,000 rows in **11.23 ms** against
**55.77 ms** for macOS `awk`. [`ksort`](../examples/ksort/ksort.kern) sorted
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

## Build something you can see

### Orbital

[![KRN 07 closing in on the station above the clouds. Launch Orbital.](images/orbital.jpg)](https://kernlang.org/orbital.html)

**[Launch Orbital](https://kernlang.org/orbital.html)** ·
[Flight guide](../examples/web-graphics/orbital/README.md) ·
[Read the flight model](../examples/web-graphics/orbital/flight.kern)

Fly the final 38 meters to the docking port. Press **G** for automatic
guidance, then **2** for the docking scope. A manual burn hands control
back to you. Can you reach the port within 25 centimeters of center
at a closing speed of 0.20 m/s or less?

For a longer flight, choose **Free drift** and press **Space**. Watch a
full orbit at 120×, then tap **E** and see how a short burn changes the
predicted path.

### Metropolis

[![Central Bridge arches over the river beside the clock tower in Metropolis. Launch the traffic simulation.](images/metropolis-waterfront.jpg)](https://kernlang.org/metropolis.html)

**[Launch Metropolis](https://kernlang.org/metropolis.html)** ·
[Watch the 24-second walkthrough](https://kernlang.org/metropolis.mp4) ·
[Run it locally](../examples/web-graphics/metropolis/README.md) ·
[Read the Kern source](../examples/web-graphics/metropolis/main.kern)

Three bridges, 2,048 cars. What happens when you close the middle crossing?
Choose **Close road** with Central Bridge selected, then turn on **Congestion**.
The orange bars show where cars are waiting. Watch the counts on North and
South as drivers find other routes.

The [traffic simulation](../examples/web-graphics/metropolis/traffic/) runs
in WebAssembly in your browser. You can replay the same trips natively.
In the [seed 42 experiment](reports/metropolis.md#one-intervention-two-runs),
closing Central sent five extra cars across the other two bridges over
90 simulated seconds. The native, wasm32 and wasm64 runs agreed at every
recorded checkpoint.

### Nightline

[Drive through the neon city](https://kernlang.org/nightline.html) and tap
the coupe to change its finish, or watch the original short below.

<p align="center">
  <a href="images/nightline.mp4">
    <picture>
      <source media="(prefers-reduced-motion: reduce)" srcset="images/nightline.jpg">
      <img src="images/nightline.webp" width="100%" alt="Nightline. A silver coupe with neon wheels races down a rain-slick expressway toward a striped sunset.">
    </picture>
  </a>
  <br>
  <a href="images/nightline.mp4">Watch the 8-second film</a> ·
  <a href="../examples/web-graphics/nightline/README.md">Run it locally</a> ·
  <a href="../examples/web-graphics/nightline/main.kern">Read the Kern source</a>
</p>

### Ray tracing with kray

[**kray**](../examples/kray/kray.kern) traces reflections with SIMD vector math.
Worker threads claim rows from an atomic counter. With Clang installed,
render the scene below. Linux builds also need glibc 2.34 or newer.

```sh
kern build --opt=release -o kray examples/kray/kray.kern
./kray -w 1080 -h 432 -s 3 scene.ppm
```

[![Three reflective spheres above a checkerboard, rendered by kray](images/kray.png)](../examples/kray/kray.kern)

Run `./kray` without arguments to compare one thread with four and see
a small render in the terminal.

| Try next | What to look for |
| --- | --- |
| [Kinetic knot](../examples/web-graphics/README.md) | Orbit a sculpture and lift one of 1,024 pins. Kern handles interaction in wasm32. Three.js renders through WebGPU or WebGL 2. |
| [Packet parser](../examples/wasm64/README.md) | Pass nine bytes from JavaScript into the same Kern parser on wasm32 and wasm64. |
| [Kern compiling Kern](self-hosting.md) | Rebuild a hosted compiler, compare two generations and use it to inspect its own code. |
| [Inside the runtime](runtime.md#runtime-changes-since-rc1) | Follow a short socket write, a mutex handoff or a cold native build. |
| [Bare metal](freestanding-porting.md) | Bring up a freestanding image on QEMU's AArch64 `virt` or x86-64 `q35` board. |
