#!/bin/sh
# Builds the compiler and standard library of a revision in a temporary
# directory, runs the tests here with them, and compares the measurements
# with the recorded ones.
#
#     bench/mesh/seams/run.sh [REVISION]    by default HEAD
#
# SEAMS_OUT=DIR, an absolute path, keeps the new CSV files there.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
revision=${1:-HEAD}
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
mkdir "$scratch/src"
git -C "$here" rev-parse --verify --quiet "$revision^{commit}" > /dev/null || { echo "no commit $revision here" >&2; exit 1; }
git -C "$(git -C "$here" rev-parse --show-toplevel)" archive -o "$scratch/src.tar" "$revision" go.mod go.sum cmd compiler runtime std
tar -xf "$scratch/src.tar" -C "$scratch/src"
(cd "$scratch/src" && go build -buildvcs=false -o "$scratch/kern" ./cmd/kern)
cd "$here"
"$scratch/kern" test --human
"$scratch/kern" build --opt=release -o "$scratch/seams" seams.kern > /dev/null
out=${SEAMS_OUT:-$scratch}
for table in shading handedness; do
    "$scratch/seams" $table > "$scratch/$table.csv"
    diff "$table.csv" "$scratch/$table.csv"
done
if [ "$out" != "$scratch" ]; then
    cp "$scratch/shading.csv" "$scratch/handedness.csv" "$out/"
fi
echo "The measurements are the recorded ones."
