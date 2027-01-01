# Spline Flight highlight clipping

An offline diagnostic for the PNG captures of
[`spline-flight.browser.mjs`](../spline-flight.browser.mjs). It reports how much
of the drawn scene has a color channel at 255. It needs only Node, writes
nothing and has no pass mark. Compare captures of the same pose.

```sh
node --test tests/web-graphics/spline-exposure.test.mjs
node tests/web-graphics/spline-exposure/measure.mjs [capture.png | directory]...
```

Without arguments it reads `dist/web-graphics/spline-flight/captures/`.
`any` counts pixels with at least one channel at 255, and `all` counts pure
white. Every column is a percentage of `scene px`.

## What counts as scene

1. **Page UI.** Only the canvas box counts: x 418–1439, y 69–836 of the
   1440 × 900 page. The end of the title overlaps it, so the box x 418–459,
   y 372–454 is left out, including any scene behind it.
2. **Background.** The canvas is transparent over a CSS radial gradient, not one
   flat color. `backdrop` calculates that gradient from the rule in
   [`stage.html.in`](../../../examples/web-graphics/stage.html.in). A pixel
   within 1.5 levels of it in every channel is background.

The tool first checks the gradient beside the canvas, where nothing else is
drawn. It refuses a capture of another size, or one where that area differs.
After a change to the page's layout or gradient, update the constants in
`measure.mjs`. The check cannot notice a title that only grew wider.

The background never exceeds 59, so the tolerance cannot hide a clipped pixel.
It only affects the number of scene pixels. On the 12 captures of 2027-01-01,
tolerances from 1 to 4 changed `any` by at most 0.004 percentage points.

## Limits

- 255 in an 8-bit capture means "at or above the top of the range". It does not
  tell how far above, or whether a saturated color was intended.
- Scene pixels that match the gradient count as background. Edge pixels blended
  with it count as scene.
- Shares depend on the pose and on how much of the picture the scene fills.
