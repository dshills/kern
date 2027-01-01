# Unsafe audit (PLAN.md 3.4)

Every `unsafe` block and `unsafe assert` in the standard library (the kern
containers), the benchmark programs and the executable fixtures, with the
contract that covers it and the run that exercises its failure path. Rule 6.4 requires a contract block on every
function that contains `unsafe`; `UNSAFE_MISSING_CONTRACT` enforces it
(`tests/negative/unsafe_missing_contract.kern`) and `UNSAFE_OP_OUTSIDE_UNSAFE`
rejects every enumerated operation outside a block
(`tests/negative/unsafe_op_outside_unsafe.kern`,
`tests/negative/packed_access_outside_unsafe.kern`).

## Standard library (`std/core.kern`)

The library containers (`Box`, `Vec`, `Pool`, `Arena`) are kern code over the
raw-pointer core (spec §6, Rule 6.6): every raw operation sits in an `unsafe`
block inside a method that carries a contract, and the rest of each container
is ordinary checked kern. The destructors only call the contracted `release`
methods (a destructor cannot carry a contract). The allocation helpers
`heap_alloc`, `heap_try_alloc`, `heap_alloc_zeroed`, `heap_try_alloc_zeroed`,
`heap_realloc`, `heap_try_realloc` and `heap_free` wrap `SystemAllocator`, whose §6 obligations (alignment a power
of two at most 4096, size a multiple of it, `realloc`/`free` with the values
of one live allocation) they satisfy by construction: every
request is `n * size_of[T]()` bytes at `align_of[T]()`, and `elems_bytes`
reports an unrepresentable product as `None` (`oom`, or `Err(OutOfMemory)`
from `Pool.alloc`/`Arena.alloc` and the `try_` forms of `Box` and `Vec`,
`specs/fallible-alloc/SPEC.md`; the `try_` forms reach only the `heap_try_*`
helpers, which `compiler/analysis/try_alloc_test.go` checks). Fields of a nocopy core struct are private
to the prelude (`NAME_PRIVATE`), so the invariants named in the contracts
cannot be broken from safe user code. `BoxIn` and `VecIn`
(`specs/alloc-containers`), `ArenaIn` and `PoolIn`
(`specs/alloc-containers-more`, `specs/in-forms`) and `map.MapIn`
(`specs/map-in`) call their held allocator `a` instead of the
`heap_*` helpers, with the same obligations: every request is
`n * size_of[T]()` bytes at `align_of[T]()`, and every `free` passes the
pointer, size and alignment of one earlier `alloc` of the same container.
A user allocator's `alloc` and `free` are not enumerated unsafe
operations; its own body carries its `unsafe` and contract.

Returning an access opened on raw memory (`ptr_view`, `ptr_edit`,
`ptr_view_seq`, `ptr_edit_seq`, `ptr_edit2`, `ptr_view2`, `ptr_view_edit`) is permitted only from inside
`unsafe` and is covered by the function's contract in place of the elision
rule (Rule 6.6); the resolver classifies these intrinsics as unsafe
operations like every `ptr_*` function.

The table below covers all 90 functions and 95 `unsafe` blocks in
`std/core.kern` (89 container and allocation functions with 94 blocks, plus
`Mutex.try_with` with 1 block). The fixtures
include `tests/run/containers.kern` (nested vectors,
pool and arena elements with destructors, `Box.into`, `copy` of a vector,
`pop`, `clear`), `tests/run/vec_resize.kern`, `tests/run/vec_extend.kern`, `tests/run/vec_remove_prefix.kern`, `tests/run/pool_handles.kern`, `tests/run/hello.kern`, `tests/run/sync_basics.kern` (`Mutex.try_with` returning `false` without calling its closure when held, including by the caller),
the in-place fixtures (`tests/run/{box,pool,arena}_*alloc_with*.kern`, `box_new_with*.kern`),
the allocator-generic fixtures (`tests/run/vecin_*.kern`, `tests/run/{arenain_poolin,in_alloc_with,poolin_get2}.kern`, `tests/trap/{boxin_released,vecin_bounds,poolin_stale,poolin_get2_same,poolin_get2_stale}.kern`, `tests/freestanding/vecin.kern`, each with a budget allocator that traps on a `free` naming no live allocation), the fallible-allocation fixtures (`tests/run/{box_try_new,vec_try,vec_try_size,vec_reserved_append,string_try}*.kern`,
`tests/freestanding/try_alloc.kern`), the
examples and the container benchmarks; the failure paths are the trap
fixtures `tests/trap/{bounds,vacant,generation,identity,disjoint,oom,vec_remove_prefix_bounds}.kern`, the `_oom` fixtures
of the `alloc_with` and `try_` forms, `tests/trap/oom_vec_grow.kern` (`testing.fail_next_alloc`), `tests/negative/mutex_try_acquire_unsafe.kern` (rejecting `try_acquire` and `held` outside `unsafe`)
(the span reported is the user-level call that entered the library, as the
runtime's C containers reported it) and the `_fail` benchmark twins. The
interpreter runs the same kern code over its byte-addressed heap, so the two
executions of every fixture compare the containers' behaviour directly.

| Function | Blocks | Raw operations | Contract |
|---|---|---|---|
| `heap_alloc` | 1 | `ptr_addr` | requires "align is a power of two at most 4096 and size is a multiple of it" |
| `heap_try_alloc` | 1 | `a.alloc`, `ptr_null` | requires "align is a power of two at most 4096 and size is a multiple of it" |
| `heap_alloc_zeroed` | 1 | `a.alloc_zeroed` | requires "align is a power of two at most 4096 and size is a multiple of it" |
| `heap_try_alloc_zeroed` | 1 | `a.alloc_zeroed`, `ptr_null` | requires "align is a power of two at most 4096 and size is a multiple of it" |
| `heap_realloc` | 1 | `ptr_addr` | requires "p, old_size and align are those of one live allocation; new_size is a multiple of align" |
| `heap_try_realloc` | 1 | `a.realloc`, `ptr_null` | requires "p, old_size and align are those of one live allocation; new_size is a multiple of align" |
| `heap_free` | 1 | `a.free` | requires "p, size and align are those of one live allocation" |
| `Box.new` | 1 | `heap_alloc`, `ptr_cast`, `ptr_store` | requires "the allocation holds one T until into or the destructor takes it" |
| `Box.new_with` | 1 | `heap_alloc`, `heap_free`, `ptr_cast`, `ptr_init` | requires "init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `Box.new_with_ctx` | 1 | `heap_alloc`, `heap_free`, `ptr_cast`, `ptr_init_ctx` | requires "init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `Box.try_new` | 1 | `heap_try_alloc`, `ptr_addr`, `ptr_cast`, `ptr_store` | requires "the allocation holds one T until into or the destructor takes it" |
| `Box.try_new_with` | 1 | `heap_free`, `heap_try_alloc`, `ptr_addr`, `ptr_cast`, `ptr_init` | requires "init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `Box.try_new_with_ctx` | 1 | `heap_free`, `heap_try_alloc`, `ptr_addr`, `ptr_cast`, `ptr_init_ctx` | requires "init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `Box.get` | 1 | `ptr_addr`, `ptr_view` | requires "p is null or addresses the live T owned by this Box" |
| `Box.at` | 1 | `ptr_addr`, `ptr_edit` | requires "p is null or addresses the live T owned by this Box" |
| `Box.into` | 1 | `heap_free`, `ptr_addr`, `ptr_cast`, `ptr_take` | requires "p is null or addresses the live T owned by this Box; the Box is consumed" |
| `Box.release` | 1 | `heap_free`, `ptr_addr`, `ptr_cast`, `ptr_take` | requires "p is null (after into) or addresses the live T owned by this Box" |
| `ptr_vec_reserve` | 1 | `heap_alloc`, `heap_realloc`, `ptr_cast` | requires "n > cap and data is the allocation for cap elements when cap is nonzero" |
| `Vec.reserve` | 1 | `ptr_vec_reserve` | requires "data addresses cap elements of which the first size are live" |
| `Vec.push` | 1 | `ptr_offset`, `ptr_store` | requires "data addresses cap elements of which the first size are live" |
| `Vec.pop` | 1 | `ptr_offset`, `ptr_take` | requires "data addresses cap elements of which the first size are live" |
| `Vec.resize` | 3 | `heap_alloc_zeroed`, `ptr_cast`, `ptr_load`, `ptr_offset`, `ptr_store`, `ptr_take` | requires "data addresses cap elements of which the first size are live; an all-zero copy of x owns nothing" |
| `Vec.extend` | 1 | `ptr_offset`, `ptr_store_seq` | requires "data addresses cap elements of which the first size are live; src does not overlap the spare capacity" |
| `Vec.try_reserve` | 1 | `heap_try_alloc`, `heap_try_realloc`, `ptr_addr`, `ptr_cast` | requires "data addresses cap elements of which the first size are live" |
| `Vec.try_push` | 1 | `ptr_offset`, `ptr_store` | requires "data addresses cap elements of which the first size are live" |
| `Vec.try_extend` | 1 | `ptr_offset`, `ptr_store_seq` | requires "data addresses cap elements of which the first size are live; src does not overlap the spare capacity" |
| `Vec.try_resize` | 3 | `heap_try_alloc_zeroed`, `ptr_addr`, `ptr_cast`, `ptr_load`, `ptr_offset`, `ptr_store`, `ptr_take` | requires "data addresses cap elements of which the first size are live; an all-zero copy of x owns nothing" |
| `Vec.get` | 1 | `ptr_offset`, `ptr_view` | requires "data addresses cap elements of which the first size are live" |
| `Vec.ptr_at` | 1 | `ptr_offset` | requires "data addresses cap elements of which the first size are live" (bounds-checked; the pointer is used only inside `unsafe`) |
| `Vec.at` | 1 | `ptr_edit`, `ptr_offset` | requires "data addresses cap elements of which the first size are live" |
| `Vec.as_view` | 1 | `ptr_view_seq` | requires "data addresses cap elements of which the first size are live" |
| `Vec.as_edit` | 1 | `ptr_edit_seq` | requires "data addresses cap elements of which the first size are live" |
| `Vec.clear` | 1 | `ptr_offset`, `ptr_take` | requires "data addresses cap elements of which the first size are live" |
| `Vec.remove_prefix` | 2 | `ptr_copy`, `ptr_offset`, `ptr_take` | requires "data addresses cap elements of which the first size are live" |
| `Vec.clone` | 1 | `ptr_copy`, `ptr_offset`, `ptr_store`, `ptr_view` | requires "data addresses cap elements of which the first size are live" |
| `Vec.release` | 1 | `heap_free`, `ptr_cast` | requires "data addresses cap elements of which the first size are live" |
| `BoxIn.try_new_in` | 1 | `a.alloc`, `ptr_cast`, `ptr_store` | requires "the allocation from a holds one T until release takes it" |
| `BoxIn.get` | 1 | `ptr_addr`, `ptr_view` | requires "p is null or addresses the live T allocated from a" |
| `BoxIn.at` | 1 | `ptr_addr`, `ptr_edit` | requires "p is null or addresses the live T allocated from a" |
| `BoxIn.release` | 1 | `ptr_addr`, `ptr_cast`, `ptr_take`, `self.a.free` | requires "p is null or addresses the live T allocated from a" |
| `VecIn.try_reserve` | 1 | `ptr_cast`, `ptr_copy`, `self.a.alloc`, `self.a.free` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `VecIn.try_push` | 1 | `ptr_offset`, `ptr_store` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `VecIn.try_extend` | 1 | `ptr_offset`, `ptr_store_seq` | requires "data addresses cap elements allocated from a, of which the first size are live; src does not overlap the spare capacity" |
| `VecIn.pop` | 1 | `ptr_offset`, `ptr_take` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `VecIn.get` | 1 | `ptr_offset`, `ptr_view` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `VecIn.at` | 1 | `ptr_edit`, `ptr_offset` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `VecIn.as_view` | 1 | `ptr_view_seq` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `VecIn.as_edit` | 1 | `ptr_edit_seq` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `VecIn.clear` | 1 | `ptr_offset`, `ptr_take` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `VecIn.release` | 1 | `ptr_cast`, `self.a.free` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `ArenaIn.try_grow` | 1 | `ptr_cast`, `ptr_copy`, `self.a.alloc`, `self.a.free` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `ArenaIn.try_alloc` | 1 | `ptr_offset`, `ptr_store` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `ArenaIn.try_alloc_with` | 1 | `ptr_init`, `ptr_offset` | requires "data addresses cap elements allocated from a, of which the first size are live; init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `ArenaIn.try_alloc_with_ctx` | 1 | `ptr_init_ctx`, `ptr_offset` | requires "data addresses cap elements allocated from a, of which the first size are live; init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `ArenaIn.get` | 1 | `ptr_offset`, `ptr_view` | requires "data addresses cap elements of which the first size are live" |
| `ArenaIn.at` | 1 | `ptr_edit`, `ptr_offset` | requires "data addresses cap elements of which the first size are live" |
| `ArenaIn.release` | 1 | `ptr_cast`, `ptr_offset`, `ptr_take`, `self.a.free` | requires "data addresses cap elements allocated from a, of which the first size are live" |
| `PoolIn.meta_at` | 1 | `ptr_cast`, `ptr_offset` | requires "i < cap" |
| `PoolIn.elem_at` | 1 | `ptr_cast`, `ptr_offset` | requires "i < cap" |
| `PoolIn.try_grow` | 1 | `ptr_cast`, `ptr_copy`, `self.a.alloc`, `self.a.free` | requires "the two buffers hold cap entries allocated from a; the first count slots are initialized" |
| `PoolIn.try_alloc` | 1 | `ptr_load`, `ptr_offset`, `ptr_store` | requires "the two buffers hold cap entries allocated from a; the first count slots are initialized" |
| `PoolIn.try_alloc_with` | 1 | `ptr_init`, `ptr_load`, `ptr_offset`, `ptr_store` | requires "the two buffers hold cap entries allocated from a; the first count slots are initialized; init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `PoolIn.try_alloc_with_ctx` | 1 | `ptr_init_ctx`, `ptr_load`, `ptr_offset`, `ptr_store` | requires "the two buffers hold cap entries allocated from a; the first count slots are initialized; init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `PoolIn.check` | 1 | `ptr_load` | requires "the two buffers hold cap entries; the first count slots are initialized" |
| `PoolIn.get` | 1 | `ptr_view` | requires "data addresses cap slots; slot idx holds a live element after check" |
| `PoolIn.at` | 1 | `ptr_edit` | requires "data addresses cap slots; slot idx holds a live element after check" |
| `PoolIn.get2` | 1 | `ptr_edit2` | invariant "a != b is checked at runtime; the two accesses are disjoint" |
| `PoolIn.free` | 1 | `ptr_load`, `ptr_offset`, `ptr_store`, `ptr_take` | requires "data addresses cap slots; slot idx holds a live element after check" |
| `PoolIn.release` | 1 | `ptr_cast`, `ptr_load`, `ptr_take`, `self.a.free` | requires "the two buffers hold cap entries allocated from a; the first count slots are initialized" |
| `Pool.meta_at` | 1 | `ptr_cast`, `ptr_offset` | requires "i < cap" |
| `Pool.elem_at` | 1 | `ptr_cast`, `ptr_offset` | requires "i < cap" |
| `Pool.grow` | 1 | `heap_free`, `heap_try_alloc`, `heap_try_realloc`, `ptr_addr`, `ptr_cast`, `ptr_copy` | requires "the two buffers hold cap entries; the first count slots are initialized" |
| `Pool.alloc` | 1 | `ptr_load`, `ptr_offset`, `ptr_store` | requires "the two buffers hold cap entries; the first count slots are initialized" |
| `Pool.alloc_with` | 1 | `ptr_init`, `ptr_load`, `ptr_offset`, `ptr_store` | requires "the two buffers hold cap entries; the first count slots are initialized; init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `Pool.alloc_with_ctx` | 1 | `ptr_init_ctx`, `ptr_load`, `ptr_offset`, `ptr_store` | requires "the two buffers hold cap entries; the first count slots are initialized; init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `Pool.check` | 1 | `ptr_load` | requires "the two buffers hold cap entries; the first count slots are initialized" |
| `Pool.get` | 1 | `ptr_view` | requires "data addresses cap slots; slot idx holds a live element after check" |
| `Pool.at` | 1 | `ptr_edit` | requires "data addresses cap slots; slot idx holds a live element after check" |
| `Pool.get2` | 1 | `ptr_edit2` | invariant "a != b is checked at runtime; the two accesses are disjoint" |
| `Pool.free` | 1 | `ptr_load`, `ptr_offset`, `ptr_store`, `ptr_take` | requires "data addresses cap slots; slot idx holds a live element after check" |
| `Pool.seed_generation` | 1 | `ptr_load`, `ptr_offset`, `ptr_store` | requires "the two buffers hold cap entries; the first count slots are initialized" |
| `Pool.release` | 1 | `heap_free`, `ptr_cast`, `ptr_load`, `ptr_take` | requires "the two buffers hold cap entries; the first count slots are initialized" |
| `Arena.grow` | 1 | `heap_try_alloc`, `heap_try_realloc`, `ptr_addr`, `ptr_cast` | requires "data addresses cap elements of which the first size are live" |
| `Arena.alloc` | 1 | `ptr_offset`, `ptr_store` | requires "data addresses cap elements of which the first size are live" |
| `Arena.alloc_with` | 1 | `ptr_init`, `ptr_offset` | requires "data addresses cap elements of which the first size are live; init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `Arena.alloc_with_ctx` | 1 | `ptr_init_ctx`, `ptr_offset` | requires "data addresses cap elements of which the first size are live; init initializes the whole T through out on Ok and leaves the storage uninitialized on Err" |
| `Arena.get` | 1 | `ptr_offset`, `ptr_view` | requires "data addresses cap elements of which the first size are live" |
| `Arena.at` | 1 | `ptr_edit`, `ptr_offset` | requires "data addresses cap elements of which the first size are live" |
| `Arena.release` | 1 | `heap_free`, `ptr_cast`, `ptr_offset`, `ptr_take` | requires "data addresses cap elements of which the first size are live" |
| `Mutex.try_with` | 1 | `self.try_acquire`, `self.held` | invariant "the lock is held from try_acquire to unlock, so the edit passed to f is exclusive for the call" |

The four runtime-provided objects keep their marker assertions (`std/core.kern`
also carries the contract `invariant "the lock guarantees exclusivity of the
returned edit while it is live"` on the `Mutex.lock` intrinsic); their
obligations are met by the C runtime (`runtime/hosted/src/kern_rt.c`) and the
interpreter:

| Declaration | Obligation | Exercised by |
|---|---|---|
| `unsafe assert Interior for Atomic` | every `Atomic` operation through a `view` is an atomic read-modify-write with the stated ordering (an LLVM atomic instruction on the inline cell natively, `atomicMu` in the interpreter) | `tests/concurrency/atomic_counter.kern` (two threads, 10,000 `fetch_add`), the litmus fixtures under `tests/concurrency/litmus/` |
| `unsafe assert Interior for Condvar` | `wait`, `wait_ns`, `notify_one` and `notify_all` update sequence and bound-mutex state through a `view` atomically (natively `_Atomic` sequence and mutex-identity fields with `kern_park`/`kern_park_ns`/`kern_unpark_*` in `runtime/hosted/src/rt_sync.c`; a channel and bound mutex in the interpreter); `wait`/`wait_ns` trap `explicit` when the guard is not held by the calling thread or names a different `Mutex` from the first wait | `tests/concurrency/condvar_handoff.kern`, `tests/concurrency/sync_timeouts.kern`, `tests/trap/condvar_mismatch.kern`, `tests/trap/condvar_wait_ns_mismatch.kern`, `tests/negative/condvar_guard.kern`, `tests/negative/condvar_wait_ns_guard.kern` |
| `unsafe assert Interior for Mutex` | `lock` is runtime-exclusive escalation (Rule 5.3.6; `invariant "the lock guarantees exclusivity of the returned edit while it is live"`): one holder at a time, recursive acquisition traps `explicit` (natively the runtime's own parking lock, whose owner word only the holder writes and which a thread finding its own id in traps before any wait, `docs/reports/perf-gaps.md`; the owner thread identifier in the interpreter) | `tests/concurrency/mutex_counter.kern`, `tests/concurrency/mutex_parked.kern`, `tests/trap/mutex_recursive.kern`, `tests/native_test.go` (`TestNativeStackTrapUnderMutexWithHandler`) |
| `unsafe assert Interior for Shared` | clones and drops update the count atomically (compare-exchange loop natively); overflow traps `overflow` | `tests/trap/overflow.kern` family (`testing.seed_shared_count`), `tests/concurrency/shared_handoff.kern` |

`std/map` (`std/map.kern`): `Map[K, V]` is a `MapIn` over the system
allocator (`docs/reports/perf-review.md` §2.1) and has two unsafe blocks,
both for the cursor protocol's two-name `for` (spec/types.md §7):

| Function | Blocks | Raw operations | Contract |
|---|---|---|---|
| `Map.cursor_entry` | 1 | `MapIn.cursor_entry` | invariant "the accesses are MapIn.cursor_entry's: the position is checked live, and the key and the value are in distinct buffers, so they are disjoint" |
| `Map.cursor_entry_mut` | 1 | `MapIn.cursor_entry_mut` | invariant "the accesses are MapIn.cursor_entry_mut's: the position is checked live, and the key and the value are in distinct buffers, so they are disjoint" |

Neither performs a raw operation: each hands on the two accesses `MapIn`'s
function of the same name returns, and is written inside `unsafe` because
a function returning several accesses must be (Rule 5.3.4). Every other
`Map` method is safe code over `MapIn`'s methods.
Exercised by `tests/run/for_cursor.kern` (Copy and `String` keys and
values, an edit of each value, tombstones, an empty map) and
`tests/run/map_order_kept.kern` in both engines.

`map.MapIn` (`specs/map-in`) keeps its table in three buffers from its
allocator, so its slot accessors, rebuild and release are raw-memory code
(29 unsafe blocks in `std/map.kern` in all, counting the two above):

| Function | Blocks | Raw operations | Contract |
|---|---|---|---|
| `map.state_word` | 1 | `ptr_view_seq`, `load_le` | Eight initialized state bytes fit starting at the offset. The borrow ends before table mutation. |
| `map.probe_in` | 1 | `probe_hashed` | Valid table, capacity returned if no slot exists. Hash computed from the search key. |
| `map.probe_hashed` | 1 | `ptr_load`, `ptr_offset`, `ptr_view` | At most one circuit of the table. Only full slots with matching hash tags open key views. |
| `map.probe_find` | 1 | `ptr_load`, `ptr_offset`, `ptr_view` | Same table requirements. Returns capacity on a miss. |
| `map.probe_empty` | 1 | `ptr_load`, `ptr_offset` | Key absent, no tombstones. A full scan returns capacity. |
| `MapIn.state` | 1 | `ptr_load`, `ptr_offset` | requires "i < cap; states addresses cap bytes" |
| `MapIn.key_ptr` | 1 | `ptr_offset` | requires "i < cap; keys addresses cap keys" |
| `MapIn.val_ptr` | 1 | `ptr_offset` | requires "i < cap; vals addresses cap values" |
| `MapIn.slot` | 1 | `map.probe_in` | Zero capacity checked before probing. |
| `MapIn.try_table` | 1 | `ptr_cast`, `ptr_offset`, `ptr_store`, `self.a.alloc`, `self.a.free` | ensures "Ok holds three buffers of 2^bits slots allocated from a, every state empty (0), which only adopt and free_table release" |
| `MapIn.try_rebuild` | 1 | `ptr_offset`, `ptr_store`, `ptr_take`, `ptr_load`, `map.state_word` | requires "the three buffers address cap slots allocated from a; full slots hold initialized entries". The requested capacity must leave a spare slot, checked before allocation. |
| `MapIn.free_table` | 1 | `ptr_cast`, `self.a.free` | requires "the three buffers address cap slots allocated from a; no slot holds a live entry the caller still needs" |
| `MapIn.place` | 1 | `probe_hashed`, `ptr_offset`, `ptr_store`, `ptr_take` | requires "cap > 0 and the table has a free slot within its 3/4 load" |
| `MapIn.contains`, `MapIn.find` | 2 | `probe_find` | Empty table checked before probing. Lookup stops at an empty slot or after one circuit. |
| `MapIn.get` | 1 | `probe_find`, `ptr_offset`, `ptr_view` | requires "a full slot holds an initialized value" |
| `MapIn.at` | 1 | `probe_find`, `ptr_offset`, `ptr_edit` | requires "a full slot holds an initialized value" |
| `MapIn.key_at` | 1 | `ptr_view` | requires "a full slot holds an initialized key" |
| `MapIn.value_at` | 1 | `ptr_view` | requires "a full slot holds an initialized value" |
| `MapIn.value_at_mut` | 1 | `ptr_edit` | requires "a full slot holds an initialized value" |
| `MapIn.remove_ref` | 1 | `probe_find`, `ptr_store`, `ptr_offset`, `ptr_take` | Only a live matching key is removed. Mark deleted before destroying key and returning value. |
| `MapIn.remove_at` | 1 | `ptr_offset`, `ptr_store`, `ptr_take` | requires "a full slot holds an initialized entry" |
| `MapIn.cursor_entry` | 1 | `ptr_view2` | invariant "the position is checked live, so the key and the value are initialized; they are in distinct buffers, so the accesses are disjoint" |
| `MapIn.cursor_entry_mut` | 1 | `ptr_view_edit` | invariant "the position is checked live, so the key and the value are initialized; they are in distinct buffers, so the accesses are disjoint" |
| `MapIn.each` | 1 | `ptr_view2` | requires "full slots hold initialized entries" |
| `MapIn.each_mut` | 1 | `ptr_view_edit` | requires "full slots hold initialized entries" |
| `MapIn.destroy_slot` | 1 | `ptr_take` | requires "i < cap and slot i is full; it holds the parts named, initialized, and nothing reads them again before drop_table" |

`MapIn.try_table` is the allocation half of what `try_rebuild` was, apart
so that `Map`'s `with_bits` can make a first table for a key type that is
not `Hashable`; `MapIn.adopt` installs its result, and has no unsafe block
but a contract (the map holds no table). The result is a `map.Table`,
which is nocopy: its fields are the module's own, so only `try_table`
makes one, and `adopt` takes it by move. `MapIn.destroy_slot` is the block
`release` had, so that `release` (key then value, first slot to last) and
`release_map_order` (`Map`'s destructor: every value from the last slot to
the first, then every key) share it; `drop_table` then frees the table.
Exercised by `tests/run/{map_in,map_in_diff}.kern` and
`tests/freestanding/map_in.kern`, over budget allocators that trap on a
`free` naming no live allocation, and by every `Map` fixture
(`tests/run/{std_map,std_map_borrow,map_try,map_try_oom,map_reserve,map_order_kept,for_cursor}.kern`),
in both engines.

## The runtime work's additions (`specs/runtime`, 2026-11-09)

The prelude gained one function with an `unsafe` block (`Mutex.try_with`,
which wraps `try_acquire` and `held` — the two operations Rule 5.3.6's
escalation leaves unsafe — and is audited and counted in the `std/core.kern`
table above rather than repeated here), and two of the new modules hold raw
memory. The other new modules (`std/net`,
`std/signal`, `std/rand`, and the additions to `std/io` and
`std/process`) have none: they are checked kern over runtime entries
that take and return plain values.

| Function | Operations | Contract | Failure path |
|---|---|---|---|
| `RwLock.new`, `release` (`std/sync.kern`) | `heap_alloc`, `ptr_store`; `ptr_take`, `heap_free` | ensures "data addresses one live T until the destructor takes it"; requires "data addresses the live T, which nothing reads after this" | the sanitized run of `tests/concurrency/sync_types.kern` reports no leak and no use after free |
| `RwLock.read`, `write` | `ptr_view`, `ptr_edit` on the held value | invariants: state counts the reader until `read_unlock` and no writer holds the lock meanwhile; state is `WRITER` until `write_unlock`, which no reader and no other writer gets past | `sync_types.kern` under the thread sanitizer: four writers and four readers, a torn pair would be a report and a wrong sum |
| `Channel.new`, `release` | `heap_alloc`; `ptr_take` of each queued value, `heap_free` | ensures "buf addresses storage for capacity values of T, none of them live"; requires "no other thread uses the channel: the queued values are live and buf is its allocation" | `tests/run/sync_basics.kern` (a counted destructor: every queued value is destroyed once with the channel) |
| `Channel.put`, `pop` | `ptr_store`, `ptr_take` at a ring slot; writes of `head` and `count` through a `view` (Interior) | requires "the caller holds lock and count < cap: the slot is free storage"; "the caller holds lock and count > 0: the slot at head holds a live T" | `tests/concurrency/sync_channel_pool.kern` under the thread sanitizer: six producers and six consumers through one slot, every value received exactly once |
| `Channel.room`, `some`, `len` | reads of `count` and `cap` through a `view` | requires "the caller holds lock" (`len` takes it) | the same run |
| `PageAllocator.alloc`, `free` (`std/mem.kern`) | `mem_map`, `mem_unmap` (the system's pages, which only the caller gives back) | requires "align is a power of two and size a multiple of it", ensures "Ok addresses pages_for(size) bytes of zeroed memory that only free releases"; requires "ptr and size are those of one live allocation of a PageAllocator, which nothing uses afterwards" | `tests/run/mem_pages.kern` (zeroed to the page's last byte, five containers over it); `tests/negative/mem_map_unsafe.kern` rejects the primitives outside `unsafe`; the interpreter traps `explicit` on an unmap that names no live mapping |
| `mem.map_file`, `Mapping.bytes`, `bytes_mut`, `sync`, `release` (`std/mem.kern`) | `mem_map_file` (a mapping the caller must unmap), `ptr_view_seq` and `ptr_edit_seq` over it, `mem_sync`, `mem_unmap` | ensures "p addresses n mapped bytes until release, or n is 0"; each method requires the same of `p` and `n`; `bytes_mut` first traps `explicit` on a mapping that is not writable, where the system would fault | `tests/run/mem_map_file.kern` (read, write, sync, a mapping that outlives its `File`, an empty file); `tests/run/mem_map_shared.kern` (two mappings and a read see each other's writes); `tests/trap/mem_map_readonly_mut.kern`; `TestMappedFileFaultsAreTraps` (a file cut short under its mapping and a write through a read-only mapping trap `unreachable` in both engines) |

**Marker assertions.** `std/sync.kern` asserts `Interior` for `RwLock` and
`Channel` (their words are written through a `view`, under their own
locking), and, conditionally, `Share for RwLock where T: Send + Share`,
`Send for RwLock where T: Send`, and `Share` and `Send for Channel where
T: Send`. The conditions are the obligations: a reader of an `RwLock`
shares the value with other readers, so the value must be `Share`; a
channel moves values between threads and never shares one, so `Send`
suffices. `tests/negative/sync_channel_not_send.kern` shows a channel of
a type that is not `Send` refused across threads, and
`tests/negative/assert_where_*.kern` the conditional form itself.

**`swap_at`** is a safe prelude operation: it checks both indices and
exchanges the elements' bytes, so no value is duplicated or lost and no
destructor runs (`tests/run/swap_at.kern`, with a move-only element type).

## TLS bridge (`std/tls.kern`)

The [TLS adapter](tls.md) owns the TCP stream and passes its descriptor
to the native bridge. The bridge borrows the descriptor and owns the
OpenSSL state. Kern copies data across the C boundary. Run
`extras/tls/tests/run.sh` for local handshake, transfer and closure tests.

## SQLite bridge (`std/sqlite.kern`)

The [SQLite module](sqlite.md) calls `extras/sqlite/sqlite_bridge.c` through
the C ABI. Each live statement retains its connection until finalization.
The bridge uses `SQLITE_TRANSIENT` to copy bound text and blobs before the
Kern borrow ends. Column data is copied into owned storage before stepping,
resetting or finalizing the statement. Run `extras/sqlite/test.sh` for
lifetime, error and empty-value cases, including sanitizer builds.

## Scene adapter (`std/scene.kern`)

The [scene protocol](../specs/web-graphics/PROTOCOL.md) requires the host
to provide three live, non-overlapping, 16-byte-aligned regions. The host
initializes input and state and grants exclusive state and output access.
The adapter cannot prove provenance or whether an address is mapped.

| Operation | Contract and checks |
|---|---|
| `step` | Checks nonzero addresses, alignment, size, wrapping and overlap before opening state as an exclusive `edit[T]`. The caller supplies pointer-free `Copy` state with a valid all-zero representation. Only the callback borrows state. The adapter writes the header after the callback succeeds. |
| `read_frame` | Reads aligned four-byte words inside the 80 initialized input bytes. The frame passed to the callback contains values only. |
| `Writer.word`, `Writer.number` | Store one aligned `u32` or `f32` after checking at least four bytes remain. The move-only writer keeps the output pointer and cursor private. |

[Writer tests](../tests/web-graphics/writer/scene_test.kern) check guard
bytes and capacity failures. [Host tests](../tests/web-graphics/protocol-writer.test.mjs)
compare both widths with an independent encoder and verify input bytes
remain unchanged.

## Benchmarks (`bench/kern/`)

`bench/kern/UNSAFE.md` is the per-block inventory written with the programs;
in summary:

| Program | Blocks | Contracts | Failure path |
|---|---|---|---|
| `intrusive_run_queue.kern` | 13 (field address arithmetic over a raw `Task` array, link manipulation, allocation and release) | `requires` on every accessor ("p addresses a live Task in the task array"), `invariant` on the list structure for `insert_sorted`/`pop_head`/`walk` | a violated invariant exits 1 before printing; `Err(OutOfMemory)` exits 2; any wrong offset changes the checksum compared with `bench/c` |
| `lock_free_queue.kern`, `lock_free_queue_fail.kern` | 2 (the slot write in `push`, the slot read in `pop`) plus `unsafe assert Interior for Spsc` and `unsafe assert Share for Spsc` | invariants stating the release/acquire protocol that makes the slot access data-race-free | `_fail`: 1024 pushes on a full ring return `false` before the block; every consumer spin is a `pop` on an empty ring returning `None` |
| every other workload | none | — | — |

## Executable fixtures

| Fixture | Operation | Contract | Failure path |
|---|---|---|---|
| `tests/run/raw_ptr.kern` | allocator, `ptr_store`/`ptr_load`/`ptr_offset`/`ptr_cast`/`ptr_addr`/`ptr_null` | "the allocator obligations of §6 hold for every call" | the interpreter traps `explicit` on an unmapped address or a bad `free`; the allocator obligations trap `explicit` natively and interpreted (`kern_sysalloc_alloc`) |
| `tests/run/raw_take.kern` | `ptr_store` of a `Vec`, `ptr_take` back | "the slot holds a stored Vec before ptr_take" | a double take would hand out a dead handle: covered by the ownership rules of the surrounding safe code (the value is moved into raw memory once) |
| `tests/run/packed.kern` | unaligned field access, raw stores of a packed struct | "unaligned access is supported by the target" | `show-layout` and `compiler/layout/layout_c_test.go` pin the packed layout |
| `tests/run/asm_nop.kern` | `asm("nop")` | "the template is valid for the build target" | native-only; the interpreter traps `explicit` |
| `tests/freestanding/mmio.kern` | `ptr_store_volatile` to the console device | "0x0900_0000 is the console device of the target machine" | the emulation maps the address; natively the UART register |
| `tests/ffi/{scalars,pointers}.kern` | imported `extern "C"` calls, raw buffer handed to C | "the C counterpart is linked", "p addresses n writable bytes owned by the caller" | the C side never frees; `c_sum` over the filled range is checked |
| `tests/concurrency/race_raw_ptr.kern` | `unsafe assert Send for Slot`, racing `ptr_store` | "the data race is intentional" | the ThreadSanitizer run must report it (`tsan: race`) |
| `tests/negative/interior_write_unsafe.kern` | write through a `view` of an `Interior` type in its module | invariant "hits is written only while lock is 1" | the twin without `unsafe` is `ASSIGN_IMMUTABLE` |
| `tests/negative/vec_raw_reserve_ok.kern` | call the vector buffer growth helper directly | requires "p owns the allocation for four u64 elements" | the twin without `unsafe` is `UNSAFE_OP_OUTSIDE_UNSAFE` |
| `tests/trap/sysalloc_*.kern`, `tests/freestanding/{double_free,realloc_freed}.kern` | `free` and `realloc` with a wrong size, a wrong alignment, twice, of an address that is not a block | "this fixture breaks the obligation on purpose" | the failure is the point: a debug build, the interpreter and the freestanding allocator trap `explicit` at the call (`specs/runtime` RF1, RJ2) |
| `tests/run/mem_pages.kern`, `tests/negative/mem_map_unsafe_ok.kern` | `PageAllocator` used directly, `mem_map`/`mem_unmap` | "each block is used within its pages and freed once with its own size" | the interpreter traps `explicit` on a block that is not a live mapping |

## Rules the audit relies on

- Rule 6.4: the enumerated operations and the contract obligation.
- Rule 6.6: raw pointers and the allocator obligations.
- Rule 6.7: packed layout, volatile access, inline assembly, Interior escalation.
- ADR-012: trap handlers are trusted boundaries, not enforced.
