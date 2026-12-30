importScripts("wasm_exec.js");

let moduleReady;
self.onmessage = async ({ data }) => {
  try {
    moduleReady ??= fetch("checker.bin").then(async (response) => {
      if (!response.ok) throw Error("Checker download failed");
      const bytes = response.body.pipeThrough(new DecompressionStream("gzip"));
      return WebAssembly.compile(await new Response(bytes).arrayBuffer());
    });
    const go = new Go();
    self.kernSource = data;
    self.sendDiagnostics = (json) =>
      self.postMessage({ diagnostics: JSON.parse(json) });
    await go.run(
      await WebAssembly.instantiate(await moduleReady, go.importObject),
    );
  } catch {
    self.postMessage({
      error: "Couldn’t load the compiler. Check your connection and retry.",
    });
  }
};
