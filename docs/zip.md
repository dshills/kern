# Classic ZIP archives (`std/zip`)

`std/zip` is a pure-Kern in-memory reader and writer for classic (32-bit)
PKWARE ZIP archives. It uses `std/checksum` for IEEE CRC-32 verification and
`std/compress` for raw RFC 1951 DEFLATE compression and decompression. It
contains no `unsafe` blocks and performs no filesystem I/O.

```kern
module demo
import "std/zip"

func main() -> i32 {
    w := zip.Writer.new()
    match w.add_stored("hello.txt", "hello world\n") {
        Ok(u) => {}
        Err(e) => return 1i32
    }
    match w.add_deflate("notes/info.txt", "packed with deflate") {
        Ok(u) => {}
        Err(e) => return 1i32
    }
    var archive: Vec[u8] = Vec[u8].new()
    match w.finish() {
        Ok(buf) => { archive = buf }
        Err(e) => return 1i32
    }

    match zip.open(archive.as_view()) {
        Ok(r) => {
            for e in r.entries() {
                print_str(e.name())
                println()
            }
            match r.read_name(archive.as_view(), "hello.txt") {
                Ok(bytes) => print_str(bytes.as_view())
                Err(e) => return 2i32
            }
        }
        Err(e) => return 3i32
    }
    return 0i32
}
```

## What it supports

- **Multi-file in-memory writing and reading.** Build archives with
  `zip.Writer` and parse them with `zip.open` / `zip.Reader.open`. Empty
  archives (0 entries), empty files (0 bytes), directory entries (`add_dir`),
  UTF-8 filenames and comments (general-purpose flag bit 11), MS-DOS
  timestamps, external attributes, and archive/entry comments are supported.
- **Stored and DEFLATE entries.** `Method.Stored` (method 0) and
  `Method.Deflate` (method 8, via `std/compress`).
- **Streaming-produced data descriptors (reading).** Entries with
  general-purpose bit 3 set (zeroed CRC/sizes in the Local File Header, with
  authoritative metadata in the Central Directory) are accepted and verified
  against the Central Directory. `Writer` always writes exact CRC-32 and sizes
  in the Local File Header without data descriptors.
- **Integrity verification.** Every read re-validates the Local File Header
  against the Central Directory (signature, method, flags, filename, sizes,
  bounds), checks the exact decompressed length, and verifies the IEEE CRC-32
  of the output bytes.
- **Checked limits.** `Reader.open` enforces conservative defaults against
  untrusted archives (`Limits.default()`), checks all offset/size arithmetic
  with overflow checks before allocating, and bounds DEFLATE inflation to the
  declared entry size (itself capped by the active limit).
- **Atomic writer errors.** `Writer.add_*` validates names, comments,
  compression, and classic 32-bit offset/size bounds before mutating the output
  buffer; a failing call leaves the `Writer` unchanged.

## What it explicitly rejects

`std/zip` implements classic 32-bit single-disk unencrypted ZIP only and
returns explicit errors rather than misinterpreting unsupported formats:

| Format or feature | Error |
|---|---|
| ZIP64 (EOCD locator `0x07064b50`, `0xFFFF`/`0xFFFFFFFF` sentinels, version-needed 4.5, or `0x0001` extra field) | `Error.UnsupportedZip64` |
| Multi-disk / spanned archives (non-zero disk numbers or mismatched disk entry counts) | `Error.UnsupportedMultiDisk` |
| Traditional PKWARE encryption (bit 0), strong encryption (bit 6/13), WinZip AES (method 99 or `0x9901` extra field) | `Error.UnsupportedEncrypted` |
| Compression methods other than Stored (0) and Deflate (8) | `Error.UnsupportedMethod(code)` |
| Unsupported general-purpose flags (bit 4 enhanced deflating, bit 5 patched data) | `Error.UnsupportedFeature(flags)` |
| Trailing data after the EOCD comment or missing/corrupt EOCD | `Error.InvalidArchive` |
| Corrupt Central Directory signature, bounds, entry count, or Stored size mismatch | `Error.InvalidCentralDirectory` |
| Corrupt Local File Header or disagreement with the Central Directory | `Error.InvalidLocalHeader` |
| Truncated archive passed to `read` | `Error.Truncated` |
| Inflated byte count differs from header `uncompressed_size` | `Error.SizeMismatch` |
| Computed IEEE CRC-32 differs from header `crc32` | `Error.CrcMismatch(expected, actual)` |
| Configured `Limits` or classic 32-bit ZIP format bounds exceeded | `Error.LimitExceeded` |
| Empty name, NUL byte in name, or name longer than 65,535 bytes on `Writer` | `Error.InvalidName` |
| `compress.deflate` / `compress.inflate` failure (including inflate limit exceeded) | `Error.CompressFailed` / `Error.DecompressFailed` |
| Missing entry name or out-of-range index on `read` / `read_name` | `Error.EntryNotFound` / `Error.IndexOutOfBounds` |

**No filesystem extraction.** `std/zip` operates strictly on byte slices and
`Vec[u8]` buffers. Entry names are returned as raw bytes without path
normalization or confinement; callers writing entries to disk must validate
paths against traversal (`..`, absolute paths, drive prefixes, symlinks)
themselves.

## Limits

`Limits` controls safety caps for `Reader.open_with_limits` and
`Writer.with_limits`:

| Field | `Limits.default()` (`Reader.open`) | `Limits.classic()` (`Writer.new`) |
|---|---|---|
| `max_entries` | `10_000` | `65_534` |
| `max_entry_size` | `64 MiB` (`67_108_864`) | `0xFFFFFFFE` (capped at `usize` max) |
| `max_total_size` | `256 MiB` (`268_435_456`) | `usize` max |
| `max_name_len` | `4_096` | `65_535` |
| `max_comment_len` | `65_535` | `65_535` |
| `max_extra_len` | `65_535` | `65_535` |

Classic 32-bit ZIP format ceilings (`65_534` entries, `0xFFFFFFFE` byte
sizes/offsets, `65_535`-byte names/comments/extra fields) are always enforced
even if a caller supplies larger values in `Limits`.

## API reference

### Opening and reading (`Reader`)

Because Kern structs cannot hold borrowed byte views, `Reader` owns the parsed
Central Directory metadata and accepts the archive `view[]u8` on each read call.

| Function / method | Purpose |
|---|---|
| `zip.open(archive)` / `zip.Reader.open(archive)` | Parse Central Directory with `Limits.default()` |
| `zip.open_with_limits(archive, limits)` / `zip.Reader.open_with_limits(archive, limits)` | Parse Central Directory with custom `Limits` |
| `r.len()`, `r.is_empty()` | Entry count |
| `r.comment()` | Borrow archive-level comment bytes (`view[]u8`) |
| `r.entries()` | Borrow all entries in Central Directory order (`view[]Entry`) |
| `r.entry(index)` | Borrow entry `index` (`view[Entry]`; traps bounds if out of range) |
| `r.find(name)` | First entry index matching `name` (`Option[usize]`) |
| `r.read(archive, index)` | Extract, check size, and CRC-verify entry `index` |
| `r.read_with_limit(archive, index, max_size)` | Same, with an explicit per-read byte limit |
| `r.read_name(archive, name)` | Find `name` and extract its bytes |
| `r.read_name_with_limit(archive, name, max_size)` | Find `name` and extract with a per-read limit |

### Entry metadata (`Entry`)

| Method | Description |
|---|---|
| `e.name()` | Entry filename bytes (`view[]u8`) |
| `e.comment()` | Entry comment bytes (`view[]u8`) |
| `e.is_dir()` | True when filename ends with `'/'` |
| `e.is_utf8()` | True when general-purpose bit 11 (EFS) is set |
| `e.method()` | `Method.Stored` or `Method.Deflate` |
| `e.crc32()` | Declared IEEE CRC-32 (`u32`) |
| `e.compressed_size()`, `e.uncompressed_size()` | Declared sizes in bytes (`u32`) |
| `e.mod_time()`, `e.mod_date()` | Packed MS-DOS modification time and date (`u16`) |
| `e.external_attrs()`, `e.flags()`, `e.local_header_offset()` | Raw Central Directory metadata |

### Writing (`Writer`)

| Function / method | Purpose |
|---|---|
| `zip.Writer.new()` | New writer enforcing classic 32-bit ZIP limits |
| `zip.Writer.with_limits(limits)` | New writer enforcing custom `Limits` |
| `w.len()` | Number of entries added so far |
| `w.set_comment(comment)` | Set the EOCD archive comment |
| `w.add_stored(name, data)` | Add an uncompressed entry |
| `w.add_deflate(name, data)` | Add a DEFLATE-compressed entry |
| `w.add(name, data, method)` | Add an entry with explicit `Method` |
| `w.add_dir(name)` | Add a zero-byte stored directory entry (appending `'/'` if absent) |
| `w.add_with_options(name, data, opts, comment)` | Add an entry with `EntryOptions` and entry comment |
| `w.finish()` | Consumes `w`, writes Central Directory and EOCD, returns `Result[Vec[u8], Error]` |

### Helpers

- `zip.default_limits()`, `zip.Limits.default()`, `zip.Limits.classic()`
- `zip.EntryOptions.stored()`, `zip.EntryOptions.deflate()`
- `zip.Method.code()`, `zip.Method.from_code(code)`
- `zip.dos_date(year, month, day)` -> `Option[u16]` (1980..=2107)
- `zip.dos_time(hour, minute, second)` -> `Option[u16]` (2-second resolution)
