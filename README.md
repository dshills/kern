<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/kern-logo-dark.svg">
    <img src="docs/brand/kern-logo.svg" width="300" alt="Kern">
  </picture>
</h1>

<p align="center">
  <strong>If you can imagine it, you can build it.</strong><br>
  Kern is a human-readable systems language designed for fast iteration with AI coding agents.
</p>

<p align="center">
  <a href="#try-kern">Get started</a> ·
  <a href="docs/showcase.md">Showcase</a> ·
  <a href="docs/benchmarks.md">Benchmarks</a> ·
  <a href="docs/INDEX.md">Documentation</a>
</p>

<p align="center">
  <a href="https://kernlang.org/freefall.html">
    <picture>
      <source media="(prefers-reduced-motion: reduce)" srcset="docs/images/freefall.jpg">
      <img src="docs/images/freefall.webp" width="100%" alt="Freefall. Dive past 801 Grand, race through downtown Des Moines and skim the river before the Iowa State Capitol comes into view.">
    </picture>
  </a>
  <br>
  <a href="https://kernlang.org/freefall.html">Fly through Des Moines</a> ·
  <a href="examples/web-graphics/des-moines/README.md">How we built the city in Kern</a>
</p>

## Written in Kern. Compiled by Kern.

Kern [builds its own compiler](docs/self-hosting.md). On macOS arm64 and Linux
x86-64, two successive builds produced byte-for-byte identical binaries on each host.

- **[18.72 ms](docs/benchmarks.md#kern-builds-kern)** to check an edit to the compiler with a persistent session on an M4 Pro.
- **[241.1 ms](docs/benchmarks.md#compile-times)** to build 20,304 lines in debug mode with the Go-built reference compiler on an M1 Pro.

[Compare build times, runtime and real applications](docs/benchmarks.md)

## Try Kern

[Install a native kit](docs/getting-started.md#install-a-release) on macOS arm64
or Linux x86-64 and put its `bin` directory on your `PATH`. In a fresh directory, run

```sh
kern new hello
cd hello
kern check
kern dev --once --engine=interp
kern run --engine=interp
```

The starter passes one test and prints `42`. [Build your first project](docs/getting-started.md)
or [try the browser playground](https://kernlang.org/#playground).

## What can an edit change?

```kern
func checksum(xs: view[]u64, idx: view[]usize, sums: edit[Vec[u64]]) -> u64 {
    s := fold(xs, idx)
    sums.push(s)
    return s
}
```

`view` lets the function read the inputs. `edit` lets it change the caller’s
vector. The caller keeps ownership. Kern has deterministic destruction and
no garbage collector.

Now ask an agent to make this faster without adding an allocation site.
The tests can still pass if the agent adds `sums.reserve(8usize)`.
[Run the cost gate](examples/gate/README.md) and Kern points to the new site.
Whether it saves time is a separate question for a benchmark.

The compiler runs locally and [returns diagnostics as JSON](docs/ai-coding.md).
No AI model is required. [Give your agent the Kern skill](skills/kern/SKILL.md).

## From algorithms to worlds

[Split a database page](https://kernlang.org/#kdb), [trace a build with Forge](tools/forge/README.md)
or [dock a spacecraft](https://kernlang.org/orbital.html). The [showcase](docs/showcase.md)
pairs working examples with their source.

Two **source previews** have landed since v0.4.0-rc.2.

- **[Kern Render](render/README.md)** — Orbit Pavilion and change the metal finish in a wasm32 scene rendered with WebGPU or WebGL 2.
- **[Physics Lab](examples/physics-lab/README.md)** — Break a ring of springs and follow the pieces in a Three.js viewer or run the simulation headless.

## Release status

The self-hosted compiler is experimental in [v0.4.0-rc.2](CHANGELOG.md#v040-rc2---2027-01-01).
The [Go implementation](cmd/kern/) remains the reference. Keep [cost baselines](docs/cost-gate.md)
separate for each compiler. Minor releases in the 0.x series may introduce breaking changes.

[Changelog](CHANGELOG.md) · [Editor setup](docs/editors.md) · [MIT license](LICENSE)
