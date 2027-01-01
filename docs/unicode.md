# Unicode normalization and case folding (`std/unicode`)

`std/unicode` implements Unicode Normalization Forms (**NFC**, **NFD**,
**NFKC**, **NFKD** per UAX #15), canonical ordering, algorithmic Hangul
syllable composition/decomposition (Unicode Standard §3.12), and default
full case folding (`CaseFolding.txt` statuses `C` and `F`, Unicode
Standard §3.13) in pure Kern with zero `unsafe` blocks and zero C runtime
entries. It runs identically in the interpreter and native builds; the
allocation-free primitives (`combining_class`, `canonical_compose`,
`canonical_order`, `casefold_scalar`, and `equal_casefold`) also build
directly on freestanding and `wasm32` targets without a system allocator,
while functions returning or buffering into `str.String` / `Vec[u32]`
require heap allocation.

```kern
module demo

import "std/str"
import "std/unicode"

func main() -> i32 {
    match unicode.nfc("e\xcc\x81") {
        Ok(s) => expect(s.equals("\xc3\xa9"))
        Err(e) => return 1i32 // e.at is the first malformed UTF-8 byte offset
    }
    match unicode.equal_casefold("Stra\xc3\x9fe", "STRASSE") {
        Ok(eq) => expect(eq)
        Err(e) => return 1i32
    }
    return 0i32
}
```

## Pinned Unicode data and license

- **Unicode Standard version:** `17.0.0` (`unicode.unicode_version == "17.0.0"`)
- **License:** Unicode License V3 (`Unicode-3.0`); verbatim notice in
  [`extras/unicode/UNICODE-LICENSE.txt`](../extras/unicode/UNICODE-LICENSE.txt)
- **Provenance & checksums:** [`extras/unicode/ucd-manifest.json`](../extras/unicode/ucd-manifest.json)
- **Vendored source files:** `UnicodeData.txt`, `CompositionExclusions.txt`,
  and `CaseFolding.txt` under `extras/unicode/ucd/`
- **Deterministic generator:** `python3 extras/unicode/gen.py --check` verifies
  the embedded tables in `std/unicode.kern` offline against SHA-256-verified
  UCD inputs.

Tables are stored in `std/unicode.kern` as 8 compact fixed-width Base90
printable-ASCII string constants totaling **58,082 bytes (56.72 KiB)**
(zero escape sequences, zero runtime table unpacking, and O(log N) binary
search over run-compressed sorted tables).

## Invalid UTF-8 handling

- Every strict string function validates UTF-8 using the same rules as
  `std/utf8` and `std/str.utf8_decode` (Unicode Standard Table 3-7:
  rejects overlong forms, UTF-16 surrogates `U+D800..U+DFFF`, values above
  `U+10FFFF`, truncated sequences, and stray continuation bytes).
- Strict functions return `Err(utf8.Malformed { at })` naming the exact byte
  offset of the first malformed byte. Two-argument equality functions
  (`equal_normalized`, `equal_casefold`, `equal_canonical_casefold`) validate
  both inputs so invalid UTF-8 is never masked by an early mismatch.
- `normalize_into` and `casefold_into` validate the input before mutating
  `dst`, leaving `dst` untouched on `Err(utf8.Malformed)`.
- `try_*` counterparts return `Result[..., unicode.Error]` where
  `Error` distinguishes `Malformed(at: usize)` from `OutOfMemory`.
- `normalize_lossy` and `casefold_lossy` explicitly replace each maximal
  ill-formed UTF-8 subpart (Unicode Standard §3.9 Table 3-7) with `U+FFFD`
  before normalizing or folding.

## API summary

### Version constants and types

| Declaration | Description |
|---|---|
| `unicode_version`, `unicode_major`, `unicode_minor`, `unicode_update` | Pinned Unicode version (`"17.0.0"`, `17`, `0`, `0`) |
| `union Form { NFC; NFD; NFKC; NFKD }` | Unicode Normalization Form selector |
| `union Error { Malformed(at: usize); OutOfMemory }` | Error type for fallible `try_*` functions |
| `struct Folded { codes: [3]u32; len: u8 }` | 1-to-3 scalar result of `casefold_scalar` |

### Scalar-level primitives (allocation-free)

| Function | Description |
|---|---|
| `combining_class(cp: u32) -> u8` | Canonical Combining Class (0..=254; 0 for starters/unassigned) |
| `canonical_compose(a: u32, b: u32) -> Option[u32]` | Primary canonical composite (includes Hangul L+V and LV+T; honors `Full_Composition_Exclusion`) |
| `canonical_order(codes: edit[]u32)` | In-place stable canonical ordering by ascending CCC (insertion sort for runs <= 32, in-place rotation merge sort for longer runs) |
| `casefold_scalar(cp: u32) -> Folded` | Default full case folding (`C` + `F`) of one scalar value |

### Normalization

| Function | Description |
|---|---|
| `normalize(s, form)` / `nfc(s)` / `nfd(s)` / `nfkc(s)` / `nfkd(s)` | Returns `Result[str.String, utf8.Malformed]` |
| `normalize_into(s, form, dst)` | Appends normalized UTF-8 to `dst`; leaves `dst` unchanged on invalid UTF-8 |
| `try_normalize(s, form)` / `try_nfc` / `try_nfd` / `try_nfkc` / `try_nfkd` / `try_normalize_into` | Fallible allocation counterparts returning `Result[..., unicode.Error]` |
| `is_normalized(s, form)` / `is_nfc` / `is_nfd` / `is_nfkc` / `is_nfkd` | Exact normalization predicate returning `Result[bool, utf8.Malformed]` |
| `equal_normalized(a, b, form)` | Equality under `form` (`Result[bool, utf8.Malformed]`) |
| `normalize_lossy(s, form)` | Replaces maximal ill-formed UTF-8 subparts with `U+FFFD` then normalizes |

### Default full case folding

| Function | Description |
|---|---|
| `casefold(s)` / `casefold_into(s, dst)` | Default full case folding (`CaseFolding.txt` `C` + `F`) returning `Result[..., utf8.Malformed]` |
| `try_casefold(s)` / `try_casefold_into(s, dst)` | Fallible allocation counterparts returning `Result[..., unicode.Error]` |
| `equal_casefold(a, b)` | Allocation-free streaming caseless equality (`toCasefold(a) == toCasefold(b)`) |
| `equal_canonical_casefold(a, b)` | Unicode §3.13 canonical caseless equality (`NFD(toCasefold(NFD(a))) == NFD(toCasefold(NFD(b)))`) |
| `casefold_lossy(s)` | Replaces maximal ill-formed UTF-8 subparts with `U+FFFD` then folds |

## Performance characteristics and limitations

- **ASCII fast path:** Inputs are pre-scanned 8 bytes at a time via `load_le[u64]`.
  Pure ASCII strings bypass table lookups and `Vec[u32]` buffering completely
  for normalization and predicates, and fold directly in a byte loop for
  `casefold`.
- **Bounded working memory:** Non-ASCII normalization streams segment by
  segment, flushing at every safe starter boundary (a post-decomposition
  starter that cannot compose as a second character: non-Hangul V/T and not
  in the 33 non-Hangul `ccc == 0` second-starter set). Normal text uses only
  a few scalars of working storage regardless of input length.
- **Adversarial combining runs:** `canonical_order` switches from insertion
  sort to an allocation-free in-place stable merge sort for combining runs
  longer than 32 marks, preventing O(N²) blowup on hostile inputs.
- **Scope / non-goals:**
  - Default full case folding (`C` + `F`) only; locale-specific Turkic
    case folding (`T`), simple case folding (`S`), `toUpper`/`toLower`/
    `toTitle` casing, `NFKC_Casefold`, grapheme cluster segmentation (UAX #29),
    and collation (UCA) are out of scope.
  - Stream-Safe Text Format (UAX #15 §12, inserting `U+034F` CGJ after 30
    non-starters) is not applied automatically; standard UAX #15 normalization
    is performed on arbitrarily long combining runs.
  - All top-level declarations in `std/unicode.kern` are exported per Kern's
    module rules (`spec/types.md §1`), including internal table constants
    (`tbl_*`) and helper routines; treat only the documented API above as
    stable.
