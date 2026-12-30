# Calling the Kern packet parser from JavaScript

Run these commands from the checkout root with the Go reference compiler,
Clang and wasm-ld on PATH. The demo builder needs Node with Memory64.

```sh
mkdir -p dist/wasm
kern build --target=wasm64 --opt=release --stack-bytes=65536 -o dist/wasm/packet.wasm \
    examples/wasm64/src/packet.kern examples/packet_parser/parser.kern
node examples/wasm64/demo.mjs dist/wasm/packet.wasm dist/wasm/packet.html
```

Open `dist/wasm/packet.html` directly in a Memory64 browser. The page
contains the library and host. Change the last byte from 0C to 0D to
change the sum from 42 to 43. The [adapter](src/packet.kern) maps a
short header to −1 and truncated data to −2. It borrows the bytes for
one call to the [original parser](../packet_parser/parser.kern).

## Using the host

Given a trusted ABI v1 module in `bytes`, use [host.mjs](host.mjs) like this.

```js
import {openLibrary} from "./host.mjs";
const parser = openLibrary(bytes, {packet_sum: ["usize", "u32"]});
const ptr = parser.reserve(65541);
const packet = [0, 1, 0, 2, 0, 3, 10, 20, 12];
parser.view(ptr, packet.length).set(packet);
console.log(parser.call("packet_sum", ptr, packet.length)); // 42n
```

A raw pointer is a BigInt byte offset. Match the argument list to the
Kern declaration, including signedness. Reserve scratch pages once and
reuse them. Request a new view after growing memory. Pass the required
alignment as the third argument of `view`. The caller must ensure that
each pointer and length describe a valid initialized range.

An exception during execution retires the instance. Discard its views
and call `openLibrary` again with the original bytes or compiled module.
See the [ABI and target limits](../../specs/wasm64/SPEC.md) and the
[three-engine tests](../../tests/wasm64/hosts.mjs).
