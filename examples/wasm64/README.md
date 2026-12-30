# Call a Kern packet parser from JavaScript

Nine bytes are enough to see the whole boundary. The [Kern parser](../packet_parser/parser.kern)
reads a six-byte header and borrows the payload. A small [adapter](src/packet.kern)
exports `packet_sum`. JavaScript owns the buffer and gets an integer back.

| Source | Destination | Payload length | Payload | Sum |
| --- | --- | --- | --- | ---: |
| `00 01` | `00 02` | `00 03` | `0A 14 0C` | 42 |

## Start with wasm32

Use the [Go reference compiler from this checkout](../../docs/getting-started.md)
on `PATH`. Run from the repository root. Checking needs only Kern.
Building also needs Clang with the Wasm backend and `wasm-ld`.
Use a recent Node with BigInt integration for the host.

```sh
mkdir -p dist/wasm
kern check --target=wasm32 examples/wasm64/src/packet.kern examples/packet_parser/parser.kern
kern build --target=wasm32 --opt=release --stack-bytes=65536 -o dist/wasm/packet32.wasm \
  examples/wasm64/src/packet.kern examples/packet_parser/parser.kern
```

The host supplies the argument and return types so the loader can verify
the export signature. Try a valid packet, a short header and a truncated
payload using the same bytes.

```sh
node --input-type=module <<'JS'
import {readFileSync} from "node:fs";
import {openLibrary} from "./examples/wasm64/host.mjs";

const bytes = readFileSync("dist/wasm/packet32.wasm");
const parser = openLibrary(bytes, {packet_sum: ["usize", "u32"]},
                           "wasm32", {packet_sum: "i64"});
const packet = [0, 1, 0, 2, 0, 3, 10, 20, 12];
const ptr = parser.reserve(packet.length);
parser.view(ptr, packet.length).set(packet);
for (const length of [9, 4, 8]) {
  console.log(parser.call("packet_sum", ptr, length));
}
JS
```

Expect `42n`, `-1n` and `-2n`. The return type is `i64`, so even the
wasm32 module returns a JavaScript BigInt. The negative results are ordinary
parser errors. The instance remains usable.

## Build the Memory64 demo

Use a Memory64-capable Clang, linker, Node and browser. The existing
[demo builder](demo.mjs) uses the loader's wasm64 default.

```sh
mkdir -p dist/wasm
kern build --target=wasm64 --opt=release --stack-bytes=65536 -o dist/wasm/packet.wasm \
  examples/wasm64/src/packet.kern examples/packet_parser/parser.kern
node examples/wasm64/demo.mjs dist/wasm/packet.wasm dist/wasm/packet.html
```

Open `dist/wasm/packet.html` directly. The page embeds the module and
host. Change the last byte from `0C` to `0D` to make the sum 43.
To run the Node example above with this build, change the filename to
`packet.wasm` and the target argument to `"wasm64"`.

## Using the host

| Build target | ABI byte | JavaScript pointer | Result of `packet_sum` |
| --- | --- | --- | --- |
| `wasm32` | `0x02` | Number | BigInt |
| `wasm64` | `0x01` | BigInt | BigInt |

The [reference host](host.mjs) expects trusted modules. Pass the target
explicitly when integrating a new project. The host checks the ABI marker
and memory width. Providing the fourth argument also checks the typed
function signature. Keep the Kern declaration handy for signedness.

- Reserve scratch pages once and reuse them. Refresh views after memory
  growth. Supply alignment as the third argument to `view`.
- Each pointer and length must identify a valid initialized range for
  the duration of the call. Keep mutable output exclusive.
- An exception during execution retires the instance. Discard its views
  and open a fresh instance from the original module or bytes.

See the [library contract](../../specs/wasm64/SPEC.md), [engine tests](../../tests/wasm64/hosts.mjs)
and [Memory64 results](../../docs/reports/wasm64.md). For a host that
draws geometry, try [the Three.js starter](../web-graphics/README.md).
