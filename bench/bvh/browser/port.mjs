// What ../worker/worker.mjs uses of node:worker_threads, in a Web Worker.
// bundle.mjs puts this file in its place.
export const parentPort = {
  on: (kind, listener) => self.addEventListener(kind, event => listener(event.data)),
  postMessage: (message, transfer) => self.postMessage(message, transfer),
};
