# The cost gate (`kern gate`, `show-reach`)

A project names the functions whose cost it cares about. `kern gate`
records, for each, what the code it can reach costs, in a file committed
with the source, and fails when a cost grows. The contract is
`specs/cost-gate/SPEC.md` and rule 7.7 of the language specification;
this page is the short form. `examples/gate` is a program that uses it.

```bash
kern gate --update --opt=release --root=gate.checksum --root=gate.stamp
```

writes `kern.gate.json` beside `kern.mod`. From then on

```bash
kern gate
```

exits 0 when no count of any root is above the file's, and otherwise
exits 2 naming each new place:

```
gate.kern:1484-1498: error [GATE_REGRESSION rule 7.7]: root `gate.checksum` has 1 foreign call, baseline 0: gate.checksum 39:35 `malloc(8usize)`; its counts were proven and are now assumed-unsafe
```

(`--human`; without it the answer is the machine API's JSON.)

## Comparing compilers

Record `kern --version` with benchmark results. The self-hosted and Go
reference compilers can [prove different bounds checks](reports/selfhost-correctness.md#capability-callbacks-and-diagnostic-replay).
When evaluating a second compiler, record a separate baseline on the
unchanged source. Then use that same driver and file to check the patch.

```sh
(cd examples/gate && kern gate --baseline=self.gate.json --update --opt=release --root=gate.checksum --root=gate.stamp)
(cd examples/gate && kern gate --baseline=self.gate.json --human)
```

This leaves the project's `kern.gate.json` intact. Review any difference
in the reported sites before adopting a new baseline.

## What is counted

A **root** is named as `show-effects` names a function at `--opt=debug`,
without a specialization suffix: `p.hot`, `Acc.add` for a method, `p.pick`
for every instantiation of a generic. It must be a function of the
program's own with a body, outside the test files, that the program can
reach from `main` or an exported `extern "C"` function.

The root's **reach** is everything it can get to: the functions it calls
and they call; the destructors of what any of them drops; the closures
and functions whose value any of them creates; and, for a call through a
function value, every function the program creates a value of with that
signature, wherever it creates it. It is computed on the program as
built at `debug`, where nothing is inlined, so it is the same whatever
level the counts are taken at.

In that code, six classes of place are counted:

| class | a place is | label |
|---|---|---|
| `allocations` | an entry of `show-allocations` | the query's |
| `bounds_checks` | a runtime-checked bounds entry of `show-bounds-checks` | `runtime-checked` |
| `copies` | an entry of `show-copies` | `proven` |
| `unsafe_ops` | an unsafe operation of Rule 6.4 other than a foreign call: a raw-pointer operation, a field of a packed struct, a foreign function taken as a value | `assumed-unsafe` |
| `foreign_calls` | a call of an imported `extern "C"` function | `assumed-unsafe` |
| `indirect_calls` | a call through a function value, or a call of a library function that makes one | `unknown` |

The first three are taken at the level the baseline names. The last three
are where the compiler stops seeing, and they are what makes the gate
hard to get around: rewriting an indexed read with `ptr_load` takes a
bounds check away and adds two unsafe operations; replacing a `Vec` with
memory from `malloc` takes an allocation site away and adds a foreign
call. A count fell, another rose, and the gate fails.

A root's **label** says how far its counts go. `proven`: no member of its
reach calls through a function value or into foreign code, and none of
its own uses an unsafe operation, so the counts are every such place it
can reach. `assumed-unsafe`: it has an unsafe operation or a foreign
call, and the counts are what the compiler sees. `unknown`: it has a call
through a function value.

`kern show-reach --root=NAME... [--opt=LEVEL] files` answers the same
facts as a query, with each entry's location: the declarations in the
reach (`functions`), the counts, and the entries.

## The baseline

`kern.gate.json` holds the level, and for each root its label, its counts
and its entries, each as a class, the function it is in and its source
text. An entry has no offset: editing elsewhere in a file does not
change the baseline. `counts` and `label` follow from `entries` and are
there for the reader; a file in which they disagree is refused.

`kern gate --update` rewrites it for the program as it is, keeping the
file's roots and level unless `--root` or `--opt` say otherwise; an
update that changes nothing writes the same bytes. The intent is that a
cost that is meant to change changes the file in the same commit, where a
reviewer reads it.

| situation | what happens |
|---|---|
| a count is above the baseline's | `GATE_REGRESSION`, one a root and class |
| a count is below it | passes; `--update` records the lower count |
| the program has an error | its diagnostics, and nothing else |
| the baseline is missing, or not one | `API_FILE_NOT_FOUND`, `GATE_BASELINE_INVALID` |
| a root was renamed, removed, or is no longer reached | `GATE_ROOT_INVALID`: a root never passes by ceasing to exist |
| the baseline cannot be written | `GATE_BASELINE_UNWRITABLE`; the existing file keeps its bytes |

`--baseline=PATH` names another file, relative to the working directory.

## How it differs from a budget

A `budget` block (Rule 7.6) is written in the source, states an absolute
bound, and counts one declaration: a function passes
`budget { bounds_checks 0; allocations 0 }` while the functions it calls
hold a check and an allocation. The gate is kept beside the source,
compares with what was recorded, and counts everything a root can reach.
The two answer different questions and work together: a budget says "this
loop has none", the gate says "this path has no more than it had".

## What it does not see

- The body of a foreign function. The call is counted; what C does is not.
- What an unsafe operation it has counted goes on to do.
- A function value the program did not create (one an unsafe operation
  made from memory the program did not write).
- How often a place runs. A place counts once wherever it stands, in a
  loop or not, and two places merged into one helper are one place.

Counts are places in the source, not time. A check shared with a caller
outside the reach counts for the root when that caller leaves it
unproven, as it does in `show-bounds-checks` and for a budget.
