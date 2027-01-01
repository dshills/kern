# Building the picking tree in a Web Worker

[The worker benchmark](../worker/README.md) moved the build of the picking
tree of the [City Block Study](../../../examples/web-graphics/block-study/README.md)
off the main thread in Node. This repeats it in desktop Chrome, with a real
page, a real Web Worker and animation frames. The mesh, the rays, the wasm32
module and the worker's source are the same.

**Build in the worker, then hand the tree back.** Building on the main thread
stopped the animation for 272 to 316 ms, once in every run. With any of the
three worker arrangements no frame was late in 24 runs, and the longest gap
between frames was that of an idle page. The tree was ready after about the
same time, 280 to 289 ms at the median. With the tree handed back, a pick
stays a call of about 0.6 µs, where asking the worker takes about 13 µs. Every
answer is the same to the bit.

It needs the tools of [../wasm](../wasm/README.md), desktop Chrome and the
locked npm packages of the web graphics tests. After that it uses no network
and no server:

```sh
npm --prefix examples/web-graphics ci             # once
python3 bench/bvh/browser/browser.py --smoke      # answers only, about 15 seconds
python3 bench/bvh/browser/browser.py              # about a minute
python3 -m unittest discover bench/bvh/browser
```

`-o FILE` keeps the samples as JSON, `--show FILE` prints its tables again,
`--turns` changes the number of samples and `--kern PATH` uses another
compiler. `CHROME_BIN` or `CHROME_CHANNEL` choose another Chrome. The results
below took `--turns 8`, about two minutes. Run nothing else meanwhile.

## What is compared

| Arrangement | Build | Mesh | Picks |
| --- | --- | --- | --- |
| same | main thread | copied into the module | main thread, a call |
| clone | worker | structured clone, 13.0 MB | worker, a message each way |
| transfer | worker | transferred, and the page loses it | worker, a message each way |
| hand-back | worker | structured clone | main thread, a call |

For hand-back the worker transfers the used nodes and the triangles, 24.8 MB,
and the page copies them into a second instance of the module.

[chrome.mjs](chrome.mjs) starts Chrome with the
[harness of the web graphics tests](../../../examples/web-graphics/test/launch.mjs)
and opens one page from its `file:` URL, offline. Any request but for the page
and its own worker ends the run. The page gets the module and the mesh through
file inputs, because a `file:` page may not fetch.

[bundle.mjs](bundle.mjs) makes that page from [page.mjs](page.mjs), the main
thread, and [../worker/worker.mjs](../worker/worker.mjs). A `file:` page may
start no worker from another file either, so the page carries the worker's
source and starts it from a Blob. The source is the one Node runs: only its
[message port](port.mjs) and its [clock](clock.mjs) are replaced.

## What is measured

Each sample is a fresh Chrome, because a page builds once, and because pages
of one process can share compiled WebAssembly. Samples run one at a time and
the arrangements take turns. Times are wall clock.

- **Tree ready** runs from the mesh and the module's bytes in plain buffers on
  the main thread until that thread can ask for a pick. It includes starting
  the worker, compiling the module and every copy and message. **First
  answer** adds one pick.
- **Gaps between frames** are between the starts of two `requestAnimationFrame`
  callbacks in a row, from the last before the work to the first after the
  first answer. The work starts just after a frame. Each callback also moves a
  small square, so that there is something to present.
- **When idle** is the same for 60 gaps of the same page, just before.
- A **late frame** comes after more than 1.5 usual gaps.
- **Steps on the main thread** add up those that the table below gives to
  *main*, or all three of *same*. Dispatching the reply is not in it.
- **One query** is a pointer ray on fronts only, with one on its way at a
  time. The clock is too coarse for a single one, so a round of 8,192 is timed
  whole. The table has the middle of 4 rounds in each process.

## What is checked

- First, everything that [../wasm](../wasm/README.md) checks: the tree and the
  answers of the wasm32 module equal the native ones, and 5,746 rays agree
  with testing every triangle.
- Then every Chrome, timed or not, must leave the native tree and the native
  answers to all 55,936 rays on both sides, byte for byte. These bytes leave
  the page and the code of the Node benchmark compares them.
- The first 4,096 rays are also asked one at a time, by message where that is
  the arrangement, on both sides. They, the first answer and the answers of
  the timed queries must equal the native ones too.
- The page's mesh must be gone after a transfer, and only then.

Any failure, also an error in the page or its worker, stops the run with exit
status 1.

## Results

On an Apple M4 Pro, macOS arm64, Homebrew Clang 23.1.8 and headless Chrome
159.0.8154.113, with 8 processes for each arrangement. **The machine was
busy**, with a one-minute load of 12 to 20 on 14 cores. Cells are medians,
with the range in brackets.

| From the mesh to the first answer | Same thread | Worker, clone | Worker, transfer | Worker, hand-back |
| --- | ---: | ---: | ---: | ---: |
| tree ready | 287 ms (271 ms to 315 ms) | 280 ms (274 ms to 324 ms) | 280 ms (270 ms to 296 ms) | 289 ms (279 ms to 343 ms) |
| first answer | 288 ms (272 ms to 315 ms) | 281 ms (275 ms to 325 ms) | 281 ms (271 ms to 298 ms) | 289 ms (279 ms to 343 ms) |
| longest gap between frames | 288 ms (272 ms to 316 ms) | 18.3 ms (16.8 ms to 18.6 ms) | 18 ms (16.8 ms to 18.6 ms) | 17.7 ms (16.8 ms to 18.6 ms) |
| the same when idle | 18.6 ms (16.8 ms to 18.8 ms) | 18.7 ms (16.8 ms to 18.9 ms) | 18.4 ms (17.3 ms to 18.6 ms) | 18.4 ms (16.8 ms to 18.8 ms) |
| usual gap when idle | 16.7 ms (16.7 ms to 16.7 ms) | 16.7 ms (16.7 ms to 16.7 ms) | 16.7 ms (16.7 ms to 16.7 ms) | 16.7 ms (16.6 ms to 16.7 ms) |
| frames until the answer | 0 (0 to 0) | 16.5 (16 to 19) | 16 (16 to 17) | 17 (16 to 20) |
| late frames | 1 (1 to 1) | 0 (0 to 0) | 0 (0 to 0) | 0 (0 to 0) |
| steps on the main thread | 287 ms (271 ms to 315 ms) | 2.05 ms (1.9 ms to 4.3 ms) | 500 µs (400 µs to 3.4 ms) | 5.25 ms (4.4 ms to 12.5 ms) |

| Step | Thread | Same thread | Worker, clone | Worker, transfer | Worker, hand-back |
| --- | --- | ---: | ---: | ---: | ---: |
| start the worker | main |  | 500 µs | 400 µs | 550 µs |
| post the mesh | main |  | 1.55 ms | 100 µs | 2 ms |
| until the worker listens | between |  | 1.6 ms | 2.1 ms | 2.2 ms |
| the mesh arrives | between |  | 900 µs | 100 µs | 1.25 ms |
| compile, instantiate, reserve | either | 1.45 ms | 800 µs | 800 µs | 900 µs |
| copy the mesh into the module | either | 1.45 ms | 800 µs | 900 µs | 1.05 ms |
| build the tree | either | 283 ms | 273 ms | 276 ms | 276 ms |
| copy the tree out | worker |  |  |  | 1.5 ms |
| the reply arrives | between |  | 100 µs | 150 µs | 300 µs |
| open a module, copy the tree in | main |  |  |  | 2.45 ms |

| One query | Same thread | Worker, clone | Worker, transfer | Worker, hand-back |
| --- | ---: | ---: | ---: | ---: |
| back to back, mean of a round | 662 ns (623 ns to 732 ns) | 13 µs (12.5 µs to 13.8 µs) | 12.8 µs (11.9 µs to 14.1 µs) | 638 ns (616 ns to 690 ns) |

[Every sample](m4-pro.json)

What stands out:

- **The freeze goes away completely.** In every worker run the longest gap was
  within 2 ms of the longest of the same page when idle. On the main thread
  the build swallowed about 16 frames.
- **The worker costs no time that shows.** The medians are within 10 ms of each
  other and the ranges overlap. Starting the worker took about 2 ms, where
  Node took about 15 ms.
- **Hand-back costs the page about 5 ms** in all, in two parts: 2.5 ms to start
  the worker and clone the mesh, and 2.5 ms to take the tree. The worst run had
  12.5 ms. That fits in a frame at 60 Hz, but a page that already needs most
  of its frame for drawing could miss one.
- **Transfer saves the page 1.5 to 2 ms**, and takes away a mesh that it needs
  to draw.
- **A query by message takes 20 times as long as a call**, but 13 µs is far
  below a frame. Hand-back is for code that needs the answer at once, or casts
  many rays in a frame.

## Limits

- **Only headless desktop Chrome was measured**, at 60 Hz. No window, no other
  browser and no phone. Safari and Firefox have other engines and other
  compiler tiers.
- **A frame here is a callback, not a picture on a screen.** The page draws
  next to nothing. The City Block Study's own rendering was not running, and
  the demo was not changed. Its frames leave less room for the 5 ms.
- **The clock has steps of 0.1 ms**, since a `file:` page is not cross-origin
  isolated. Steps of a few 100 µs are rough. The worker's clock can be off by
  a step or two as well, so times *between* the threads are rougher still. A
  time out of order is moved to its neighbour, and more than 1 ms ends the
  run. *Tree ready*, *first answer* and the frames use the page's clock alone.
- **The latency of single queries was not measured**, nor queries at the pace
  of a pointer, when both threads have gone to sleep. In Node those took
  longer than back to back.
- **It is one busy machine**, and 8 samples do not rank the arrangements'
  *tree ready* against each other.
- **The mesh is taken as given**, in buffers of its own. Making it from the
  demo's scene is main-thread work that no arrangement includes.
- **A page from a server differs.** It would load the worker by URL, and its
  content security policy may forbid one from a Blob.
