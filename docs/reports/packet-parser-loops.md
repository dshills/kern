# Packet parsing with whole-word loop bounds

29 December 2026. The [earlier investigation](packet-parser-gap.md)
identified the checksum loop as the largest source of the throughput gap.
The [ordinary Kern parser](../../bench/kern/packet_parser/packet_parser.kern)
still uses the same checked reads, handles the odd final byte separately
and samples latency on the same operations.

## What the compiler can prove

When `i` is even, `i + 1 < n` is equivalent to `i < (n & ~1)`.
The second expression gives LLVM the end of the last complete word,
including when the slice is empty. The same reasoning works for any
power-of-two group size `S` and an index that is a multiple of `S`.

The [release pass](../../compiler/opt/loop_bounds.go) first lets the
bounds prover use the original condition. It then changes the comparison
for `i + (S - 1) < n` or `i + S <= n` if every initialization and increment
preserves alignment. An unknown assignment or an alias disqualifies the
index. The original checked addition stays in place. For example, an
aligned index of `2^64 - 2` still traps on `i + 2`.

On hosted x86-64, the [LLVM backend](../../compiler/opt/word_sum.go)
also recognizes a straight-line wrapping sum of big-endian 16-bit words
from a byte view into a 32-bit accumulator. For views of at least 32 bytes
it asks LLVM to vectorize eight words at a time before unrolling. Smaller
inputs keep the ordinary loop. The compiler leaves checked accumulators
and reads with outstanding bounds checks alone. No target-specific hint
is applied to ARM.

## Correctness checks

The [execution fixture](../../tests/run/word_sum.kern) exercises 259 prefix
lengths starting one byte into a buffer, with an accumulator close to
overflow. The Linux release executable also matched an independent
byte-by-byte calculation for every prefix. The [optimizer tests](../../compiler/opt/loop_bounds_test.go)
compare the interpreter before and after optimization, including odd
starts, variable assignments, aliases and overflow. The [backend tests](../../compiler/backend/llvm/loops_test.go)
check target selection, distinct loop IDs and repeatable code generation.

## M1 Pro

The strict-bound change alone raised mean throughput from 58.37 to
63.12 million packets/s. Across 60 alternating pairs the geometric mean
of the ratios was **1.0814×** (95% interval 1.0684–1.0945). Median p99
latency stayed at 42 ns. Every run reported 10 million operations and
checksum `9459311143157445824`. Round-start load ranged from 2.14 to 2.29.

Both compilers were built from `6b0955b` with Apple Clang 21.0.0 for
native code generation. This test preceded the additional inclusive-bound
case. The parser uses the strict form.

## Linux x86-64

On a Ryzen 7 9800X3D running Ubuntu 24.04.4, both compilers used Ubuntu
Clang 18.1.3. This differs from the repository pin of 23.1.4. The baseline
was `617bb9a`. The updated compiler included both loop changes. The same
parser source was used in both release builds.

The follow-up rotated six executables through 60 rounds, reversing each
ordering on its second use. Each binary ran in each position ten times.
Round-start load was 1.53–1.88. All 360 runs agreed on the operation count
and checksum. The throughput column is the arithmetic mean. Ratios are
geometric means of paired measurements with 95% Student intervals in log
space.

| Release binary | Million packets/s | Updated Kern / row |
| --- | ---: | ---: |
| Updated Kern | 184.48 | 1.000 |
| Original Kern | 124.05 | **1.487 [1.485, 1.490]** |
| C (Clang 18.1.3) | 76.24 | 2.420 [2.415, 2.424] |
| Rust 1.99.0 | 159.84 | 1.154 [1.152, 1.156] |
| Blood 0.0.26 | 192.50 | 0.958 [0.956, 0.960] |
| Rattle `3237c1496bb7` | 90.10 | 2.047 [2.044, 2.051] |

A separate ten-round run of the full suite put the standard parser at
183.4 million packets/s, ahead of the explicit SIMD variant at 170.2.
The standard parser exceeded the 90% Rust target in both experiments.

## Where the change costs time

An isolated wrapping sum over an unaligned view is sensitive to whether
LLVM knows the length. In 16 alternating pairs per case, a fixed 32-byte
sum ran at **0.947×** baseline (95% interval 0.907–0.988). Varying the
length from 32 to 47 bytes gave 1.034×. Varying 8–23 or 16–31 bytes lost
about 1.5%. Fixed 64-byte and 1,024-byte sums gained 38% and 42%.
The full parser also decodes the header, validates lengths, handles the
trailing byte and folds the checksum. Its speedup does not generalize to
every byte loop.
