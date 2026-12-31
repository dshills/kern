# Standard Library

The kern standard library is embedded in the `kern` binary from [`std/`](../std/).
Every container is written in kern over audited `unsafe` blocks
([`docs/unsafe-audit.md`](unsafe-audit.md)), and every allocating operation has
a fallible `try_` form that returns `Err(OutOfMemory)` where the convenience
form traps ([`docs/reports/fallible-alloc.md`](reports/fallible-alloc.md)).

For the exact list of library functions that reach hosted-only runtime entries,
see [`docs/reports/freestanding-availability.md`](reports/freestanding-availability.md).

## Sorting (`std/sort`)

`sort.by[T](items, less)` sorts an editable slice of Copy values in place.
The comparator must define a strict weak ordering. Heap sort uses constant
extra space and O(n log n) worst-case time. Equal values may change order.

```kern
import "std/sort"

func earlier(a: u64, b: u64) -> bool { return a < b }

func order(times: edit[Vec[u64]]) {
    sort.by[u64](times.as_edit(), earlier)
}
```

See [kroute](../examples/kroute/README.md) for numeric keys and
[kload](../examples/kload/README.md) for multi-field event ordering.

## Prelude (`std/core.kern`)

Implicitly imported in every program.

- **Containers**: `Box`, `Vec`, `Pool`, `Arena`, and allocator-parameterized
  `BoxIn`, `VecIn`, `PoolIn`, `ArenaIn`, with in-place initializers
  (`new_with`, `alloc_with`) and fallible `try_*` forms.
- **Concurrency & synchronization**: `Shared`, `Mutex` (with `try_with`),
  `Condvar` (with timed `wait_ns`), `Atomic`, `park`/`unpark`, and scoped
  threads (`thread.spawn`, `thread.scope`).
- **Low-level & numeric intrinsics**: raw pointers (`RawPtr[T]`), `size_of`,
  `align_of`, `needs_drop`, `zero`, `wrapping_add`/`sub`/`mul`,
  `count_leading_zeros`/`count_trailing_zeros`/`count_ones`, IEEE-754 `sqrt`
  for `f32`/`f64`, and endian loads/stores (`load_be`/`load_le`,
  `store_be`/`store_le`).
- **Testing & diagnostics**: `expect`, `expect_msg`, `trap_kind`.

## Modules

For WebAssembly libraries, the compiler checks the operations reachable
from exports. An unused hosted helper may remain in a module. A reachable
call to a hosted service or system allocator fails the [library checks](runtime.md#14-webassembly-libraries).

| Module | Environment | Summary |
|---|---|---|
| `std/scene` | WebAssembly and native | [Scene writer](../std/scene.kern) for meshes, instances, materials, lights, cameras and model placements. The [browser starter](../examples/web-graphics/README.md) supplies storage and a Three.js renderer. |
| `std/str` | Hosted & freestanding | Owned `String` with 23-byte small-string optimization (zero heap allocations up to 23 bytes), decimal, signed, hexadecimal, padded and round-trip floating-point formatting, `parse_f64`, fallible `try_` appends, byte-view helpers, and UTF-8 decoding, validation, counting and encoding |
| `std/map` | Hosted & freestanding | Hash map over `Hashable` keys (`Map` and `MapIn` over a caller's allocator), borrowed-key lookup and removal (`get`, `get_mut`, `remove_ref`, `remove_at`), `String`-key lookup and removal by `view[]u8` (`get_text`, `get_text_mut`, `remove_text`, `remove_text_in`), closure visits (`each`/`each_mut`), `for k, v in m` cursor iteration, and `reserve`/`try_reserve` |
| `std/json` | Hosted & freestanding | JSON values, a parser that keeps numbers' text and rejects invalid UTF-8, numbers read and written as integers or floats, and a writer |
| `std/regex` | Hosted & freestanding | Regular expressions over bytes in POSIX extended syntax, written in kern with no `unsafe` ([`docs/regex.md`](regex.md), [`specs/std-regex/SPEC.md`](../specs/std-regex/SPEC.md)) |
| `std/rand` | Mixed | `Rng`, a seeded generator whose sequence is identical everywhere (`below`, `fill`, `shuffle`, usable on bare metal); system CSPRNG (`fill`, `u64`, `below`, hosted only; [`docs/reports/runtime-signal-rand.md`](reports/runtime-signal-rand.md)) |
| `std/prop` | Hosted only | [Shrinkable generators](generators.md) for scalars, bytes, ASCII, Unicode (`rune`, `utf8`), vectors (`vec`, `vec_u64`, `vec_i64`) and optional values (`optional`). Compose callbacks to build records. |
| `std/stateful` | Hosted only | [Stateful tests](stateful-testing.md) with named operations and invariant checks. `run` creates a generator and `run_with` continues an existing one. |
| `std/io` | Hosted only | `File` with `OpenOptions`, seeking, `sync`, `set_len`, advisory file/range locks; metadata, links, renames, `canonicalize`, `copy_file`; directories (`read_dir`, `create_dir_all`, `remove_dir_all`) and temporary files; `Reader`/`Writer` interfaces, `BufReader`, `BufWriter`, and non-owning `LineBuf`; standard streams, arguments, portable `ErrKind`, and the `Fs` capability (`io.fs`, `HostFs`, `MemFs`; [`docs/capabilities.md`](capabilities.md), [`docs/reports/runtime-files.md`](reports/runtime-files.md)) |
| `std/process` | Hosted only | Child processes with arguments, environment edits, working directory, inherited, null or piped streams, and [file-backed stdin](reports/std-process.md#file-backed-stdin). Supports waiting, polling, signals, deadlock-free `output` and process environment. |
| `std/time` | Hosted only | Monotonic clock, durations, deadlines, sleep, wall clock, and the `Clock` capability (`time.clock`, `SystemClock`, `FakeClock`; [`docs/capabilities.md`](capabilities.md), [`docs/reports/std-time.md`](reports/std-time.md)) |
| `std/sync` | Hosted only | `RwLock`, `Once`, `WaitGroup`, and bounded `Channel`, written in kern over the prelude's `park` and `Atomic` ([`docs/reports/runtime-sync.md`](reports/runtime-sync.md)) |
| `std/mem` | Hosted only | Page size, `PageAllocator` (OS-mapped allocations), and `map_file` ([`docs/reports/runtime-memory.md`](reports/runtime-memory.md)) |
| `std/net` | Hosted only | IPv4/IPv6 parsing, formatting, scoped link-local addresses and system resolver; `TcpListener`, `TcpStream`, `UdpSocket`, `UnixListener`, `UnixStream`, `UnixDatagram` with timed waits, socket options, fd passing, and peer credentials; `Poller` multiplexing sockets and caught signals; streams implement `io.Reader` and `io.Writer` ([`docs/reports/runtime-net.md`](reports/runtime-net.md), [`docs/reports/std-streams.md`](reports/std-streams.md)) |
| `std/signal` | Hosted only | Signals caught, ignored, reset, and raised; caught signals are queued and delivered synchronously via `wait` or `net.Poller` ([`docs/reports/runtime-signal-rand.md`](reports/runtime-signal-rand.md)) |

### Deterministic time in tests

For a component that accepts a clock, use `time.FakeClock` to control its
readings. For existing code that calls the clock directly, run
`kern test --clock-ns=17 --human` with either driver. Each interpreter
test, property attempt and replay starts again at 17 nanoseconds. Both
`now_ns()` and `time.wall_nanos()` read the same clock. A call to
`time.sleep(time.seconds(2u64))` advances it to 2000000017 immediately.
Overflow traps. Native execution cannot use this flag.

Only explicit sleeps advance time. Polling a clock in a loop can time out.
Threads share the clock and concurrent sleeps add their durations. I/O,
host scheduling and the test runner's real deadline remain independent.
For schedule-sensitive code see also `kern test --det-seed=42`.
