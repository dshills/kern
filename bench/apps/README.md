# Five applications, one output check

These tests time complete command-line programs. Each pair reads the same
input and produces byte-identical stdout on every run. A mismatch, timeout
or nonzero exit stops the comparison. The two implementations can still
agree on an incorrect answer. This checks the selected tasks only.

The **self-hosted compiler** built and timed these programs at
`b6e2464`. Medians include startup, execution and hashing stdout.

| Task | Kern median | Other program | Median |
| --- | ---: | --- | ---: |
| Sum column two across 100,000 rows | [kawk](../../examples/kawk/) 11.23 ms | awk | 55.77 ms |
| Select IDs from 50,000 JSON records | [kq](../../examples/kq/) 10.45 ms | jq | 35.80 ms |
| Print 885 numbered timeout lines, one worker | [krg](../../tools/krg/) 2.79 ms | ripgrep | 3.37 ms |
| Sort 100,000 lines bytewise | [ksort](../../examples/ksort/) 18.52 ms | sort | 21.89 ms |
| Inflate a 392,955-byte gzip stream | [kzip](../../examples/kzip/) 13.21 ms | gzip | 8.21 ms |

[Self-hosted samples and digests](m4-pro-selfhost.json) ·
[Earlier reference run](m4-pro.json) ·
[Compile times and edit latency](../../docs/reports/selfhost-benchmarks.md)

All five stdout digests match the earlier run. Compare tools **within**
a run. Host load and the benchmark driver changed between runs, and even
the system tools recorded different times.

Local Apple M4 Pro, macOS arm64, Darwin 27.2.0, Clang 23.1.8, ripgrep
16.0.0, jq 1.7.1-apple, awk 20200816, Apple gzip 487.40.2 and Apple sort
2.3 (201). The reports retain the local revision IDs from measurement.
The separate sorting and gzip studies below used the Go reference driver.
For both three-way studies, the default comparison revision
[`902e03d`](https://github.com/dshills/kern/tree/902e03db486d246e80e741a8599500ad66fc61ef)
contains the same previous ksort and kzip sources as the recorded
`9f2487d`. Each run builds both versions with the compiler in your checkout.
These exploratory samples were taken on a working machine without load
isolation. They do not establish a general language ranking.

Both search tools ran with `-j1 -n -H timeout log` on 100,000 rows.
The [12-workload search study](krg.md) also covers missing matches,
case folding, regular expressions and recursive searches. Its 21-round
timings come from a separate run with three executables.

## Sorting study

[ksort measurements](ksort-m4-pro.json) compare the previous example at
`9f2487d`, the optimized one and macOS sort. Both Kern versions use the
same release compiler. Times are median milliseconds from 12 rounds
after two warmups, rotating launch order. The driver checks output
after timing each command, including process startup and stdout capture.
The five-application table above uses a separate run with the updated code.

| Input | Previous ksort | Updated ksort | sort |
| --- | ---: | ---: | ---: |
| 100,000 log lines | 38.78 | 13.68 | 19.24 |
| Random keys | 27.73 | 12.32 | 17.97 |
| Ordered keys | 17.61 | 6.70 | 12.49 |
| Shared 96-byte prefix | 29.11 | 7.28 | 12.85 |
| Log with a 256 KiB ksort budget | 49.02 | 33.37 | 19.40 |

Only ksort is memory-limited in the last row. Byte sorting now partitions
line offsets in place. Numeric sorts and deeply nested partitions retain
heap sort. Run `python3 bench/apps/compare.py ksort` to reproduce or
`python3 bench/apps/check_sort.py dist/ksort` to check a built executable.

## Gzip study

[kzip measurements](kzip-m4-pro.json) use the same three-way timing
procedure as the sorting study. The driver verifies each decompression
against system gzip. For compression it inflates every result after timing
and checks that both Kern builds produced byte-identical archives.

| Input and operation | Previous kzip | Updated kzip | gzip |
| --- | ---: | ---: | ---: |
| Log, decompress | 14.75 | 8.70 | 4.13 |
| Log, compress | 36.91 | 16.83 | 17.26 |
| Random bytes, decompress | 8.53 | 4.55 | 3.09 |
| Random bytes, compress | 23.31 | 20.84 | 17.95 |
| Repeated text, decompress | 13.69 | 7.15 | 4.41 |
| Repeated text, compress | 17.03 | 12.45 | 11.98 |

Archive sizes vary by encoder. The 3,188,805-byte log compressed to 389,712
bytes with kzip and 392,955 with gzip. Three million bytes of repeated
`abc` compressed to 7,035 bytes with kzip and 2,944 with gzip.
Run `python3 bench/apps/compare.py kzip` to reproduce. Use
`python3 bench/apps/check_zip.py dist/kzip` to check a built executable
against zlib streams, overlapping copies, concatenated members and bad data.

## Reproduce

From the repository root with Python 3, Clang and the listed tools on
PATH, use the [self-hosted compiler](../../docs/getting-started.md#build-from-source).
The script creates fixtures in a temporary directory, sets the C locale
and uses the chosen compiler for both release builds and `kern bench`.

```sh
python3 bench/apps/run.py --compiler dist/bootstrap/kern-self > results.json
```

For an installed kit use `--compiler "$(command -v kern)"`. Omit
`--compiler` to build the Go reference driver and repeat the earlier
protocol. That option requires Go 1.25 or newer.

## Measure your own edit

Use trusted commands that are safe to repeat. Both programs run with the
current directory and environment. No shell is involved. Set --input=FILE
before -- to reopen a fixture on stdin for each invocation. Without it the
program receives EOF. Program arguments appear in the JSON report.

```sh
kern build --opt=release -o myawk examples/kawk/kawk.kern
printf 'oak 7\nelm 5\n' > sample.txt
kern bench --runs=10 --input=sample.txt -- ./myawk '{s += $2} END {print s}' --vs awk '{s += $2} END {print s}'
kern profile examples/gate/gate.kern
```

Each command gets an untimed warmup. Measured rounds alternate launch order.
The median includes process startup, execution and hashing stdout. Stderr is
discarded. Each invocation has a one-minute timeout. Omit --vs and its
command to measure one program across repeated runs.

Both drivers use the interpreter for `kern profile`. It leaves the program's
stdout intact and appends a JSON array to stderr ranked by basic block
visits. These are dynamic counts of user code. Intrinsics and separate
library bodies are excluded. Debug keeps call boundaries. Release inlining
can charge work to the caller. A hot block is a place to investigate, not
a measurement of CPU time or allocated bytes.
