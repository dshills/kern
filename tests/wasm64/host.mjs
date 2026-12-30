import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../../examples/wasm64/host.mjs";

// Exercise the reference host with the isolated stack probe.
const raw = readFileSync(process.argv[2]);
const tag = Buffer.from([0,10,8,...Buffer.from("kern.abi"),1]);
const signatures = {frame:["i32","usize"]};
for (const sections of [[],[tag,tag],[Buffer.from([...tag.slice(0,-1),2])]]) {
  assert.throws(() => openLibrary(Buffer.concat([raw,...sections]), signatures), /ABI v1/);
}
const module = new WebAssembly.Module(Buffer.concat([raw,tag]));
const lib = openLibrary(module, signatures);
const p = lib.reserve(8);
lib.view(p,8,8)[0] = 42;
lib.reserve(1);
assert.equal(lib.view(p,8)[0],42);
for (const ptr of [0n,p+1n,1n<<63n]) assert.throws(() => lib.view(ptr,8,8), RangeError);
assert.throws(() => lib.reserve(-1), RangeError);
assert.throws(() => lib.call("frame", 2**32, 0n), TypeError);
assert.throws(() => lib.call("frame", 0, -1n), TypeError);
assert.throws(() => lib.call("frame", 256, 0n), {kind:"stack",start:1n,end:2n});
assert.throws(() => lib.call("frame",0,0n), /Retired/);
assert.throws(() => lib.view(p,1), /Retired/);
assert.equal(openLibrary(module,signatures).call("frame",0,0n),65296n);
