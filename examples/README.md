# Kern by example

[Build Kern](../README.md#try-kern) · [First project](../docs/getting-started.md) · [Coding with AI](../docs/ai-coding.md) · [Documentation](../docs/INDEX.md)

Run from the repository root with [either compiler](../docs/getting-started.md)
on `PATH`. Self-hosted `kern run` and `kern dev` use Clang for hosted programs
by default. For the starter without Clang, use `kern run --engine=interp`
and `kern dev --once --engine=interp`. The Go reference CLI already uses
the interpreter for both. Some examples are libraries. Use `kern check` or an
inspection command for those, and `kern run` for programs with an entry point.

## Three things to try before installing Clang

| Try it | What to look for |
| --- | --- |
| `kern run examples/hello/hello.kern` | [A complete program](hello/hello.kern) prints `hello, kern`. |
| `(cd examples/testing && kern dev --once)` | Four [tests](testing/) pass, including two that expect a trap. |
| `(cd examples/gate && kern gate --human)` | [A checksum](gate/README.md) has one allocation site. Its helper accounts for the one runtime bounds check. |

For a small AI coding exercise, ask your agent to break `Stack.Len` in
a disposable copy of the stack project, then identify which test depends
on it. [Run the same experiment yourself](../docs/ai-coding.md#run-an-edit-a-failure-and-a-repair).

## Build something visual

[![Dusk over the three bridges of Metropolis](../docs/images/metropolis.jpg)](web-graphics/metropolis/README.md)

**[Metropolis](web-graphics/metropolis/README.md)** lets you close a bridge,
watch 2,048 cars reroute and compare the results against a native replay.
Try the [silent walkthrough](../docs/images/metropolis.mp4).

**[Nightline](web-graphics/nightline/README.md)** puts a chase camera behind
a neon coupe. Tap the car to change its paint, then follow the control
points in [`coupe`](web-graphics/nightline/main.kern) from the nose to the tail.

[![Kinetic knot, a teal sculpture suspended above a dial of gold pins in the WebGPU demo](../docs/images/kinetic-knot.png)](web-graphics/README.md)

**[Kinetic knot](web-graphics/README.md)** runs Kern in a browser. Lift a
single pin, change the material shared by the knot and dial, or tap the
base to rebuild all 1,024 pins. Start your own scene with the
[box](web-graphics/box/main.kern). The [sculpture](web-graphics/sculpture/main.kern)
shows how to handle animation and picks in Kern.

**[kray](kray/kray.kern)** traces reflections on the CPU. With Clang,
compare one worker with four in your terminal.

```sh
mkdir -p dist
kern build --opt=release -o dist/kray examples/kray/kray.kern
dist/kray
```

[Render a full-size image](../README.md#build-something-you-can-see).

## See what ownership buys you

| Source | Follow the value |
| --- | --- |
| [Vector](vector/vector.kern) | A `with` block edits one element. A later reader computes statistics. |
| [Job queue](selfhost_memory/main.kern) | Replace an owner, watch its destructor run, then drain the box. |
| [Generic buffers](selfhost_slices/main.kern) | One `fill` loop edits borrowed windows of bytes and integers. |
| [B-tree](btree/btree.kern) | Checked handles link nodes in a pool. |
| [Expression tree](arena_ast/ast.kern) | An arena owns the syntax tree's nodes. |
| [Thread handoff](thread_handoff/handoff.kern) | Move a job to a worker, lend data to scoped threads and lock a shared counter. |
| [Packet parser](packet_parser/parser.kern) | Decode a header and borrow a payload without copying it. |
| [JavaScript host](wasm64/README.md) | Call that parser as a wasm32 or Memory64 library. |

## Test a claim

- **Behavior.** [The stack](testing/stack/stack_test.kern) traps on overflow
  or underflow. Run `(cd examples/testing && kern test --human)` with Clang
  to compare interpreter and native outcomes.
- **Inputs.** [Byte packing](properties/bytes_test.kern) checks a round trip
  in both byte orders. [Break a shift](../docs/dev.md#property-tests) and
  let Kern shrink the failure.
- **Sequences.** [The property lab](property_lab/) exercises Unicode
  records, a stack model and a four-byte marker. Run
  `(cd examples/property_lab && kern dev --once --fuzz)` to see the
  inputs retained for new coverage.
- **Cost.** [The gate](gate/README.md) catches changes even when output is
  identical. [The gzip codec](kzip/kzip.kern) declares zero-allocation
  budgets on individual functions.

## Read a complete application

Build the AWK interpreter and ask it to add a column. The result is `12`.

```sh
mkdir -p dist
kern build --opt=release -o dist/kawk examples/kawk/kawk.kern
printf 'oak 7\nelm 5\n' | dist/kawk '{ total += $2 } END { print total }'
```

If an AWK program pipes output to a command such as `print $1 | "head -1"`
and that command closes its input early, a failed write produces a diagnostic
and exit status 2. Kern reports broken pipes to child processes as write errors.
For a shell pipeline such as `dist/kawk '{print}' file | head -1`, the default
`SIGPIPE` action still ends `kawk` silently.

| Area | Programs |
| --- | --- |
| Bytes | [Byte splice](byte-splice/README.md) finds and applies the smallest single replacement between two byte arrays. |
| Collections | [Top K](top-k/README.md) keeps the best K records in a stream and breaks ties by arrival order. [Rolling peak](rolling-peak/README.md) finds the maximum in each sliding window with a deque. |
| Graphs | [Minimum spanning forest](minimum-forest/README.md) uses Kruskal’s algorithm to connect seven nodes in three components. [Transit routes](transit-routes/README.md) finds the fewest hops to a destination with one reverse search. |
| Languages | [kawk](kawk/) with its [comparison corpus](kawk/corpus/README.md), [klisp](klisp/) with a collected heap, and [kvm](kvm/) with a compiler and stack VM |
| Data and storage | [kq](kq/) for JSON queries, [kdb](kdb/) for a paged B+ tree, [ksort](ksort/) for external merge sorting under a memory budget |
| Statistics | [Latency buckets](latency-buckets/README.md) merges two workers’ histograms to report p50, p95 and p99 intervals. |
| Streaming | [Stream log](stream-log/README.md) checks addresses from standard input against an IPv4 or IPv6 prefix and writes JSON lines. |
| Files and processes | [ksearch](ksearch/) for parallel search over mapped files, [krg](../tools/krg/) for recursive regex search, [ksum](ksum/) for pipelined file digests, [supervise](supervise/) for child process management |
| Servers | [httpd](httpd/) with a worker pool, [kvstore](kvstore/) with a poller and write-ahead log, [kcache](kcache/) with eviction over UDP, [kpass](kpass/) with socket handoff over a Unix stream |
| Simulation | [ksim](ksim/) runs discrete events using generic containers and a bounded allocator. |

## Follow Kern through the compiler

Start with the [lexer](selfhost/) and [parser](selfhost_parser/). The
[sum loop](selfhost_ir/main.kern) is small enough to follow through
`emit-ir`. Then [rebuild the compiler](../docs/self-hosting.md) and use it
to compile the same AWK interpreter.

## Physics Lab

[Break a ring or split a panel](physics-lab/README.md) and replay the same impulses headlessly.
