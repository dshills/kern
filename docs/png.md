# PNG images (`std/png`)

`std/png` reads and writes 8-bit RGB and RGBA PNG images in memory. It is pure
Kern with no `unsafe` block, and needs nothing from the host but an allocator.
It uses `std/compress` for DEFLATE, `std/checksum` for CRC-32 and Adler-32, and
`std/color` for single pixels.

```kern
module demo
import "std/png"

func invert(file: view[]u8) -> Result[Vec[u8], png.Error] {
    limits := png.Limits { max_width: 4096u32, max_height: 4096u32, max_bytes: 67108864usize }
    image := png.decode(file, limits)?
    channels := image.format().channels()
    with pixels := image.pixels_edit() {
        for i in 0usize..len(pixels) {
            if i % channels != 3usize { pixels[i] = 255u8 - pixels[i] }
        }
    }
    return png.encode(image, 100000000usize)
}

func main() -> i32 {
    pixels := Vec[u8].new()
    pixels.extend("\xff\x00\x00\x00\xff\x00")  // a red pixel and a green one
    match png.Image.from_pixels(2u32, 1u32, png.Format.Rgb, pixels) {
        Ok(image) => match png.encode(image, 1000usize) {
            Ok(file) => match invert(file.as_view()) {
                Ok(inverted) => return 0i32
                Err(e) => return 1i32
            }
            Err(e) => return 1i32
        }
        Err(e) => return 1i32
    }
}
```

## Public API

| declaration | description |
|---|---|
| `png.decode(data: view[]u8, limits: Limits) -> Result[Image, Error]` | Reads one complete PNG file. |
| `png.encode(image: view[Image], limit: usize) -> Result[Vec[u8], Error]` | Writes a PNG file of at most `limit` bytes. |
| `png.Limits { max_width: u32, max_height: u32, max_bytes: usize }` | What `decode` accepts. `max_bytes` is of pixels: `width * height * channels`. |
| `png.Format` | `Rgb` (3 bytes a pixel) or `Rgba` (4). `channels()` gives the count. |
| `Image.from_pixels(width: u32, height: u32, format: Format, pixels: own Vec[u8]) -> Result[Image, Error]` | Makes an image that owns `pixels`, without copying them. |
| `image.width()`, `image.height()`, `image.format()` | The dimensions and the format. |
| `image.pixels()`, `image.pixels_edit()` | All the bytes, to read or to change in place. |
| `image.pixel(x: u32, y: u32) -> Option[color.Rgba8]` | One pixel, or `None` outside the image. An RGB pixel has alpha 255. |

Pixels are rows from the top and, in a row, pixels from the left, with no
padding. Alpha is straight, not premultiplied. The length always matches the
dimensions and format, because an image's fields are private to the module.

## Scope

`decode` reads color types 2 (RGB) and 6 (RGBA) at bit depth 8, not
interlaced, with any mix of the five filter types and any split into `IDAT`
chunks. Everything else that PNG defines is refused with an error that names
it. Nothing is converted.

- Grayscale, grayscale with alpha, and palette images: `UnsupportedColorType`.
- 16-bit samples: `UnsupportedBitDepth`.
- Adam7 interlacing: `UnsupportedInterlace`.
- An RGB image with a transparent color (`tRNS`): `UnsupportedTransparency`.
  Ignoring the chunk would silently make those pixels opaque.

Other ancillary chunks have their CRC checked and are then skipped. That
includes `gAMA`, `sRGB`, `iCCP`, text and time, so samples are returned as
stored, with no gamma or color profile applied. `decode` also skips a suggested
palette (`PLTE`) after checking its size and place, and the animation chunks of
an APNG, which gives its default image.

`encode` writes `IHDR`, `IDAT` chunks of at most 256 KiB, and `IEND`, and no
metadata. Each row gets the filter whose output has the least sum of absolute
values, as the PNG specification suggests. The same image always gives the same
bytes in one version of Kern. There is no compression level to choose.

Both functions work on whole files in memory. There is no reading or writing by
row.

## Limits and memory

`decode` checks `limits` as soon as it has read the header, before it looks at
later chunks. Decompression stops at the size the header calls for, so a small
file that expands without end is a `SizeMismatch`. Memory is allocated as data
is decompressed, not from the size the header claims.

At most, `decode` holds a copy of the compressed data and the decompressed
rows, which are one byte per row more than the pixels. Growing a `Vec` can
double that for a moment. `encode` holds the filtered rows, the compressed
stream and the file, and compares the file's size with `limit` after
compressing, so `limit` bounds the result but not the memory used on the way.

Running out of memory traps `oom`, as elsewhere in the library. No other input
traps.

## Errors (`png.Error`)

`decode` is strict. Every chunk's CRC-32 and the Adler-32 of the image data
have to match, and the file has to end where `IEND` does.

| variant | meaning |
|---|---|
| `NotPng` | The data does not start with the PNG signature. |
| `Truncated` | The data ends before the `IEND` chunk does. |
| `TrailingData` | There are bytes after the `IEND` chunk. |
| `InvalidChunk` | A chunk has an impossible length or name, or is missing, repeated or out of order. `IDAT` chunks have to be consecutive. |
| `ChecksumMismatch` | The CRC-32 of a chunk does not match. |
| `InvalidDimensions` | A width or height is zero or above 2147483647. `from_pixels` returns it too. |
| `InvalidHeader` | The header has a color type, bit depth or method that PNG does not define. |
| `UnsupportedColorType(u8)` | Color type 0, 3 or 4. |
| `UnsupportedBitDepth(u8)` | 16-bit RGB or RGBA. |
| `UnsupportedInterlace` | Adam7. |
| `UnsupportedTransparency` | `tRNS` in an RGB image. |
| `UnsupportedChunk([4]u8)` | An unknown chunk that is marked as critical. The payload is its name. |
| `LimitExceeded` | The image is larger than `limits`, or the encoded file larger than `limit`. |
| `CorruptData` | The image data is not exactly one complete zlib stream. |
| `AdlerMismatch` | The Adler-32 of the decompressed data does not match. |
| `SizeMismatch` | The decompressed data is shorter or longer than the image. |
| `InvalidFilter(u8)` | A row has a filter type above 4. |
| `InvalidPixels` | `from_pixels` was not given `width * height * channels` bytes. |
