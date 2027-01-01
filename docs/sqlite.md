# SQLite (`std/sqlite`)

`std/sqlite` is an optional, native-only Kern interface to the system SQLite
library (`libsqlite3`) through Kern's C FFI and a small opt-in C bridge
(`extras/sqlite/sqlite_bridge.c`). Imported with `import "std/sqlite"`.

Ordinary Kern programs that do not import `std/sqlite` do not compile the
bridge and do not link `libsqlite3`.

## Quick example

```kern
module demo
import "std/sqlite"

func run() -> Result[i64, sqlite.Error] {
    conn := sqlite.open_memory()?
    conn.exec("CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL, weight REAL)")?

    conn.transaction(|c| {
        ins := c.prepare("INSERT INTO items (name, weight) VALUES (:name, :weight)")?
        ins.bind_text_named(":name", "bolt")?
        ins.bind_float_named(":weight", 1.25f64)?
        ins.execute()?

        ins.reset_and_clear()?
        ins.bind_text_named(":name", "nut")?
        ins.bind_null_named(":weight")?
        ins.execute()?
        return Ok(())
    })?

    q := conn.prepare("SELECT id, name, weight FROM items ORDER BY id")?
    var count: i64 = 0i64
    while q.next_row()? {
        id := q.column_int(0i32)?
        name := q.column_text(1i32)?
        weight := q.column_opt_float(2i32)?
        expect(id > 0i64 && name.len() > 0usize)
        match weight {
            Some(w) => expect(w > 0.0f64)
            None => { }
        }
        count = count + 1i64
    }
    q.finalize()?
    conn.close()?
    return Ok(count)
}

func main() -> i32 {
    match run() {
        Ok(n) => {
            print_i64(n)
            println()
            return 0i32
        }
        Err(e) => {
            eprint_str(e.message.as_view())
            eprint_str("\n")
            return 1i32
        }
    }
}
```

## Dependencies and linking

`std/sqlite` requires:

- A C11 compiler (`clang`) and system SQLite development headers and library
  (`<sqlite3.h>` and `-lsqlite3`).
  - **macOS**: system SQLite is included in the Command Line Tools SDK
    (`-lsqlite3`).
  - **Debian/Ubuntu**: `libsqlite3-dev` (`pkg-config --cflags --libs sqlite3`).
  - **Fedora/RHEL**: `sqlite-devel`.
- The opt-in bridge source `extras/sqlite/sqlite_bridge.c` compiled and linked
  into the final native executable.

### Build a native program

From the repository root, save the example as `demo.kern` and run

```sh
scripts/bootstrap.sh
KERN_FRONT="$PWD/dist/bootstrap/kern-front" scripts/selfhost-build.sh -o demo --sqlite demo.kern
./demo
```

The example prints `2`. Add `--release` before the source path for an
optimized build. The `--sqlite` flag belongs to the self-hosted build
script. The standalone `kern build` command does not link the bridge.

### Manual linking

Alternatively, link the
emitted assembly or LLVM IR with the hosted runtime, the bridge, and
`-lsqlite3`:

```sh
# Using pkg-config when available (falls back to -lsqlite3 on macOS):
SQLITE_CFLAGS=$(pkg-config --cflags sqlite3 2>/dev/null || true)
SQLITE_LIBS=$(pkg-config --libs sqlite3 2>/dev/null || echo -lsqlite3)

# Compile and link LLVM IR (or assembly) emitted by Kern:
clang -Wno-override-module -ffp-model=strict -fno-omit-frame-pointer \
    -O2 -DKERN_RELEASE $SQLITE_CFLAGS \
    program.ll runtime/hosted/src/kern_rt.c extras/sqlite/sqlite_bridge.c \
    $SQLITE_LIBS -lpthread -lm -o program
```

To run the local offline test suite against temporary files:

```sh
extras/sqlite/test.sh
```

## API overview

### Opening and closing databases

| Function / Method | Behavior |
|---|---|
| `sqlite.open(path)` | Opens a file-backed database for reading and writing, creating it if absent. |
| `sqlite.open_read_only(path)` | Opens an existing file-backed database read-only. |
| `sqlite.open_memory()` | Opens a private in-memory database (`:memory:`). |
| `sqlite.open_with(path, opts)` | Opens with `OpenOptions` (`read_only`, `create`, `uri`, `memory`, `no_mutex`, `full_mutex`). Start from `sqlite.open_options()`. |
| `conn.close()` | Explicitly closes `conn` (consuming `own self`) and reports close errors. |
| `sqlite.version()`, `sqlite.version_number()` | Returns the linked `libsqlite3` version string and numeric version. |

Paths containing embedded NUL bytes are rejected with `ErrorKind.Misuse`.
Setting both `no_mutex` and `full_mutex` in `OpenOptions` is rejected with
`ErrorKind.Misuse`. When `read_only` is `true`, `create` is ignored.

### Direct SQL execution and connection status

| Method | Behavior |
|---|---|
| `conn.exec(sql)` | Executes one or more semicolon-separated statements that do not return rows. |
| `conn.busy_timeout(ms)` | Sets the SQLite busy timeout in milliseconds (`<= 0` disables). |
| `conn.changes()` | Rows modified by the most recent `INSERT`, `UPDATE`, or `DELETE`. |
| `conn.total_changes()` | Cumulative rows modified on this connection. |
| `conn.last_insert_rowid()` | Rowid of the most recent successful `INSERT` into a rowid table. |
| `conn.in_transaction()` | `true` when autocommit is off (inside an explicit transaction). |

### Prepared statements and typed parameter binding

Parameter indices are **1-based** (`1..=param_count`), matching SQLite's C API.
`conn.prepare(sql)` compiles a single SQL statement; empty/whitespace-only SQL,
embedded NUL bytes, and trailing extra statements return `ErrorKind.Misuse`
(trailing whitespace and comments after `;` are accepted).

| Method | Behavior |
|---|---|
| `conn.prepare(sql)` | Prepares a single SQL statement into an owned `Stmt`. |
| `stmt.param_count()` | Highest parameter index in the statement. |
| `stmt.param_index(name)` | Returns `Some(index)` for named parameters (`":id"`, `"@name"`, `"$val"`), or `None`. |
| `stmt.bind_null(i)` | Binds SQL `NULL`. |
| `stmt.bind_int(i, v)` | Binds an `i64`. |
| `stmt.bind_bool(i, v)` | Binds `true` as `1i64`, `false` as `0i64`. |
| `stmt.bind_float(i, v)` | Binds an `f64` (note: SQLite stores IEEE-754 `NaN` as `NULL`). |
| `stmt.bind_text(i, bytes)` | Copies UTF-8 bytes (`SQLITE_TRANSIENT`); `""` binds empty `TEXT`, not `NULL`. |
| `stmt.bind_blob(i, bytes)` | Copies raw bytes (`SQLITE_TRANSIENT`); empty slice binds `X''`, not `NULL`. |
| `stmt.bind_value(i, val)` | Binds a dynamic `sqlite.Value`. |
| `stmt.bind_*_named(name, ...)` | Looks up `name` and binds it, returning `ErrorKind.Range` if absent. |
| `stmt.clear_bindings()` | Resets all bound parameters to `NULL`. |
| `stmt.step()` | Advances the statement: `Ok(Step.Row)`, `Ok(Step.Done)`, or `Err`. |
| `stmt.next_row()` | Convenience wrapper over `step()`: `Ok(true)` for a row, `Ok(false)` when done. |
| `stmt.has_row()` | `true` while positioned on a row from `step()` / `next_row()`. |
| `stmt.execute()` | Steps a non-query DML statement to `Done`, resets it, and returns `changes()`. Returns `Misuse` if it yields rows. |
| `stmt.reset()`, `stmt.reset_and_clear()` | Rewinds the statement for reuse (optionally clearing bindings). |
| `stmt.finalize()` | Explicitly finalizes `stmt` (consuming `own self`), surfacing any recorded error. |

### Typed row reads

Column indices are **0-based** (`0..column_count`). Value readers require the
statement to be positioned on a row (`has_row() == true`), validate column
bounds (`ErrorKind.Range`), and enforce the column's actual SQLite storage
class (`ErrorKind.Mismatch`) rather than silently coercing `NULL` or text to
`0`.

| Method | Return type |
|---|---|
| `stmt.column_count()` | `i32` |
| `stmt.column_name(col)` | `Result[str.String, Error]` |
| `stmt.column_type(col)` | `Result[ColumnType, Error]` (`Null`, `Integer`, `Float`, `Text`, `Blob`) |
| `stmt.column_is_null(col)` | `Result[bool, Error]` |
| `stmt.column_int(col)` | `Result[i64, Error]` |
| `stmt.column_float(col)` | `Result[f64, Error]` |
| `stmt.column_text(col)` | `Result[str.String, Error]` |
| `stmt.column_blob(col)` | `Result[Vec[u8], Error]` |
| `stmt.column_opt_int(col)` | `Result[Option[i64], Error]` (`Ok(None)` on `NULL`) |
| `stmt.column_opt_float(col)` | `Result[Option[f64], Error]` |
| `stmt.column_opt_text(col)` | `Result[Option[str.String], Error]` |
| `stmt.column_opt_blob(col)` | `Result[Option[Vec[u8]], Error]` |
| `stmt.column_value(col)` | `Result[Value, Error]` |
| `stmt.row_values()` | `Result[Vec[Value], Error]` |

### Transactions and savepoints

```kern
module tx_example
import "std/sqlite"

func transfer(conn: edit[sqlite.Conn], from_id: i64, to_id: i64, amount: i64) -> Result[(), sqlite.Error] {
    return conn.transaction_with(sqlite.TxMode.Immediate, |c| {
        debit := c.prepare("UPDATE accounts SET balance = balance - ?1 WHERE id = ?2")?
        debit.bind_int(1i32, amount)?
        debit.bind_int(2i32, from_id)?
        debit.execute()?

        credit := c.prepare("UPDATE accounts SET balance = balance + ?1 WHERE id = ?2")?
        credit.bind_int(1i32, amount)?
        credit.bind_int(2i32, to_id)?
        credit.execute()?
        return Ok(())
    })
}
```

- **Explicit control**: `conn.begin()`, `conn.begin_with(mode)`
  (`TxMode.Deferred`, `Immediate`, `Exclusive`), `conn.commit()`,
  `conn.rollback()`.
- **Scoped transactions**: `conn.transaction(f)` and
  `conn.transaction_with(mode, f)` commit when `f` returns `Ok(())` and roll
  back automatically when `f` returns `Err(e)` (or when `COMMIT` fails, e.g.
  on a deferred foreign-key violation). Use `conn.transaction_value[T](f)` and
  `conn.transaction_with_value[T](mode, f)` to return a value `T` from the
  transaction.
- **Nested savepoints**: `conn.savepoint(name, f)` and
  `conn.savepoint_value[T](name, f)` run inside `SAVEPOINT <name>`, releasing
  on `Ok` and rolling back + releasing on `Err`. Savepoint names must be
  non-empty ASCII identifiers (`[A-Za-z_][A-Za-z0-9_]*`).

### Error handling

Every fallible operation returns `Result[T, sqlite.Error]`, where:

- `e.code`: primary SQLite result code (`sqlite.CONSTRAINT`, `sqlite.BUSY`,
  `sqlite.MISUSE`, `sqlite.MISMATCH`, `sqlite.RANGE`, `sqlite.CANTOPEN`,
  `sqlite.READONLY`, ...).
- `e.extended_code`: SQLite extended result code (for example
  `SQLITE_CONSTRAINT_UNIQUE`).
- `e.kind`: `ErrorKind` union for exhaustive pattern matching.
- `e.message`: owned UTF-8 diagnostic message copied immediately from SQLite.

## Resource ownership

- `Conn` and `Stmt` are move-only (`nocopy`) structs whose raw handle fields
  are private to `std/sqlite`.
- Both carry destructors: dropping a `Stmt` finalizes it, and dropping a `Conn`
  releases its reference to the database handle.
- The bridge atomically reference-counts each `sqlite3*` handle across the
  `Conn` and every live `Stmt` prepared from it:
  - If a `Conn` is dropped while a `Stmt` is still alive, the database handle
    remains open and valid until the last `Stmt` is finalized or dropped (no
    use-after-free and no SQLite zombie-connection undefined behavior).
  - If `conn.close()` is called explicitly while a `Stmt` is still alive,
    `close()` returns `Err` with `ErrorKind.Busy`, drops `Conn`'s reference,
    and defers closing `sqlite3*` until the last `Stmt` drops.
- Prefer explicit `stmt.finalize()` and `conn.close()` when you want to observe
  close or finalization errors (for example, a pending error on a statement or
  unfinalized statements at close).

## Native-only limitations

- **Hosted native builds only**: `std/sqlite` calls C FFI functions backed by
  `extras/sqlite/sqlite_bridge.c` and system `libsqlite3`. It is not available
  in the Kern interpreter, freestanding targets, or `wasm32`/`wasm64` builds.
- **Not `Send` or `Share`**: `Conn` and `Stmt` contain `RawPtr[u8]` and do
  not assert `Send` or `Share`, so they stay on the thread that created them.
  Use one connection per thread (with `busy_timeout` / WAL mode on file-backed
  databases) for concurrent access.
- **No custom SQL functions, collations, or virtual tables**: callback
  registration from C back into Kern closures is not currently exposed.
- **No streaming incremental BLOB I/O**: BLOBs are bound and read as contiguous
  byte slices / `Vec[u8]`.
- **Single-statement `prepare`**: `conn.prepare` rejects multi-statement SQL
  strings; use `conn.exec` for multi-statement scripts.
