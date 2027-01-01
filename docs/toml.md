# TOML configuration files (`std/toml`)

`std/toml` parses, queries, constructs and deterministically serializes
TOML 1.0 configuration files. It is pure Kern, with no `unsafe` block and
no hosted runtime entry, so it also builds for freestanding targets that
have a heap.

```kern
module demo
import "std/str"
import "std/toml"

func main() -> i32 {
    with r := toml.parse("title = \"Kern\"\n[server]\nhost = \"127.0.0.1\"\nport = 8080\ntls = true\n") {
        match r {
            Ok(doc) => {
                port := doc.get_i64("server.port")
                tls := doc.get_bool("server.tls")
                host := doc.get_string("server.host")
                text := doc.to_string()
                print_str(text.as_view())
            }
            Err(e) => {
                msg := e.to_string()
                print_str(msg.as_view())
                println()
                return 1i32
            }
        }
    }
    return 0i32
}
```

It prints:

```toml
title = "Kern"

[server]
host = "127.0.0.1"
port = 8080
tls = true
```

## Data model

A `Document` owns all values in a flat node table addressed by copyable
`ValueId` handles, with `doc.root()` (index 0) always representing the
top-level table.

Using `ValueId` handles works naturally with Kern's second-class
references:

- Path and table lookups return `Option[ValueId]` (copyable), so callers
  can hold handles to multiple sub-tables or array elements at once and
  traverse arbitrary depths without borrow conflicts.
- `doc.value(id)` returns `view[Value]` and `doc.as_str(id)` returns
  `view[]u8` without copying string bytes.
- Programmatic setters check reachability so a `Document` is always
  acyclic.

The `Value` variants (and matching `Kind` tags) are:

| `Value` variant | `Kind` | Payload |
|---|---|---|
| `Bool(b)` | `Kind.Bool` | `bool` |
| `Int(n)` | `Kind.Int` | `i64` |
| `Float(f)` | `Kind.Float` | `f64` |
| `String(s)` | `Kind.String` | `str.String` |
| `DateTime(dt)` | `Kind.DateTime` | `DateTime` (`OffsetDateTime`, `LocalDateTime`, `LocalDate`, `LocalTime`) |
| `Array(items)` | `Kind.Array` | `Vec[ValueId]` |
| `Table(entries)` | `Kind.Table` | `Vec[Entry]` (`Entry { key: str.String; value: ValueId }`) |

## Supported TOML 1.0 syntax

- **Keys**: bare keys (`[A-Za-z0-9_-]+`), basic-quoted keys (`"..."`),
  literal-quoted keys (`'...'`), empty quoted keys (`""`, `''`), and
  dotted keys (`a.b.c`, `site."example.com"`).
- **Strings**:
  - Basic strings (`"..."`) with `\b`, `\t`, `\n`, `\f`, `\r`, `\"`, `\\`,
    `\uXXXX` and `\UXXXXXXXX` Unicode scalar escapes.
  - Multi-line basic strings (`"""..."""`) with initial-newline trimming,
    line-ending backslash trimming, and 1–2 embedded quotes (up to 5
    consecutive closing quotes).
  - Literal strings (`'...'`) and multi-line literal strings (`'''...'''`)
    with no escaping.
- **Booleans**: `true`, `false`.
- **Integers**: 64-bit signed decimal (with optional `+`/`-` and `_`
  digit separators, no leading zeros except `0`), plus unsigned `0x` hex,
  `0o` octal and `0b` binary literals.
- **Floats**: IEEE 754 `f64` decimal floats with fractional part and/or
  exponent (with `_` digit separators), signed zero `-0.0`, overflow to
  `inf`/`-inf`, and special values `inf`, `+inf`, `-inf`, `nan`, `+nan`,
  `-nan`.
- **Date-times**: RFC 3339 offset date-time (`1979-05-27T07:32:00Z`,
  `1979-05-27 07:32:00.5-07:00`), local date-time (`1979-05-27T07:32:00`),
  local date (`2000-02-29`), and local time (`07:32:00.123456789`),
  including Gregorian leap-year and month-length validation.
- **Tables & arrays**: standard tables `[a.b]`, arrays of tables
  `[[items]]`, inline tables `{ a = 1, b.c = 2 }`, and heterogeneous
  multi-line arrays with comments and optional trailing commas.
- **Comments & UTF-8**: `# ...` comments to end of line; full UTF-8 and
  control-character validation across strings, keys and comments.
- **Table redefinition rules**: enforces TOML 1.0's implicit super-table,
  explicit table, dotted-key table, immutable inline-table, and static
  array rules.

## Typed lookups

`Document` separates **TOML key-path lookups** from **literal single-key
lookups** so keys containing dots are never ambiguous:

- **Dotted/quoted paths from root** (`path`, `get_bool`, `get_i64`,
  `get_f64`, `get_string`, `get_datetime`, `get_array`, `get_table`):
  interpret `key_path` using TOML key syntax (e.g. `"server.port"`,
  `"sites.\"example.com\".tls"`, `"'a.b'.c"`). Missing paths, invalid path
  syntax, or type mismatches return `None`.
- **Literal keys** (`get`, `get_from`, `contains_key`, `table_bool`,
  `table_i64`, `table_f64`, `table_string`, `table_datetime`,
  `table_array`, `table_table`): match the exact byte string of one key in
  a table without splitting on `.` (so `doc.get("a.b")` finds the literal
  key `"a.b"`).
- **Relative paths** (`path_from(table_id, key_path)`): resolve a TOML
  key path starting from any table handle (for example, an element of
  `[[workers]]`).
- **Value extraction by handle**: `kind(id)`, `is_*`, `as_bool(id)`,
  `as_i64(id)`, `as_f64(id)`, `as_string(id)` (owned copy),
  `as_datetime(id)`, `as_str(id)` (zero-copy `view[]u8`; traps if `id` is
  not a `String`), and `value(id)` (borrows `view[Value]` for `match`).
- **Containers**: `array_len(id)`, `array_get(id, idx)`, `table_len(id)`,
  `table_key(id, idx)`, `table_value(id, idx)`.

## Programmatic construction

```kern
module build_demo
import "std/str"
import "std/toml"

func main() -> i32 {
    doc := toml.Document.new()
    root := doc.root()
    ok := doc.set_string(root, "name", "demo")
    match doc.ensure_table(root, "server") {
        Some(srv) => {
            ok = doc.set_i64(srv, "port", 8080i64)
            tags := doc.new_array()
            v0 := doc.new_string("api")
            ok = doc.array_push(tags, v0)
            ok = doc.table_set(srv, "tags", tags)
        }
        None => return 1i32
    }
    text := doc.to_string()
    print_str(text.as_view())
    return 0i32
}
```

It prints:

```toml
name = "demo"

[server]
port = 8080
tags = ["api"]
```

Because `new_*` and `array_push`/`table_set` both take `edit self`, bind
the returned `ValueId` before passing it to `array_push` or `table_set`.
`table_set` and `array_push` return `false` without mutating `doc` if an
id is invalid, the target is the wrong kind, or attaching `val` would
create a cycle. `table_remove(tbl, key)` removes a literal key if present.
The `DateTime` constructors do not check their fields, and an impossible
date is written as given, which is not valid TOML.

## Deterministic serialization

`toml.write(doc, dst)`, `doc.write(dst)` and `doc.to_string()` emit
canonical, deterministic TOML 1.0:

- Keys in every table (both section tables and inline tables) are sorted
  lexicographically by UTF-8 bytes, so semantically identical documents
  serialize to byte-for-byte identical output regardless of input or
  insertion order.
- Direct key-value pairs are emitted before child `[table]` and `[[array]]`
  sections. Empty tables emit `[table]`; non-empty arrays whose elements
  are all tables emit `[[array]]` sections; empty or mixed arrays emit
  inline `[...]`.
- Bare keys are written unquoted when valid (`[A-Za-z0-9_-]+`) and
  basic-quoted otherwise.
- Whole-number floats include `.0` (e.g. `42.0`, `-0.0`) and special
  floats emit `inf`, `-inf`, `nan` so float values never round-trip back
  as integers.
- Invalid UTF-8 bytes inside programmatically constructed strings are
  replaced with U+FFFD so output is always valid UTF-8 TOML.
- Output uses LF (`\n`) line endings. For every document `parse` returns,
  the output parses back to the same values and is written again as the
  same bytes. A document built by hand with an impossible date, or with
  keys that differ only in invalid UTF-8, may not parse back.

`toml.write_value(doc, id, dst)` formats a single value in inline form.

Writing traps if a document built by hand nests deeper than `max_depth`
(see the limits below). Any document `parse` returns can be written.

## Errors and locations

`toml.parse` returns `Result[Document, Error]`. Every `Error` carries:

- `kind: ErrorKind` — specific error category (`DuplicateKey`,
  `TableRedefined`, `ImmutableTable`, `InvalidEscape`,
  `InvalidUnicodeScalar`, `InvalidControlChar`, `InvalidUtf8`,
  `UnterminatedString`, `InvalidKey`, `InvalidNumber`, `IntOverflow`,
  `InvalidDateTime`, `ExpectedEquals`, `ExpectedValue`, `ExpectedNewline`,
  `ExpectedCloseBracket`, `ExpectedCloseBrace`, `ExpectedComma`,
  `Unsupported`, `TooDeep`, `UnexpectedToken`, `UnexpectedEof`).
- `offset: usize` — 0-based byte offset in the input.
- `line: usize` — 1-based line number.
- `column: usize` — 1-based UTF-8 character column.

`err.format(dst)`, `err.to_string()` and `err.message()` format messages
such as `line 2, column 1: duplicate key`.

## TOML 1.0 limitations and rejected syntax

The following bounds, normalizations and strict rejections apply:

- **Signed 64-bit integers (`i64`)**: integers outside
  `-9223372036854775808`..`9223372036854775807` (including unsigned `0x`,
  `0o` and `0b` literals `>= 2^63`) are rejected with `ErrorKind.IntOverflow`.
- **Nesting depth limit**: at most `max_depth` (`128`) arrays and tables
  may enclose a value, not counting the root table. Each key of a path
  opens one table and an element of `[[items]]` counts as two levels, so
  `[a.b]` followed by `x = [[1]]` is four deep. Deeper documents are
  rejected with `ErrorKind.TooDeep` to guard stack usage.
- **Large tables**: a table is searched in order, so reading one with *n*
  keys takes time proportional to *n*². Bound the size of files from
  untrusted sources.
- **Byte order mark**: a file that begins with one is rejected with
  `ErrorKind.InvalidKey`.
- **Fractional seconds precision**: `DateTime.nanos` stores nanoseconds
  (up to 9 fractional digits); additional fractional digits are validated
  as digits and truncated (not rounded), as permitted by TOML 1.0.
- **UTC offset `-00:00`**: parsed as `OffsetDateTime` with
  `offset_minutes = 0` and serialized canonically as `Z`.
- **Multi-line string CRLF normalization**: unescaped `\r\n` newlines
  inside `"""..."""` and `'''...'''` are normalized to `\n` (permitted by
  TOML 1.0); bare `\r` is rejected everywhere. Explicit `\r\n` escapes in
  basic strings remain `\r\n`.
- **Leap seconds**: second `60` (e.g. `23:59:60`) is rejected with
  `ErrorKind.InvalidDateTime`.
- **Strict TOML 1.0 (TOML 1.1 syntax rejected)**: TOML 1.1 additions such
  as `\e` and `\xHH` escapes, trailing commas or newlines/comments inside
  inline tables, and local times omitting seconds (`07:32`) are rejected
  explicitly (`ErrorKind.Unsupported` or `ErrorKind.InvalidDateTime`).
- **Non-preserving formatting**: comments, whitespace, quote styles,
  integer bases and original key order are not retained in `Document`;
  serialization produces canonical TOML.
- **NaN**: the sign of `-nan` is not kept. Every NaN is written `nan`.
- **Allocation**: parsing and document construction use standard `Vec` and
  `str.String` growth and trap `oom` if memory cannot be allocated.

## How it is tested

[`toml_test.go`](../tests/toml_test.go) parses and rewrites hand-picked
documents and 250 random ones from a fixed seed, and compares validity and
values with Python's `tomllib`. Python 3.11 or later is needed for that
comparison only, which is skipped without it. The other checks always run.
