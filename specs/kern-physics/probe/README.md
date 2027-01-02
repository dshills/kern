# Ring reference experiment

This is the physics researcher's standalone numerical control, retained with
the [proposal](../SPEC.md). The Node checker omits the original optional
HTML export. No proposed library code is used. Run from the repository root
with Go and Node installed.

```sh
set -e
out=dist/physics-study
probe=specs/kern-physics/probe
mkdir -p "$out"
go build -o "$out/kern" ./cmd/kern
"$out/kern" build --target=wasm32 --opt=release -o "$out/kern.wasm" "$probe/ring.kern"
node "$probe/check.mjs" "$out/kern.wasm" > "$out/kern.txt"
cat "$out/kern.txt"
# with the self-hosted compiler built by scripts/bootstrap.sh and scripts/selfhost-rebuild.sh
dist/bootstrap/kern-self build --target=wasm32 --opt=release -o "$out/kern-self.wasm" "$probe/ring.kern"
node "$probe/check.mjs" "$out/kern-self.wasm" > "$out/kern-self.txt"
diff -u "$out/kern.txt" "$out/kern-self.txt"
```

The harness reserves space for its largest case, 12,801 frames of 194
doubles. Each frame holds 64 triples (x, y, outgoing broken flag), accounted
energy and momentum magnitude. It checks the intact solution only up to the
first break. The piece counter relies on cyclic adjacency. Do not use it for
general graphs. The export trusts the caller's memory reservation and the
fixture traps on coincident endpoints. Neither behavior is a public API.

On macOS arm64 with Node 26.15.1 and the checkout at `2ba98763`, both
drivers produced matching **printed rows** for all 18 cases. Each build also
repeated its entire exported 1× trace at 1,600 steps after a 2× run. The
printed comparison rounds values and the trace omits velocity. Neither
establishes cross-compiler bit equality or full checkpoint replay.
