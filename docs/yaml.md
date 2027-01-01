# YAML configuration (`std/yaml`)

`std/yaml` reads and writes configuration files in a subset of
[YAML 1.2.2](https://yaml.org/spec/1.2.2/). It is pure Kern, with no
`unsafe` block and no hosted runtime entry. The subset covers the YAML
people write by hand. A document that uses anything else is refused with an
error that names the feature and its position.

```kern
module demo
import "std/str"
import "std/yaml"

func main() -> i32 {
    match yaml.parse("name: demo\nport: 0x1F90\ntags: [a, b]\n") {
        Ok(doc) => {
            match doc {
                Mapping(entries) => {
                    for e in entries.as_view() {
                        if e.key.equals("port") { expect(yaml.as_u64(e.value) == Some(8080u64)) }
                    }
                }
                _ => return 1i32
            }
            text := str.String.new()
            match yaml.write(doc, text) {
                Ok(u) => print_str(text.as_view())
                Err(e) => return 1i32
            }
            return 0i32
        }
        Err(e) => {
            line := str.String.new()
            yaml.describe(e, line) // line 3, column 5: duplicate mapping key
            print_str(line.as_view())
            return 1i32
        }
    }
}
```

It prints:

```yaml
name: demo
port: 0x1F90
tags:
  - a
  - b
```

[`yaml_config.kern`](../tests/run/yaml_config.kern) loads a file into a
struct with defaults, changes a setting and writes the document back.

## API

| declaration | description |
|---|---|
| `parse(text: view[]u8) -> Result[Value, Error]` | Reads the one document of `text`. An empty document is `Null`. |
| `write(v: view[Value], dst: edit[str.String]) -> Result[(), WriteError]` | Appends `v` as a document. On `Err`, `dst` is unchanged. |
| `describe(e: Error, dst: edit[str.String])` | Appends the error as one line of text. |
| `find(v: view[Value], key: view[]u8) -> Option[usize]` | The index of a mapping's entry. |
| `as_bool`, `as_u64`, `as_i64`, `as_f64` | The value as that type, or `None`. |
| `text`, `number_u64`, `number_i64`, `number_f64` | Build a value. |

`Value` is a union of `Null`, `Bool(b)`, `Number(text)`, `Text(s)`,
`Sequence(items: Vec[Value])` and `Mapping(entries: Vec[Entry])`. An `Entry`
has a `key` and a `value`. A mapping keeps the order of its entries. A
number keeps its text, so `1.50`, `0x1F` and integers of any size survive a
round trip. `as_u64` and `as_i64` take numbers written as integers only, and
`as_f64` is `None` for a finite number past the `f64` range.

## What it reads

- **Block mappings and sequences**, nested by any number of spaces. A
  sequence may be indented as little as the key it belongs to. Compact
  forms such as `- name: x` and `- - x` are included.
- **Flow collections** `[a, b]` and `{a: 1}`, on one line or several, with
  an optional trailing comma. JSON texts are read as they are, except for
  the limits below.
- **Plain scalars** on one line, typed by the core schema:

  | type | spellings |
  |---|---|
  | null | nothing, `~`, `null`, `Null`, `NULL` |
  | boolean | `true`, `True`, `TRUE`, `false`, `False`, `FALSE` |
  | number | `12`, `-1.5e3`, `.5`, `0x1F`, `0o17`, `.inf`, `-.inf`, `.nan` |
  | string | everything else, such as `yes`, `1:30`, `1_000` and `2026-12-31` |

  `010` is ten. YAML 1.1 readers take it for eight.
- **Quoted strings** on one line. Double quotes take every YAML escape,
  single quotes only `''`.
- **Block strings**, literal `|` and folded `>`, with `-`, `+` and an
  indentation digit. A last line with no line break at the end of the file
  adds none to the string. When the whole document is a block string, its
  text may begin in the first column, as in example 9.5 of the specification.
- **Comments**, `---` before the document, `...` after it, LF and CRLF line
  breaks, and a byte order mark at the start.

## What it refuses

`Error` has the `reason`, the byte offset `at`, and the `line` and `column`
(in characters) counted from 1. These reasons are features of YAML outside
the subset:

| reason | refused |
|---|---|
| `Anchor`, `Alias`, `Tag` | `&a`, `*a`, `!t` and `!!str`. Merge keys need an alias, so `<<: *a` is refused too. |
| `Directive` | `%YAML` and `%TAG` |
| `MultipleDocuments` | A second document. |
| `ComplexKey` | `? key`, a collection as a key, and a pair in a sequence, `[a: 1]`. |
| `NonStringKey` | An unquoted key that is null, a boolean or a number. Write `"80": http`. |
| `MultilineScalar` | A plain or quoted scalar continued on the next line. Use a block string. An extra-indented line after `key: value` gives this error as well. |

The others are mistakes in the text: `InvalidUtf8`, `InvalidCharacter`,
`Syntax`, `BadIndentation`, `TabIndentation`, `Unterminated`, `BadEscape`,
`DuplicateKey`, `KeyTooLong` and `TooDeep`. Keys are compared after their
quotes and escapes are resolved, so `a` and `"\x61"` are duplicates.

Some choices differ from other readers:

- A tab may separate tokens, and may indent the lines of a flow collection.
  Before anything else on a line it is `TabIndentation`.
- A flow collection's lines must be indented more than the collection around
  it, as YAML requires. Its closing bracket may line up with the parent key,
  which YAML does not allow but many files do.
- A CR without an LF is `InvalidCharacter`.
- `\u` escapes of UTF-16 surrogates are `BadEscape`, even in pairs. Write
  `\U0001F600`, or the character itself.

## Limits

Collections nest up to 128 deep (`max_depth`), in `parse` and in `write`. A
key of a block mapping has at most 1,024 characters as written, quotes
included (`max_key`, the limit YAML sets). Input size is limited only by
memory, and running out of memory traps. Duplicate keys are found through a
hash with no secret seed, so bound the size of files from untrusted sources.

## What it writes

The same value always gives the same bytes, and `parse` reads them back as
the same value.

- Entries stay in order, two spaces a level, one item a line. Empty
  collections are `[]` and `{}`. The text ends in a line break.
- A string is plain if it begins with a letter, `_`, `/` or a character past
  ASCII and no reader of YAML 1.1 or 1.2 would take it for another type.
  `no`, `12` and `1:30` are quoted.
- A string of several lines is a literal block, unless a line ends in white
  space, the first line is empty or indented, or a character needs an escape.
- Every other string is double-quoted.

`write` refuses a value that has no such text: `InvalidUtf8`,
`InvalidNumber` (a `Number` built by hand that is not one), `DuplicateKey`,
`KeyTooLong` and `TooDeep`. A key that `parse` read can be `KeyTooLong` only
if it is within a few characters of the limit and needs quotes or longer
escapes, or if it came from a flow mapping, where YAML sets no limit.

Comments, blank lines and the original style are not kept, so rewriting a
hand-edited file loses them.

## How it is tested

[`yaml_test.go`](../tests/yaml_test.go) compares both directions with
libyaml, through Ruby's Psych, on the documents listed there and 16,000
random ones from a fixed seed, most of them mutated. Everything `std/yaml` reads
must be the same tree to libyaml, apart from a few named forms that libyaml
refuses and YAML 1.2 allows. Everything it writes must be too, with no
string that YAML 1.1 would retype. The comparison needs Ruby with libyaml
0.2.5 or later and is skipped without it.
The listed documents and the round trips run either way.
