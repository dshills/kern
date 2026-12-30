# krg

A recursive search tool written in Kern, inspired by [ripgrep](https://github.com/BurntSushi/ripgrep).
It runs as a native executable using Kern's standard library. The separate
[ksearch benchmark](../../examples/ksearch/) exercises memory-mapped files.

## Build and try it

Run from the Kern repository root with the [Kern build prerequisites](../../README.md).

```sh
mkdir -p dist
go build -o dist/krg-kern ./cmd/kern
(cd tools/krg && ../../dist/krg-kern build --opt=release -o ../../dist/krg)
dist/krg -n -t kern '^func (scan|visit)' tools/krg
dist/krg --help
```

With an existing self-hosted compiler, the build command is
`(cd tools/krg && ../../dist/bootstrap/kern-self build --std ../../std --opt=release -o ../../dist/krg)`.

## Examples

```sh
# Show candidate files, excluding tests.
dist/krg --files -t kern -g '!*_test.kern' tools

# Search for either literal with two lines of surrounding context.
dist/krg -nF -C2 -e 'io.stdin()' -e 'io.args()' tools/krg

# Count matching lines across a tree using eight workers.
dist/krg -j8 -c -t kern 'regex\.' .

# Extract fields from stdin. Replacement changes printed output only.
printf 'port=8100 host=localhost\n' | dist/krg -o '(\w+)=(\w+)' -r '$1 -> $2'

# Get one JSON object per event, including byte offsets.
dist/krg --json 'func \w+' tools/krg/main.kern
```

With no paths, `krg` searches piped input or, in a terminal, the current
directory. Use `.` to force a recursive search and `-` to read stdin explicitly.
Use `--` before a pattern beginning with a dash. `--files` defaults to the
current directory. `--type-list` shows the built-in file types.

Exit status is **0** for a match or listed file, **1** for no results and **2**
for an error. In quiet mode (`-q`), a match takes precedence over earlier
file errors.

## Behavior and limits

- Kern's `std/regex` searches one line at a time. It supports grouping,
  alternation, anchors, character classes and repetition. `krg` adds a leading
  `(?i)`, ASCII `\d`, `\w`, `\s`, their inverses outside character classes, and
  `\b` at the edges of a pattern. Case folding and word tests use ASCII.
  Use `-F` for literals. There is no PCRE2, multiline search or Unicode case
  folding. The regex dialect and match selection can differ from ripgrep.
- `-e` and `-f` combine patterns. The earliest match wins, with ties going to
  the first pattern. `-r` accepts `$0` for the match, `$1` through `$9` for
  numbered captures and `$$` for a dollar sign.
- Traversal skips hidden entries and symlinks by default. Use `--hidden` or
  `-L` to include them. Explicit file arguments bypass traversal filters.
  Common rules in `.git/info/exclude`, `.gitignore`, `.ignore` and `.rgignore`
  are honored, including negation and directory rules. The walker reads
  `.gitignore` even outside a Git repository and does not load global Git
  configuration. Use `-g` for overrides and `--no-ignore` to bypass ignore files.
- A NUL byte stops a recursive search of that file. With an explicit file or
  `--binary`, the normal line display reports a binary match. Previously
  streamed output can still appear. Use `-a` to treat all bytes as text.
- Workers share a bounded queue of directories and files. If the queue fills,
  the worker handles the next item itself. Each branch inherits its parent's
  ignore rules and symlink ancestry. Parallel output preserves complete lines.
  For deterministic file order, including with `--files`, use `--sort path`.
  Line searches with headings, context, quiet mode or JSON run serially.
- Each worker has a 64 KiB read buffer and private regex scratch space. A
  partial line can span any number of reads. For a single pattern with a
  required literal prefix, the scanner can skip groups of lines. This works
  with ASCII case folding too. The matcher verifies each candidate line.
- `--json` emits begin, match, context, end and summary events. Line numbers
  and text-mode columns start at 1. JSON byte offsets start at 0 and submatch
  ends are exclusive. Invalid UTF-8 is carried as base64 in a `bytes` field
  instead of `text`. JSON cannot be combined with counts, file lists or `-r`.

## Verify

```sh
(cd tools/krg && ../../dist/krg-kern test --human)
python3 tools/krg/check.py dist/krg
python3 tools/krg/check.py dist/krg --compare
```

The Python harness runs the native binary against a temporary tree. Only
`--compare` needs a separate `rg` executable on PATH. It compares stdout and
exit status using deterministic traversal.

## Performance

See the [comparison with Rust ripgrep](../../bench/apps/krg.md) for the
benchmark commands, per-workload timings and raw samples.
