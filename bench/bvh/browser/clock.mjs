// Milliseconds on a clock that a page and its workers nearly share: each has
// its own origin, and Chrome rounds both parts. page.mjs allows for that.
// bundle.mjs puts this file in the place of ../worker/clock.mjs.
export const now = () => performance.timeOrigin + performance.now();
