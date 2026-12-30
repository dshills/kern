# Kern krg and Rust ripgrep

[krg 0.1](../../tools/krg/) and [ripgrep 16.0.0](https://github.com/BurntSushi/ripgrep)
searched the same generated logs and the same Kern source snapshot.
The final build had a lower median on five of twelve tasks, including both
eight-worker repository searches. The full-line regex remains the largest
gap at 2.39 times the Rust median.

## Results after each change

Median wall times in milliseconds. Each Kern column includes the preceding
changes. The last column is the paired Rust measurement from phase 4.
[All four comparisons](#optimization-runs) include their own Rust samples.

| Task | Original | 1 Prefix | 2 ASCII | 3 Walk | 4 Final | Rust |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Small log, numbered lines | 4.96 | 5.23 | 5.12 | 4.93 | 4.20 | 4.74 |
| Rare literal | 23.99 | 24.17 | 23.89 | 23.49 | 9.94 | 9.01 |
| Missing literal | 10.33 | 10.63 | 10.57 | 10.34 | 9.49 | 8.86 |
| Common literal | 36.07 | 36.90 | 37.47 | 36.06 | 35.48 | 34.87 |
| Ignore ASCII case | 84.99 | 84.93 | 15.63 | 15.57 | 10.91 | 13.09 |
| Sparse regex | 82.00 | 26.75 | 25.90 | 25.83 | 11.68 | 9.68 |
| Full-line regex | 24.45 | 24.47 | 23.21 | 23.48 | 23.75 | 9.93 |
| List files | 25.77 | 27.77 | 25.28 | 12.26 | 12.23 | 12.94 |
| Literal, 1 worker | 43.15 | 51.88 | 42.96 | 43.19 | 40.65 | 34.20 |
| Literal, 8 workers | 34.96 | 39.54 | 35.19 | 21.30 | 21.33 | 23.45 |
| Regex, 1 worker | 45.85 | 49.44 | 44.79 | 44.58 | 42.47 | 34.28 |
| Regex, 8 workers | 35.42 | 38.14 | 35.97 | 20.89 | 20.87 | 24.33 |

The 51.6 MB log contains 14,160 timeouts. Searching for these lines with
ASCII case folding was 7.8× faster than in the original build.
The sparse regex was 7.0× faster. Both benefit from reducing how
often a whole line reaches the regex engine. The full-line expression
requires matching every row, so these filters offer little help there.
The next place to profile is the regex engine on dense matches.

## Original baseline at `dc3579a`

Each ratio divides Kern time by Rust time. A ratio of 2 means `krg` took
twice as long. Results count selected lines, or paths for `--files`.

| Task | Results | Kern ms | Rust ms | Ratio |
| --- | ---: | ---: | ---: | ---: |
| Print numbered timeout lines, small log | 885 | 4.963 | 4.695 | 1.06× |
| Count `timeout`, large log | 14,160 | 23.993 | 9.288 | 2.58× |
| Count `unknown`, large log | 0 | 10.330 | 9.090 | 1.14× |
| Count `complete`, large log | 1,585,840 | 36.071 | 36.005 | 1.00× |
| Count `TIMEOUT` ignoring case, large log | 14,160 | 84.991 | 13.341 | 6.37× |
| Count `timeout record-[0-9]{6}`, large log | 14,160 | 82.001 | 9.638 | 8.51× |
| Count full-line event regex, small log | 100,000 | 24.451 | 10.046 | 2.43× |
| List repository files, 8 workers requested | 4,054 | 25.766 | 12.901 | 2.00× |
| Find literal `io.` in Kern, 1 worker | 1,382 | 43.151 | 34.859 | 1.24× |
| Find literal `io.` in Kern, 8 workers | 1,382 | 34.963 | 23.957 | 1.46× |
| Find function names by regex in Kern, 1 worker | 107 | 45.854 | 34.683 | 1.32× |
| Find function names by regex in Kern, 8 workers | 107 | 35.415 | 23.582 | 1.50× |

[Raw timings, arguments, output digests and tool versions](krg-m4-pro.json)

## Observations from the original baseline

Three searches select the same 14,160 rows in the large log. Switching
from `timeout` to the case-insensitive version or the regex more than
triples Kern's elapsed time. Both disable the [literal prefilter](../../tools/krg/pattern.kern)
that lets the [scanner](../../tools/krg/scan.kern) skip groups of lines.
A useful next experiment would extract a guaranteed literal prefix from
simple regexes, then run the existing matcher on candidate lines. Profiling
would help separate the cost of finding candidates from matching them.

With eight workers, the recursive regex took 23% less time in Kern and
32% less in ripgrep than with one worker. The original Kern build parallelized file searches
but walked directories serially, including for `--files`. File listing alone
costs nearly 26 ms here. Listing and searching do different work, so their
times cannot be subtracted to isolate matching cost.

## Reproduce

From the repository root with Git, tar, Python 3, Go, Clang and ripgrep
on PATH, run the [driver](krg.py) against a trusted commit.

```sh
python3 bench/apps/krg.py --rev dc3579a --runs 20 > krg-results.json
```

Omitting `--rev` builds and searches HEAD. The driver extracts a temporary
Git archive, builds the reference compiler and compiles `krg` in release
mode. It creates an empty Git marker for ignore discovery. Local edits,
untracked files and build products stay outside the measured tree.
The small log uses the [existing application fixture](run.py) of 100,000
rows (3,188,805 bytes). The large log extends it to 1,600,000 rows
(51,620,890 bytes). Every 113th row contains `timeout`.

The recorded run used an Apple M4 Pro on macOS arm64, Clang 23.1.8 and
Homebrew ripgrep. Each program got two warmups and 20 measured runs per
case. Rounds interleaved workloads and alternated which program ran first
within each pair. Timings include process startup and capture of stdout
through a pipe. The driver compares stdout and exit status after timing
every run, sorting recursive results by whole line to allow for worker
order. It accepts status 1 for the absent literal. All 528 invocations
passed. Count cases check counts only.

These are warm-cache CLI measurements on a working machine. Startup
can dominate short runs. Small differences may reflect host load. The
results describe these builds and inputs only.

## Optimization runs

To compare a local build against the same search corpus, check out the
desired build revision and run `python3 bench/apps/krg.py --local --rev dc3579a`.
Each report includes the hashes of the working tree's Kern project inputs
and stage 0 pin. All phases use the baseline workloads, warmups and sample
count. The raw files include a fresh ripgrep run for every comparison.

1. [Required regex prefixes](krg-phases/1-prefix.json) reduced the sparse
   regex median from 82.00 to 26.75 ms. Rust took 10.18 ms. The full-line
   expression starts with a character class, so it has no literal prefix.
2. [ASCII case folding](krg-phases/2-ascii.json) reduced the case-insensitive
   median from 84.93 to 15.63 ms. Rust took 13.15 ms. The filter tests eight
   candidate positions together and verifies each possible match bytewise.
3. [Parallel traversal](krg-phases/3-walk.json) reduced the listing median
   from 25.28 to 12.26 ms. With eight workers the literal and regex searches
   took 21.30 and 20.89 ms, versus 23.60 and 23.81 ms for Rust. The serial
   searches remained slower than Rust. This phase shares directory jobs
   and file jobs on the same bounded queue.
4. [Batched literal scanning](krg-phases/4-literal.json) reduced the sparse
   literal median from 23.49 to 9.94 ms. Rust took 9.01 ms. Exact and
   case-insensitive searches now share a filter that checks two positions
   of the prefix at 32 possible starting offsets. It also batches NUL
   detection and waits for two nearby candidates before switching a block
   to line-by-line scanning.
