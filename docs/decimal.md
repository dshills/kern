# Fixed-point decimals (`std/decimal`)

`std/decimal` provides exact base-10 fixed-point arithmetic with explicit
scale, checked operations, exact text parsing, canonical formatting, and
configurable rounding. It is pure Kern with no `unsafe` blocks, no binary
floating-point conversions, and no runtime entries.

```kern
module ledger
import "std/decimal"

func main() -> i32 {
    match decimal.parse("12.34") {
        Ok(price) => {
            match decimal.from_i64_scaled(50i64, 2u32) {
                Ok(fee) => {
                    match price.add(fee) {
                        Ok(total) => {
                            match total.div(decimal.from_i64(3i64), 4u32, decimal.Rounding.HalfEven) {
                                Ok(share) => {
                                    s := decimal.format(share)   // "4.2800"
                                    print_str(s.as_view())
                                    println()
                                }
                                Err(e) => return 1i32
                            }
                        }
                        Err(e) => return 1i32
                    }
                }
                Err(e) => return 1i32
            }
        }
        Err(e) => return 1i32
    }
    return 0i32
}
```

## Representation and bounds

`decimal.Decimal` is a `Copy` value type storing a 128-bit unsigned magnitude
(`hi: u64`, `lo: u64`), a base-10 fractional `scale: u32`, and a sign bit
`neg: bool`. Its exact mathematical value is:

```
(-1)^neg * (hi * 2^64 + lo) * 10^(-scale)
```

| Limit | Value |
| --- | --- |
| Coefficient magnitude | `0` to `2^128 - 1` (`340282366920938463463374607431768211455`, 38 full decimal digits, up to 39 digits) |
| Signed range at scale 0 | `-340282366920938463463374607431768211455` to `+340282366920938463463374607431768211455` |
| Scale (`max_scale`) | `0` to `38` (`10^0` through `10^38` fit in 128 bits) |
| Smallest positive step | `10^-38` (`0.00000000000000000000000000000000000001`) |
| Max formatted length (`max_text`) | `41` bytes (for any valid `scale <= 38`) |

Key invariants and guarantees:

- **Canonical unsigned zero with explicit scale.** Zero is always stored with
  `neg == false` by all constructors and operations. Scale is preserved: `0`
  (scale `0`) and `0.00` (scale `2`) compare numerically equal via `compare`
  and `equal`, while keeping distinct scales (`d.scale`).
- **Structural `==` vs numerical equality.** Because `Decimal` is a `Copy`
  struct, Kern's `==` compares fields including `scale` (`1.2 == 1.20` is
  `false`). Use `decimal.compare(a, b) == 0i32`, `decimal.equal(a, b)`, or
  `a.eq(b)` for numerical equality.
- **No binary floats.** Parsing, formatting, comparison, arithmetic, and
  rounding use exact integer arithmetic only (`u64`, internal 128/192/256-bit
  unsigned helpers).
- **Freestanding and Wasm friendly.** Parsing, comparison, arithmetic,
  rescaling, and `decimal.write` allocate nothing and require no hosted
  runtime. `decimal.format` and `decimal.try_format` return `str.String`
  (inline up to 23 bytes; heap-allocated for 24–41 bytes).

## Text syntax and `bigint` interoperability

`decimal.parse(s)` accepts exact fixed-point base-10 text matching:

```
[+-]?[0-9]+(\.[0-9]+)?
```

- Signed base-10 integer text without separators (`"0"`, `"-0"`, `"+0"`,
  `"42"`, `"-42"`, `"+42"`) parses at scale `0`.
- Leading zeros in the integer part are accepted and do not cause overflow.
- Trailing zeros in the fractional part are preserved as the explicit `scale`.
- Whitespace, underscores, commas, bare leading or trailing decimal points
  (`".5"`, `"5."`), scientific exponents (`"1e2"`), and `"NaN"`/`"Inf"` are
  rejected with `Error.Syntax`.
- Syntax is validated across the entire slice before checking scale or
  coefficient bounds, so malformed input always yields `Error.Syntax`.

`decimal.format(d)` produces canonical base-10 text:

- At `scale == 0`, it emits canonical signed base-10 integer text without
  separators or a decimal point (`"0"`, `"42"`, `"-42"`), never `"-0"` or
  `"+42"`. This matches the canonical integer text contract for interoperating
  with arbitrary-precision integer modules without coupling the two modules.
- At `scale > 0`, it emits exact fixed-point text with `d.scale` fractional
  digits (`"0.00"`, `"12.340"`, `"-0.005"`).
- Every valid `Decimal` round-trips identically (sign, coefficient, and scale)
  through `decimal.format` and `decimal.parse`.

## Arithmetic and rounding semantics

- **Comparison (`compare`, `equal`, `less`, `min`, `max`):** Exact across
  mixed scales (`0..=38`) and never overflows. `decimal.less` can be passed
  directly to `std/sort.by` and `std/search`.
- **`add` / `sub`:** Exact at scale `max(a.scale, b.scale)`. Alignment uses a
  256-bit intermediate so opposite-sign cancellation near `2^128` never
  triggers false overflow when the exact final sum fits in `Decimal`.
- **`mul`:** Exact at scale `a.scale + b.scale`. Returns `Error.Overflow` if
  `a.scale + b.scale > 38` or the product coefficient exceeds `2^128 - 1`.
- **`mul_rescaled(a, b, scale, mode)`:** Computes the exact 256-bit product
  `a * b` and rescales it to `scale` using `mode`, succeeding even when
  `a.scale + b.scale > 38` or the intermediate product exceeds `2^128 - 1`,
  provided the rounded result fits.
- **`div(a, b, scale, mode)`:** Computes `a / b` rounded to explicit target
  `scale` using `mode`. Returns `Error.DivideByZero` when `b` is zero,
  `Error.InvalidScale` if any scale exceeds `38`, and `Error.Overflow` if the
  rounded quotient exceeds `2^128 - 1`. Handles all scale shifts
  (`scale + b.scale - a.scale` in `-38..=76`) without intermediate overflow.
- **`rescale(d, scale, mode)`:** Increases scale by multiplying by `10^diff`
  (checked for overflow), or decreases scale by dividing by `10^diff` and
  rounding with `mode`.
- **`normalize(d)`:** Strips trailing fractional zeros down to scale `0`
  without changing numerical value (`12.3400` → `12.34`, `0.00` → `0`).

### Rounding modes (`decimal.Rounding`)

| Variant | Behavior |
| --- | --- |
| `HalfEven` | Round to nearest; ties to even last digit (banker's rounding) |
| `HalfAwayFromZero` | Round to nearest; ties away from zero |
| `HalfTowardZero` | Round to nearest; ties toward zero |
| `TowardZero` | Truncate toward zero (drop discarded digits) |
| `AwayFromZero` | Round away from zero whenever any discarded digit is nonzero |
| `Floor` | Round toward negative infinity |
| `Ceiling` | Round toward positive infinity |

### Errors (`decimal.Error`)

| Variant | Cause |
| --- | --- |
| `Syntax` | Input to `parse` does not match `[+-]?[0-9]+(\.[0-9]+)?` |
| `Overflow` | Coefficient exceeds `2^128 - 1`, parsed fractional digits exceed `38`, `mul` scale sum exceeds `38`, or integer conversion exceeds `i64`/`u64` |
| `InvalidScale` | Explicit scale parameter (or manually mutated `Decimal.scale`) exceeds `38` |
| `DivideByZero` | Divisor is zero in `div` |

## API summary

| Category | Declarations |
| --- | --- |
| Constants | `max_scale` (`38u32`), `max_digits` (`39usize`), `max_text` (`41usize`) |
| Types | `Decimal`, `Rounding`, `Error` |
| Constructors | `Decimal.zero()`, `Decimal.one()`, `from_i64`, `from_u64`, `from_i64_scaled`, `from_u64_scaled`, `from_parts`, `max_value`, `min_value` |
| Parsing & formatting | `parse`, `format`, `try_format`, `write` |
| Comparison | `compare`, `equal`, `less`, `min`, `max`, plus `Decimal` methods `compare`, `eq`, `lt`, `le`, `gt`, `ge` |
| Signs & inspection | `negate`, `abs`, plus `Decimal` methods `is_zero`, `is_negative`, `is_positive`, `signum`, `negate`, `abs` |
| Arithmetic | `add`, `sub`, `mul`, `mul_rescaled`, `div`, `rescale`, `normalize`, plus matching `Decimal` methods |
| Integer conversions | `Decimal.to_i64(mode)`, `Decimal.to_u64(mode)` |

## Limitations

- Bounded 128-bit coefficient (`<= 2^128 - 1`) and scale (`0..=38`); use an
  arbitrary-precision type when unbounded magnitude or scale is needed.
- Scientific notation (`1e-6`), group separators (`1_000`), and non-finite
  sentinels (`NaN`, `Inf`) are intentionally not supported.
- Because `Decimal` is a `Copy` struct, its fields are accessible directly;
  constructing a `Decimal` with `scale > 38` bypassing constructors is caught
  with `Error.InvalidScale` by all checked operations, while `format` and
  `write` fall back defensively without trapping.
