#!/bin/sh
set -eu
cd "$(dirname "$0")/../../.."
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
go build -o "$scratch/kern" ./cmd/kern
cd bench/meshlet/refit
"$scratch/kern" test --human >&2
"$scratch/kern" build --opt=release -o "$scratch/flight" refit.kern >&2
"$scratch/flight"
