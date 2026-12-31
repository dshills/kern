# Coding with AI in Kern

[Quick start](../README.md#try-kern) · [Edit loop](dev.md) · [JSON contract](../tools/agent-api/schema.md) · [Examples](../examples/README.md)

Kern's [design premise](../specs/initial/AI_Native_Systems_Language_SPEC.md#1-vision)
is that people should be able to read the program and agents should be able
to ask the compiler precise questions about it. Both work on the same
`.kern` files. There is no model in the compiler.

Start by recording `kern --version`. Keep the same compiler for the
baseline and the patch. A different optimizer can change a bounds proof
even when the code is identical. For repeated edits, keep `kern dev --stdio`
open. In a [self-hosted compiler experiment](reports/selfhost-benchmarks.md),
the session reused 246 syntax trees after a one-line change.

For a good first task, give your agent a behavior to preserve and a cost
to check. Here's a review request you can try on this repository.

> Review `examples/gate`. Find the allocation site reachable from
> `gate.checksum` and explain why one index still needs a runtime check.
> Show the source expressions and the compiler's evidence. Would
> reserving eight slots before the push pass the existing gate? Try it
> in a temporary copy. Leave the baseline unchanged.

[Compare the result](../examples/gate/README.md). A useful answer names
the callee, distinguishes a possible allocation from an observed one,
and tells you which question still needs a benchmark.

## Run an edit, a failure and a repair

Put `kern` from the [native kit](../selfhost/PACKAGE.md) or the
[Go reference CLI](getting-started.md) on `PATH`. Run from the
repository root. This Python 3 client uses only the
standard library. It copies the [stack project](../examples/testing/)
to a temporary directory, changes `Stack.Len` to always return zero, then
restores the implementation. The tests stay the same throughout.

```sh
python3 - <<'PY'
import json
import shutil
import subprocess
import tempfile
from pathlib import Path

with tempfile.TemporaryDirectory() as tmp:
    project = shutil.copytree("examples/testing", Path(tmp) / "demo")
    stack = project / "stack" / "stack.kern"
    source = stack.read_text()
    with subprocess.Popen(
        ["kern", "dev", "--stdio", "--affected", "--explain"],
        cwd=project, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True
    ) as kern:
        def test():
            print("test", file=kern.stdin, flush=True)
            reply = json.loads(kern.stdout.readline())
            result = reply.get("result", {})
            if "tests" not in result:
                raise RuntimeError(reply)
            counts = result["tests"]
            print(result["sequence"], result["selection"]["mode"],
                  counts["pass"], "passed,", counts["fail"], "failed")
            for failure in result.get("failures", []):
                print(result["selection"]["reasons"][failure["name"]]["path"])
            return reply["ok"]

        before = test()
        stack.write_text(source.replace("return self.n", "return 0usize"))
        broken = test()
        stack.write_text(source)
        repaired = test()
        assert (before, broken, repaired) == (True, False, True)
PY
```

```text
1 full_compile 4 passed, 0 failed
2 affected 0 passed, 1 failed
['stack.test_push_pop', 'stack.Stack.Len']
3 affected 1 passed, 0 failed
```

Why did three tests disappear? Only [one test](../examples/testing/stack/stack_test.kern)
calls `Len`. It expects two after two pushes. The product test uses the same
stack but calls only `Push` and `Pop` after construction. Kern follows those
dependencies and reports the path in `selection.reasons`. The repair took
one more request in the same process.

For a real client, keep one process per project. Save a complete edit, send
a command and a newline, flush, then read one JSON line. Check `ok`,
`diagnostics` and the executed test counts on **each reply**. The process
can exit normally after a failed request. A rejected command can have no
cycle result. See the [reply fields](dev.md#reading-replies).

Use selection for isolated tests. An external file, service or clock can
change without a source edit. Before handoff, run the full suite without
selection. With Clang installed, both drivers compare interpreter and
native runs in debug and release. Check `result.skipped` before assuming
both engines ran.

```sh
(cd examples/testing && kern test --human)
```

## Preview a fix in memory

The [typo fixture](../tests/negative/fix_method_typo.kern) calls
`v.lenn()`. Run these separately. Both intentionally exit 2.

```sh
kern check --human tests/negative/fix_method_typo.kern
kern check tests/negative/fix_method_typo.kern
```

The human diagnostic says `Vec has no method lenn`. The JSON version
identifies rule `T.1` and code `NAME_UNRESOLVED`. The diagnostic covers
`v.lenn` at bytes `[145,151)`. Its suggested fix replaces just `lenn`
at `[147,151)` with `len`. Offsets count UTF-8 bytes, starting at zero.

Here is the whole round trip with `jq`. The first command handles the
expected rejection explicitly so the pipeline also works with `pipefail`.

```sh
(kern check tests/negative/fix_method_typo.kern || test "$?" -eq 2) |
  jq -e 'select(.diagnostics[0].fix != null) |
    {schema_version, command:"apply-structured-edit",
     files:.result.files, edit:.diagnostics[0].fix}' |
  kern apply-structured-edit
```

Look for `applied: 1`, `return v.len()` in the returned source and an empty
`diagnostics` array. The original file still contains the typo.

**A successful edit can still fail type checking.** For this command,
`ok` indicates whether the operations applied. Read the new diagnostics,
review the source diff and check that the input files are unchanged before
writing. If they changed, request fresh spans. A diagnostic may have no fix.
[Structured edits](../tools/agent-api/schema.md#structured-edit) also support
insertion, deletion and renaming a resolved symbol across files.

## Choose the question that matters

These are separate CLI queries. Pass a source file or use a project's
`kern.mod` entry. Use the same optimization level and target as the
build you care about. A release inliner can expose new bounds proofs.

| Review question | Query | Read first |
| --- | --- | --- |
| Who owns this value here? | `explain-ownership --line=N` | Owner, active accesses, state and drop location |
| Did a field move or the record grow? | `show-layout` | Target, offsets, size and alignment |
| Where is a value copied or storage allocated? | `show-copies`, `show-allocations` | Source spans and known sizes |
| Why did this index survive optimization? | `show-bounds-checks` | `label`, `proven_by`, `reason` and `hint` |
| Can this call trap or start a thread? | `show-effects` | Effects, trap kinds and confidence |
| Did a helper add work to my hot path? | `show-reach --root=module.function` | Reachable functions, counts and entries |

For the checksum task, filter the report to the remaining bounds checks.
This leaves overflow checks out of the answer.

```sh
kern show-bounds-checks --opt=release examples/gate/gate.kern |
  jq '.result.checks[] | select(.kind == "bounds" and .label == "runtime-checked")'
```

The reason is `computed_index`. Bind `j := idx[i]` and guard `j < len(xs)`
before indexing. The [proof rules](bounds-checks.md) explain why that
works. **Decide what a bad index means first.** Skipping the sample changes
the checksum's behavior. Even an explicit trap moves the reported failure
location. A lower check count alone cannot justify either change.

## Connect an editor or agent

| Interface | Send | Receive |
| --- | --- | --- |
| [Persistent development session](dev.md#editor-and-agent-requests) | A line such as `check`, `test`, `run` or `build` to `kern dev --stdio` | One JSON line per request. Start with `-o PATH` to enable builds. |
| [Machine API](../tools/agent-api/schema.md) | One JSON request on stdin to the matching CLI command | One response with the requested schema version |
| [Language server](editors.md) | LSP messages to `kern lsp` | Diagnostics, hover, navigation and refactoring |

Discover `result.schema_versions` with `kern version`. The reference CLI
supports 0.2 through 0.6. Use 0.6 for `show-reach`. For example, send a
one-shot request from the repository root.

```sh
printf '%s\n' '{"schema_version":"0.6","command":"check","files":["examples/testing/app.kern"]}' |
  kern check
```

For automated review, report the changed behavior, tests actually run,
remaining checks and any new `unsafe` or foreign calls. Keep
[budget changes](cost-gate.md) visible in the diff. For a generated failure,
[save the reduced input](dev.md#keeping-a-regression) with the fix.

## What the experiments tell us

The [multi-model study](reports/agent-four-arms.md) separated access to
compiler facts from the format used to deliver them. In the bounds-check
suite each model had 50 trials per configuration.

| Model | Text alone | Text + queries | JSON + queries | Text + tailored guide |
| --- | ---: | ---: | ---: | ---: |
| DeepSeek-V4.1-Flash | 2 | 41 | 44 | 44 |
| Kimi-K3 | 8 | 43 | 43 | 45 |
| GLM-5.3 | 6 | 28 | 33 | — |

The guide was written with knowledge of the tasks. Text alone gave agents
little visibility into which checks remained. In the broader
[earlier suite](../bench/agent/REPORT.md), agents passed 100/100 trials with
structured tools and 90/100 with text alone. Only one task met the
[per-model win rule](reports/agent-metric-revision.md), below the target of
eight. These trials measure task completion and iterations. For compiler
latency, see the separate [edit benchmarks](reports/dev.md).
