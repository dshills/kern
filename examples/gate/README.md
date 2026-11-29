# gate

A program that keeps a record of what its hot functions cost, and fails
when the cost grows. The command and the record are described in
[docs/cost-gate.md](../../docs/cost-gate.md).

`kern.gate.json` names two functions of `gate.kern` as roots and records,
for each, the allocation sites, runtime bounds checks and copies in
everything it can reach, and the places in that code the compiler cannot
see into. From this directory:

```bash
kern gate --human
```

```
root `gate.checksum`: proven; allocations 1, bounds_checks 1, copies 0, unsafe_ops 0, foreign_calls 0, indirect_calls 0
root `gate.stamp`: assumed-unsafe; allocations 0, bounds_checks 0, copies 0, unsafe_ops 0, foreign_calls 1, indirect_calls 0
```

`checksum` costs one allocation site (`sums.push(s)`) and one runtime
bounds check (`xs[idx[i]]`, in `fold`, which it calls), and its counts are
`proven`: nothing it reaches is hidden from the compiler. `stamp` calls
the C library, so its counts are `assumed-unsafe`: they are what the
compiler sees, and the foreign function is not in them.

The two rewrites below each make a count fall. Neither passes.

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

When a cost is meant to change, the record changes with it, in the same
commit, where a reviewer sees it:

```bash
kern gate --update
```

rewrites `kern.gate.json` for the program as it is, with the roots and
the level the file already has. `go test ./cmd/kern -run TestGateExamples`
runs the gate on this directory, and applies the two rewrites above to a
copy to check that it still says what this page shows.
