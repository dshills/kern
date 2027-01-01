# Sweeps inside a wasm32 module

The [native benchmark](../README.md) asks what a taper costs in
[`std/sweep`](../../../std/sweep.kern). Spline Flight runs as WebAssembly, so
this asks the same inside a wasm32 module: the same shapes, the same six ways
of sweeping, and the same source compiled both ways.

**Use the simplest sweep that fits.** For the same uniform taper, supplying
two scales per station took 22–27% more CPU time in wasm32 and 37–40% more
in native Kern. When the shape needs independent scales, the warmed wasm32
sweep came within 2% of native time on all three shapes.

Run it from the checkout root, with Go, Clang with a WebAssembly backend,
`wasm-ld`, Python 3 and a Node that has `process.threadCpuUsage`, such as
22.23.4. It needs no npm packages, network, browser or server:

```sh
python3 bench/sweep/wasm/sweeping_wasm.py --smoke   # answers only, a few seconds
python3 bench/sweep/wasm/sweeping_wasm.py           # about a minute
python3 -m unittest discover bench/sweep/wasm
```

`-o FILE` keeps every sample as JSON, and `--show FILE` prints its tables
again. `--turns`, `--rounds`, `--calls` and `--firsts` change the number of
samples, and `--kern PATH` uses another compiler.

## What is measured

The shapes are the rib, the deck and the rail of the native benchmark, with 37,
144 and 144 stations and 8, 6 and 4 corners. Its README describes them, the
tapers, and the memory that a sweep needs, which is the same here.

[mesh.kern](mesh.kern) is the whole library. It calls the three functions on
memory that the caller holds, since a wasm32 library has no heap.
[mesh.mjs](mesh.mjs) runs it through the
[reference host](../../../examples/wasm64/host.mjs).
[native.kern](native.kern) is the same file compiled into a program, together
with [`../sweeping.kern`](../sweeping.kern) for the shapes, the checks and the
clock. It makes the frames and scales, and writes them to the one file that
both engines read.

A sample is the processor time of the thread for 200 calls in a row, after one
that is not timed. The loop runs inside the module. Each engine gets 10
processes for each shape, taking turns, with 6 rounds in each. In a round the
six ways run one after the other, each taking every place once. In Node, 400
calls of each way and two pauses come first, so that the engine's optimized
code is what is timed.

*wasm32 / native* compares the medians of two processes in the same turn.
*Time / plain* and the last table compare samples in the same round. All show
the median and the quartiles.

*First call* is the first call into a new module, from 6 processes for each
way. It includes what the engine compiles during the call, on that thread, but
not reading and creating the module.

## What is checked

Before any timing, for each shape and each way:

- The native program runs every check of `../sweeping.kern`: sizes, positions,
  normals, triangles, refusals, and equal meshes from equal scales. The mesh of
  `mesh.kern` must then equal the one that passed.
- The mesh of the wasm32 module, built for release and for debug, must equal
  the native one byte for byte: positions, normals, texture coordinates and
  indices. Each list has room for one element more, which must stay as it was.
- In both engines, one element less in any list must be refused by name, with
  nothing written.

Each timed sample, and each first call, must make the same bytes again. Any
failure stops the run with exit status 1. No speed is ever a failure.

Both engines get the same frames, so this does not compare how they make a path.

## Results

Measured on an Apple M4 Pro running macOS arm64 with Homebrew Clang 23.1.8
and Node 26.15.1 at `cf58e2f3` plus this directory. One-minute load ranged
from 13.5 to 16.2. Every sample is in [m4-pro.json](m4-pro.json).

| Shape | Sweep | Native | wasm32 | wasm32 / native | First call, wasm32 |
| --- | --- | ---: | ---: | ---: | ---: |
| rib | `sweep_into` | 7.68 µs | 7.38 µs | 0.96x (0.95 to 0.96) | 1.01 ms |
| rib | `sweep_scaled_into`, scales of 1 | 8.4 µs | 9.96 µs | 1.18x (1.17 to 1.19) | 1.05 ms |
| rib | `sweep_scaled_xy_into`, scales of 1 | 22.2 µs | 22.7 µs | 1.05x (1.02 to 1.05) | 1.09 ms |
| rib | `sweep_scaled_into`, taper | 16.1 µs | 18.6 µs | 1.16x (1.15 to 1.16) | 1.06 ms |
| rib | `sweep_scaled_xy_into`, same taper | 22.2 µs | 22.7 µs | 1.02x (1.01 to 1.03) | 1.1 ms |
| rib | `sweep_scaled_xy_into`, taper per axis | 22.2 µs | 22.5 µs | 1.01x (1.00 to 1.01) | 1.07 ms |
| deck | `sweep_into` | 30.1 µs | 31 µs | 1.03x (1.03 to 1.04) | 951 µs |
| deck | `sweep_scaled_into`, scales of 1 | 31.4 µs | 39.2 µs | 1.25x (1.25 to 1.26) | 1.03 ms |
| deck | `sweep_scaled_xy_into`, scales of 1 | 64 µs | 62.5 µs | 0.98x (0.97 to 0.98) | 1.06 ms |
| deck | `sweep_scaled_into`, taper | 46.8 µs | 50.5 µs | 1.08x (1.08 to 1.09) | 1.02 ms |
| deck | `sweep_scaled_xy_into`, same taper | 63.9 µs | 62.3 µs | 0.98x (0.97 to 0.98) | 1.07 ms |
| deck | `sweep_scaled_xy_into`, taper per axis | 63.9 µs | 62.4 µs | 0.98x (0.97 to 0.98) | 1.06 ms |
| rail | `sweep_into` | 20.3 µs | 21.2 µs | 1.04x (1.04 to 1.05) | 944 µs |
| rail | `sweep_scaled_into`, scales of 1 | 21.4 µs | 26.6 µs | 1.24x (1.23 to 1.25) | 972 µs |
| rail | `sweep_scaled_xy_into`, scales of 1 | 44.1 µs | 43.4 µs | 0.98x (0.98 to 0.98) | 1.05 ms |
| rail | `sweep_scaled_into`, taper | 31.6 µs | 34.4 µs | 1.07x (1.06 to 1.09) | 986 µs |
| rail | `sweep_scaled_xy_into`, same taper | 44.1 µs | 43.4 µs | 0.98x (0.98 to 0.98) | 1.01 ms |
| rail | `sweep_scaled_xy_into`, taper per axis | 44.1 µs | 43.4 µs | 0.98x (0.98 to 0.98) | 1.06 ms |

| Shape | Sweep | Time / plain, native | Time / plain, wasm32 |
| --- | --- | ---: | ---: |
| rib | `sweep_scaled_into`, scales of 1 | 1.09x (1.09 to 1.10) | 1.36x (1.34 to 1.37) |
| rib | `sweep_scaled_xy_into`, scales of 1 | 2.89x (2.87 to 2.91) | 3.03x (2.81 to 3.05) |
| rib | `sweep_scaled_into`, taper | 2.11x (2.09 to 2.12) | 2.46x (2.33 to 2.49) |
| rib | `sweep_scaled_xy_into`, same taper | 2.89x (2.87 to 2.91) | 3.03x (2.91 to 3.05) |
| rib | `sweep_scaled_xy_into`, taper per axis | 2.90x (2.88 to 2.90) | 3.03x (3.00 to 3.05) |
| deck | `sweep_scaled_into`, scales of 1 | 1.05x (1.04 to 1.05) | 1.26x (1.25 to 1.27) |
| deck | `sweep_scaled_xy_into`, scales of 1 | 2.13x (2.12 to 2.13) | 2.02x (1.98 to 2.03) |
| deck | `sweep_scaled_into`, taper | 1.56x (1.55 to 1.56) | 1.63x (1.61 to 1.64) |
| deck | `sweep_scaled_xy_into`, same taper | 2.13x (2.12 to 2.13) | 2.01x (1.97 to 2.02) |
| deck | `sweep_scaled_xy_into`, taper per axis | 2.13x (2.12 to 2.13) | 2.01x (1.98 to 2.03) |
| rail | `sweep_scaled_into`, scales of 1 | 1.05x (1.05 to 1.06) | 1.26x (1.24 to 1.27) |
| rail | `sweep_scaled_xy_into`, scales of 1 | 2.18x (2.17 to 2.19) | 2.05x (2.01 to 2.07) |
| rail | `sweep_scaled_into`, taper | 1.56x (1.56 to 1.57) | 1.60x (1.57 to 1.63) |
| rail | `sweep_scaled_xy_into`, same taper | 2.18x (2.17 to 2.19) | 2.05x (2.01 to 2.06) |
| rail | `sweep_scaled_xy_into`, taper per axis | 2.18x (2.17 to 2.19) | 2.05x (2.01 to 2.07) |

| Same taper: per axis / uniform | Native | wasm32 |
| --- | ---: | ---: |
| rib | 1.37x (1.37 to 1.38) | 1.22x (1.21 to 1.23) |
| deck | 1.37x (1.36 to 1.37) | 1.23x (1.22 to 1.23) |
| rail | 1.40x (1.39 to 1.40) | 1.27x (1.26 to 1.29) |


For a deck with independent tapers, the first wasm32 call took 1.06 ms.
Once warm, the same sweep took 62.4 µs. The first call across all cases
ranged from 0.94 to 1.10 ms. This benchmark does not separate compilation
from execution during that call.

## Limits

- This is Node's V8 on one machine. Safari, Firefox and a real page were not
  tried.
- Spline Flight's own module was not timed. It has other code around its
  sweeps, and may be compiled differently.
- The module is 42,104 bytes, with all three sweeps and the refusals. Its memory
  starts at 1.1 MB for its own stack and data.
