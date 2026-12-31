# top-k

Keeps the K best records of a stream without storing the stream, using
`Heap.from_vec` and `Heap.replace_top` from `std/collections`.

- **Fill.** The first K records go into a `Vec`. `from_vec` takes over its
  storage and orders it in O(k).
- **Replace.** The heap keeps the worst record held at the top. A better record
  takes its place through `replace_top`, in O(log k) with no allocation.
  `replace_top` does not compare the two, so the caller must check first.
- **Rank.** Popping gives the worst first. The program reverses that for the
  final ranking.

For k ≥ 2 this takes O(n log k) time and O(k) storage. With k = 1 the
scan is linear. With k = 0 the function returns without reading the stream.

`Heap` is not stable, so `worse_first` breaks equal scores by arrival number and
the earlier record wins. In the output, #7 ties the worst score held and is
skipped. When #8 arrives, #6, the latest of the three 7s held, is evicted.

## Run

From the repository root, with `kern` on `PATH`:

```sh
kern run examples/top-k/main.kern
mkdir -p dist
kern build --opt=release -o dist/top-k examples/top-k/main.kern
dist/top-k
```

## Expected output

```text
top 4 of 16
fill    #0 score=0
fill    #1 score=7
fill    #2 score=7
fill    #3 score=9
replace #4 score=2 evicts #0 score=0
replace #5 score=4 evicts #4 score=2
replace #6 score=7 evicts #5 score=4
skip    #7 score=7
replace #8 score=8 evicts #6 score=7
replace #9 score=9 evicts #2 score=7
skip    #10 score=7
skip    #11 score=3
replace #12 score=8 evicts #1 score=7
skip    #13 score=5
skip    #14 score=7
skip    #15 score=6
rank 1 #3 score=9
rank 2 #9 score=9
rank 3 #8 score=8
rank 4 #12 score=8
top 4 of 2
fill    #0 score=0
fill    #1 score=7
rank 1 #1 score=7
rank 2 #0 score=0
top 0 of 3
```
