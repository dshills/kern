# byte-splice

Finds the smallest single replacement that turns one byte array into another,
applies it and verifies the result. An editor or a sync tool can send such a
splice instead of the whole file.

`find_splice` uses two functions from `std/bytes`:

1. `common_prefix_len(old, new)` gives the offset where the change starts.
2. `common_suffix_len` on the slices after that offset gives the bytes to keep
   at the end.

Finding the changed range takes O(n) time and allocates nothing. Applying
the edit builds a new vector from the unchanged prefix, the replacement
bytes and the unchanged suffix.

The suffix must come from the remaining slices. On the whole arrays, `aaa` and
`aa` share a prefix of 2 and a suffix of 2, but `aa` has only 2 bytes in all.

No contiguous replacement can remove or insert fewer bytes. Several may be
equally small: any one `a` can go from `aaa`. Taking the prefix first picks the
one that starts last.

`check_all` compares each splice with a search of every range of `old` that
does not use `std/bytes`. It covers every pair of arrays of up to five bytes,
each 0 or 255, and checks the size, the start and the rebuilt array. A mismatch
makes the program exit with status 1.

## Byte offsets and text

All offsets count bytes from 0, and a range `[start:end]` excludes its end. For
text, the program also prints the range in code points:

- After `é`, which takes two bytes, byte offsets run ahead of code points.
- `é` is `c3 a9` and `è` is `c3 a8`. Changing one to the other replaces one
  byte, so the splice starts inside a code point.

The inserted bytes may therefore not be valid UTF-8 by themselves. Apply a
splice to bytes, and never use its offsets as character positions. Binary data
has no code points, and NUL is an ordinary byte.

## Run

From the repository root, with `kern` on `PATH`:

```sh
kern run examples/byte-splice/main.kern
mkdir -p dist
kern build --opt=release -o dist/byte-splice examples/byte-splice/main.kern
dist/byte-splice
```

## Expected output

Removed and inserted bytes are in hexadecimal.

```text
edit: 31 -> 31 bytes
  old bytes [16:19], code points [15:18]
  remove 30 38 30
  insert 34 34 33
  rebuilt
insertion: 5 -> 10 bytes
  old bytes [5:5], code points [5:5]
  remove none
  insert 69 6e 64 65 78
  rebuilt
deletion: 16 -> 11 bytes
  old bytes [7:12], code points [7:12]
  remove 76 65 72 79 20
  insert none
  rebuilt
identical: 4 -> 4 bytes
  old bytes [4:4], code points [4:4]
  remove none
  insert none
  rebuilt
overlap: 3 -> 2 bytes
  old bytes [2:3], code points [2:3]
  remove 61
  insert none
  rebuilt
inside a character: 6 -> 6 bytes
  old bytes [4:5], code points [inside 3:4]
  remove a9
  insert a8
  rebuilt
binary: 6 -> 7 bytes
  old bytes [2:3]
  remove ff
  insert fe 01
  rebuilt
reference agrees on 3969 pairs
```
