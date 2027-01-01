#!/bin/sh
# WEIGHTS_OUT can name an existing directory for a copy of the verified CSV.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
mkdir "$scratch/app"
(cd "$here/../../.." && go build -o "$scratch/kern" ./cmd/kern)
sed 's/^func main() -> i32 {$/func seams_main() -> i32 {/' "$here/../seams/seams.kern" > "$scratch/app/seams.kern"
cp "$here/kern.mod" "$here/weights.kern" "$here/weights_test.kern" "$scratch/app"
cd "$scratch/app"
# Without files on the command line kern reads a request from an open stdin.
"$scratch/kern" test --timeout=60 --human < /dev/null
"$scratch/kern" build --opt=release -o "$scratch/weights" < /dev/null > /dev/null
"$scratch/weights" > "$scratch/results.csv"
diff "$here/results.csv" "$scratch/results.csv"
if [ -n "${WEIGHTS_OUT:-}" ]; then cp "$scratch/results.csv" "$WEIGHTS_OUT/"; fi
echo "The measurements match the recorded results."
