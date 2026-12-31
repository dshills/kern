# Forge

Forge runs incremental builds on macOS and Linux. It reads a dependency graph,
selects the requested outputs and starts independent shell commands in parallel.
The planner, scheduler and on-disk state are written in Kern.

## Try the included build

From the Kern repository root, with Go and Clang installed, run

```sh
mkdir -p dist
go build -o dist/kern ./cmd/kern
(cd tools/forge && ../../dist/kern build --opt=release -o ../../dist/forge)
dist/forge -f tools/forge/Forgefile -j2
cat dist/forge-demo.txt
dist/forge -f tools/forge/Forgefile
```

The first run compiles the timetable planner and capacity analyzer, runs
each against its fixture, then combines their answers. The second should
print `forge: up to date`. Delete `dist/kroute.txt` and run again. Only the
route calculation and final concatenation should run.

## Write a Forgefile

```text
# The first output is the default goal.
app: main.o util.o | cc main.o util.o -o app
main.o: main.c util.h | cc -c main.c -o main.o
util.o: util.c util.h | cc -c util.c -o util.o
```

Each line declares one file, its space-separated inputs and a shell command.
Only the first pipe separates the command. Blank lines and full-line comments
are ignored. A rule can have no inputs. Each output has one producer. Use
relative paths without whitespace, `:`, `|`, `#`, empty components, `.` or
`..`. The top-level `.forge/` directory belongs to Forge. All paths are
relative to the invocation directory, including when using `-f`.

Run trusted manifests only. Commands run under `/bin/sh -c` with access to
the working directory and environment. Recipes must create their own parent
directories and produce regular files. They must declare all inputs and
write distinct outputs. Avoid aliases through symlinks or differences in case.

```text
forge [-f FILE] [-j N] [-n] [-B] [--] [TARGET ...]
```

- `-f FILE` selects a manifest. The default is `Forgefile`.
- `-j N` or `-jN` limits concurrent commands to 1–1024. The default is four.
- `-n` prints pending commands in dependency order without writing state.
- `-B` forces a rebuild of the selected targets and their prerequisites.
- `--` ends option parsing. Multiple targets share prerequisites.

## What invalidates a build?

Forge compares each rule's command, ordered dependency paths, file sizes and
nanosecond modification times against its last successful build. This includes
the output itself. A changed prerequisite triggers downstream work. An input
edit that preserves size and timestamp can go undetected. Use `-B` when the
environment, undeclared toolchain or other implicit inputs change.

A nonblocking file lock protects the build directory. Forge invalidates the
selected pending records before starting commands and publishes new state by
rename after success. If a command fails, already-running jobs finish, and
the next invocation retries the invalidated group. Partial files can remain
on disk. Deleting `.forge/` between builds discards all history.

## Tests

```sh
(cd tools/forge && ../../dist/kern test --human)
python3 tools/forge/check.py dist/forge
```
