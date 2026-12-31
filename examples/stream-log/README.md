# stream-log

Reads IP addresses from standard input, matches them against a CIDR prefix, and
writes one JSON line per result. It is a small filter built from `std/cli`,
`std/net`, `std/cidr`, `std/io` and `std/log`, and it opens no connection.

From the root of the repository, with Go and clang:

```sh
work=$(mktemp -d)
go build -o "$work"/kern ./cmd/kern
"$work"/kern build --opt=release -o "$work"/stream-log examples/stream-log/main.kern
printf '10.1.2.3\n192.0.2.1\n2001:db8::1\nnot an address\n' |
  "$work"/stream-log --level debug 10.0.0.0/8
```

```text
{"level":"info","msg":"match","fields":{"line":1,"ip":"10.1.2.3","family":"ipv4","prefix":"10.0.0.0/8"}}
{"level":"debug","msg":"skip","fields":{"line":2,"ip":"192.0.2.1","family":"ipv4","prefix":"10.0.0.0/8"}}
{"level":"debug","msg":"skip","fields":{"line":3,"ip":"2001:db8::1","family":"ipv6","prefix":"10.0.0.0/8"}}
{"level":"warn","msg":"invalid","fields":{"line":4,"reason":"not_an_address","input":"not an address"}}
{"level":"info","msg":"summary","fields":{"prefix":"10.0.0.0/8","matched":1,"skipped":2,"invalid":1}}
```

`--opt=debug` makes a debug build. To use the interpreter, put the program's
arguments after `--`: `kern run examples/stream-log/main.kern -- 10.0.0.0/8`.

## Usage

```text
stream-log [-l|--level debug|info|warn|error] [CIDR]
```

`CIDR` is an IPv4 or IPv6 prefix, `10.0.0.0/8` when none is given. `--level` is
the least severe record written, `info` by default. The summary is an info
record, so `warn` and `error` leave it out. `-h` or `--help` prints the usage.

| Record | Level | Fields |
| --- | --- | --- |
| `match` | info | `line`, `ip`, `family`, `prefix` |
| `skip` | debug | `line`, `ip`, `family`, `prefix` |
| `invalid` | warn | `line`, `reason`, and `input` or `bytes` |
| `summary` | info | `prefix`, `matched`, `skipped`, `invalid` |

`line`, `bytes` and the three counts are JSON numbers. Addresses and prefixes
are in canonical form, with the prefix's host bits cleared.

| Exit status | |
| --- | --- |
| 0 | The whole input was read. Invalid lines do not change this. |
| 1 | Standard input could not be read, or standard output written. |
| 2 | The command line is not valid. |

Messages about statuses 1 and 2 go to standard error as plain text.

## Input

- Spaces, tabs and carriage returns around an address are ignored. Blank lines
  are numbered but give no record.
- The families never mix: `::ffff:10.0.0.1` is IPv6, so `10.0.0.0/8` does not
  contain it.
- An invalid line is copied into `input` when it is UTF-8 of at most 128 bytes.
  Otherwise `reason` is `too_long` or `not_utf8`, and `bytes` is its length
  after trimming.

## Method

`std/log` builds each record in storage of a fixed size and fails one that does
not fit or is not UTF-8. The program checks an invalid line for both before
logging it. 128 bytes are at most 768 once escaped, which leaves room for the
rest of the record in 1,024. A failure from the logger is therefore never
expected, and ends the program with status 1 if it happens.

Each record is flushed as it is written, so the next program in a pipe sees it
at once and a failed write stops the stream.

The reader processes input in 8,192-byte chunks. It skips leading whitespace
and saves the next 128 bytes, enough for the longest valid address (45 bytes)
or the longest invalid input the logger echoes.

Two counters track the bytes since the first non-whitespace byte and the
position of the last non-whitespace byte. The latter gives the trimmed length,
even if several chunks of spaces turn out to be internal. The reader scans
each line to the end to report its length while keeping memory use bounded.

## Tests

```sh
(cd examples/stream-log && kern test --human)
python3 examples/stream-log/test_stream_log.py
```

The first needs `kern` on `PATH`. It runs the filter over readers and writers in
memory, at many read sizes and with reads, writes and flushes that fail. It also
compares the line reader with `io.BufReader` and `str.trim` on every short text
of a small alphabet and on lines around the two bounds.

The second builds the compiler and the program in a temporary directory
(`KERN=/path/to/kern` uses a compiler already built). It checks the command
line and the parsed JSON on debug and release builds and in the interpreter,
and compares random matches with Python's `ipaddress`. Lines of 64 MiB check that
the native builds stay under 16 MiB of memory. This needs a Unix system and about
270 MB of temporary disk space.

The repository's fixture suite also runs the program without arguments on
[stream-log.in](stream-log.in) and expects [stream-log.out](stream-log.out).
