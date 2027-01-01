# PAL1 pipeline warmup

[palette-warmup.mjs](../../../examples/web-graphics/direct/palette-warmup.mjs)
draws one synthetic PAL1 frame so that Wildlife's first frame compiles nothing.
Call `await warmPalette(renderer)` on a fresh renderer, before any Wasm exists.
Nothing calls it yet.

Run from the repository root with Go, clang, wasm-ld, Chrome, a hardware GPU and
the [web graphics](../../../examples/web-graphics/package.json) dependencies.
`KERN` names a compiler to use instead of building one, and Go is then not needed.

```sh
node --test tests/skeletal-animation/palette-warmup/warmup.test.mjs
```

The browser test builds the PAL1 Wildlife scene. On each backend it draws
three frames on a cold renderer, then on a warmed one, and checks that

* the warmup compiles all that the cold renderer needed, and Wildlife then
  compiles no shader, pipeline or program,
* the warmup runs with `WebAssembly` removed and a canvas outside the document,
* Wildlife then uses the same GPU resources, uploads, draws and pixels.

## Limits

* `shadow:true` has no softness. It selects the default filter, which the
  backends call `hard` and which still blurs over a few texels. The separate
  `soft` filter, PBR, tone mapping, openness and several shadows stay cold.
* The warmup needs `renderer.prepare(frame)` and a ticket with `submit()` and
  `discard()`. Without them it rejects and draws nothing. If a backend has no
  `prepare`, the test wraps its `draw` instead, and reports `adapted:true`. Such
  a run shows which pipelines are warm, not that the transaction works.
* On an M4 Pro with Chrome 159, WebGPU pixels after a warmup are not always
  those of a cold renderer, although the test finds the same uploads and draws.
  Up to 49 of 2,073,600 values differed, by up to 5 of 255. Cold renderers
  matched each other. The cause remains unknown. The test
  allows 200 values and a difference of 8. WebGL 2 must match exactly.
* It counts compilation requests. It does not measure time saved, or work that
  a driver defers.
