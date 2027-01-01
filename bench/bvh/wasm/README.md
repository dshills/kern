# Picking inside a wasm32 module

Can a Kern WebAssembly module pick in a real scene by itself, with
[`std/bvh`](../../../std/bvh.kern)? This builds the tree of the
[City Block Study](../../../examples/web-graphics/block-study/README.md)
inside a wasm32 module, picks there along camera rays, and compares everything
with a native program.

**It can, and it gives the same bits.** The tree of 211,774 triangles and all
111,872 answers, on both sides and on fronts only, equal the native ones
exactly. In Node, a pick takes 0.4 to 1.7 µs, between 0.93 and 1.19 times the
native time. The costs to plan for are 28.8 MB of memory for the tree and a
first build of 0.3 s, which would stall a page that did it on its main thread.

Run it from anywhere in a checkout, with Go, Clang with a WebAssembly backend,
`wasm-ld`, Python 3 and a Node that has `process.threadCpuUsage`, such as
22.23.4. It needs no npm packages, network, browser or server:

```sh
python3 bench/bvh/wasm/wasm.py --smoke   # answers only, about 10 seconds
python3 bench/bvh/wasm/wasm.py           # about a minute
python3 -m unittest discover bench/bvh/wasm
```

`-o FILE` keeps the samples as JSON, `--show FILE` prints its tables again,
`--turns` changes the number of samples and `--kern PATH` uses another
compiler.

## What is measured

[`extract.mjs`](../block/extract.mjs) takes the triangles and the cameras from
the demo's own wasm32 module, as for the [native benchmark](../block/README.md).
[rays.mjs](rays.mjs) adds more rays from those cameras, and writes the one file
that both programs read.

| Rays | Choice |
| --- | --- |
| picture, pointer | those of the native benchmark, in 16 views of the flight |
| forward | the picture from 20 to 50 units farther along, often inside or behind a building |
| below | the mirror image of picture under the ground, looking up |
| pixels | every 20th pixel both ways of each 1440 x 900 view |

The first two sets never meet a back first, so they cannot tell the two sides
apart. The others are there for that.

[pick.kern](pick.kern) is the whole library: `city_build` calls
`bvh.build_into`, and `city_pick` calls `bvh.nearest_facing_in` for a list of
rays. The caller owns all storage. [pick.mjs](pick.mjs) runs it as a wasm32
library through the [reference host](../../../examples/wasm64/host.mjs).
[native.kern](native.kern) is the same file compiled into a program.

Each engine is timed in 6 processes, taking turns, with 3 builds and 2 rounds
of passes in each. *After a plain test* is one pass just after testing every
triangle for one ray, which clears the caches. *Repeated* is the mean of eight
more. *No tree* tests every triangle through the indices.

## What is checked

Before any timing:

- The nodes, the triangles and every answer of the wasm32 module, built for
  release and for debug, must equal the native program's byte for byte:
  triangle, side, `t` and weights.
- All rays of the first four sets, one in 32 of the pixels, and every ray
  whose two answers differ must get the same from testing every triangle.
  That makes 5,746 rays, on both sides and on fronts only.
- Where the nearest hit is a front, leaving out backs must change nothing.
  Where it is a back, the answer must be a front no nearer, or none. The run
  fails if no ray shows either case.

After each timed process, its tree and its last answers must still be the same
bytes. Any failure stops the run with exit status 1.

The plain test shares `Probe.meet` with the tree, so an error there would
go unseen here. [`tests/bvh_test.go`](../../../tests/bvh_test.go) looks for
those.

## Results

On an Apple M4 Pro, macOS arm64, Homebrew Clang 23.1.8 and Node 22.23.4. The
machine was busy, with a one-minute load of 20 to 24 on 14 cores. Times are
processor time of the thread, medians for each ray.

| Rays | Number | Hit | Back first | and a front behind |
| --- | ---: | ---: | ---: | ---: |
| picture | 1,024 | 554 | 0 | 0 |
| pointer | 1,024 | 1,024 | 0 | 0 |
| forward | 1,024 | 876 | 64 | 62 |
| below | 1,024 | 461 | 448 | 227 |
| pixels | 51,840 | 28,402 | 30 | 30 |

| Memory | Size | Bytes for each triangle |
| --- | ---: | ---: |
| nodes, reserved | 11.9 MB | 56.0 |
| nodes, used | 7.9 MB | 37.2 |
| triangles | 16.9 MB | 80.0 |
| mesh, needed only to build | 13.0 MB | 61.2 |
| the module's stack and data | 1.1 MB | 5.3 |

| Time | Native | wasm32 | wasm32 / native |
| --- | ---: | ---: | ---: |
| first build in a process | 103 ms | 300 ms | 2.90 |
| later builds | 98.4 ms | 135 ms | 1.37 |
| picture, both, after a plain test | 914 ns | 1.07 µs | 1.17 |
| picture, both, repeated | 513 ns | 547 ns | 1.07 |
| picture, fronts, after a plain test | 1 µs | 1.07 µs | 1.07 |
| picture, fronts, repeated | 599 ns | 589 ns | 0.98 |
| pointer, both, after a plain test | 670 ns | 708 ns | 1.06 |
| pointer, both, repeated | 583 ns | 558 ns | 0.96 |
| pointer, fronts, after a plain test | 572 ns | 678 ns | 1.19 |
| pointer, fronts, repeated | 508 ns | 554 ns | 1.09 |
| forward, both, after a plain test | 1.09 µs | 1.02 µs | 0.93 |
| forward, both, repeated | 691 ns | 695 ns | 1.01 |
| forward, fronts, after a plain test | 1.05 µs | 1.19 µs | 1.14 |
| forward, fronts, repeated | 711 ns | 705 ns | 0.99 |
| below, both, after a plain test | 553 ns | 587 ns | 1.06 |
| below, both, repeated | 337 ns | 366 ns | 1.09 |
| below, fronts, after a plain test | 1.52 µs | 1.72 µs | 1.14 |
| below, fronts, repeated | 1.17 µs | 1.23 µs | 1.05 |
| pixels, both, after a plain test | 667 ns | 650 ns | 0.97 |
| pixels, both, repeated | 680 ns | 659 ns | 0.97 |
| pixels, fronts, after a plain test | 630 ns | 686 ns | 1.09 |
| pixels, fronts, repeated | 630 ns | 686 ns | 1.09 |
| picture, both, no tree | 1.94 ms | 2.43 ms | 1.25 |
| picture, fronts, no tree | 1.98 ms | 2.51 ms | 1.27 |
| pointer, both, a call for each ray |  | 818 ns |  |
| pointer, fronts, a call for each ray |  | 890 ns |  |

[Every timed sample](m4-pro.json)

What stands out:

- **Picks cost about the same as native.** The ratios scatter around 1 by
  about as much as this busy machine does, so read them as near parity and
  not as a ranking.
- **Calls are cheap.** A call from JavaScript for each ray, as a pointer
  would make, costs about 0.3 µs more than a ray in a list.
- **The first build is the slow one.** It takes 3 times as long as native,
  probably because it starts in the engine's quickly compiled code. Later ones
  take 1.4 times as long. A page normally builds once, so the first is the one
  that counts. Building in a worker, or a tree for each object a frame at a
  time, would hide it.
- **Memory is the real price.** Nodes and triangles take 136 bytes for each
  triangle. Only two thirds of the nodes are used here, so a caller that puts
  them last can reuse 4 MB after the build. The mesh can go too, because the
  tree keeps its own corners.
- **Fronts only is what the demo's host picks.** Back faces came first for 30
  of 28,402 hits at pixels. From below the ground they come first almost
  always, and looking past them takes 3 times as long.

## Limits

- This is Node's V8 on one machine. Safari, Firefox and a real page were not
  tried, and the demo still picks with Three.js.
- The module is given the mesh in f64, in world space, with each tree instance
  written out. The demo's module was not changed to build it.
- The first build was timed 6 times, once in each process.
- The module is 39,918 bytes, including the test without a tree.
