# Examples

These Kern programs demonstrate the language, standard library, runtime,
tooling, and self-hosting components. Every tool in the application groups runs
a self-contained demonstration when invoked with no arguments.

Run a single-file example in the interpreter or build it natively:

```bash
kern run examples/hello/hello.kern
kern build --opt=release -o vector examples/vector/vector.kern
```

Run tests inside a project example:

```bash
(cd examples/testing && kern test --human)
```

## Core language and data structures

| Example | Description |
|---|---|
| [`hello`](hello/) | Minimal entry point printing `hello, kern` |
| [`vector`](vector/) | `Vec[u64]` traversal with `view` and `edit` access conventions |
| [`btree`](btree/) | B-tree using checked `Pool` handles |
| [`arena_ast`](arena_ast/) | Expression AST allocated in an `Arena` |
| [`packet_parser`](packet_parser/) | Bounds-checked binary packet decoder (also used in machine-API examples) |
| [`wasm64`](wasm64/) | Compile the packet decoder into a Memory64 library and call it from an offline browser demo |
| [`thread_handoff`](thread_handoff/) | Ownership transfer across threads with `Send` and `Mutex` |
| [`properties`](properties/) | Generate byte pairs and byte orders, check a round trip and [replay failures](../docs/dev.md#property-tests) |
| [`property_lab`](property_lab/) | [Guide a search](../docs/dev.md#coverage-guided-testing), bound integers, draw Unicode records and compare a two-slot stack to a reference model |
| [`testing`](testing/) | Multi-file module with `*_test.kern` unit tests, trap assertions, and `setup`/`teardown` |
| [`gate`](gate/) | Cost-budget workflow with `kern.gate.json` and two rewrites illustrating `kern gate` failures |

## Self-hosting

| Example | Description |
|---|---|
| [`selfhost`](selfhost/) | A kern lexer written in kern |
| [`selfhost_parser`](selfhost_parser/) | A kern parser written in kern, verified against the compiler's test corpus |
| [`selfhost_ir`](selfhost_ir/) | A loop and function call compiled by the [Kern-written backend](../selfhost/PLAN.md#first-native-programs) |

## Runtime applications

| Example | Description |
|---|---|
| [`kq`](kq/) | JSON query tool in the style of `jq` |
| [`kvstore`](kvstore/) | Single-threaded key-value server on `net.Poller` with write-ahead log replay |
| [`ksearch`](ksearch/) | Multi-threaded pattern search over directory trees using memory-mapped files (`std/mem`) |
| [`supervise`](supervise/) | Process supervisor starting, restarting, and stopping configured child processes (`std/process`, `std/signal`) |
| [`httpd`](httpd/) | Static file HTTP server backed by a worker thread pool |

## Language and library showcases

| Example | Description |
|---|---|
| [`klisp`](klisp/) | Lisp interpreter with a garbage-collected heap, packaged as a module with tests |
| [`ksort`](ksort/) | External merge sort over files larger than its memory budget using a counting allocator |
| [`kzip`](kzip/) | Gzip reader and writer whose inner loops declare zero allocations |
| [`kcache`](kcache/) | Expiring, evicting cache behind `sync.RwLock`, served over UDP |
| [`kray`](kray/) | Multi-threaded SIMD ray tracer rendering PPM images |

## Extended stress-test programs

Longer programs written to surface flaws in the language, compiler, and runtime
(findings recorded in [`CHANGELOG.md`](../CHANGELOG.md)):

| Example | Description |
|---|---|
| [`kdb`](kdb/) | Ordered key-value store: a paged B+tree in a single file under byte-range locks |
| [`kvm`](kvm/) | Compiler and stack virtual machine for a small scripting language with a collected heap |
| [`kpass`](kpass/) | Multi-process server handing accepted connections to workers over a `UnixStream` |
| [`ksim`](ksim/) | Discrete-event simulator over generic containers and interfaces within a bounded allocator |
| [`ksum`](ksum/) | Six cryptographic/hash digests behind one interface, hashing files through a thread pipeline |
| [`kawk`](kawk/) | AWK implementation (~6,200 lines) using `std/regex`, checked against system `awk` on a 556-program corpus |
