// Milliseconds on a clock that all threads of a Node process share. A
// browser would need performance.timeOrigin + performance.now(), which is
// coarser.
export const now = () => Number(process.hrtime.bigint()) / 1e6;
