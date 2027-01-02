# Kern Render qualification log

[Delivery plan](../../specs/kern-render/PLAN.md) · [Wire format](../../specs/kern-render/PACKET.md)

## P0 baseline

Apple M4 Pro, Chrome 159. The direct reference passed 56 Node tests and
the interactive box checks for WebGPU, WebGL 2 and fallback. Three.js
Pavilion passed picking, resize and recovery. Reproduce with
`node --test tests/web-graphics/direct*.test.mjs`,
`node tests/web-graphics/direct.browser.mjs` and
`node examples/web-graphics/test/pavilion.browser.mjs`.

| wasm32 release scene | Bytes | SHA-256 |
| --- | ---: | --- |
| Box | 10882 | e3cda0e7b482dd99b2610bac59cc7b8c683b9ea8bff03cf68a2c048341e54910 |
| Pavilion | 49889 | f602472f802bf0df281d910cfe735cfc9983e3e3361e0e7c6f4f6500e354cb7f |

The generated two-frame triangle in tests/kern-render/golden.mjs has no
external assets. Run `node --test tests/kern-render/*.test.mjs` to verify
both hashes, the transform change, immutable uploads and rejection of
invalid packets. A test caught a mistaken truncation fixture that removed
only arena padding. The invalid case now removes an index byte.

The capacity limits are provisional. Larger city profiles, timing comparisons
and the intermittent Des Moines 56-second shadow difference remain outside
the box and Pavilion baseline. Keep the reference engine as default.
