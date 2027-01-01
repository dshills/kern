# Capabilities

kern provides two complementary capability mechanisms, both checked statically at
compile time with zero runtime overhead:

1. **Compile-time capability injection** (`capability`, `needs`, `provide`;
   Rule 6.10, `CAP_MISSING`) for lexically scoped dependency injection without
   dynamic dispatch or global mutable state.
2. **Per-module capability restrictions** (`"caps"` in `kern.mod`; Rule 6.9,
   `CAP_DENIED`) for sandboxing modules and third-party dependencies against
   `unsafe`, FFI, and host OS operations.

---

## Compile-time capability injection (`needs` / `provide`)

A `capability` declaration binds a symbolic name to an interface, either
read-only (`view`, the default) or mutable (`edit`):

```kern
interface Counter {
    func get(view self) -> u64
    func add(edit self, n: u64)
}

capability counter: edit Counter
```

Functions and methods declare the capabilities they use with a `needs { ... }`
clause. Capabilities propagate transitively: calling a function that `needs`
`counter` requires `counter` either in the caller's own `needs` clause or in an
enclosing `provide` block. Calling without the capability in scope is a compile
error (`CAP_MISSING`).

```kern
func step(n: u64) needs { counter } {
    counter.add(n)
}

func run() -> u64 needs { counter } {
    step(2u64)
    step(3u64)
    return counter.get()
}
```

A `provide { name = expr, ... } { body }` block binds concrete implementations
for the lexical scope of `body`:

```kern
func main() -> i32 {
    c := BoxCounter { total: 10u64 }
    provide { counter = c } {
        print_u64(run()); println()
    }
    // Place provider `c` remains owned and readable after the block ends.
    print_u64(c.total); println()
    return 0i32
}
```

Key properties:

- **Zero-cost static dispatch.** Capability calls are monomorphized over the
  concrete provider types in scope; there are no vtables or hidden heap
  allocations.
- **Place and rvalue providers.** A place provider (like `c` above) is borrowed
  for the block (`view` or `edit`, subject to the normal aliasing rules) and
  remains owned afterward. An rvalue provider (`provide { scale = Mul { k: 7u64 } }`)
  is evaluated once and dropped when the block exits.
- **Nested shadowing and closures.** Inner `provide` blocks may override a
  subset of active capabilities while keeping outer bindings intact. Non-escaping
  closures defined inside a `provide` scope capture the active capabilities.
- **No escape.** Provided capabilities are second-class accesses and follow the
  same lifetime and aliasing discipline as `view`/`edit` parameters.

### Standard library capabilities

Two standard library modules ship ready-made capability interfaces and both
production and deterministic test providers:

| Module | Capability | Interface | Host provider | Test provider |
|---|---|---|---|---|
| `std/time` | `time.clock` (`view`) | `time.Clock` (`now_ns`, `wall_nanos`) | `time.SystemClock` | `time.FakeClock` (`new`, `with_wall`, `advance`, `set`) |
| `std/io` | `io.fs` (`edit`) | `io.Fs` (`read`, `write`, `exists`, `remove`) | `io.HostFs` | `io.MemFs` |

`io.MemFs` stores paths as exact byte keys. It accepts empty paths and
embedded NUL bytes, and treats `a/b` and `a/./b` as distinct keys.
Writing `a/b` succeeds even when directory `a` is missing. Use `io.HostFs`
in a temporary directory to test host path validation and directory rules.

Example:

```kern
module app
import "std/io"
import "std/time"
import "std/str"

func save_stamp(path: view[]u8) -> Result[(), io.IoErr] needs { time.clock, io.fs } {
    buf := str.String.from("ts:")
    buf.push_u64(time.clock.now_ns())
    fs.write(path, buf.as_view())?
    return Ok(())
}

func test_stamp() {
    fc := time.FakeClock.new(1000u64)
    mfs := io.MemFs.new()
    provide { time.clock = fc, io.fs = mfs } {
        match save_stamp("log.txt") {
            Ok(v) => { }
            Err(e) => trap()
        }
        expect(fs.exists("log.txt"))
    }
}
```

---

## Per-module capability restrictions (`kern.mod`)

A project manifest (`kern.mod`) may include a `"caps"` object restricting which
privileged or host capabilities each user module is permitted to use:

```json
{
  "entry": "app.kern",
  "caps": {
    "app": ["all"],
    "parser": [],
    "dependencies": ["io", "clock"],
    "*": []
  }
}
```

### Policy lookup order

For each non-stdlib module `M`, the compiler resolves its allowed capability set
in order:

1. `caps[M]` — explicit entry for the module name.
2. `caps["dependencies"]` — applied to any imported non-entry module without an
   explicit entry.
3. `caps["*"]` — fallback policy for any remaining module.

If no rule matches, or if the matched list contains `"all"`, the module is
unrestricted. An empty list `[]` forbids every restricted capability (pure safe
computation only).

### Capability names

| Name | Covers |
|---|---|
| `unsafe` | `unsafe { ... }` blocks and unsafe operations in the module itself |
| `ffi` | `extern "C"` declarations and calls to foreign functions |
| `fs` | Filesystem operations (opening/creating/removing files, directories, metadata, locks, temp files) |
| `io` | Standard I/O streams and descriptor read/write/seek operations (`io` or `fs` satisfies descriptor ops) |
| `net` | TCP, UDP, Unix sockets, DNS resolution, and `net.Poller` |
| `process` | Spawning child processes and process control |
| `env` | Reading/modifying environment variables and command-line arguments |
| `threads` | Spawning threads, thread parking, and OS-level synchronization primitives |
| `clock` | Monotonic/wall clocks and sleeping |
| `signal` | Catching, ignoring, waiting for, and raising OS signals |
| `mem` | OS page mapping (`mem_map`/`mem_unmap`, `std/mem`) |
| `rand` | System CSPRNG (`std/rand` system calls; seeded `rand.Rng` requires no capability) |
| `all` | Unrestricted (disables capability checks for the matching module) |

### Enforcement

`kern check`, `kern build`, `kern run`, and `kern test` enforce `"caps"` after
resolution and checking:

- **Direct AST checks** catch `unsafe` blocks and `extern "C"` declarations even
  inside unused functions or uninstantiated generics.
- **Transitive IR reachability** propagates host capabilities (`ffi`, `fs`,
  `io`, `net`, `process`, `env`, `threads`, `clock`, `signal`, `mem`, `rand`)
  across calls, function values, release hooks, and destructors on the debug IR
  so release inlining cannot mask a violation.
- **Safe encapsulation of `unsafe`.** Calling a safe wrapper in the standard
  library or in another module explicitly granted `"unsafe"` does **not**
  require the caller's module to hold `"unsafe"`.
- Any disallowed use reports `CAP_DENIED` (Rule 6.9) naming the module and the
  forbidden capability.
