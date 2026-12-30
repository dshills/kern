<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/kern-logo-dark.svg">
    <img src="docs/brand/kern-logo.svg" width="300" alt="Kern">
  </picture>
</h1>

<p align="center">
  <strong>A human-readable systems language designed for fast iteration with AI coding agents.</strong>
</p>

<p align="center">
  <a href="#try-kern">Quick start</a> ·
  <a href="docs/ai-coding.md">Coding with AI</a> ·
  <a href="examples/README.md">Examples</a> ·
  <a href="#measurements">Measurements</a> ·
  <a href="docs/INDEX.md">Documentation</a>
</p>

<p align="center">
  <a href="docs/images/nightline.mp4">
    <picture>
      <source media="(prefers-reduced-motion: reduce)" srcset="docs/images/nightline.jpg">
      <img src="docs/images/nightline.webp" width="100%" alt="Nightline. A silver coupe with neon wheels races down a rain-slick expressway toward a striped sunset.">
    </picture>
  </a>
  <br>
  <strong>Nightline</strong> · Kern on WebAssembly · Three.js<br>
  <a href="docs/images/nightline.mp4">Watch the 8-second film</a> ·
  <a href="examples/web-graphics/nightline/README.md">Run the scene</a> ·
  <a href="examples/web-graphics/nightline/main.kern">Read the Kern source</a>
</p>

## What changed when the tests stayed green?

Ask an AI coding agent to change a checksum routine without adding
allocation sites. The tests still pass. The answers are identical.
**How do you check the allocation claim?**

Commit a [cost baseline](examples/gate/kern.gate.json) alongside the code.
Kern follows calls and compares allocation sites against that baseline. If the count
grows, `kern gate` points to the new code.

That same compiler can [stay open between edits](docs/ai-coding.md),
rerun just the tests that reach a changed function and explain its
choices in JSON. You can read who owns what right in the source.

Kern is an experimental systems language with Go-inspired syntax,
deterministic destruction, no garbage collector and no lifetime annotations.
The compiler runs locally. No AI model is required.

## Try Kern

On macOS or Linux, install Go 1.25 or newer and run these commands from
the [repository](https://github.com/dshills/kern) root. Build from source
for the latest development sessions and Wasm examples. See also
[installing a release](docs/getting-started.md#install-a-release).

```sh
go build -o ./kern ./cmd/kern
export PATH="$PWD:$PATH"
kern run examples/hello/hello.kern
(cd examples/gate && kern run && kern gate --human)
```

The interpreter prints `hello, kern`. The checksum program prints
`checksums 16 2` and `kept 2`. The gate reports **one allocation site
and one runtime bounds check** for `gate.checksum`. Where are they?

## Read the code, then ask the compiler

```kern
func checksum(xs: view[]u64, idx: view[]usize, sums: edit[Vec[u64]]) -> u64 {
    s := fold(xs, idx)
    sums.push(s)
    return s
}
```

The signature tells you which arguments the function can change. It reads
the samples and indices through `view`, then appends to the caller's vector
through `edit`. The caller keeps ownership of all three.

```sh
kern show-reach --opt=release --root=gate.checksum examples/gate/gate.kern
```

An agent can read the [JSON response](tools/agent-api/schema.md#reachentry)
directly. Here are the two sites it finds.

| Kind | Function | Expression |
| --- | --- | --- |
| `allocations` | `gate.checksum` | `sums.push(s)` |
| `bounds_checks` | `gate.fold` | `xs[idx[i]]` |

The vector may need to grow. The bounds check is one call deeper.
[The loop](examples/gate/gate.kern) proves that `i` fits inside `idx`.
It can't promise that the **value** it finds there fits inside `xs`.
Ask `kern show-bounds-checks examples/gate/gate.kern` and the compiler
explains which guard is missing.

Now suppose an agent tries to avoid repeated growth.

```diff
     s := fold(xs, idx)
+    sums.reserve(8usize)
     sums.push(s)
```

The answers are still 16 and 2. [The gate](examples/gate/README.md) exits
with status 2 and names the new site.

```text
root `gate.checksum` has 2 allocation sites, baseline 1: gate.checksum 36:5 `sums.reserve(8usize)`
```

**Would you accept the patch?** Reserving space could actually reduce
allocations at runtime. Kern counts source sites. Benchmark the change
before deciding whether to update the [baseline](examples/gate/kern.gate.json).

## Keep the compiler in the coding loop

Run `kern dev` in a project to test on save. For an agent or editor, keep
one process open, save an edit, then send a command on stdin. Each reply
is one line of JSON. Try a complete session without installing a client.

```sh
(cd examples/testing && printf 'check\ntest\nrun\n' | kern dev --stdio --affected --explain)
```

Look for two checked modules, four passing tests and `"stdout":"12\n"`.
In the [next experiment](docs/ai-coding.md#run-an-edit-a-failure-and-a-repair),
break the stack's `Len` method. Kern reruns just one test and reports the
path `stack.test_push_pop → stack.Stack.Len`. The session stays open for
the repair.

- [Preview a suggested fix](docs/ai-coding.md#preview-a-fix-in-memory) with byte ranges and a fresh check before writing a file.
- [Generate and shrink failing inputs](docs/dev.md#property-tests), then save the smallest case Kern found for future runs.
- [Set an absolute budget](docs/cost-gate.md#how-it-differs-from-a-budget) on a function, as the [gzip codec](examples/kzip/kzip.kern) does with `budget { allocations 0 }`.

## Build something you can see

[**kray**](examples/kray/kray.kern) traces reflections with SIMD vector math.
Worker threads claim rows from an atomic counter. With Clang installed,
render the scene below. Linux builds also need glibc 2.34 or newer.

```sh
kern build --opt=release -o kray examples/kray/kray.kern
./kray -w 1080 -h 432 -s 3 scene.ppm
```

[![Three reflective spheres above a checkerboard, rendered by kray](docs/images/kray.png)](examples/kray/kray.kern)

Run `./kray` without arguments to compare one thread with four and see
a small render in the terminal.

| Try next | What to look for |
| --- | --- |
| [Kinetic knot](examples/web-graphics/README.md) | Orbit a sculpture and lift one of 1,024 pins. Kern handles interaction in wasm32. Three.js renders through WebGPU or WebGL 2. |
| [Packet parser](examples/wasm64/README.md) | Pass nine bytes from JavaScript into the same Kern parser on wasm32 and wasm64. |
| [AWK in Kern](examples/kawk/corpus/README.md) | Compare an interpreter against 556 recorded AWK cases. |
| [Kern compiling Kern](docs/self-hosting.md) | Rebuild a hosted compiler, compare two generations and use it to inspect its own code. |
| [Bare metal](docs/freestanding-porting.md) | Bring up a freestanding image on QEMU's AArch64 `virt` or x86-64 `q35` board. |

## Measurements

**How quickly does an edit get checked?** On a Ryzen 7 9800X3D running
Linux, changing one function in a 20,304-line generated program took a
median **11.66 ms** to check in a persistent session versus **35.89 ms**
with a fresh CLI. A native rebuild saved about 6 ms. See the
[paired measurements](docs/reports/dev.md#original-agent-requests).

**When do compiler queries help agents?** The biggest gains came when
a task depended on knowing which checks the compiler could prove.
In a [bounds-check study](docs/reports/agent-four-arms.md),
three models passed **120 of 150** trials with structured diagnostics
and queries, versus **16 of 150** with text diagnostics alone. Two models
also tried a tailored written guide without queries. Both matched or
beat their results with structured tools. In a
[broader experiment](bench/agent/REPORT.md), structured tools won only **1 of 10** tasks under the study's scoring rule.

**How fast are the programs?** In the [M1 Pro study](docs/reports/m1-pro-2026-12-29/README.md),
nine of thirteen workloads reached at least 90% of the faster C or Rust
implementation's throughput. Two missed and two were inconclusive.
The report separates the original results from follow-up runs on the
vector, queue and hash table.

## Versioning and stability

The [Go compiler](cmd/kern/) is the reference implementation. The
[Kern-built compiler](selfhost/PLAN.md) supports a growing hosted subset.
The [changelog](CHANGELOG.md) separates checkout features from tagged releases.

Kern follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html)
in the 0.x series. Minor releases may change the language, library, CLI
or machine API. Patches aim to preserve compatibility. [Diagnostic codes](spec/rules.lock)
stay tied to their rules. Use `kern version` to discover supported API schemas.

[First project](docs/getting-started.md) · [Editor setup](docs/editors.md) ·
[Language reference](docs/INDEX.md) · [Release guide](docs/releasing.md) ·
[MIT license](LICENSE)
