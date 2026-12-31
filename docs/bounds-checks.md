# Which bounds checks the compiler proves

Every index `xs[i]` and every slice `xs[a:b]` has a bounds check. The
compiler removes a check it can prove always passes and keeps the rest,
which run when the program runs and trap if they fail. `kern
show-bounds-checks` lists every check as `proven`, with the reason, or
`runtime-checked`.

This guide describes the shipping Go compiler. In the
[Kern-built compiler](../selfhost/PLAN.md#verification), use `show-bounds-checks`
for [source locations and hints](../selfhost/PLAN.md#inspecting-source-sites)
or `emit-ir` to look for `proven.checked.index` and other operations marked `proven.`.
Release builds expand small direct calls before proving bounds and
checking budgets. A loop guard can prove an access inside an inlined
helper. Any remaining check still counts against the helper’s budget.
Larger helpers and loop hoisting can give different results in Go.

The proof is local to one function (after release inlining of small
helpers) and follows the function's control flow. It proves only what
the rules below give. A check the rules do not cover stays checked even
when the index is obviously in range to a reader.

## What proves a check

A check is proven when one of these holds on every path that reaches
it.

**A guard on the same length** (`dominated_by_check`). An earlier branch
condition or an earlier check compares the index against the length of
the place being indexed:
- `if i < len(xs) { ... xs[i] ... }`, and a `while i < len(xs)` loop's
  body;
- a `for i in 0usize..len(xs)` loop indexing `xs[i]`;
- `&&` conditions count: `if i < len(xs) && j < len(ys)` guards both,
  and so do conditions inside parentheses, so
  `if !(i < len(xs) && j < len(xs)) { return 0u64 }` guards the accesses
  after it.

What counts as "the same index":
- the same local, or a local copied from it (`j := i`) with no store in
  between;
- the same pure expression recomputed (`xs[a + b]` under `a + b <
  len(xs)`);
- an index plus or minus a literal: `i + 1 < len(xs)` covers `xs[i]` and
  `xs[i + 1]`; `i < len(xs)` covers `xs[i - 1]`; `x <= y` gives
  `x - 1 < y`, so `n <= len(xs)` covers `xs[n - 1]` (not `xs[n]`) and
  `i + 2 <= len(xs)` covers `xs[i + 1]`.

What counts as "the same length":
- `len` of the same access (it never changes) or of the same array;
- an array's length from its type, so a literal equal to it is that
  length;
- a guard `len(a) == len(b)` makes the two lengths one, and `len(xs) ==
  K` gives `K - 1 < len(xs)`.

A length comparison can also justify an index in one direction. After
`if len(b) < len(a) { return }`, a loop with `i < len(a)` can read
`b[i]`. The same test does not justify `b[i + 1usize]`. The bootstrap
compiler looks through one intermediate length for nonnegative index
offsets, skipping this extra search above 64 active strict bounds.

**A constant bound** (`constant`). A literal index into an array whose
type gives its length, or an index bounded by a constant below that
length:
- a mask by a literal, `x & 7u64` into a `[8]` array;
- a remainder by a literal, `x % 16u64` into a `[16]` array;
- a local every store to which, on every path, was so bounded;
- through conversions to an unsigned type and plus a constant offset.

A mask by a value one below the length, `x & (len(xs) - 1usize)`, is
also proven: the subtraction is checked, so for an empty `xs` it traps
before the index is reached.

**Slices.** A slice `xs[lo:hi]` is proven when its high bound is in
range and its low bound is not above the high one. The high bound is in
range when it is:
- `len(xs)` (or omitted);
- a literal within an array's length, or the literal 0;
- a value plus a literal under a guard that keeps it within the length:
  `h[0usize:n]` and `h[i:n]` under `n <= len(h)`, and `h[i:i + 2usize]`
  under `i + 2usize <= len(h)`.

The low bound is not above the high one when it is `0usize` (or
omitted), a literal not above a literal high bound, the same value with
a smaller offset (`a[i:i + 2usize]`), or under a guard against the high
bound: `a[s:e]` under `s <= e`, and `a[s:len(a)]` under `s <= len(a)`.

**Loop-invariant and monotone hoisting (release builds).** Before the
proof pass runs in `--opt=release`, the optimizer (`HoistChecks`) lifts
loop-body bounds checks that execute on iteration 0 before any observable
side effect into a pre-loop check guarded by the loop header's own
condition, whenever every update to the indexed local in the loop body
preserves the bound established by that check (loop-invariant, monotone
decreasing via checked unsigned subtraction, or constant-bounded below an
array's length via mask/remainder). The proof pass then marks the in-loop
check proven so the hot loop runs check-free while the pre-loop check
preserves exact trap kind, span, and zero-iteration behavior.

## What does not prove a check

Nothing beyond the rules above is assumed. In particular:
- **A signed comparison** proves nothing, and a wrapping operation is
  not read as an offset.
- **A store to the index, a call that takes it by `edit`, or a store
  through an access that may reach it** forgets what the guard
  established, even when the stored value is the same (`i = i0` after
  `if i < len(xs)` with `i := i0`). A call that cannot reach the index
  forgets nothing about it, and the lengths of arrays and sequences
  survive every call.
- **A high bound read as a value minus a literal**: `h[0usize:n - 1usize]`
  under `n <= len(h)`, and `h[0usize:len(h) - 1usize]` even after
  `h[len(h) - 1usize]` passed; also through a local (`k := n - 1usize`
  and `h[0usize:k]`).
- **Arithmetic the rules do not track**: a midpoint `(lo + hi) / 2`, a
  reversed index `n - 1 - i`, `len(xs) - 1` under `len(xs) > 0`, a grid
  index `y * w + x` under `x < w && y < h`, a digit offset `c - 48`
  under a digit test.
- **A value's range from its type**: a `u8` converted to index a
  `[256]` array.
- **A remainder by a value**: `x % len(xs)`.
- **A relation between two variables** established elsewhere: `j <= i`
  with `i < len(xs)`, an index a helper function returned, two pointers
  that meet, `len(ps) == len(xs) + 1`.

To make such an access proven, compute the index into a local and
compare that local against `len` of the indexed place on the path just
before the access, with no store to the local, and no call that edits
it, in between.

## Declaring a budget

A budget block before a function turns these rules into a check error.
With `budget { bounds_checks 0 }`, `kern check` and `kern build` fail
when the function has a runtime-checked bounds check, and the error
names every one (spec §7, rule 7.6; `docs/ownership.md` Rule 7.6):

```kern
module rank

// rank is the number of elements of the sorted xs below key.
budget { bounds_checks 0 }
func rank(xs: view[]u64, key: u64) -> usize {
    if len(xs) == 0usize || xs[len(xs) - 1usize] < key { return len(xs) }
    lo := 0usize
    hi := len(xs)
    while lo < hi {
        mid := (lo + hi) / 2usize
        if xs[mid] < key { lo = mid + 1usize } else { hi = mid }
    }
    return lo
}
```

```
rank.kern:176-196: error [BUDGET_EXCEEDED rule 7.6]: function `rank` has 2 runtime-checked bounds checks, budget 0: 6:29 `xs[len(xs) - 1usize]` (no guard establishes `len(xs) - 1usize < len(xs)` on every path to it, and the rules do not derive it from guards on the parts of `len(xs) - 1usize`: put `len(xs) - 1usize` in a local and test it below `len(xs)` just before the access); 11:12 `xs[mid]` (test `mid < len(xs)` on every path to it)
```

Each location carries the hint of its reason (next section). Both are
forms the rules do not track: `len(xs) - 1` under a length test, and a
midpoint. Rewritten as the previous section says, with each
index in a local compared against `len(xs)` just before the access, the
function meets its budget:

```kern
budget { bounds_checks 0 }
func rank(xs: view[]u64, key: u64) -> usize {
    if len(xs) == 0usize { return 0usize }
    last := len(xs) - 1usize
    if last < len(xs) && xs[last] < key { return len(xs) }
    lo := 0usize
    hi := len(xs)
    while lo < hi {
        mid := (lo + hi) / 2usize
        if mid < len(xs) && xs[mid] < key { lo = mid + 1usize } else { hi = mid }
    }
    return lo
}
```

The count is the function's `runtime-checked` entries of
`show-bounds-checks` at the command's `--opt` level, `debug` by default.
A check in a helper counts in the helper, also where release inlining
copies it into the caller, and release inlining can prove a helper's
check that debug leaves checked, so a budget met with `--opt=release`
may fail at `debug`. `kern run`, `kern test` and the show queries do
not enforce budgets, so a program over its budget still runs. The same
block takes `copies` and `allocations`, counted from `show-copies` and
`show-allocations`.

## Why a check is not proven

`kern show-bounds-checks` (at `schema_version` 0.5) gives every
runtime-checked bounds check a `reason` and a `hint`, and a
`BUDGET_EXCEEDED` for `bounds_checks` puts each location's hint in its
message (`specs/unproven-reasons`). The reason is judged from the source
of the function that contains the access. A *guard* here is a comparison
`v + a < len(q)` (or `<=`, `>`, `>=`, either way round) in an `if` or
`while` condition, or a header `for v in a..len(q)`, in the same body as
the access (a closure's body is its own); `v` is a name or field path and
`a` an optional literal offset. The first reason that applies is given:

| reason | when | example access |
|---|---|---|
| `guard_not_on_every_path` | a guard on the same length covers the index but does not hold on every path to it: a path bypasses it or takes its other branch, or a store, an edit call or a write after it forgets it | `xs[i]` after `if c { if i >= len(xs) { return 0u64 } }` |
| `guard_too_weak` | a guard on the same length bounds the index's variable, but not by enough as the rules read it | `xs[i + 1usize]` under `i + 1usize <= len(xs)` |
| `other_length` | a guard bounds the index's variable by another place's length | `xs[i]` under `i < len(ys)` |
| `type_range` | the index is a narrower unsigned value converted, into an array its type's range fits | `counts[usize(b)]` with `b: u8`, `counts: [256]u64` (mask it: `usize(b) & 255usize`) |
| `remainder_by_value` | the index is a remainder by a value | `src[i % len(src)]` |
| `computed_index` | the index is computed, not a variable plus or minus a literal | `s[n - 1usize - i]`, `xs[len(xs) - 1usize]` |
| `no_guard` | any other index: no guard at all | `xs[mid]`, `ps[0usize]` |
| `slice_high_bound` | a slice's high bound is not proven | `h[0usize:n]` with no guard (test `n <= len(h)`), `h[0usize:n - 1usize]` (slice to `len(h)` and test each index) |
| `slice_low_bound` | a slice's high bound is proven and its low bound is not | `a[s:e]` under `e <= len(a)` alone (test `s <= e`) |

Every hint gives a rewrite the rules prove: test the index (put in a
local first when it is computed) below `len` of the indexed place just
before the access, or mask a converted byte. For a slice, test the high
bound `<=` the length and, when the low bound is not 0, the low bound
`<=` the high one (test `s <= n && n <= len(h)` just before it),
putting a computed bound in a local first. The exception is a high bound
the rules read as a value minus a literal, which no guard proves. For
that one the hint gives the form that is always proven: slice to the
length, `h[0usize:len(h)]` (or `h[s:len(h)]` after testing
`s < len(h)`), and test each index below the slice's length. That
rewrite no longer traps when the bound is past the end; whether that is
right is the program's decision.
