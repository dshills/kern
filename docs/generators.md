# Generating structured test inputs

Give a parameterless property one `prop.Gen` and pass it to functions that
build valid values for your domain. Kern infers the vector element type
from the function's return type.

Save this as `records_test.kern` and run `kern test --human records_test.kern`.

```kern
module records
import "std/prop"
import "std/str"

struct Record { id: u64; name: str.String }

func record(g: edit[prop.Gen]) -> Record {
    id := g.u64_range(1u64, 99u64)
    return Record { id: id, name: g.utf8(1usize, 4usize) }
}

//! prop: cases=30 seed=9
func test_name() {
    g := prop.Gen.new()
    items := g.vec(1usize, 4usize, record)
    expect(items.get(0usize).name.len() >= 1usize)
}
```

Change `>=` to `==` to try a deliberately wrong assertion. Kern shrinks
the failure to `0,0,1`. The first zero chooses one record, the next
chooses ID 1, and the final choice selects two Unicode scalar values.
The missing choices default to zero, so the name contains two NUL bytes.
Replay only that input with

```sh
kern test --human --replay=0,0,1 records_test.kern
```

For a real property, use `kern dev --capture` to
[keep failures across restarts](dev.md#keeping-a-regression). Keep the
order of draws stable when you want old tapes to generate the same data.
Creating a second `Gen.new()` restarts the tape.

## Seeded draws and replay

Use `prop.Gen.from_seed(seed)` for a deterministic stream outside the
test runner. For example, `g.i64_range(0i64, 1i64)` can return either
zero or one. Seeded signed draws across zero now reduce the raw word
over the full inclusive range, so values may differ from earlier versions.

Saved tapes still use the original signed mapping. Choices 0, 1, 2
decode to 0, 1, −1 when the range includes all three. An exhausted tape
keeps returning zero choices. The runner's seven fixed boundary patterns
apply to typed properties. For custom generators, test important upper
bounds explicitly.

For manual properties using `prop.Gen.new()`, the first five fresh tapes
contain zeros, ones, maximum words, then alternating zeros and maximum
words in both orders. Trial 9 and every 16th trial thereafter draw 240
full-width words. Other fresh tapes contain 128 choices. Guided mutations
can have different lengths. A generator that consumes more choices than
the tape contains still receives zeros.

The runner now mixes each trial index before drawing random choices for
manual and typed properties. The same seed can produce different cases
after an upgrade. Use the saved `--replay` tape to reproduce an old failure.

## Composing generators

| Expression | Result |
| --- | --- |
| `g.vec(lo, hi, record)` | A `Vec[Record]` with an inclusive length range. The callback can itself draw another vector. |
| `g.optional(record)` | An `Option[Record]`. Even choices yield `None`. Odd choices call `record` once. |
| `g.rune()` | A Unicode scalar value as `u32`. One choice spans U+0000 through U+10FFFF, skipping surrogates. |
| `g.utf8(lo, hi)` | A valid UTF-8 `str.String` containing an inclusive number of scalar values. Use `str.utf8_count` to count them. `String.len()` counts bytes. |
| `g.ascii(max_len)` | A string of zero to `max_len` printable ASCII bytes. |
| `g.bytes(max_len)` | A byte vector that can contain malformed text. |

The length bounds are `usize` values. For `vec` and `utf8`, equal bounds
fix the length without consuming a choice. Reversed bounds trap.
Shrinking a length choice to zero selects its lower bound. Set a positive
lower bound for code that reads the first element unconditionally.
