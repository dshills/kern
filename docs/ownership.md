# kern language reference — Ownership

## Purpose
This chapter is the normative restatement of the ownership model (specification §5, with the §4.1, §6 and §7 rules that interact with it), numbered so that every diagnostic code in `compiler/diag/codes.go` points at exactly one rule. The specification takes precedence where the two differ.

## Non-goals
Grammar, name resolution and the type system (`spec/types.md`), execution semantics other than the trap kinds named here, the machine API, and library container internals are out of scope. Which index and slice bounds checks the compiler proves, and which stay checked at run time, is described in `docs/bounds-checks.md`.

## Acceptance criteria and testing
Every rule with a `Diagnostics:` line has a rejecting fixture under `tests/negative/` or `tests/adversarial/` that produces exactly that code and rule number, and an accepting twin; `go test ./tests/` enforces this. Rules without a code are exercised by the accepting fixtures and the five example programs under `examples/`.

## Terms
- **ABI** — application binary interface.
- **ADR** — architecture decision record.
- **CAS** — compare-and-swap.
- **FFI** — foreign function interface.
- **IR** — intermediate representation.
- **MMIO** — memory-mapped input/output.
- **TLS** — thread-local storage.

## Requirements (normative rules)

This chapter restates spec §5 (and the §4.1, §6 and §7 rules that interact with it) rule by rule, in the spec's order. **Rule S.s.b** is bullet (or paragraph) *b* of spec §S.s; the number is stable and is the `rule` field of every diagnostic (`compiler/diag/codes.go`). Each diagnostic code appears under exactly one rule; where the spec mentions a code in a second place, that place says *reported under Rule X* instead of listing the code again. A rule without a Diagnostics line has no code of its own. Sketches follow `spec/grammar.ebnf`: `Box[T]`, `Pool[T]`, `PoolId[T]`, `Arena[T]`, `ArenaId[T]`, `Mutex[T]`, `Atomic[T]`, `Join[R]`, `Thread[R]`, `SpawnErr`, `thread` and `trap` come from the implicit `std/core`; `Box[T]` is move-only and `u64` is `Copy`. Accepted and rejected sketches of one rule differ by as little as possible; the comment on the offending line names the code.

### Rule 4.1.2 — Arithmetic
`+ - *` and unary negation on integers trap on overflow (kind `overflow`) in every build configuration; division and remainder by zero trap (`div_zero`); dividing the minimum value of a signed type by `-1` traps (`overflow`). **Accepted decision (spec §13, item 2):** the remainder of the minimum signed value by `-1` also traps with kind `overflow`, matching division. The explicit alternatives are exactly the `wrapping_*`, `saturating_*` and `checked_*` forms of §4.1.

### Rule 4.1.5 — Layout
Struct fields are laid out in declaration order with the target C ABI alignment and padding. A union's discriminant is at offset 0, is `u8` when the union has at most 256 variants and `u16` otherwise, and numbers variants from 0 in declaration order; a union with more than 65,536 variants is rejected. The payload begins at the next offset aligned to the maximum alignment of all variant payloads. `[N]T` is `N` contiguous elements; a sequence access is a (pointer, length) pair of two `usize`; a scalar access is one pointer. Reordering is never performed implicitly. A `packed` struct lays its fields out without padding, so one whose fields hold an `Atomic` inline (directly, or through arrays, tuples, structs or unions) is rejected: an atomic cell keeps its natural alignment.
Diagnostics: `TYPE_TOO_MANY_VARIANTS`, `TYPE_PACKED_ATOMIC`
Accepted:
```kern
module m
union Small { A; B; C }          // discriminant u8, variants numbered 0, 1, 2
struct Counter { hits: Atomic[u64] }
struct Frame packed { tag: u8; len: u32 }
```
Rejected:
```kern
module m
union Huge { V0; V1; V2 }        // TYPE_TOO_MANY_VARIANTS: sketch stands for a union declaring 65,537 variants
struct Counter { hits: Atomic[u64] }
struct Frame packed { tag: u8; c: Counter }   // TYPE_PACKED_ATOMIC: c holds an Atomic at an unaligned offset
```

### Rule 4.1.6 — SIMD vectors
A fixed array `[N]E` with `N` in 2, 4, 8, 16 and a numeric `E` is a SIMD vector for the intrinsics `simd_add`, `simd_sub`, `simd_mul` (integer lanes wrap), `simd_and`, `simd_or`, `simd_xor` (integer lanes only), `simd_shuffle(a, b, idx: [N]u32)` (lane `i` of the result is lane `idx[i]` of the concatenation of `a` and `b`; an index of `2N` or more traps with kind `bounds`), and `simd_reduce_add(v) -> E` (the wrapping sum of the lanes; floats are summed in lane order). Any other type is `TYPE_MISMATCH`. Array literals `[e1, e2, ...]` build vectors and arrays alike.

## 5.1 Unique ownership and moves
### Rule 5.1.1 — One owner, one destruction
Every value has exactly one owner: a variable, a field, an array element, or a slot in a library container. Destruction occurs exactly once, at scope exit of the owner, unless ownership is transferred.

### Rule 5.1.2 — `Copy` derivation
Integer, float and `bool` types, raw pointers, function pointers, and container handles (Rule 5.6.1) are `Copy`. A struct, union or array type is `Copy` iff it declares no destructor (Rule 5.7.1), does not opt out of `Copy`, and every field or element type is `Copy`. Every other type is **move-only**. A field is an **owning field** iff its type is move-only; an aggregate is move-only iff it has a destructor, opts out, or has an owning field. `Copy` values are duplicated bitwise on use.

### Rule 5.1.3 — Explicit deep copies
Use `copy(x)` or a `clone` method for an explicit deep copy. For a user
record, `copy` copies each field. For a union, every variant must support
copying, and only the active payload is copied. A `Vec` or `Box` copies
its contents. A `Shared` handle retains the same allocation.

An owning library type needs clone support. For example,
`copy(mutex)` and `copy(files)` for a `Vec[io.File]` report
`CONSTRAINT_UNSATISFIED`. The same restriction applies when cloning a
box or vector, or using `Vec.resize` to duplicate a fill value.
Use a borrow to inspect the original, move it to transfer ownership,
or share a lock through `Shared[Mutex[T]]`.

### Rule 5.1.4 — Moves
Moves are implicit at any by-value use of a move-only value: passing to an `own` parameter, assignment, return, or storing into a field or container; `move x` names the move explicitly. A move invalidates the source, and any later access to a moved variable is an error. (A conflict between a `consume` of a variable and another live access, Rule 5.4.4, is reported here too.)
Diagnostics: `OWN_USE_AFTER_MOVE`
Accepted:
```kern
module m
func sink(b: own Box[u64]) { drop(b) }
func f(b: own Box[u64]) { sink(move b) }
```
Rejected:
```kern
module m
func sink(b: own Box[u64]) { drop(b) }
func f(b: own Box[u64]) { sink(move b); sink(move b) }    // OWN_USE_AFTER_MOVE: b was moved by the first call
```

### Rule 5.1.5 — Moved-ness is static
At every program point the checker knows whether each variable is owned or moved. A control-flow join where one predecessor moved a variable and another did not is an error unless the variable is never used again on any path, scope exit included (scope exit destroys an owned variable, so it counts as a use). The machine-applicable fix inserts `drop(x)` on the non-moving path. Consequence: every destructor call site is static in the IR.

Every path that reaches the next loop iteration must preserve the ownership state at loop entry. For a partially initialized `out` parameter, this includes every field known to be initialized at entry. If a [failed call](../tests/negative/out_loop_fields.kern) clears the parameter, [restore those fields](../tests/negative/out_loop_fields_ok.kern) before continuing. A `break` goes to the loop exit instead.

Diagnostics: `OWN_CONDITIONAL_MOVE`
Accepted:
```kern
module m
func sink(b: own Box[u64]) { drop(b) }
func f(b: own Box[u64], c: bool) { if c { sink(move b) } else { drop(b) } }
```
Rejected:
```kern
module m
func sink(b: own Box[u64]) { drop(b) }
func f(b: own Box[u64], c: bool) { if c { sink(move b) } }    // OWN_CONDITIONAL_MOVE: b moved on one path, still owned on the other
```

### Defaults for `take`

`take(place)` returns the old value and installs a default. A [zeroable
type](../spec/types.md) gets its all-zero value. This includes
`Option[u8]`, whose first variant is `Some(0)`. An option that cannot
be zeroed, such as `Option[func()]`, gets `None`. A `Vec[T]` becomes empty.

For a type with no default, such as `Box[u8]`, use
`replace(place, new_value)`. Both checkers report
`CONSTRAINT_UNSATISFIED` at the `take` expression. When the default
depends on a generic argument, `kern check` checks the concrete uses,
including those in test files.

### Rule 5.1.6 — No partial moves
The rule also applies to temporary owners. If `make()` returns a record
with a move-only field, `x := make().item` would give two owners
responsibility for the same value. Bind the record first and use
`replace` to leave it with a new value, or use `copy(make().item)`
when the field supports explicit copying.

Moving out of a field or element is an error; move tracking is per variable. Use `take(place)` (moves the value out and leaves the type's declared default, which the type must define) or `replace(place, v)`. The same code is reported for a `consume` through a bound access name (Rule 5.4.2) and for moving `self` or a field of `self` out inside a destructor (Rule 5.7.3).
Diagnostics: `OWN_PARTIAL_MOVE`
Accepted:
```kern
module m
struct Pair { a: Box[u64]; b: Box[u64] }
func sink(x: own Box[u64]) { drop(x) }
func f(p: own Pair) { sink(replace(p.a, Box.new(0u64))) }
```
Rejected:
```kern
module m
struct Pair { a: Box[u64]; b: Box[u64] }
func sink(x: own Box[u64]) { drop(x) }
func f(p: own Pair) { sink(p.a) }       // OWN_PARTIAL_MOVE: by-value use of a field moves out of it
```

### Rule 5.1.7 — Definite initialization
Definite initialization is flow-sensitive. Reading a variable or field before it is initialized on any path is an error.
Diagnostics: `INIT_UNINITIALIZED_READ`
Accepted:
```kern
module m
func f(c: bool) -> u64 { var x: u64; if c { x = 1u64 } else { x = 2u64 }; return x }
```
Rejected:
```kern
module m
func f() -> u64 { var x: u64; return x }    // INIT_UNINITIALIZED_READ: x has no initial value
```

### Rule 5.1.8 — Whole-value initialization of locals
An ordinary local is initialized only as a whole: by a whole-value expression, or by being passed as an `out` argument (Rule 5.2.1). Assigning a field of an uninitialized local is an error. Per-field initialization exists only inside a callee for its `out` storage. Consequently a partially initialized ordinary local never exists, and an uninitialized local leaving scope is destroyed as a no-op.
Diagnostics: `INIT_FIELD_OF_UNINITIALIZED`
Accepted:
```kern
module m
struct P { x: u64; y: u64 }
func f() -> u64 { var p: P; p = P{ x: 1u64, y: 2u64 }; return p.x }
```
Rejected:
```kern
module m
struct P { x: u64; y: u64 }
func f() -> u64 { var p: P; p.x = 1u64; p.y = 2u64; return p.x }    // INIT_FIELD_OF_UNINITIALIZED: p.x assigned on an uninitialized local
```

### Rule 5.1.9 — Reassignment and scope exit
Reassignment destroys the previous value first, in the order of §4: `expr` is evaluated, then the previous value of `place` is destroyed, then the new value is stored. This holds for every initialized target: an owned variable, a field or an array element of one, the value behind an `edit` parameter, `self` or a `with` binding (`self = v`, `self.f = v`, `e = v`), and a place a projection returned. The one assignment that destroys nothing is the first store into storage that holds no value: an uninitialized or moved variable, or a field of `out` storage not yet initialized (§5.2). Early return and `?` propagation destroy all owned locals of exited scopes in reverse declaration order. Recursion creates one owner per activation. *(Until 2026-11-09 only an assignment to a whole owned variable destroyed the previous value; every other form leaked it. `tests/run/assign_destroys_previous.kern`.)*

## 5.2 Parameter conventions
### Rule 5.2.1 — The four conventions
A convention is written on the parameter and chosen by the callee. A parameter with neither a modifier nor an access type is passed by value: `Copy` values are copied; a move-only type must be declared `own` so that transfer is visible.

| Convention | Meaning | Caller passes | Callee obligations |
|---|---|---|---|
| `view[T]` | read-only, non-escaping | any place of type `T`, or an existing view | only reads; is permitted to pass it down as `view` and return a projection of it (Rule 5.3.4) |
| `edit[T]` | exclusive mutable, non-escaping | a mutable owned place, or an existing edit | is permitted to read and write in place, pass it down as `view` or `edit`, and return a projection of it (Rule 5.3.4) |
| `own T` | ownership transfer | an owned value (moved) or `copy(x)` | must destroy or move the value on every path |
| `out T` | initialize uninitialized storage in place | an uninitialized local, or a fresh slot provided by a container | must initialize the whole value on every normal-return path; failure paths per Rule 5.2.3 |

Only the `Err` constructor of the core `Result` type guarantees an error return. Parentheses and qualification preserve that meaning. A [method named `Err`](../tests/negative/out_err_method.kern) might return `Ok`, so the caller must finish initializing its own output before returning the method's result.

Diagnostics: `INIT_OUT_NOT_SET`, `PARAM_OWN_REQUIRED`
Accepted:
```kern
module m
func make(o: out Box[u64], c: bool) { if c { o = Box.new(1u64) } else { o = Box.new(2u64) } }
func sink(b: own Box[u64]) { drop(b) }
```
Rejected:
```kern
module m
func make(o: out Box[u64], c: bool) { if c { o = Box.new(1u64) } }    // INIT_OUT_NOT_SET: o uninitialized on the normal return when c is false
func sink(b: Box[u64]) { drop(b) }                                    // PARAM_OWN_REQUIRED: Box[u64] is move-only
```

### Rule 5.2.2 — Second-class restrictions
`view` and `edit` are second-class. An access must not be stored in a struct, union, array or container; must not be returned except under the elision rule (Rule 5.3.4), and in particular never when derived from a local; must not be captured; must not be live across a thread spawn except a scoped spawn (Rule 5.5.3); and must not be live across any future suspension point. A `view struct` field (Rule 5.6.3) is rejected with the store code unless the extension is enabled.
A non-escaping closure (spec §4) is second-class in the same way: its captures are accesses to the enclosing function's places, live for the call it is an argument of, and the closure value itself is never stored in a field (`ACC_ESCAPE_STORE`), bound with `:=` (`ACC_UNBOUND_PROJECTION`) or returned (`ACC_ESCAPE_RETURN`).
Diagnostics: `ACC_ESCAPE_STORE`, `ACC_ESCAPE_RETURN`
Accepted:
```kern
module m
struct Cell { v: u64 }
struct Holder { c: Cell }
func fresh() -> Cell { c := Cell{ v: 0u64 }; return c }
```
Rejected:
```kern
module m
struct Cell { v: u64 }
struct Holder { c: view[Cell] }                                  // ACC_ESCAPE_STORE: an access cannot be a field
func fresh() -> view[Cell] { c := Cell{ v: 0u64 }; return c }    // ACC_ESCAPE_RETURN: access derived from a local
```

### Rule 5.2.3 — `out` failure rule and caller-side state
*Callee:* initialization of `out` storage is tracked per field, statically. On an error-return path (`return Err(...)` or `?`), the compiler inserts destruction of every initialized field of the `out` storage in reverse initialization order, and the caller then observes the storage as uninitialized. If the whole value is initialized and the callee then returns an error, the whole value is destroyed by Rule 5.7.2; no type destructor runs for a partial value. A callee that must hand back a fully constructed value together with an error returns it inside the error value. *Caller:* when a function with an `out` parameter returns `Result[_, E]`, the call must be consumed in the same statement by `?` or `match`; storing, ignoring or otherwise using the result is an error. After `f(out x)?`, `x` is initialized. In `match f(out x) { Ok(v) => A, Err(e) => B }`, `x` is initialized throughout `A` and uninitialized throughout `B`; at the join after the `match`, `x` is initialized iff it is initialized on every incoming path, and a mixed join is an error whose fix inserts `drop(x)` on the initialized path or initializes `x` on the other. An infallible `out` call initializes `x` unconditionally.
Diagnostics: `INIT_OUT_RESULT_UNHANDLED`, `INIT_CONDITIONAL`
Accepted:
```kern
module m
union E { Bad }
func make(o: out Box[u64]) -> Result[(), E] { o = Box.new(1u64); return Ok(()) }
func f() -> Result[(), E] { var b: Box[u64]; make(out b)?; return Ok(()) }
func g() { var b: Box[u64]; match make(out b) { Ok(v) => {}; Err(e) => return; } }
```
Rejected:
```kern
module m
union E { Bad }
func make(o: out Box[u64]) -> Result[(), E] { o = Box.new(1u64); return Ok(()) }
func f() -> Result[(), E] { var b: Box[u64]; r := make(out b); return Ok(()) }    // INIT_OUT_RESULT_UNHANDLED: result stored, not consumed by ? or match
func g() { var b: Box[u64]; match make(out b) { Ok(v) => {}; Err(e) => {}; } }    // INIT_CONDITIONAL: b initialized on the Ok path only
```

### Rule 5.2.4 — Scalar and sequence access
`view[T]` and `edit[T]` denote access to exactly one value of type `T`. `[]T` is the slice type: an unsized contiguous sequence of `T` with a length. `view[]T` and `edit[]T` are shorthand for `view[[]T]` and `edit[[]T]`: access to a sequence, with `len(v)` defined, element projection `v[i]` and sub-slice projection `v[i:j]`. An array place `[N]T` coerces to a sequence access at a call site. A scalar access is one pointer; a sequence access is a (pointer, length) pair.

## 5.3 Named access, projections, and the elision rule
### Rule 5.3.1 — The three binding forms
Parentheses preserve ownership. In `match (make())` and `match copy(x)`,
the arm can consume the payload of the fresh union. In
`match (make().item)`, the enclosing record still owns the field.

An owning `with` block needs a whole move-only value. A value constant
constructs a fresh owner at each use, so changes inside the block leave
later uses unchanged. To work with one field of a new record, bind the
record with `with r := make() { ... }` and use `r.item` inside the block.

Only three forms bind an access to a name; all are lexically scoped and the access ends at the closing brace. (1) `with n1, ..., nk := <projection> { ... }` binds one name per access returned by the projection. Alternatively the subject is a move-only owned value: the block then owns it, `n1` is an `edit` of it for the block, and it is destroyed at block exit, including early exit (`thread.scope() -> own Scope` is used this way; `Scope`'s destructor joins every thread it spawned). (2) `match <place or projection> { Variant(a, b) => ... }` — arm bindings are views (edits, when the subject is an edit) of the matched place for the arm, and while an arm has such a binding the matched place is reached only through the arm's bindings (Rule 5.4.2); an arm without one leaves it free. A binding of a `Copy` payload field that the arm only reads is instead a copy made on entering the arm, which is not an access. It is an edit of the field when the arm uses it as one (assigns to it or to a part of it, passes it or a part of it to an `edit` parameter or an `edit self` method, `take`s or `replace`s it, returns it as an edit, or does one of these through a binding that a nested `match` or a `with` makes from it, or through the variable of a `for` over it when that variable's element is `Copy`), and that use is an error when the subject is not an edit. Alternatively the subject is an owned value (a temporary: a call's result, a literal, what `take` or `replace` moved out of a place, or the value `?` unwraps from one of these; or `move x` for an owned local): the `match` consumes it; on entering an arm the payload fields are moved into arm-owned locals, which the arm destroys where it ends, newest first (a pattern names every field of its variant, so none is left over); a wildcard arm destroys the whole subject before it runs; and nothing of the subject remains. An owned subject whose type declares a destructor must not be destructured this way; match it as a place and use `take` on its fields. (3) `for x in <place or projection> { ... }` yields a per-iteration `view` of each element (an `edit`, when iterating an `edit`). A variable of a `Copy` element that the body only reads is instead a copy of the element. It is an edit of the element when the body uses it as one, in the ways form (2) lists for an arm's binding, and that use is an error when the loop gives that variable no edit: it iterates a view, or it iterates a type with the cursor protocol whose `_mut` getter is missing or returns a view for that name (`spec/types.md` §7).
Diagnostics: `OWN_DESTRUCTURE_DESTRUCTOR`
Accepted:
```kern
module m
union Slot { Empty; Full(Box[u64]) }
func f(s: own Slot) { match move s { Full(b) => drop(b); Empty => {}; } }
```
Rejected:
```kern
module m
union Slot { Empty; Full(Box[u64]) }
impl Slot { destructor(edit self) {} }
func f(s: own Slot) { match move s { Full(b) => drop(b); Empty => {}; } }    // OWN_DESTRUCTURE_DESTRUCTOR: Slot declares a destructor
```

### Rule 5.3.2 — No reference locals
There are no reference-typed `:=` locals. For a `Copy` value, `:=` copies the projected value into an independent local. For a move-only value, use `with` to bind the access or consume the projection in the same statement.
Diagnostics: `ACC_UNBOUND_PROJECTION`
Accepted:
```kern
module m
struct Node { n: u64; payload: Box[u64] }
func f(p: edit[Pool[Node]], id: PoolId[Node]) { with e := p.at(id) { e.n = 1u64 } }
```
Rejected:
```kern
module m
struct Node { n: u64; payload: Box[u64] }
func f(p: edit[Pool[Node]], id: PoolId[Node]) { e := p.at(id); e.n = 1u64 }    // ACC_UNBOUND_PROJECTION: at returns an access
```

### Rule 5.3.3 — Projections
A projection is an expression denoting a sub-place: field access `s.f`, indexing `a[i]`, slicing `a[i:j]`, or a call to a function whose return type is `view[U]`, `edit[U]` or a tuple of those. A returned projection is expression-scoped: it must be consumed in the same statement as an argument, an assignment target, a `with`/`match`/`for` subject, or a read of a `Copy` field. (Zero-copy packet parser, evaluation §8.3.)
Accepted:
```kern
module packet
struct Header { src: u16; dst: u16; len: u16 }
union ParseErr { Short }
func parse_header(pkt: view[]u8) -> Result[Header, ParseErr] { if len(pkt) < 8 { return Err(Short) }; return Ok(Header{ src: u16(pkt[0]), dst: u16(pkt[1]), len: u16(pkt[2]) }) }
func payload(pkt: view[]u8, h: Header) -> view[]u8 { return pkt[8 : 8 + usize(h.len)] }
func deliver(dst: u16, body: view[]u8) {}
func handle(pkt: view[]u8) -> Result[(), ParseErr] {
    h := parse_header(pkt)?                                  // returned value: no access attached
    with body := payload(pkt, h) { deliver(h.dst, body) }    // returned projection: block-scoped
    return Ok(())
}
```

### Rule 5.3.4 — Elision, permission, release-escape and multi-access rules
*Elision.* A function is permitted to return `view[U]`, `edit[U]` or a tuple of those only if it has exactly one `view`/`edit` parameter (a receiver counts); every returned access is derived from that parameter and carries its root place. Two or more candidate parameters is an error; returning an access derived from a local is reported under Rule 5.2.2; an access derived from multiple sources is not expressible. *Permission.* A returned access must not be stronger than its source: a function whose single access parameter is `view` must not return `edit`. *Release-escape.* Returning an access that carries a pending release function (Rule 5.3.5), directly or through a binding, is an error: release obligations never transfer across a return, so a release-bearing access is consumed only within the function that obtained it. *Multi-access.* A function returning a tuple of two or more accesses must be implemented inside `unsafe`, and its contract block must state that the returned accesses are pairwise disjoint, enforced by a runtime check that traps (`get2(a, b)` traps when `a == b`). This reference reads the spec's "or compose only such functions" as describing what the `unsafe` body is permitted to consist of (a call to another multi-access function, with no raw-pointer work); the `unsafe` marker and the contract are still required.
Diagnostics: `ACC_AMBIGUOUS_SOURCE`, `ACC_PERMISSION_ESCALATION`, `ACC_RELEASE_ESCAPE`, `ACC_MULTI_ACCESS_SAFE`
Accepted:
```kern
module m
struct Cell { v: u64 }
func pick(xs: view[]Cell, i: usize) -> view[Cell] { return xs[i] }
func bump(c: edit[Cell]) -> edit[u64] { return c.v }
func held(m: edit[Mutex[Cell]]) -> u64 { with g := m.lock() { return g.v } }
contract { ensures "the returned accesses are disjoint: traps with kind disjoint when a == b" }
func pair(p: edit[Pool[Cell]], a: PoolId[Cell], b: PoolId[Cell]) -> (edit[Cell], edit[Cell]) { unsafe { return p.get2(a, b) } }
```
Rejected:
```kern
module m
struct Cell { v: u64 }
func pick(xs: view[]Cell, ys: view[]Cell) -> view[Cell] { return xs[0] }   // ACC_AMBIGUOUS_SOURCE: xs and ys are both candidate sources
func bump(c: view[Cell]) -> edit[u64] { return c.v }                      // ACC_PERMISSION_ESCALATION: edit returned from a view source
func held(m: edit[Mutex[Cell]]) -> edit[Cell] { return m.lock() }         // ACC_RELEASE_ESCAPE: the access carries a pending unlock
func pair(p: edit[Pool[Cell]], a: PoolId[Cell], b: PoolId[Cell]) -> (edit[Cell], edit[Cell]) { return p.get2(a, b) }   // ACC_MULTI_ACCESS_SAFE: not inside unsafe
```

### Rule 5.3.5 — Accessor release
A function returning an access is permitted to declare a release function: `func lock(view self) -> edit[T] release unlock`. The release function receives the same receiver and runs exactly once when the returned access ends: when the operation that consumes it within its statement completes (the call it is an argument of has returned, the read or the store is done, as Rule 5.4.3 has the access end), at the closing brace of the binding `with`/`match`/`for` block, or on early exit from that block by `return`, `?`, `break` or `continue`. An access that a call derives from it (`first(m.lock())`, where `first` returns a projection of its parameter) keeps it: the release function runs when that access ends. A trap (§6) runs no release functions. Release functions run in reverse order of access creation. *(Until 2026-11-10 an access passed as an argument ended without its release function, so `bump(m.lock())` left the `Mutex` locked; `tests/run/release_accessor.kern`.)*

Call an accessor that declares `release` directly. Converting it to a
plain function value is a `TYPE_MISMATCH`. A function pointer carries
only the address of the function, so a caller invoking it indirectly
would have no way to run the required cleanup. To use such an accessor
inside a callback, bind its result with `with` and finish using the
access before the callback returns.

### Rule 5.3.6 — Runtime-exclusive escalation
`Mutex[T].lock(view self) -> edit[T] release unlock` returns an access stronger than its `view` receiver. This escalation is an enumerated unsafe operation (Rule 6.4): it is permitted only inside `unsafe`, and the implementation's documented contract must state the runtime mechanism (here, the lock) that guarantees exclusivity for as long as the access is live. The checker treats the returned `edit` as rooted at the `Mutex` value, so the mutex itself is frozen for the block; this is why a `Shared[Mutex[T]]` is viewable from many threads while each lock holder has an exclusive `edit`. Buffer-pool `pin(view self, id) -> edit[Page] release unpin` follows the same pattern. **Accepted decision (spec §13, item 4):** recursive acquisition of a `Mutex` already held by the calling thread traps with kind `explicit`.

## 5.4 Aliasing check
### Rule 5.4.1 — Access classes
Every operation on a place is one of: `view` (read); `edit` (write-capable, leaves the place initialized: in-place mutation, whole-place reassignment `place = v`, `take(place)`, `replace(place, v)`); `consume` (leaves the place uninitialized or moved: a by-value use of a move-only place, including passing to `own`, returning, storing elsewhere, and `drop(place)`); or `init`, created by passing a place as an `out` argument: it is exclusive, begins when the argument is evaluated, ends when the call returns, and conflicts with every other simultaneously live access to an overlapping path, including a second `init` of the same place in the same call (reported under Rule 5.4.4). `consume` and `init` are the strongest accesses.

### Rule 5.4.2 — Derived accesses
An operation that goes through a bound access name (a `with`/`match`/`for` binding, or an `edit`/`view` parameter) creates a derived access whose root is that binding, not the binding's own root place. A derived access must not be stronger than the binding (reported under Rule 5.3.4); `consume` through a binding is never permitted (reported under Rule 5.1.6), so moving a value out through an `edit` is done with `take` or `replace`, which are `edit` accesses. While a binding is live, its underlying root place must not be accessed except through the binding (reported under Rule 5.4.4); this is how a bound name continues, rather than conflicts with, its enclosing access.

### Rule 5.4.3 — Access lifetimes within a statement
Accesses are checked for conflict only while simultaneously live, and liveness follows the evaluation order of §4: a read of a `Copy` value is an access that begins and ends at the moment of the read, producing a value with no access attached; an argument access begins when that argument is evaluated and ends when the call returns, except that an `edit` argument that is a field path (a name followed only by field selections) is *two-phase*: its access is *reserved* from the argument's evaluation until every argument of the call has been evaluated, and *active* from then until the call returns, and a reserved access conflicts like any `edit` access except with a `view` access that ends before the access becomes active (arguments to `thread.spawn` and `Scope.spawn` are not two-phase); a returned projection's access lasts until the consuming operation completes, or for the whole block when it is a `with`/`match`/`for` subject; the `edit` access of an assignment target begins only after the right-hand side has been fully evaluated and ends when the store completes. Every live enclosing binding is live throughout the statement. Consequently `total = total + u64(b)` in a loop is accepted: the read of `total` ends before the write begins.
Likewise `v.push(v.get(0usize))` and `self.setp(n, self.pstart(x))` are accepted: each read of the edited place ends, leaving a `Copy` value, before the call starts. A `view` argument of the same place (`both(v, v)` with `edit` then `view` parameters), an `edit` or `take` of it in a later argument, a live binding of it, and a receiver that is a projection or an indexed place (`v.at(0usize).set(v.len())`, `xs[i].set(xs[0usize].n)`) are still rejected under Rule 5.4.4. (ADR-016, specs/two-phase-edit.)

### Rule 5.4.4 — Conflict
In `v.as_view()[index(v)]`, the view is live while `index(v)` runs.
The function can read the vector, but it cannot append to it or move it.
The same rule applies while evaluating either bound of a slice. If the
index calculation needs to edit the vector, compute the index in a
separate statement before creating the view.

Two simultaneously live accesses with the same root conflict iff their paths overlap and at least one is `edit`, `consume` or `init`. Paths overlap iff one is a prefix of the other; or they index the same array or sequence with indices that are not both compile-time constants with different values; or either is a sub-slice `a[i:j]` of the same array or sequence, unless both the slice bounds and the other index or bounds are compile-time constants and the ranges are disjoint. Accesses with different roots never conflict. A conflict involving a `consume` of a variable is reported under Rule 5.1.4; every other conflict is reported here. Any access to a root place that is already moved is reported under Rule 5.1.4. The check is syntactic path disjointness plus lexical scope: there is no non-lexical lifetime inference, the constant cases above are the only static disjointness facts, and every other pair of indices or slices into one array or sequence is treated as overlapping, so disjointness is otherwise established only at runtime by a multi-access function (Rule 5.3.4), whose check `show-bounds-checks` reports. (B-tree split, evaluation §8.1; the rejected form is its deliberate negative case.)
Diagnostics: `ACC_CONFLICT`
Accepted:
```kern
module btree
struct Node { keys: [5]u64; count: u32; children: [6]PoolId[Node] }
func insert_child(p: edit[Node], i: usize, c: PoolId[Node], k: u64) {}
func split_child(nodes: edit[Pool[Node]], parent: PoolId[Node], i: usize, right: PoolId[Node]) {
    left := nodes.get(parent).children[i]                                  // projection consumed in-statement: a Copy handle
    with l, r := nodes.get2(left, right) { r.count = 2u32; l.count = 2u32 } // runtime check: left != right; both accesses end at }
    median := nodes.get(left).keys[2]                                      // read before the next block opens
    with p := nodes.at(parent) { insert_child(p, i + 1, right, median) }
}
```
Rejected:
```kern
module btree
struct Node { keys: [5]u64; count: u32; children: [6]PoolId[Node] }
func insert_child(p: edit[Node], i: usize, c: PoolId[Node], k: u64) {}
func split_child(nodes: edit[Pool[Node]], parent: PoolId[Node], i: usize, right: PoolId[Node]) {
    left := nodes.get(parent).children[i]
    with l, r := nodes.get2(left, right) { r.count = 2u32; l.count = 2u32 }
    with p := nodes.at(parent) { insert_child(p, i + 1, right, nodes.get(left).keys[2]) }   // ACC_CONFLICT: p is a live edit into nodes; get(left) views the same root
}
```

### Rule 5.4.5 — Multi-access bindings
The names bound by a single `with` from one tuple-returning projection are distinct roots and therefore never conflict with each other; their pairwise disjointness is the responsibility of the callee's contract (Rule 5.3.4), which is why such functions are unsafe-implemented. The projection's own root place is frozen for the block as in Rule 5.4.2.

### Rule 5.4.6 — `Interior` and the aliasing guarantees
A type is `Interior` iff it or any field is a type declared with `unsafe assert Interior for T` (the standard library declares it for `Mutex`, `Atomic` and `Shared`, whose runtime state changes through a `view`). For the duration of a call: an `edit` parameter is the only live access to its place; a `view` parameter of a non-`Interior` type is one of possibly many live `view`s and no write to the place occurs; a `view` parameter of an `Interior` type is one of possibly many live `view`s and writes to the place's interior state are permitted from the declaring module's unsafe code. Generated code must preserve these guarantees. `unsafe assert Interior for T` is an enumerated unsafe operation whose obligation is that every write through a `view` of `T` is made data-race-free by the type's own synchronization.

## 5.5 Concurrency
### Rule 5.5.1 — `Send` and `Share` derivation
`Send` (the value is permitted to move to another thread) and `Share` (a `view` of the value is permitted to be read concurrently from several threads) are compiler-derived marker properties computed structurally from fields. Raw pointers, non-atomic interior-mutable cells and thread-affine handles are neither. `unsafe assert Send for T` and `unsafe assert Share for T` opt in with documented obligations. For a generic type the assertion may carry a condition on the type's own parameters, `unsafe assert Share for Channel where T: Send` (several, `where A: Send + Share, B: Send`): the type then has the marker only for arguments that satisfy every condition, and is otherwise judged by its fields, as without the assertion. A condition is one of `Copy`, `Send` and `Share`; an `Interior` assertion takes none. Without a condition the assertion holds for every argument, which is right only for a type whose safety does not depend on its parameters (`std/sync`'s locks and channel are conditional: a lock around a value that must not change threads must not be shared between them). Data-race freedom follows from: within a thread `edit` is exclusive (Rule 5.4.4); across threads only `Share` values are viewed and only `Send` values are moved; cross-thread mutation happens only through an exclusive scoped `edit` argument (Rule 5.5.3), inside `Mutex`, or through atomics. Lock-free structures is permitted to use audited unsafe internals behind a safe API.

### Rule 5.5.2 — Transfer
`thread.spawn(f: func(own args...) -> R, own args...) -> Result[Thread[R], SpawnErr]`. Every argument type and `R` must be `Send`. On `Err`, the arguments have been destroyed and no thread exists. `Thread[R].join(own self) -> R` blocks until the thread completes and returns its result; destroying a `Thread[R]` without joining detaches it, and a detached thread destroys its own result when its function returns. When the function had already returned, the handle's destruction destroys the result; either way it is destroyed exactly once. A spawn that cannot start its thread, for want of memory or because the system refuses one, is `Err(SpawnErr)` and leaves nothing behind. `thread.set_stack_bytes(n: usize) -> bool` sets the stack size of every thread spawned afterwards (65,536 to 1,073,741,824 bytes, rounded up to a whole page; false and no change outside that range), `thread.stack_bytes()` returns the size the next spawn uses (by default `KERN_STACK_BYTES`, else the build's `--stack-bytes`, else 8 MiB), `thread.available_parallelism()` the number of processors the process may run on, and `thread.current_id()` the calling thread's identifier (0 for the thread that runs `main`); these four are hosted only (`specs/runtime` RC1 to RC4).
Diagnostics: `SEND_NOT_SEND`
Accepted:
```kern
module m
func work(b: own Box[u64]) -> u64 { return 0u64 }
func f(b: own Box[u64]) -> Result[u64, SpawnErr] { t := thread.spawn(work, move b)?; return Ok(t.join()) }
```
Rejected:
```kern
module m
struct Raw { p: RawPtr[u8] }
func work(r: Raw) -> u64 { return 0u64 }
func f(r: Raw) -> Result[u64, SpawnErr] { t := thread.spawn(work, r)?; return Ok(t.join()) }    // SEND_NOT_SEND: Raw holds a RawPtr
```

### Rule 5.5.3 — Scoped sharing
`with s := thread.scope() { ... s.spawn(f, args...) ... }`: `s.spawn` returns `Result[Join[R], SpawnErr]` and `R` must be `Send`; on `Err`, `own` arguments have been destroyed, `view`/`edit` arguments are released, and no thread exists. Arguments may be `view` (requires `Share`), `edit` (requires `Send`) or `own` (requires `Send`). Every access passed to `s.spawn` is treated as live until the end of the enclosing `with s` block, which joins every thread it spawned before the block exits, including when a later `s.spawn` returns `Err`. The underlying storage must outlive the scope. An inner `with` can name a slice of an outer parameter, provided no release runs before the join. Storage created inside the scope or protected by a guard released before the join cannot be borrowed by the thread. This block-long extension is the only cross-thread borrow in the language. `Join[R].get(own self) -> R` blocks until that thread completes, inside or after the block; `Join[R]` is `Send`. At block exit the scope joins each thread; a live `Join[R]` stores the result for a later `get` or destroys it when destroyed, and a `Join[R]` destroyed earlier makes the scope destroy the result at the join. (Scoped parallel sum, evaluation §8.4.)
Diagnostics: `ACC_LIVE_ACROSS_SPAWN`, `SHARE_NOT_SHARE`
Accepted:
```kern
module par
func sum_part(data: view[]u64) -> u64 { total := 0u64; for b in data { total = total + b }; return total }
func par_sum(data: view[]u64) -> Result[u64, SpawnErr] {
    with s := thread.scope() {
        a := s.spawn(sum_part, data[0:2])?      // view rooted in the parameter, which encloses the block
        b := s.spawn(sum_part, data[2:4])?
        return Ok(a.get() + b.get())
    }
}
func fill(slot: edit[u64], v: u64) { slot = v }
func fill_both(lo: edit[u64], hi: edit[u64]) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        a := s.spawn(fill, lo, 1u64)?           // edit: exclusive to that thread until the scope joins
        b := s.spawn(fill, hi, 2u64)?           // a second edit of lo here would be ACC_CONFLICT
        return Ok(())
    }
}
```
Rejected:
```kern
module par
struct Raw { p: RawPtr[u8] }
func peek(r: view[Raw]) {}
func share_raw(raw: Raw) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        j := s.spawn(peek, raw)?    // SHARE_NOT_SHARE: Raw contains a raw pointer
        return Ok(())
    }
}
```

Rejected:
```kern
module par
func sum_part(data: view[]u64) -> u64 { total := 0u64; for b in data { total = total + b }; return total }
func borrow_local() -> Result[u64, SpawnErr] {
    with s := thread.scope() {
        data := Vec[u64].new()
        j := s.spawn(sum_part, data.as_view())?    // ACC_LIVE_ACROSS_SPAWN: data is local to the scope
        return Ok(j.get())
    }
}
```

### Rule 5.5.4 — Shared ownership and `Mutex`
`Shared[T]` is an atomically reference-counted immutable value; it is `Share` iff `T: Share`, and `Send` iff `T: Send` and `T: Share` (the last owner, on any thread, destroys `T`). The count is a `usize`; `clone` when the count equals the maximum `usize` traps with kind `overflow`, so the count never wraps and destruction is never premature. `Mutex[T]` is `Send` and `Share` iff `T: Send`; `with g := m.lock() { ... }` binds `g: edit[T]` for the block, and the lock is released when the bound `edit` ends, including on every early exit of the `with` block (Rules 5.3.5, 5.3.6). An allocator shared between threads is `Shared[Mutex[A]]` or an `Interior` allocator with internal synchronization (§6).
`Condvar` is a `Send`, `Share`, `Interior` type: `wait(view self, g)` takes the `edit` bound by `with g := m.lock()`, unprojected, releases `m`, blocks until `notify_one` or `notify_all` (spurious wakeups are permitted, so the condition is re-tested in a loop), reacquires `m` and returns with `g` still live; every `wait` on one `Condvar` must use the same `Mutex`, and a `wait` with a different `Mutex` or by a thread that does not hold the lock traps with kind `explicit`. `wait_ns(view self, g, ns: u64) -> bool` is `wait` that also returns when `ns` nanoseconds have passed: false only when the time elapsed, and with the lock held again either way, so the condition is re-tested as after `wait`. `Mutex.try_with(view self, f: closure(edit[T])) -> bool` calls `f` with the guarded value if the lock is free and reports whether it did; a lock held by any thread, the caller included, gives false with no trap. It is built on `Mutex.try_acquire` and `Mutex.held`, which are unsafe operations (a lock taken with nothing to release it). **Parking** is the one blocking primitive under these types: `park(a: view[Atomic[u32]], expect: u32)` blocks the calling thread while the atomic's value equals `expect` and may return at any time, so a caller re-checks its condition in a loop; a wake between the caller's check and its sleep is not lost. `park_ns(a, expect, ns) -> bool` also returns after `ns` nanoseconds (false only then); `unpark_one(a)` and `unpark_all(a)` wake one or every thread parked on the atomic. They are safe operations and hosted only. `std/sync` is kern code over them and `Atomic`: `RwLock[T]` (`read() -> view[T]`, `write() -> edit[T]`, each with a release; any number of readers or one writer, a waiting writer blocking new readers; `Share` when `T: Send + Share`), `Once` (`call(f: closure())` runs `f` exactly once across all threads, every caller returning after that run), `WaitGroup` (`add`, `done`, `wait`; `done` below zero and an `add` past 4,294,967,295 trap `explicit`) and `Channel[T]`, a bounded first-in-first-out queue for any number of senders and receivers (`send` blocks while full and returns `Err(v)` when closed; `recv` blocks while empty and returns `None` when closed and empty; `try_send`, `try_recv`, `recv_ns`, `close`; `Send` and `Share` when `T: Send`) (`specs/runtime` RD1 to RD5).
Diagnostics: `CONDVAR_NOT_GUARD`
Accepted:
```kern
module m
struct Cell { ready: bool }
func f(cv: view[Condvar], m: view[Mutex[Cell]]) {
    with g := m.lock() {
        while !g.ready { cv.wait(g) }
    }
}
```
Rejected:
```kern
module m
struct Cell { ready: bool }
func f(cv: view[Condvar], c: edit[Cell]) {
    cv.wait(c)   // CONDVAR_NOT_GUARD: c is an edit parameter, not the edit bound by a Mutex lock
}
```

### Rule 5.5.5 — Atomics
`Atomic[T]` is move-only. Construct a cell with `Atomic[T].new(value)`
and use its methods to access the private storage. Passing a cell through
`view[Atomic[T]]` lets another function perform atomic operations without
taking ownership. Records that contain a cell are also move-only.

`copy(cell)` and `cell.clone()` each use one `seq_cst` load to initialize an
independent cell. Copying a record, array or active union variant reads
each contained cell separately. If another thread is writing, the values
can come from different points in time.

`Atomic[T]` for `T` in `u8 u16 u32 u64 usize i8 i16 i32 i64 isize bool` is an `Interior` type. Every ordering argument is a compile-time constant of `Ordering { relaxed, acquire, release, acq_rel, seq_cst }`: `load(view self, ord)` with `ord` in `relaxed | acquire | seq_cst`; `store(view self, v, ord)` with `ord` in `relaxed | release | seq_cst`; `swap`, `fetch_add`, `fetch_sub`, `fetch_and`, `fetch_or`, `fetch_xor` (integer `T` only, wrapping) accept every ordering; `compare_exchange` (strong) and `compare_exchange_weak` `(view self, expected, desired, success, failure) -> Result[T, T]` permit `failure` orderings of `relaxed` for `success = relaxed`; `relaxed, acquire` for `acquire`; `relaxed` for `release`; `relaxed, acquire` for `acq_rel`; `relaxed, acquire, seq_cst` for `seq_cst`; `fence(ord)` with `ord` in `acquire | release | acq_rel | seq_cst`. Any other ordering argument is an error. The memory model is the ISO C++ 2020 memory model. Volatile MMIO is a separate unsafe operation and is never conflated with atomics.
Diagnostics: `ATOMIC_INVALID_ORDERING`
Accepted:
```kern
module m
func f(a: view[Atomic[u64]]) -> u64 { return a.load(Ordering.acquire) }
```
Rejected:
```kern
module m
func f(a: view[Atomic[u64]]) -> u64 { return a.load(Ordering.release) }   // ATOMIC_INVALID_ORDERING: release is not a load ordering
```

## 5.6 Arenas and handles (library, not type system)
### Rule 5.6.1 — Arenas, pools and handles
There are no regions in the type system. `Arena[T]` (bump, freed as a whole) and `Pool[T]` (free list with generation counters; a slot whose generation would wrap is retired) are standard-library owned containers with audited unsafe internals. A handle (`ArenaId[T]`, `PoolId[T]`) is a `Copy` integer-like value that is permitted to be stored anywhere, including inside objects in the same container; this is how trees, graphs, parent pointers and cycles are expressed in safe code. Dereference is a projection: `get(id) -> view[T]`, `at(id) -> edit[T]`, `get2(a, b) -> (edit[T], edit[T])` (traps when `a == b`). A container destroys its live contents when destroyed. (Arena AST, evaluation §8.2.) Construction in place (spec §5.2, "a fresh slot provided by a container"): `Box[T].new_with(init)`, `Pool[T].alloc_with(init)` and `Arena[T].alloc_with(init)`, with `init: func(out T) -> Result[(), E]`, build the value in its final storage. `Box.new_with` returns `Result[Box[T], E]` (a failed allocation traps `oom`, as `Box.new`); the two `alloc_with` return `Result[Id, AllocOrInit[E]]`: `Alloc(OutOfMemory)` when the container cannot grow, before `init` runs, and `Init(e)` when `init` fails, after which `init`'s own failure rule has destroyed what it had initialized, a pool slot is back on the free list (vacant, generation unchanged) and an arena is as it was. The library's primitive is the unsafe `ptr_init(p, init)` (`specs/in-place-init/SPEC.md`). An initializer that needs per-call data takes it as a context: `Box[T].new_with_ctx(init, ctx)`, `Pool[T].alloc_with_ctx(init, ctx)` and `Arena[T].alloc_with_ctx(init, ctx)`, with `init: func(out T, view[C]) -> Result[(), E]` and `ctx: view[C]`, behave as their `_with` forms and pass `ctx` to `init` unchanged. The context is an ordinary view argument of the call, so one rooted in the container being edited is `ACC_CONFLICT`; several values travel in one struct (`specs/init-context/SPEC.md`, over the unsafe `ptr_init_ctx`).
Accepted:
```kern
module ast
union Expr { Num(i64); Add(lhs: ArenaId[Expr], rhs: ArenaId[Expr]) }
struct Ast { nodes: Arena[Expr] }
func eval(a: view[Ast], id: ArenaId[Expr]) -> i64 {
    match a.nodes.get(id) { Num(n) => return n; Add(l, r) => return eval(a, l) + eval(a, r); }   // l and r are Copy handles the arm only reads: copies, so a is free for the calls
}
```

### Rule 5.6.2 — Validity
A successful dereference requires, in this order: the slot index is within bounds (else trap kind `bounds`); in debug builds, when both the handle's and the container's identity tags are nonzero, they are equal (else `identity`); the slot is occupied by a live, fully initialized element (else `vacant`); the slot's generation equals the handle's generation (else `generation`). A `PoolId[T]` is its 32-bit index and 32-bit generation (8 bytes) in release builds and adds the 32-bit identity tag (12 bytes) in debug builds; an `ArenaId[T]` is its 32-bit index (4 bytes) in release and 8 bytes with the tag in debug; the generation is never dropped from a release handle (ADR-014). **Accepted decision (spec §13, item 3):** `get2(a, b)` validates `a`, then validates `b`, each by the sequence above, and only then compares them, trapping when `a == b`. A handle is not bound to a container: using it with a different container of the same element type is a logic error, memory-safe because bounds and generation are checked against the container actually used; in debug builds every container carries a 32-bit identity tag, drawn from a process-global atomic counter starting at 1 and never reused, stored in the handles it issues and checked on dereference; tag 0 means unchecked, and once the counter is exhausted every further container receives tag 0. Generations are 32-bit; when a slot's generation would wrap, the slot is retired and never reused. `Pool.free(id)` performs the same checks in the same order as dereference (a repeated free of a not-yet-reused slot traps `vacant`; a free whose slot was reused traps `generation`; a foreign handle traps `identity`, `vacant` or `generation` as those checks dictate), then runs the element destructor and increments the slot's generation. Logical validity (runtime) and memory safety (static) are distinct guarantees.

### Rule 5.6.3 — Reserved extension: view-kinded aggregates *(resolved: not adopted)*
*Resolution (Phase 5):* the Phase 0 classification found no §8 workload that needs a reference-holding aggregate (`docs/reports/phase-0-workload-summary.md`, count 0 of 13), and Phases 2–4 implemented all thirteen workloads without it, so the extension is not part of the language. The text below is kept as the record of what was reserved.
A struct declared `view struct` is permitted to contain `view`/`edit` fields and is itself second-class: producible only by Rule 5.3.3, bindable only by `with`/`match`/`for`, passable only as `view`/`edit`, never stored or otherwise returned. It is not in the core: Phase 0 rejects it under Rule 5.2.2, and it is added iff Phase 0 shows that at least one §8 workload requires it (Phase 0 passes only if that count is at most two).

### Rule 5.6.4 — Allocation failure
`SystemAllocator.alloc`, `Pool.alloc`, `Arena.alloc` and the `alloc_with` forms report allocation failure as `Err(OutOfMemory)`. The convenience operations of `Box`, `Vec` and `str.String` (`Box.new`, `new_with`, `new_with_ctx`; `Vec.with_capacity`, `reserve`, `push`, `extend`, `resize`; `String.from`, `push`, `push_str` and the `push_*` formatters) trap `oom` instead, and each has a fallible counterpart that returns the error and leaves the container as it was (`specs/fallible-alloc/SPEC.md`): `Box.try_new(v) -> Result[Box[T], AllocErr]`, `Box.try_new_with(init)` and `try_new_with_ctx(init, ctx) -> Result[Box[T], AllocOrInit[E]]`; `Vec.try_with_capacity(n)`, `try_reserve(n)`, `try_push(v)`, `try_extend(src)` (`T: Copy`) and `try_resize(n, x)` (`T: Copy`), each `-> Result[_, AllocErr]`; `String.try_from(s)`, `try_reserve(n)`, `try_push(b)` and `try_push_str(s)`. `Vec.capacity()` and `String.capacity()` report the capacity. On `Err(OutOfMemory)` (for the `_with` forms `Err(Alloc(OutOfMemory))`) the receiver's length, capacity and elements are unchanged, an owned argument has been destroyed exactly once, and no initializer has been called; `Err(Init(e))` is the initializer's own failure, after which the allocation is freed. A byte size or a length sum past `usize`, and a capacity past the `2^63 - 1` growth guard, are reported as `Err(OutOfMemory)`, never as a trap. On success each form leaves the state its convenience operation would, capacity included. **Reserve, then append:** an append of *k* elements (`push`, `try_push`, `extend`, `try_extend`, `resize`, `try_resize`, and every `String` append, the formatters included) to a vector or string with `capacity() - len() >= k` makes no allocation call for its buffer and cannot trap `oom`, so `try_reserve` followed by the convenience appends is a complete fallible pattern; a `String` formatter appends at most 20 bytes (`push_u64`, `push_i64`), 16 (`push_hex`), 4 (`push_rune`) or `max(width, 20)` (`push_padded`). Element code is outside the guarantee: `resize` of a non-`Copy` `x` copies it by `copy(x)`, which allocates for a container element. `map.Map` has `try_new` and `try_insert` (`specs/effect-trap-kinds`): a failed growth destroys the key, then the value, and leaves the map unchanged. `map.Map.reserve(n)` and `try_reserve(n)` (`specs/map-in`) make room for *n* absent inserts: the next *n* inserts of keys the map does not hold make no allocation call and never rebuild, with removes and inserts of present keys in between; a request past `usize` or past 2^58 slots is `oom` (`reserve`) or `Err(OutOfMemory)` (`try_reserve`), the map unchanged. A slot from `find` stays valid until the next insert, remove, `reserve` or `try_reserve`. `Shared`, `Mutex` and `Condvar` have `try_new` (`specs/fallible-runtime-objects`); the spawns have no fallible forms (their storage is the C runtime's, which traps `oom`). `show-effects` lists the trap kinds each function may raise (`trap_kinds`, schema 0.4): no fallible form lists `oom`, except that the `_with` constructors' summaries cover the caller's initializer and so list every kind with label `unknown`.

### Rule 5.6.5 — Containers over a caller's allocator
`BoxIn[T, A: Allocator]` and `VecIn[T, A: Allocator]` (`specs/alloc-containers/SPEC.md`) hold their allocator inline, own it, and allocate their storage only through it: every request is one `a.alloc(n * size_of[T](), align_of[T]())`, and every free one `a.free` with exactly the pointer, size and alignment of one earlier successful `alloc` of the same container, once. They are fallible throughout: `BoxIn.try_new_in(v, a)` (on `Err`, `v` is destroyed, then `a`), `VecIn.new_in(a)`, `try_reserve`, `try_push` (destroys its value on `Err`), `try_extend` (`T: Copy`), with `len`, `capacity`, `pop`, `get`, `at`, `as_view`, `as_edit`, `clear`, `release` and `allocator() -> view[A]` as for `Vec` and `Box`; capacities and failure states are those of the `Vec` `try_` forms (rule 5.6.4), and no method traps `oom`. The `Allocator` interface has no `realloc`, so a vector grows by allocating the new buffer, moving its live elements into it and then freeing the old one; a failed `alloc` leaves the vector untouched. `release` frees the storage and keeps `a`; the destructor releases, then destroys `a` as a field. Neither is `Copy`; each is `Send` (`Share`) iff both `T` and `A` are, and `Interior` iff `T` or `A` is. `VecIn.seed_len` is a test hook (`--test-hooks`, zero-size `Copy` elements only). `ArenaIn[T, A]` and `PoolIn[T, A]` (`specs/alloc-containers-more`) and `map.MapIn[K, V, A]` (`specs/map-in`) follow the same rules. `ArenaIn` and `PoolIn` construct in place as `Arena` and `Pool` do (`try_alloc_with`, `try_alloc_with_ctx`, rule 5.6.2), with the allocator's own error in `Alloc(e)`, and `PoolIn.get2` lends two distinct elements as `Pool.get2` does (`specs/in-forms`). A `MapIn` is `Map`'s table, with the same probe, growth rule and slot order, in three allocations from `a` per table (states, `cap` bytes at alignment 1; keys; values). A rebuild requests them in that order and, when one is refused, frees the granted ones in reverse order and leaves the map unchanged. It has `new_in`, `try_insert`, `try_reserve`, `release` and `Map`'s lookups, slot accessors, `each`, `each_mut` and cursor protocol, and no method traps `oom`. `ArenaIn` and `PoolIn` are `Send` (`Share`) iff `T` and `A` are, and `MapIn` iff `K`, `V` and `A` are; each is `Interior` iff any of its arguments is. `String` has no allocator form yet, and one allocator is shared between containers through a handle type (a small value that refers to allocator state held elsewhere).

## 5.7 Destructors
### Rule 5.7.1 — Declaration
A type declares at most one destructor, `destructor(edit self) { ... }`, in the type's own module. A type with a destructor, or with any field whose type has a destructor, is move-only (Rule 5.1.2).

### Rule 5.7.2 — Destruction order
When an owner is destroyed (scope exit, reassignment, `drop(x)`, container destruction, `Pool.free`), the runtime first runs the type's destructor with `self` bound as an `edit` access, then destroys the fields in reverse declaration order, each recursively by this rule. Array elements are destroyed from the last index to the first. A temporary, an owned value an expression produces that no variable binds, is an owner too: one used as a method receiver (`make().len()`, `path().as_view()`) is destroyed when that call returns, or, when the call returns an access, which may be derived from it, when that access ends (after the call it is passed to, or at the end of the block that binds it). *(Until 2026-11-09 such a temporary was never destroyed; `tests/run/temp_receiver_drop.kern`.)* The operands of a call or of a struct, variant or array literal are evaluated in order, and each owned value is an owner until the call or the literal takes them all: when a later operand leaves the function (a `?` whose value is `Err`), the operands already evaluated are destroyed, newest first, after the accesses the call had opened for its earlier arguments have ended. *(Until 2026-11-09 they were not destroyed, and such a `?` after an argument that edits a value with a destructor was not compiled at all; `tests/run/try_in_arguments.kern`.)*

### Rule 5.7.3 — Inside the destructor
`self` is reachable only through the `edit self` binding; moving `self` or a field out is reported under Rule 5.1.6 (use `take`/`replace`). The destructor must not return a value and must not be called explicitly; `drop(x)` is the only explicit destruction operation and consumes `x`.

### Rule 5.7.4 — Non-reentrancy
Because a value has exactly one owner and destruction consumes that owner, no other access path to the value exists while its destructor runs, so the destructor of a given value runs at most once and never observes itself running. A trap inside a destructor terminates (§6).

### Rule 5.7.5 — `Copy` types
`Copy` types have no destructor by definition, and destruction of a `Copy` value is a no-op.

### Rule 6.4 — Unsafe: enumerated operations and contracts
The unsafe operations are exactly: raw pointers, pointer arithmetic, memory-mapped registers, volatile access, packed/unaligned access, inline assembly, allocator internals, `assert Send/Share/Interior`, multi-access returns and runtime-exclusive escalation (Rules 5.3.4, 5.3.6), writes through a `view` of an `Interior` type inside its declaring module, and the FFI operations of Rule 7.2 (calling an imported `extern "C"` function, and using one as a function value). `unsafe` authorizes exactly these; conventions, moves, initialization and types are still checked inside `unsafe`. Each safe wrapper over unsafe internals must carry a contract block on its declaration, `contract { invariant "..."; requires "..."; ensures "..." }`, with zero or more of each clause. A function containing `unsafe` without a contract block is an error.
Diagnostics: `UNSAFE_OP_OUTSIDE_UNSAFE`, `UNSAFE_MISSING_CONTRACT`
Accepted:
```kern
module m
extern "C" func getpid() -> i32
contract { ensures "returns the calling process id" }
func pid() -> i32 { unsafe { return getpid() } }
```
Rejected:
```kern
module m
extern "C" func getpid() -> i32
func pid() -> i32 { return getpid() }                // UNSAFE_OP_OUTSIDE_UNSAFE: imported extern "C" call outside unsafe
func pid2() -> i32 { unsafe { return getpid() } }    // UNSAFE_MISSING_CONTRACT: no contract block on a function containing unsafe
```

### Rule 6.5 — Thread-local storage
A module-level `thread_local name: T = init` declares one instance of `name` per thread, including the main thread, initialized to `init` when the thread starts. `T` must be `Copy` and `init` a literal of type `T` or `zero()`; the variable is a mutable place in every function of its module and is never moved or destroyed. Hosted builds lower it to the target's TLS; freestanding TLS is decided by ADR-011.
Diagnostics: `TLS_INVALID_DECL`
Accepted:
```kern
module m
thread_local depth: u32 = 0u32
func enter() -> u32 { depth = depth + 1u32; return depth }
```
Rejected:
```kern
module m
thread_local buf: Vec[u64] = Vec[u64].new()   // TLS_INVALID_DECL: not Copy, not a literal
```

### Rule 6.6 — Raw pointers
`RawPtr[T]` is a `Copy` address with no ownership and no `Send`/`Share`. Its operations are unsafe and require an `unsafe` block: `ptr_null[T]()`, `ptr_from_addr[T](a: usize)`, `ptr_addr(p)`, `ptr_cast[U, T](p)`, `ptr_offset(p, n: isize)` (`n` elements of `T`), `ptr_load(p) -> T` for `Copy` `T`, `ptr_store(p, own T)` (the pointee owns the stored value until it is taken), `ptr_take(p) -> T` (moves the value out), `ptr_load_volatile`/`ptr_store_volatile` for `Copy` `T` (device access; never reordered or elided), `ptr_copy(dst, src, n)` (overlapping ranges permitted), and `ptr_store_seq(p, src: view[]T)` (writes the elements of a sequence view at `p`; the ranges must not overlap). `SystemAllocator.alloc`/`realloc`/`free` are unsafe operations with the §6 obligations (alignment a power of two at most 4096, size a multiple of it; `free` with exactly the values of one prior `alloc` or `realloc`; `realloc` keeps the common prefix and leaves the old allocation untouched on failure), trapping with kind `explicit` when violated. The obligations on the request (the alignment and the size) are checked everywhere. Those on the block are checked by the interpreter and by a hosted debug build, which keeps a table of the live blocks: a `free` or `realloc` whose pointer is not a live block of the allocator, or whose size or alignment is not the block's, traps `explicit` at the call, so a double free and a wrong size are found where they happen; a release build does not check them. **Allocation report:** a hosted debug build run with `KERN_ALLOC_REPORT=1` writes one line to standard error when the program returns from `main` or calls `exit`: `{"alloc":{"total":N,"live":N,"live_bytes":N,"peak_bytes":N,"sites":[{"file":F,"line":L,"count":N,"bytes":N},...]}}`. `total` counts the blocks allocated (a `realloc` only when it moved the block), `live` and `live_bytes` those not freed and the sum of the sizes they were asked for, `peak_bytes` the largest `live_bytes` reached, and `sites` the up to 16 call sites holding the most live bytes, largest first, then by file and line. A block belongs to the call that allocated it, a block the library allocates to the user's call, and a runtime object (`Shared`, `Mutex`, `Condvar`, a thread, a scope, a join handle: one block each) to the call that made it. A program that traps is not reported, and a release build and the interpreter write nothing (`specs/runtime` RF1, RF2). **Pages:** `std/mem` (hosted only) has `page_size()` and `PageAllocator`, an `Allocator` that maps each allocation from the operating system as whole zeroed pages at a page-aligned address and unmaps it on `free`; an alignment above the page size is `Err(OutOfMemory)`. It serves `BoxIn`, `VecIn`, `ArenaIn`, `PoolIn` and `MapIn`; its primitives `mem_map` and `mem_unmap` are unsafe operations (RF3). The pointee's representation is the §4.1 layout. The interpreter addresses a byte heap of its own; natively a raw pointer is the machine address. `size_of[T]()` and `align_of[T]()` give that layout's size and alignment (safe operations). `ptr_view(p) -> view[T]`, `ptr_edit(p) -> edit[T]`, `ptr_view_seq(p, n) -> view[]T`, `ptr_edit_seq(p, n) -> edit[]T`, `ptr_edit2(a, b) -> (edit[T], edit[T])`, `ptr_view2(a, b) -> (view[A], view[B])` and `ptr_view_edit(a, b) -> (view[A], edit[B])` open accesses on raw memory; they are unsafe operations, and a function may return such an access only from inside `unsafe` (its contract then states the obligation that the memory holds a live value for the access's lifetime, in place of the elision rule's derivation from a parameter). The library containers (`Box`, `Vec`, `Pool`, `Arena`) are kern code built this way in `std/core.kern`; a trap raised inside the library reports the span of the user-level call that entered it.
Diagnostics: `UNSAFE_OP_OUTSIDE_UNSAFE`

### Rule 6.7 — Packed layout, volatile access and inline assembly
`struct S packed { ... }` lays its fields out without padding (alignment 1); every field access is an unaligned access and an unsafe operation. `ptr_load_volatile`/`ptr_store_volatile` (Rule 6.6) are the volatile MMIO operations. `asm("template")` executes an operand-free inline assembly template that may clobber memory; it is unsafe, target-specific, and traps with kind `explicit` in the interpreter. A write through a `view` of an `Interior` type is permitted only inside its declaring module and inside `unsafe` (the module's own synchronization). Each of these is enumerated by Rule 6.4.
Diagnostics: `UNSAFE_OP_OUTSIDE_UNSAFE`, `ASSIGN_IMMUTABLE`

### Rule 6.8 — Freestanding mode
`--env freestanding` builds for a bare-metal target: no operating system, no threads, a `SystemAllocator` served by the runtime from a static arena of 1 MiB (the size constant in `runtime/freestanding/src/rt.c`; a first-fit free list with the §6 obligations, exhaustion returns `Err(OutOfMemory)` and never traps, so the library containers `Box`, `Vec`, `Pool` and `Arena` work as in hosted mode; the interpreter's emulation serves the same allocator from its unbounded raw heap, so only the point of exhaustion differs), output through the console device at the target's address (the PL011 at `0x0900_0000` on AArch64 `virt`, port `0x3F8` on x86-64 `q35`), a compiler-inserted stack-limit check in every function prologue trapping with kind `stack` (disabled only by `--unsafe-no-stack-check`, which makes stack overflow a trusted-boundary obligation), traps that write their record to the console and halt, and `exit(code)`/the end of `main` writing `{"halt": {"code": n}}` before powering the machine off. The mandatory runtime symbol set is recorded in ADR-011.

A freestanding program must not reach a runtime entry that the freestanding runtime does not define. For example, `time.wall_nanos` needs the hosted wall clock. The monotonic clock used by `time.now` and `now_ns` is available in freestanding images. `check`, `build` and `run` in freestanding mode (`--env freestanding` or the manifest's `env`) report `ENV_HOSTED_ONLY` at each call or function reference in the program's own source that reaches one: directly, through an intrinsic, or through the library functions the callee calls or references. The message names the callee and the first entry it reaches, ``call to `time.wall_nanos` needs the hosted runtime (`kern_time_wall_ns`), which a freestanding image does not have``. The evaluation comes after resolution and checking succeed, and before anything is compiled to native code, linked, written or executed. It reads the compiler's own IR, so a call is reported even where LLVM's optimizer would delete it, and the result is the same at both levels. The entries are the ones the compiler's freestanding emission declares, and the provided set is read from the embedded freestanding runtime (`runtime/freestanding/provided.go`), so the diagnostic and the linker agree (`specs/freestanding-availability`). Hosted mode never evaluates it.

### Rule 6.9 — Per-module capability restrictions
A project manifest (`kern.mod`) may declare a `"caps"` map restricting which capabilities each user module may use: `"unsafe"`, `"ffi"`, `"fs"`, `"io"`, `"net"`, `"process"`, `"env"`, `"threads"`, `"clock"`, `"signal"`, `"mem"`, `"rand"`, or `"all"`. Policy lookup checks the module's own name, then `"dependencies"` (for imported non-entry modules), then `"*"`; an omitted entry or `"all"` leaves the module unrestricted, while `[]` allows only pure safe computation. `check`, `build`, `run` and `test` enforce the policy via direct AST checks for `unsafe` blocks and `extern "C"` declarations and transitive call-graph reachability over debug IR for host capabilities (`docs/capabilities.md`). Calling a safe abstraction in the standard library or in a module granted `"unsafe"` does not require `"unsafe"` in the caller. Any disallowed use reports `CAP_DENIED`.
Diagnostics: `CAP_DENIED`
Accepted:
```json
{ "entry": "app.kern", "caps": { "app": ["all"], "dependencies": ["clock"] } }
```
Rejected:
```kern
// In a dependency module under "dependencies": ["clock"]
module dep
import "std/io"
func ReadSecret() {
    result := io.read_file("/etc/hosts")   // CAP_DENIED: module "dep" uses capability "fs"
}
```

### Rule 6.10 — Compile-time capability injection
`capability name: Iface` (or `capability name: edit Iface`) declares a lexically scoped capability over an interface. A function or method declares its required capabilities with `needs { c1, c2, ... }`, and a `provide { c1 = expr, ... } { body }` block binds concrete implementations of those interfaces for the lexical scope of `body` (nested `provide` blocks may shadow individual bindings; closures inside `provide` capture the active bindings). Capability requirements propagate transitively across calls and are resolved statically by monomorphization with no dynamic dispatch (`docs/capabilities.md`). Calling a function that requires a capability not present in the caller's `needs` clause or an enclosing `provide` block is `CAP_MISSING`.
Diagnostics: `CAP_MISSING`
Accepted:
```kern
module m
interface Clock { func now(view self) -> u64 }
capability clock: Clock
struct Fixed { t: u64 }
impl Clock for Fixed { func now(view self) -> u64 { return self.t } }
func read_time() -> u64 needs { clock } { return clock.now() }
func main() -> u64 {
    c := Fixed { t: 42u64 }
    provide { clock = c } { return read_time() }
}
```
Rejected:
```kern
module m
interface Clock { func now(view self) -> u64 }
capability clock: Clock
func read_time() -> u64 needs { clock } { return clock.now() }
func main() -> u64 {
    return read_time()   // CAP_MISSING: capability `clock` is not provided in scope
}
```

### Rule 6.11 — WebAssembly libraries

A `wasm32-unknown-unknown` or `wasm64-unknown-unknown` library has no
`main`. Its roots are the entry module's non-test `extern "C"` definitions.
Each exports its source name.
Live C symbols must be distinct ASCII identifiers and must avoid runtime,
compiler and linker names reserved by [the Wasm specification](../specs/wasm64/SPEC.md).
After Rule 7.2, a public parameter or result must be a 32- or 64-bit
integer, a pointer-sized integer, a float or a raw pointer. A function
returning unit exports no result. The host must uphold each raw pointer
contract, including lifetime, alignment and exclusivity. The selected
width governs pointer-sized integers and the layout of nested types.
An unrepresentable aggregate is a `WASM_ABI` error, including after
generic substitution. The [ABI registry](../specs/wasm64/SPEC.md#r5-wasm-application-binary-interface-abi-registry)
assigns a distinct marker and trap signature to each width.

Target checks follow calls, function references, matching indirect calls,
closures, drops and releases before optimization. Reachable foreign
imports, system services, threading, atomics, thread-local storage, inline
assembly and explicit SIMD are errors. Host imports are limited to the
compiler's trap notification. A trap ends the instance without unwinding.
Diagnostics: `WASM_ENTRY`, `WASM_SYMBOL`, `WASM_ABI`, `WASM_UNAVAILABLE`

### Rule 7.2 — FFI: C ABI subset
The ABI string must decode to `"C"`. An external function has at most
one result. To return several fields together, use a C-compatible record.

A function declared `extern "C"` (exported or imported) uses the target's C calling convention and an unmangled symbol equal to its name. Its parameter and return types must be integer types, `f32`, `f64`, `bool`, raw pointers, or `Copy` structs whose fields are recursively of these types (laid out per Rule 4.1.5); any other type, including `own`/`view`/`edit`/`out` parameters, slices, unions and generics, is an error. Variadic functions are not supported. Calling an imported `extern "C"` function is an unsafe operation (Rule 6.4), and so is using one as a function value (naming it anywhere but as the callee of a call, for example as an argument or as the function of a spawned thread): whoever holds the value calls it with no `unsafe` of its own, so the function that makes the value takes the obligation for every later call in its contract block. Exporting one is safe, and a trap inside it terminates per §6. The interpreter has no bridge to C: there a call that reaches an imported function, by name, through a function value or as the function of a spawned thread, traps with kind `explicit` at that call, as inline assembly does (Rule 6.7), and an exported function runs as any other.
Diagnostics: `FFI_UNSUPPORTED_TYPE`
Accepted:
```kern
module m
extern "C" func write(fd: i32, buf: RawPtr[u8], n: usize) -> isize
```
Rejected:
```kern
module m
extern "C" func write(fd: i32, buf: view[]u8) -> isize    // FFI_UNSUPPORTED_TYPE: a sequence access is not a C ABI type
```

### Rule 7.6 — Declared budgets
A function may declare how many runtime-checked bounds checks, copies and allocations it is allowed, in a budget block between its contract block, if any, and `func`. `budget` is not a keyword: it starts a block only at the start of a declaration (top level or inside `impl`) when `{` follows, so `budget` stays usable as a function, local or field name. Items are `bounds_checks`, `copies` and `allocations`, each followed by a plain integer from 0 to 2147483647, separated by newlines or `;`; an empty block constrains nothing. A misplaced block (before anything but `func`, or on an interface method) or an item that is not a name and an integer is a syntax error. An unknown item name, an item given twice, or a value with a type suffix or out of range is `BUDGET_INVALID`, once per offending item. A budget counts the entries of `show-bounds-checks` (only `runtime-checked` bounds checks), `show-copies` and `show-allocations` located in its function's declaration, closures included, at the command's optimization level and over the program the show queries see (test files count only for functions declared in them); a bounds check in a helper counts in the helper, also where release inlining copies it into a caller, a library call that allocates counts in its caller, and a generic function counts the entries of its instantiations (none when it is never instantiated). A count over the budget is `BUDGET_EXCEEDED`, once per item, at the first entry over the budget, with a message that lists the counted locations as `line:column` and their source text (the first 10, then how many more); it is reported only for a program that otherwise checks clean. `kern check` and `kern build` enforce budgets (exit 2; `build` writes no output), counting at their `--opt` level, `debug` by default; `run`, `test` and the show queries do not, so an over-budget program can still be run and inspected.
Diagnostics: `BUDGET_INVALID`, `BUDGET_EXCEEDED`
Accepted:
```kern
module m
budget { bounds_checks 0; allocations 0 }
func rank(xs: view[]u64, key: u64) -> usize { return 0usize }
```
Rejected:
```kern
module m
budget { bounds_checks 0; loops 1 }    // BUDGET_INVALID: loops is not a budget item
func rank(xs: view[]u64, key: u64) -> usize { return 0usize }
```
```kern
module m
budget { bounds_checks 0 }
func at_mid(xs: view[]u64) -> u64 {
    mid := (0usize + len(xs)) / 2usize
    return xs[mid]    // BUDGET_EXCEEDED: function `at_mid` has 1 runtime-checked bounds check, budget 0: 5:12 `xs[mid]` (test `mid < len(xs)` on every path to it)
}
```

## Trap handlers
A trap (§6) runs no destructors and no release functions, unwinds no frames, and must not be caught or resumed. `trap.set_handler(f: func(view TrapInfo)) -> func(view TrapInfo)` installs `f` process-wide as a single atomic `seq_cst` exchange and returns the previously installed handler; a trapping thread selects the handler by one `seq_cst` load at the moment of the trap, runs it at most once, and then terminates (halt in freestanding mode, process abort in hosted mode). A trap inside the handler terminates immediately. **Handler obligation (ADR-012):** a custom handler is a trusted boundary. It may run in signal context on an interrupted thread (a hosted stack trap is a guard-page fault), so it must not allocate, take a lock, spawn, perform buffered I/O, or call FFI or a custom allocator that does any of these; the guaranteed-safe operations are the runtime's unbuffered `print_*` output, atomics, and computation on `TrapInfo` and pre-existing data. The obligation applies to every trap kind and the runtime performs no checks for it: a violation may deadlock the process or trap a second time, in which case the nested-trap path terminates it by `SIGABRT`; memory safety is unaffected. **The default handler's record** is one line on standard error (the console in freestanding mode): `{"trap":{"kind":K,"file":F,"span":{"start":S,"end":E},"line":L,"col":C,"thread":T}}`, where `S` and `E` are byte offsets in `F`, `L` is the 1-based line of byte `S` and `C` its 1-based byte column. `L` and `C` are 0 when the program has no line table for `F`, when `S` is past the file's end, and for the span 0-0, which stands for "no location". The interpreter and the two runtimes write the same record for the same trap. **Backtrace:** a hosted native program run with `KERN_BACKTRACE=1`, or built with `--backtrace` and not run with `KERN_BACKTRACE=0`, follows the record with one line `{"backtrace":{"thread":T,"frames":[{"function":N,"file":F,"line":L},...]}}`: the kern functions on the trapping thread's stack, innermost first, each with its qualified name and its declaration's file and line, at most 64 (then `"truncated":true` follows `frames`). Library and C frames are left out, and a function the optimizer inlined has no frame of its own; a debug build made with `--backtrace` keeps every user function's frame, so its line lists the calls as written. `kern run --backtrace` makes the interpreter write a line of the same shape. A custom handler gets no backtrace (`specs/runtime` RE1 to RE3).

**Obligation on custom handlers (ADR-012).** A custom trap handler is a documented trusted-boundary obligation, not a runtime-enforced restriction. The handler is permitted to run in signal context on an interrupted thread (for example after a stack trap taken while the thread holds a `Mutex` or is in the middle of buffered output), so it must not allocate, take a lock, spawn, perform buffered I/O, or call FFI or a custom allocator that does any of these. The only guaranteed-safe operations are `write(2)`-based unbuffered output, atomics, and computation on `TrapInfo` and pre-existing data. The obligation applies uniformly to every trap kind (`bounds`, `overflow`, `div_zero`, `shift`, `conversion`, `generation`, `vacant`, `identity`, `disjoint`, `oom`, `stack`, `explicit`, `unreachable`), and the runtime performs no checks for it. Violating it is permitted to deadlock the process or trap a second time, in which case the nested-trap path terminates the process; memory safety is unaffected. The default handler satisfies the obligation by construction. The trap handler is the only cleanup hook: programs that must flush or release external resources on failure do so there, within this obligation, without relying on destructors.
