// Run the same functions and bytes in Node and in a self-contained Chrome page.
import {createHash} from "node:crypto";
import {readFileSync, writeFileSync} from "node:fs";
import {join} from "node:path";
import {openLibrary} from "../../examples/wasm64/host.mjs";
import {testSuite} from "./suite.mjs";

function testHosts({suite, packet, slot}) {
  function equal(actual, expected, where) {
    if (actual !== expected) throw Error(`${where}: expected ${expected}, got ${actual}`);
  }
  function rejects(call, pattern) {
    try { call(); } catch (err) {
      if (pattern.test(err.message)) return err;
      throw err;
    }
    throw Error(`expected rejection matching ${pattern}`);
  }

  testSuite(suite);
  const parser = openLibrary(packet, {packet_sum: ["usize", "u32"]});
  const p = parser.reserve(65541);
  const input = parser.view(p, 65541);
  function sum(bytes) {
    input.set(bytes);
    return parser.call("packet_sum", p, bytes.length);
  }
  const valid = [0, 1, 0, 2, 0, 3, 10, 20, 12];
  equal(sum(valid), 42n, "packet");
  equal(sum([...valid, 123]), 42n, "trailing byte");
  for (let n = 0; n < valid.length; ++n)
    equal(sum(valid.slice(0, n)), n < 6 ? -1n : -2n, "truncated packet");
  equal(sum([0, 1, 0, 2, 0, 0]), 0n, "empty packet");
  equal(sum(new Uint8Array(65541).fill(255)), 65535n * 255n, "max payload");

  const slots = openLibrary(slot, {reported: [], store_slot: ["usize"]});
  equal(slots.call("reported"), 16n, "slot size");
  const ptr = slots.reserve(16);
  slots.view(ptr, 16, 8).fill(0);
  slots.call("store_slot", ptr);
  slots.reserve(1);
  const view = slots.view(ptr, 16, 8); // Renew after growth.
  const data = new DataView(view.buffer, view.byteOffset, view.byteLength);
  equal(data.getBigUint64(0, true), ptr, "slot address");
  equal(data.getUint32(8, true), 42, "slot tag");
  rejects(() => slots.view(ptr + 1n, 16, 8), /Invalid host memory range/);
  rejects(() => slots.view(0n, 1), /Invalid host memory range/);

  const module = new WebAssembly.Module(suite);
  const signatures = {choice: ["usize"]};
  const first = openLibrary(module, signatures);
  rejects(() => first.call("choice", -1n), /Invalid Kern arguments/);
  equal(first.call("choice", 0n), 42, "input error leaves instance usable");
  const record = rejects(() => first.call("choice", 2n), /Kern bounds/);
  equal(record.kind, "bounds", "reported trap kind");
  equal(record.file.endsWith("suite.kern"), true, "reported trap file");
  equal(record.start, 2062n, "reported trap start");
  equal(record.end, 2071n, "reported trap end");
  rejects(() => first.call("choice", 1n), /Retired Kern instance/);
  rejects(() => first.reserve(1), /Retired Kern instance/);
  equal(openLibrary(module, signatures).call("choice", 1n), 43, "fresh instance");
}

const dir = process.argv[2];
if (!dir) throw Error("usage: node tests/wasm64/hosts.mjs DIR");
const read = name => JSON.parse(readFileSync(join(dir, name + ".json"), "utf8")).result;
const layout = read("layout"), copies = read("copies");
const slot = layout.types.find(t => t.name === "Slot");
if (layout.target !== "wasm64-unknown-unknown" || copies.target !== layout.target ||
    slot.size !== 16 || slot.align !== 8 || slot.fields[0].size !== 8 || slot.fields[1].offset !== 8 ||
    !copies.copies.some(c => c.type === "[2]i32" && c.bytes === 8))
  throw Error("Kern inspection disagrees with the expected memory layout");
const modules = {};
const encoded = {};
for (const name of ["suite", "packet", "slot"]) {
  const bytes = readFileSync(join(dir, name + ".wasm"));
  modules[name] = bytes;
  encoded[name] = bytes.toString("base64");
  const hash = createHash("sha256").update(bytes).digest("hex");
  console.log(`Node ${process.version} ${name}.wasm ${bytes.length} bytes sha256=${hash}`);
}
testHosts(modules);
console.log("Node passed suite, packet, slot and reference host checks");

// Inline both dependency-free ES modules. No fetch, server or file origin
// exemptions are needed. PASS appears in the output only after execution.
const source = path => readFileSync(new URL(path, import.meta.url), "utf8");
writeFileSync(join(dir, "index.html"), `<!doctype html>
<meta charset="utf-8">
<title>Kern wasm64 qualification</title>
<output id="result">Pending</output>
<script type="module">
${source("../../examples/wasm64/host.mjs")}
${source("./suite.mjs")}
${testHosts.toString()}
const output = document.getElementById("result");
try {
  const modules = {};
  for (const [name, text] of Object.entries(${JSON.stringify(encoded)}))
    modules[name] = Uint8Array.from(atob(text), c => c.charCodeAt(0));
  testHosts(modules);
  output.textContent = "PASS";
} catch (err) {
  output.textContent = "FAIL " + err.stack;
}
</script>\n`);
