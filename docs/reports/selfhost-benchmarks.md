# Kern checking its own source

[Compiler comparisons](../benchmarks.md#comparing-the-compilers) · [Build the compiler](../self-hosting.md) · [Earlier edit studies](dev.md)

On 31 December 2026, we changed one number in Kern's own development
loop. The self-hosted compiler checked the edit in **18.72 ms** with a
session open and **120.43 ms** in a new process. The median fresh check
took 6.43 times as long. That gap matters to an editor or coding agent
that asks for feedback after every change.

Clean builds tell a different story. On a generated 20,304-line program,
the self-hosted compiler finished checking first, but the Go reference
compiler produced the release executable in **410 ms** against **17.45 s**.
We timed whole commands. These measurements cannot isolate which compiler
phase accounts for the difference.

Both drivers and all the measured Kern sources came from
[`b6e2464`](https://github.com/dshills/kern/tree/b6e2464143b1cdda479cd54a43df9870a4db04e0).
We used an Apple M4 Pro running macOS 27.2.1 arm64, Homebrew Clang 23.1.8,
Go 1.27.5 and a fresh stage 3 compiler. The rebuild produced identical
LLVM and matching stage 2 and 3 executables. All 132 compiler tests
passed with zero live allocations. These are local development builds
on a working machine without load isolation. The earlier
[six-language comparison](m1-pro-2026-12-29/README.md) used a different
compiler revision and an M1 Pro.

## Edit one function

![Median time for a fresh check, a persistent edit and an unchanged repeat.](../images/bench-selfhost.svg)

| Self-hosted project | Fresh process | After edit | Repeat unchanged | Syntax trees reused after edit |
| --- | ---: | ---: | ---: | ---: |
| Compiler | 120.43 ms | 18.72 ms | 5.70 ms | 246 |
| Stack tests | 6.21 ms | 0.64 ms | 0.21 ms | 4 |

The [driver](../../bench/dev/selfhost.py) edits disposable copies.
It alternates the delay in [`resolve.run_dev`](../../selfhost/resolve/dev.kern)
between 25 and 26 and the expected product in
[`app.test_product`](../../examples/testing/app_test.kern) between 12 and 13.
Both versions must pass type checking. The changed assertion would fail
if executed. This experiment runs no tests.

After one warmup per mode, each of [16 rounds per project](dev/m4pro-selfhost-rc1.csv)
compares a fresh `kern check` with a `check` request to `kern dev --stdio`.
The fresh process goes first in odd rounds and last in even rounds.
The persistent session also receives an unchanged request after every
edit. Times include startup for the fresh process and the stdin/stdout
round trip for the running session. They exclude the file write and
JSON decoding. Changes to signatures or imports may need more work.

## Build the same 20,304 lines

| Median wall time | Self-hosted | Go-built reference |
| --- | ---: | ---: |
| Check | 33.16 ms | 45.97 ms |
| Debug build | 1,447.85 ms | 222.00 ms |
| Release build | 17,452.85 ms | 409.87 ms |

The [scale-1 generator](../../bench/compile_stress/gen.go) exercises
256 specialized type pairs, 40 branching blocks, 24 tagged-union
evaluators and 120 functions in a dense call graph. Each task uses
[one warmup pair and six measured pairs](dev/m4pro-drivers.csv) with
alternating launch order. Each command starts a fresh process. Each build
gets a new output path and no explicit application object cache. Drivers
can reuse runtime artifacts. Debug means `--opt=debug` without `--debug`.

The [comparison script](../../bench/dev/compile_drivers.py) runs every
executable outside the timer. All 24 measured builds and the four warmup
builds printed `checksum=12749891652333117353`. This verifies the result
for this input. It does not establish equivalent code generation.

## Run five command-line tools

The same stage 3 compiler built five applications with `--opt=release`
and timed them with its own `kern bench`. In ten alternating rounds,
`kawk`, `kq`, `krg` and `ksort` had lower medians than their counterparts.
System gzip decompressed the log faster. All five output digests also
matched the earlier Go-built run. See the [inputs and medians](../../bench/apps/README.md)
and [individual samples](../../bench/apps/m4-pro-selfhost.json).
The separate sorting, compression and search studies used the reference
compiler and different timing protocols.

## Reproduce

Use the checkout containing this report. Its compiler and application
sources match `b6e2464`, which predates the paired benchmark script.
Run from the repository root with [bootstrap prerequisites](../self-hosting.md#choose-a-starting-compiler),
Python 3, ripgrep, awk, jq, sort and gzip. The Go harness generates the
stress source and does a preliminary reference run. Only the subsequent
paired script contributes to the compiler table.

```sh
scripts/bootstrap.sh && scripts/selfhost-rebuild.sh
work=$(mktemp -d)
go build -o "$work/reference" ./cmd/kern
go run ./bench/compile_stress -langs kern -runs 1 -keep "$work/generated"
python3 bench/dev/selfhost.py --rounds 16 > "$work/edits.csv"
python3 bench/dev/compile_drivers.py "$work/generated/kern/stress.kern" \
  --reference "$work/reference" --selfhost dist/bootstrap/kern-self > "$work/builds.csv"
python3 bench/apps/run.py --compiler dist/bootstrap/kern-self > "$work/apps.json"
echo "$work"
```

The CSV files store nanoseconds. Group by project or task, take the
median of each timing column and divide by 1,000,000 before rounding
to two decimal places. The application JSON also includes command
arguments, input sizes, the compiler version and stdout digests.
