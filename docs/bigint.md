# Arbitrary-precision integers (`std/bigint`)

`bigint.BigInt` is a signed integer limited only by memory. The module is
Kern code with no `unsafe` block. Operations borrow their operands and
return new values.

```kern
module demo
import "std/bigint"

func main() -> i32 {
    match bigint.parse("-170141183460469231731687303715884105728") {
        Ok(a) => {
            b := bigint.BigInt.from_i64(1000i64)
            product := a.mul(b)
            text := bigint.format(product)
            print_str(text.as_view())
            println()
        }
        Err(e) => match e {
            NoDigits => return 1i32
            InvalidByte(at) => return 2i32
        }
    }
    return 0i32
}
```

## Interface

| Call | Result |
| --- | --- |
| `bigint.parse(text: view[]u8)` | `Result[BigInt, ParseError]` |
| `bigint.format(value: view[BigInt])` | `str.String` |
| `BigInt.new()` | zero |
| `BigInt.from_i64(v)`, `BigInt.from_u64(v)` | `BigInt`, for every `v` |
| `a.to_i64()`, `a.to_u64()` | `Option`, `None` when the value does not fit |
| `a.compare(b)` | `-1i32`, `0i32` or `1i32` |
| `a.equals(b)`, `a.is_zero()`, `a.is_negative()` | `bool` |
| `a.add(b)`, `a.sub(b)`, `a.mul(b)`, `a.neg()`, `a.abs()`, `a.clone()` | `BigInt` |
| `a.div_rem(b)` | `Division`: `Parts(quotient, remainder)` or `DivideByZero` |
| `a.div(b)`, `a.rem(b)` | `Result[BigInt, DivError]`, for use with `?` |

The module also contains functions whose names begin with `mag_`, along
with `from_mag` and `add_signed`. They are internal and can change.

## Decimal text

`parse` reads an optional `+` or `-` followed by one or more ASCII digits.
This is the grammar of `str.parse_i64` without its size limit. Leading
zeros are allowed. Spaces, separators, a decimal point, an exponent and a
base prefix are refused. `NoDigits` means that the text was empty or only
a sign. `InvalidByte(at)` gives the offset of the first byte that is not a
digit.

`format` writes one canonical text for each number: a `-` if it is
negative, then the digits with no leading zeros. It never writes a `+`.
`parse` reads its output back as the same number. Modules can exchange
integers of any size in this form.

There is no negative zero. `-0` parses as zero, and no operation returns a
zero for which `is_negative()` is true.

## Division

Quotients round toward zero, as `/` does on an `i64`. The remainder is zero
or has the sign of the dividend, and `a = q * b + r` always holds.

| `a` | `b` | quotient | remainder |
| ---: | ---: | ---: | ---: |
| 7 | 2 | 3 | 1 |
| -7 | 2 | -3 | -1 |
| 7 | -2 | -3 | 1 |
| -7 | -2 | 3 | -1 |

Division by zero does not trap. `div_rem` returns `DivideByZero`, and a
`match` on it has to say what happens then.

```kern
module share
import "std/bigint"

// The whole units each of n people gets, and what is left over.
func split(total: view[bigint.BigInt], n: view[bigint.BigInt]) -> bool {
    match total.div_rem(n) {
        Parts(each, left) => {
            a := bigint.format(each)
            b := bigint.format(left)
            print_str(a.as_view())
            print_str(" each, ")
            print_str(b.as_view())
            print_str(" left\n")
            return true
        }
        DivideByZero => return false
    }
}

// Both calls can refuse, so ? passes the error on.
func scale(a: view[bigint.BigInt], b: view[bigint.BigInt], m: view[bigint.BigInt]) -> Result[bigint.BigInt, bigint.DivError] {
    q := a.div(b)?
    return q.rem(m)
}
```

`div` and `rem` each do all the work of `div_rem`. Call `div_rem` when you
need both parts.

## Limits

- **Arguments need names.** Kern passes a `view` of a place, so write
  `k := a.add(b)` and then `c.mul(k)`. `c.mul(a.add(b))` is
  `PLACE_REQUIRED`. Chaining on the receiver, as in `a.add(b).mul(c)`, is
  accepted.
- **Time.** Addition, subtraction and comparison are linear. Multiplication
  and long division are the schoolbook methods, quadratic when both numbers
  grow. `parse` and `format` are quadratic in the number of digits. Limit
  the length of untrusted text before parsing it.
- **Timing depends on the values.** Do not use this module for cryptography.
- **Memory.** Each operation allocates its result. Running out of memory
  traps, as it does for `Vec`. There are no `try_` forms. Zero holds no
  heap memory.
- **Targets.** The module needs the system allocator, so a Wasm build that
  reaches it is refused with `WASM_UNAVAILABLE`.
- There are no bitwise operations, shifts, powers, roots, other bases,
  floating-point conversions or in-place updates.

## Representation

A value is a sign and a vector of 32-bit limbs, least significant first,
with no zero limb at the high end. The fields are private to the module.
With 32-bit limbs every intermediate result fits in a `u64`, so the
arithmetic uses ordinary checked operators. Long division is Knuth's
Algorithm D.

## Tests

[`bigint_basics`](../tests/run/bigint_basics.kern) covers the documented
edge cases. [`TestBigIntDifferential`](../tests/bigint_test.go) compares
every operation with Go's `math/big` over a fixed set of operand pairs in
the interpreter and in debug and release native builds.

```sh
go test ./tests -run 'TestBigIntDifferential|TestFixtures/run/bigint'
```
