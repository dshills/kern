# A passing program can still break its cost budget

[The checksum](gate.kern) prints two numbers and remembers both in a
vector. The [baseline](kern.gate.json) covers two roots, `gate.checksum`
and `gate.stamp`. Each root includes the code it can reach. See
[how Kern counts sites](../../docs/cost-gate.md) for the exact rules.

With [Kern on your PATH](../../README.md#try-kern), run from the
repository root.

```sh
(cd examples/gate && kern run && kern gate --human)
```

```text
checksums 16 2
kept 2
root `gate.checksum`: proven; allocations 1, bounds_checks 1, copies 0, unsafe_ops 0, foreign_calls 0, indirect_calls 0
root `gate.stamp`: assumed-unsafe; allocations 0, bounds_checks 0, copies 0, unsafe_ops 0, foreign_calls 1, indirect_calls 0
```

`checksum` costs one allocation site (`sums.push(s)`) and one runtime
bounds check (`xs[idx[i]]`, in `fold`, which it calls), and its counts are
`proven`: nothing it reaches is hidden from the compiler. `stamp` calls
the C library, so its counts are `assumed-unsafe`: they are what the
compiler sees, and the foreign function is not in them.

## Reproduce the README change

Try reserving capacity in a disposable copy. This leaves the source and
baseline in your checkout untouched.

```sh
trial=$(mktemp -d)
cp examples/gate/kern.mod examples/gate/kern.gate.json "$trial/"
sed '/^    sums.push(s)$/i\
    sums.reserve(8usize)
' examples/gate/gate.kern > "$trial/gate.kern"
(cd "$trial" && kern run && kern gate --human)
```

The program still prints `checksums 16 2` and `kept 2`. The gate exits
2 with `GATE_REGRESSION` and points to `sums.reserve(8usize)` at line 36.
The original push can still allocate. Inspect both entries with
`(cd "$trial" && kern show-reach --root=gate.checksum --opt=release)`.

**What if a rewrite makes a count fall?** The next two experiments show
why the gate also tracks unsafe operations and foreign calls. Both rewrites
are intentionally flawed. The second even leaks the allocated memory.

## Rewriting the indexed read with raw pointers

`fold`'s one bounds check goes away if it reads through a pointer:

```kern
contract { requires "p points at every sample idx selects" }
func fold(p: RawPtr[u64], idx: view[]usize) -> u64 {
```

```kern
        unsafe { s = s + ptr_load(ptr_offset(p, isize(idx[i]))) }
```

with `checksum` taking the pointer and passing it on, and `main` passing
`data.ptr_at(0usize)`. `show-bounds-checks` now lists no runtime check in
`fold`, and a `budget { bounds_checks 0 }` on it would pass. The gate:

```
gate.kern:1153-1191: error [GATE_REGRESSION rule 7.7]: root `gate.checksum` has 2 unsafe operations, baseline 0: gate.fold 27:26 `ptr_load(ptr_offset(p, isize(idx[i])))`, gate.fold 27:35 `ptr_offset(p, isize(idx[i]))`; its counts were proven and are now assumed-unsafe
```

The check did not become free: it became two operations the compiler
takes on trust, and the root is no longer `proven`.

## Replacing the Vec with memory from `malloc`

`checksum`'s one allocation site goes away if the sum is stored in memory
the C library hands out:

```kern
extern "C" func malloc(n: usize) -> RawPtr[u8]
```

```kern
contract { requires "the C library is linked" }
func checksum(xs: view[]u64, idx: view[]usize, sums: edit[Vec[u64]]) -> u64 {
    s := fold(xs, idx)
    unsafe {
        slot := ptr_cast[u64, u8](malloc(8usize))
        ptr_store(slot, s)
    }
```

`show-allocations` now lists nothing in `checksum`. The gate:

```
gate.kern:1466-1499: error [GATE_REGRESSION rule 7.7]: root `gate.checksum` has 2 unsafe operations, baseline 0: gate.checksum 39:17 `ptr_cast[u64, u8](malloc(8usize))`, gate.checksum 40:9 `ptr_store(slot, s)`; its counts were proven and are now assumed-unsafe
gate.kern:1484-1498: error [GATE_REGRESSION rule 7.7]: root `gate.checksum` has 1 foreign call, baseline 0: gate.checksum 39:35 `malloc(8usize)`; its counts were proven and are now assumed-unsafe
```

## Accepting a change

After reviewing a deliberate change, run this in the project directory.
For this experiment, stay in the temporary copy.

```bash
(cd "$trial" && kern gate --update && kern gate --human)
```

The update records the new counts in `kern.gate.json`, keeping the existing
roots and optimization level. Commit intentional changes with the code.

From the checkout root, `go test ./cmd/kern -run TestGateExamples`
runs the gate on this directory, and applies the two rewrites above to a
copy to check that it still says what this page shows.
