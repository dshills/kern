# Building the picking tree in a worker

[Picking inside a wasm32 module](../wasm/README.md) found that the first build
of the tree of the
[City Block Study](../../../examples/web-graphics/block-study/README.md)
takes about 0.3 s, which a page would feel. This moves the build to a
dedicated worker, with the same module, mesh and rays, and measures what the
main thread gains and what the messages cost.

**These are Node `worker_threads`, not a browser.** No page, Web Worker or
Safari was measured. See [Limits](#limits) for what does not carry over.

**Build in the worker, then hand the tree back.** The longest time the main
thread was held up fell from 265 ms to about what this busy machine causes by
itself, for a tree that was ready 10 to 17% later. With the tree handed back,
picks stay synchronous and take under 1 µs back to back. Asking the worker for each pick
takes 10 to 11 µs back to back and about 50 µs at the pace of a pointer. It
does not even relieve the main thread: sending and receiving took it 5 to 8 µs
of processor time, and a pick about 1 µs. Every answer is the same to the bit.

Run it from anywhere in a checkout, with the tools that
[../wasm](../wasm/README.md) needs. It uses no npm packages, network, browser
or server:

```sh
python3 bench/bvh/worker/worker.py --smoke   # answers only, about 10 seconds
python3 bench/bvh/worker/worker.py           # about a minute
python3 -m unittest discover bench/bvh/worker
```

`-o FILE` keeps the samples as JSON, `--show FILE` prints its tables again,
`--turns` changes the number of samples and `--kern PATH` uses another
compiler. The results below took `--turns 8`, about two minutes.

## What is compared

| Arrangement | Build | Mesh | Picks |
| --- | --- | --- | --- |
| same | main thread | copied into the module | main thread, a call |
| clone | worker | structured clone, 13.0 MB | worker, a message each way |
| transfer | worker | transferred, and the main thread loses it | worker, a message each way |
| hand-back | worker | structured clone | main thread, a call |

For hand-back the worker transfers the used nodes and the triangles, 24.8 MB,
and the main thread copies them into a second instance of the module. That
works because the tree holds indices and no addresses.

[picker.mjs](picker.mjs) is the same code on either thread, around
[pick.kern](../wasm/pick.kern). [worker.mjs](worker.mjs) is the worker, and
[bench.mjs](bench.mjs) the main thread of one process.

## What is measured

Each sample is a fresh process, because a page builds once, with code that the
engine has only just met. The arrangements take turns. Times are wall clock.

- **Tree ready** runs from the mesh and the module's bytes in plain buffers on
  the main thread until that thread can ask for a pick. It includes starting
  the worker, compiling the module and every copy and message. **First
  answer** adds one pick.
- **Longest main-thread gap** is the longest time between two turns of the
  event loop until the first answer. A chain of `setImmediate` watches for it.
  *The same when idle* is the gap with no work for 300 ms just before: what
  the system does by itself.
- **One query** is a pointer ray on fronts only, from before the call or
  `postMessage` until the answer is in the main thread, with one on its way at
  a time. *Back to back* is 4,096 queries without a pause, when both threads
  stay awake. *Every 8 ms* is 128 queries at about the pace of a pointer, when
  both have gone to sleep. The percentiles are of each process, and the table
  has their medians.
- **Main-thread processor time** is for one query, back to back, without the
  clocks.

## What is checked

- First, everything that [../wasm](../wasm/README.md) checks: the tree and the
  answers of the wasm32 module equal the native ones, and 5,746 rays agree
  with testing every triangle.
- Then every process, timed or not, must leave the native tree and the native
  answers to all 55,936 rays on both sides, byte for byte.
- The first 4,096 rays are also asked one at a time, by message where that is
  the arrangement, on both sides. They, the first answer and the answers of
  the timed queries must equal the native ones too.
- The main thread's mesh must be gone after a transfer, and only then.

Any failure stops the run with exit status 1.

## Results

On an Apple M4 Pro, macOS arm64, Homebrew Clang 23.1.8 and Node 22.23.4, with 8
processes for each arrangement. **The machine was busy**, with a one-minute
load of 13 to 50 on 14 cores. Cells are medians, with the range in brackets.

| From the mesh to the first answer | Same thread | Worker, clone | Worker, transfer | Worker, hand-back |
| --- | ---: | ---: | ---: | ---: |
| tree ready | 265 ms (252 ms to 1.24 s) | 310 ms (280 ms to 1.38 s) | 291 ms (274 ms to 1.23 s) | 302 ms (280 ms to 1.48 s) |
| first answer | 265 ms (252 ms to 1.24 s) | 311 ms (281 ms to 1.43 s) | 292 ms (275 ms to 1.25 s) | 302 ms (281 ms to 1.48 s) |
| longest main-thread gap | 265 ms (252 ms to 1.24 s) | 7.93 ms (2.38 ms to 23.1 ms) | 2.38 ms (2.09 ms to 30.2 ms) | 8.78 ms (2.52 ms to 23.2 ms) |
| the same when idle | 5.8 ms (170 µs to 25.4 ms) | 7.08 ms (205 µs to 14.9 ms) | 970 µs (215 µs to 27.1 ms) | 6.93 ms (286 µs to 15.1 ms) |

In one of the 8 turns every arrangement took over 1.2 s, so the upper ends say
more about the machine than about the arrangements.

| Step | Thread | Same thread | Worker, clone | Worker, transfer | Worker, hand-back |
| --- | --- | ---: | ---: | ---: | ---: |
| start the worker | main |  | 2.23 ms | 2.02 ms | 1.99 ms |
| post the mesh | main |  | 422 µs | 42.3 µs | 399 µs |
| until the worker listens | between |  | 15.1 ms | 14.4 ms | 13.4 ms |
| the mesh arrives | between |  | 1.5 ms | 115 µs | 1.44 ms |
| compile, instantiate, reserve | either | 2.28 ms | 2.49 ms | 1.33 ms | 1.2 ms |
| copy the mesh into the module | either | 854 µs | 1.35 ms | 888 µs | 853 µs |
| build the tree | either | 261 ms | 289 ms | 273 ms | 278 ms |
| copy the tree out | worker |  |  |  | 2.11 ms |
| the reply arrives | between |  | 204 µs | 136 µs | 137 µs |
| open a module, copy the tree in | main |  |  |  | 3.2 ms |

| One query | Same thread | Worker, clone | Worker, transfer | Worker, hand-back |
| --- | ---: | ---: | ---: | ---: |
| back to back, median | 771 ns | 11 µs | 10.4 µs | 771 ns |
| back to back, 95% | 1.48 µs | 18.8 µs | 15.9 µs | 1.42 µs |
| back to back, 99% | 2.06 µs | 30.6 µs | 22.3 µs | 2.04 µs |
| every 8 ms, median | 5.83 µs | 49.7 µs | 55.7 µs | 9.17 µs |
| every 8 ms, 95% | 14 µs | 222 µs | 340 µs | 19.3 µs |
| every 8 ms, 99% | 25.3 µs | 2.67 ms | 2.21 ms | 29.2 µs |
| main-thread processor time | 650 ns | 8.39 µs | 5.42 µs | 1.11 µs |

| Median part of a round trip | Worker, clone, back to back | Worker, clone, every 8 ms | Worker, transfer, back to back | Worker, transfer, every 8 ms |
| --- | ---: | ---: | ---: | ---: |
| `postMessage` returns | 1.67 µs | 10.2 µs | 1.4 µs | 9.81 µs |
| the worker has the ray | 4.71 µs | 26.5 µs | 4.5 µs | 29.8 µs |
| the worker picks | 1.08 µs | 8.19 µs | 1.08 µs | 7.87 µs |
| the answer arrives | 5 µs | 13.6 µs | 4.79 µs | 16.5 µs |

[Every sample](m4-pro.json)

What stands out:

- **The stall goes away.** What is left on the main thread is about 2 ms to
  start the worker, 0.4 ms to clone the mesh, and for hand-back 3 ms to take
  the tree. In the quietest processes the longest gap was 2.1 to 2.5 ms in all
  three. The medians above those are mostly the machine's: idle gaps were as
  long.
- **The messages are cheap next to the build.** Cloning 13 MB takes about 2 ms
  on both sides together, and transferring it under 0.2 ms. Handing the tree
  back takes about 5 ms. Starting the worker, at 15 ms, costs more than any of
  them, and could be done before the mesh is there.
- **Transfer saves little.** It also takes away a mesh that a page needs to
  draw, and memory of a WebAssembly instance cannot be transferred at all. A
  mesh from there must be copied out first.
- **A query by message is slow for a pick, but not for a person.** About 50 µs
  is far below a frame. Its tail is long here, 2 to 3 ms at 99%, where a call
  took 25 to 29 µs. Code that needs the answer at once, or casts many rays in
  a frame, gains by hand-back.
- **Hand-back costs memory.** For a moment the tree is there three times: in
  the worker's module, on its way and in the main thread's module. Stop the
  worker once the tree has arrived. The main thread keeps 28.8 MB, and with
  the other two a worker keeps that and, in this benchmark, the 13.0 MB mesh.
- **The build itself is no faster.** Two runs with `node --no-liftoff`, which
  leaves out V8's quick first compiler, had the tree in 163 and 186 ms, so
  much of the first build is spent in that compiler's code. A page cannot
  choose this.

## Limits

- **Browsers differ.** A Web Worker loads its script by URL, has other startup
  costs and another message queue. A browser's main thread also lays out,
  paints and collects garbage. Its clocks are coarser, so single picks could
  not be timed like this. Safari has another engine, with other compiler
  tiers. Take the order of the costs from here, not their size.
- **It is one busy machine.** The load makes the tails and the gaps longer. The
  arrangements took turns, but 8 samples each do not rank clone, transfer and
  hand-back against each other.
- **The mesh is taken as given**, in f64 and world space, in buffers of its
  own. Making it from the demo's scene is main-thread work that no
  arrangement includes. The demo was not changed.
- **A busy worker answers late.** A query sent during the build would wait for
  it. None was, and no queries overlapped.
- **The heart beat keeps the main thread awake**, so replies during the build
  are noticed sooner than by a sleeping thread. It does not run while queries
  are timed.
- `SharedArrayBuffer`, which needs a cross-origin isolated page, and building
  a part at a time on the main thread were not tried.
