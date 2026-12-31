# kload

`kload` is a standalone resource usage and peak capacity analyzer written entirely in Kern (`examples/kload/kload.kern`), using only Kern's standard library (`std/io`, `std/map`, `std/str`) with no FFI, subprocesses, or external dependencies.

## Specification

### Input (stdin)

`kload` reads records from standard input, one record per line (LF or CRLF line endings; final newline optional; blank lines and ASCII-whitespace-only lines are ignored). Fields on a line are separated by ASCII whitespace (`' '`, `'\t'`, `'\v'`, `'\f'`).

Records must appear in two phases:

1. Zero or more reservation lines (in arbitrary order):
   ```text
   R NAME START END UNITS
   ```
2. One or more query lines (after all reservations):
   ```text
   Q NAME START END
   ```

Field rules:
- `NAME`: `[A-Za-z0-9_]{1,32}`, case-sensitive.
- `START`, `END`: decimal integers (`[0-9]+`) in `0..1000000000` with `END > START`.
- `UNITS`: decimal integer (`[0-9]+`) in `1..1000000`.
- All intervals are half-open `[START, END)`. Duplicate reservations are cumulative.

### Output (stdout) & Errors

For each query in input order, `kload` writes one line:

```text
PEAK FIRST AREA
```

- `PEAK`: maximum active usage for `NAME` over `[START, END)`.
- `FIRST`: earliest timestamp in `[START, END)` achieving `PEAK`.
- `AREA`: integrated unit-time across `[START, END)` in signed 64-bit integer range (`0..9223372036854775807`).
- If `NAME` is unknown or usage is zero throughout `[START, END)`, output is `0 START 0`.

On any error (invalid syntax, out-of-range values, `END <= START`, `R` after `Q`, zero queries, overflowing query area `> 9223372036854775807`, unexpected CLI arguments, or I/O error), `kload` writes a diagnostic to stderr, writes **nothing** to stdout, and exits with a nonzero status. Output is buffered until all input has been validated and all queries have succeeded without overflow.

## Architecture

- **Parsing & indexing**: Zero-allocation per-line field scanner over `view[]u8` backed by `std/map` (`map.find_text` avoids allocating a `String` on lookups for repeated or unknown resource names).
- **Lazy per-resource profiles**: Each queried resource sorts its `(time, delta)` events in place with an iterative heap sort ($O(R \log R)$ worst case, negative deltas ordered before positive deltas at equal timestamps), coalesces simultaneous events, and compresses adjacent equal-usage segments.
- **Exact queries in $O(\log R)$**:
  - `PEAK` and earliest `FIRST` are answered by an iterative bottom-up segment tree storing `(val, idx)` with deterministic tie-breaking on smaller segment index.
  - `AREA` is computed via exact 128-bit unsigned prefix sums (`U128`), so a timeline whose total area exceeds `i64::MAX` (`10^19`) never causes a false overflow on narrower queries whose true area fits in signed 64-bit integers, while any query whose true area exceeds `9223372036854775807` is rejected cleanly.

## Building

Build the local Kern compiler from the repository root:

```sh
go build -o /tmp/kern ./cmd/kern
```

Build `kload` in debug and release modes:

```sh
/tmp/kern build --opt=debug -o /tmp/kload-debug examples/kload/kload.kern
/tmp/kern build --opt=release -o /tmp/kload-release examples/kload/kload.kern
```

Run against stdin:

```sh
printf 'R cpu 10 20 5\nR cpu 15 25 7\nQ cpu 0 30\n' | /tmp/kload-release
# 12 15 120
```

## Testing

Run Kern's built-in unit tests (interpreter, native debug, and native release):

```sh
(cd examples/kload && /tmp/kern test --human)
```

Run the full Python CLI test harness (builds both debug and release binaries, tests syntax/range/order/whitespace/CRLF/overflow/exact `i64::MAX`, runs 50 deterministic differential fuzz trials against an independent Python reference oracle, and exercises 10k–20k reservation scale workloads):

```sh
python3 examples/kload/test_kload.py --kern /tmp/kern
```

If `--kern` is omitted, `test_kload.py` checks `$KERN`, then `PATH`, and otherwise builds `./cmd/kern` into a temporary directory.

## Limitations

- The entire stdin stream is buffered into memory (`io.read_stdin`) and the entire stdout response is buffered before writing, so memory usage is linear in total input size plus total reservations and queries.
- Leading zeros in decimal integer fields (e.g., `00`, `010`) are accepted as valid decimal integers when within range; signed prefixes (`+`, `-`) are rejected.
- Bare CR (`\r` not immediately followed by `\n`) is rejected rather than treated as a line ending or intra-line whitespace.
