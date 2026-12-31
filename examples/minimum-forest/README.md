# minimum-forest

Kruskal's minimum spanning forest over a fixed 7-node weighted graph, written in
Kern with `std/graph` (`DisjointSets`) and `std/sort` (`sort.by`).

## Graph

The seven nodes are numbered 0 through 6. The input edges appear in this order.

| Edge | Weight | Role |
| --- | ---: | --- |
| `0-3` | 5 | Redundant heavier chord in `{0, 1, 2, 3}` |
| `1-2` | 2 | Tied at weight 2 and redundant after `0-1` and `0-2` |
| `2-3` | 3 | Connects node `3` to `{0, 1, 2}` |
| `0-2` | 2 | Second of the tied edges kept |
| `4-5` | 1 | Lightest edge in a separate component `{4, 5}` |
| `0-1` | 2 | First of the tied edges kept |

Node `6` has no incident edges, leaving three disconnected components
(`{0, 1, 2, 3}`, `{4, 5}`, and `{6}`). Because `std/sort.by` is unstable,
`edge_less` breaks equal-weight ties by `(u, v)` so the chosen forest is
deterministic.

## Reproduce

Run these commands from the repository root with Go and Clang installed.

```sh
work=$(mktemp -d)
go build -o "$work"/kern ./cmd/kern
"$work"/kern run examples/minimum-forest/main.kern
"$work"/kern build --opt=debug -o "$work"/minimum-forest-debug examples/minimum-forest/main.kern
"$work"/minimum-forest-debug
"$work"/kern build --opt=release -o "$work"/minimum-forest-release examples/minimum-forest/main.kern
"$work"/minimum-forest-release
```

With the compiler on `PATH`, `(cd examples/minimum-forest && kern run)` also
runs the project via `kern.mod`.

## Expected output

```text
keep 4-5 weight=1
keep 0-1 weight=2
keep 0-2 weight=2
skip 1-2 weight=2
keep 2-3 weight=3
skip 0-3 weight=5
forest edges=4 skipped=2 weight=8 components=3
component 0 size=4
component 4 size=2
component 6 size=1
```
