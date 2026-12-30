# kernlang.org

The Astro site builds from the same checkout as the compiler. Its playground
runs the reference resolver, type checker, ownership checker and entry-point
check in a Web Worker. It checks one file with the built-in prelude. It
doesn't load project files or execute the submitted program. The worker
loads on the first check and receives source text locally.

## Build

Use a recent Node.js and npm, Go 1.25 or newer, Clang with the WebAssembly
backend, and `wasm-ld`. The [web graphics guide](../examples/web-graphics/README.md)
covers the demo toolchain. From the repository root, run

```sh
npm --prefix examples/web-graphics ci
npm --prefix website ci
npm --prefix website run build
npm --prefix website run preview -- --host 127.0.0.1 --port 4327
```

Open [the preview](http://127.0.0.1:4327). Use `npm --prefix website run dev`
for live editing. To reuse a compatible Kern compiler for the scenes,
set `KERN` to an absolute path. Go still builds the checker from this tree.

## Check the site

With the preview running and Google Chrome installed, run
`npm --prefix website test`. Override `TEST_URL` for another preview.
The tests cover the demos, navigation, benchmark charts, real compiler
diagnostics, reduced motion, and desktop and narrow layouts.

- [assets.mjs](assets.mjs) builds Nightline, Kinetic Knot and the checker.
  It copies the README's charts, posters and film into the static output.
- [guides.js](src/guides.js) lists the Markdown guides to render locally.
  The docs renderer links other repository references back to GitHub.
- The benchmark figures come from the [README](../README.md#measurements).
  Regenerate the SVGs with [the chart script](../scripts/benchmark-charts.py)
  when the raw tables change. Review the homepage summaries at the same time.

## Static hosting

Serve the contents of `website/dist/` at the domain root over HTTPS with
directory index pages enabled. Keep `checker.bin` as a binary file. The
worker decompresses its gzip payload. No API server, analytics service or
environment secrets are required. The canonical URLs and sitemap use
`https://kernlang.org/`. Building locally leaves hosting and DNS unchanged.
