# Frustum culling over a city

A camera flies one lap through a city of 100,400 instanced boxes. Each frame
finds the visible ones twice: by testing every box with `std/frustum`, and with
the hierarchy of `std/cull`. Here `std/cull` is about 11 times as fast and gives
exactly the same ids.

## Run

From the checkout root, with an installed `kern`:

```sh
export KERN_ROOT="$PWD"
kern build --opt=release -o /tmp/frustum bench/frustum/city.kern
/tmp/frustum
(cd bench/frustum && kern test --human)
```

The benchmark and the tests each take about five seconds.

## Results

Apple M4 Pro, macOS arm64, release build.

| Per frame | Every box | `std/cull` |
| --- | ---: | ---: |
| Median time | 2,999 µs | 264 µs |
| Fastest time | 2,448 µs | 167 µs |
| Group tests | 0 | 1,754 |
| Box tests | 100,400 | 3,256 |
| Visible boxes | 9,786 | 9,786 |

The median paired speedup was 11.39× over 15 rounds, with a low of 2.94×.
Building the 25,099 nodes took 2.68 ms at the median.

## Method

- The city is 64 × 64 cells of 32 m from a fixed seed: towers with rooftop
  plant, trees, lamps and cars, with one cell in ten a park. Cells are in Morton
  order, so neighbors in the slice are neighbors in space. `std/cull` relies on
  that order for speed, and an unordered scene would gain less.
- The camera makes 96 frames of an ellipse between 5 and 85 m up, with a 60°
  field of view, 16:9, and a far plane at 650 m.
- Before any timing, every frame's ids are compared one by one, in order. A
  difference ends the run with exit status 1.
- Each round times a whole lap of both ways, alternating which goes first. The
  first round is a warmup. Buffers are allocated beforehand.
- Output is `name,value` lines. Counters are means per frame, rounded down, and
  `speedup_percent` is 100 × scalar / cull within a round.

Only CPU culling is measured, not drawing or refitting of moved boxes.
