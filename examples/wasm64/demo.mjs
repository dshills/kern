// Produce a self-contained page that can run from file:// without a server.
import {readFileSync, writeFileSync} from "node:fs";
import {openLibrary} from "./host.mjs";

const [, , input, output] = process.argv;
if (!input || !output) throw Error("usage: node demo.mjs packet.wasm packet.html");
const bytes = readFileSync(input);
const lib = openLibrary(bytes, {packet_sum: ["usize", "u32"]});
const p = lib.reserve(9);
lib.view(p, 9).set([0, 1, 0, 2, 0, 3, 10, 20, 12]);
if (lib.call("packet_sum", p, 9) !== 42n) throw Error("unexpected packet result");

const source = name => readFileSync(new URL(name, import.meta.url), "utf8");
writeFileSync(output, source("packet.html.in")
  .replace("HOST_SOURCE", () => source("host.mjs"))
  .replace("WASM_BASE64", bytes.toString("base64")));
