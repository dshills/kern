#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
export KERN="${KERN:-$(command -v kern)}"
web=examples/web-graphics
project=$PWD/$web/metropolis/prototype
out=$PWD/dist/metro-tiny
mkdir -p "$out"
case "$(uname -sm)" in
  'Darwin arm64') target=aarch64-apple-macosx ;;
  'Darwin x86_64') target=x86_64-apple-macosx ;;
  'Linux aarch64') target=aarch64-unknown-linux-gnu ;;
  'Linux x86_64') target=x86_64-unknown-linux-gnu ;;
  *) exit 2 ;;
esac
(
  cd "$project"
  "$KERN" check
  "$KERN" build --target="$target" -o "$out/trace" trace.kern
)
"$KERN" test "$project/tiny/map.kern"
"$out/trace" > "$out/trace.txt"
for mode in wasm32 wasm64; do
  node "$web/build-scenes.mjs" --project "$project" --target "$mode" --out "$out"
done
node tests/web-graphics/metropolis/prototype.mjs
