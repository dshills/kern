# Compression (`std/compress`)

`std/compress` implements raw DEFLATE (RFC 1951) and gzip (RFC 1952)
compression and decompression in pure Kern, with no `unsafe` blocks and no
hosted runtime entries. It reuses `std/checksum` for IEEE CRC-32 and runs
identically in the interpreter and native builds.

```kern
module demo
import "std/compress"
import "std/bytes"

func roundtrip(payload: view[]u8) -> Result[(), compress.Error] {
    raw := compress.deflate(payload)?
    restored := compress.inflate(raw.as_view(), 4096usize)?
    expect(bytes.compare(restored.as_view(), payload) == 0i32)

    gz := compress.gzip(payload)?
    unpacked := compress.gunzip(gz.as_view(), 4096usize)?
    expect(bytes.compare(unpacked.as_view(), payload) == 0i32)
    return Ok(())
}

func main() -> i32 {
    match roundtrip("hello, hello, hello, kern") {
        Ok(u) => { return 0i32 }
        Err(e) => { return 1i32 }
    }
}
```

## Public API

| declaration | description |
|---|---|
| `compress.deflate(data: view[]u8) -> Result[Vec[u8], Error]` | Compresses `data` into a raw DEFLATE stream (RFC 1951). |
| `compress.inflate(data: view[]u8, limit: usize) -> Result[Vec[u8], Error]` | Decompresses a complete raw DEFLATE stream into a `Vec[u8]`, failing with `Error.LimitExceeded` if output would exceed `limit` bytes or `Error.TrailingData` if bytes remain after the final block. |
| `compress.gzip(data: view[]u8) -> Result[Vec[u8], Error]` | Compresses `data` into a single RFC 1952 gzip member (minimal 10-byte header with `OS=255`, raw DEFLATE stream, CRC-32, and ISIZE). |
| `compress.gunzip(data: view[]u8, limit: usize) -> Result[Vec[u8], Error]` | Decompresses one or more concatenated RFC 1952 gzip members, enforcing `limit` across total decompressed bytes and validating header fields, CRC-32, and ISIZE per member. |

## Errors (`compress.Error`)

Malformed, truncated, or oversized inputs return an `Error` value instead of
trapping:

| variant | meaning |
|---|---|
| `Truncated` | Input ended before a header, block, Huffman code, stored payload, or trailer finished (including empty input to `inflate` or `gunzip`). |
| `Corrupt` | Malformed DEFLATE stream: reserved block type `3`, stored `LEN`/`NLEN` mismatch, invalid dynamic Huffman header or code lengths, incomplete/oversubscribed Huffman tree, missing end-of-block symbol, illegal symbol (`286`–`287` or distance `30`–`31`), or a back-reference past the start of the current member. |
| `LimitExceeded` | Decompressed output would exceed the caller-provided `limit` byte count. |
| `InvalidHeader` | Invalid gzip member header: wrong magic bytes (`0x1f 0x8b`), compression method other than `8`, or non-zero reserved flag bits. |
| `ChecksumMismatch` | Gzip header CRC-16 (`FHCRC`) or member trailer CRC-32 mismatch. |
| `SizeMismatch` | Gzip member trailer `ISIZE` (`uncompressed_len mod 2^32`) mismatch. |
| `TrailingData` | Unexpected bytes remaining after the final block of a raw DEFLATE stream in `inflate`. |

## Guarantees and behavior

- **Block types.** Compression emits 32 KiB LZ77 blocks and chooses the
  smallest encoding per block among stored (`BTYPE=00`), fixed Huffman
  (`BTYPE=01`), and dynamic Huffman (`BTYPE=10`, with RFC 1951 run-length
  coded code-length trees). Empty input encodes to the canonical 2-byte fixed
  block (`0x03 0x00`). Decompression decodes all three block types, including
  mixed multi-block streams.
- **Checked output limit.** Both `inflate` and `gunzip` enforce `limit`
  strictly before copying stored payloads, emitting literals, or expanding
  LZ77 matches, so high-expansion inputs (DEFLATE bombs) stop promptly with
  `Error.LimitExceeded`. Output buffers grow incrementally and never
  pre-allocate `limit` bytes. `limit = 0` succeeds for streams that decode to
  zero bytes.
- **Stream and member boundaries.**
  - `inflate` decodes a single raw DEFLATE stream and rejects any trailing
    bytes after the byte-aligned end of the final block (`Error.TrailingData`).
    Unused padding bits in the final byte are ignored per RFC 1951.
  - `gunzip` decodes one or more concatenated gzip members (RFC 1952 §2.2).
    Each member's LZ77 history resets at the member boundary so a later member
    cannot back-reference bytes from an earlier member. CRC-32 and `ISIZE` are
    verified per member, and `limit` applies to the combined output across all
    members.
- **Gzip header support.** `gunzip` accepts `FTEXT`, `FEXTRA`, `FNAME`,
  `FCOMMENT`, and `FHCRC` (validating the low 16 bits of the header CRC-32
  when `FHCRC` is set), and rejects reserved flag bits or trailing garbage
  after the last member.
- **Interoperability.** Raw DEFLATE output is directly usable in ZIP entries
  (method 8) and standard `flate`/`zlib` decoders; gzip output interoperates
  with standard `gzip`/`gunzip` tools and Go's `compress/gzip`.

## Limitations and scope

- **Whole-buffer API.** `deflate`, `inflate`, `gzip`, and `gunzip` operate on
  complete in-memory `view[]u8` inputs and return `Vec[u8]`. Incremental
  streaming readers/writers and tunable compression levels are not part of
  this module.
- **No zlib wrapper.** Only raw DEFLATE (RFC 1951) and gzip (RFC 1952) are
  provided here; RFC 1950 zlib framing is not included.
- **Gzip metadata.** `gzip` always writes a minimal deterministic header (no
  filename, comment, extra field, or timestamp, `OS=255`). `gunzip` validates
  and skips optional header fields without returning metadata structs.
