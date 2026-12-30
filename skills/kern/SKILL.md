---
name: kern
description: Write, test and review Kern programs, kern.mod projects and compiler cost baselines. Use when editing .kern files or interpreting Kern diagnostics.
---

# Working in Kern

Use the project's compiler. Check `kern version` and `kern help` before
assuming a command is available. These instructions target the Go reference
driver. From a Kern source checkout, build with Go 1.25 or later.

```sh
go build -o ./kern ./cmd/kern
export PATH="$PWD:$PATH"
kern doctor
kern guide start
```

## First exercise

Run these commands from a parent directory where hello does not exist.

```sh
kern new hello
cd hello
kern check
kern dev --once
kern run
kern show-reach --opt=release --root=samples.total app.kern
```

Expect one passing test, 42 on stdout and zero allocation sites for total.
Change the test input and expected result together to cover a second case.
Keep the original case. Use `kern guide --search ownership` for local help.

## Editing an existing project

1. Read kern.mod and nearby tests. Preserve the project's target and budgets.
2. Start `kern dev --stdio --affected --explain` in the project directory for
   repeated edits. Send a newline-terminated check or test request after saving.
   Read one reply each time. Inspect ok, diagnostics, result.tests and
   result.selection.reasons. A successful process exit can hide a failed request.
3. Follow the first diagnostic. Use view for reading and edit for exclusive
   changes. Moving an owner ends its use at the old binding. Match integer
   suffixes to their types. Ask `kern explain-ownership --line=5 app.kern`
   about a specific line before adding a copy.
4. For regressions inspect `kern show-bounds-checks app.kern` and
   `kern show-allocations app.kern`. Use show-reach for transitive costs.
   A site count measures source locations. Benchmark actual runtime effects.
5. Review the diff. Run the full interpreter suite with `kern dev --once`,
   then `kern test --human` where supported. Run `kern gate --human` if a
   baseline exists. Keep baseline updates separate for review. Report failures,
   skipped checks and any new unsafe or foreign calls.

[More experiments](https://kernlang.org/docs/ai-coding/) ·
[JSON schemas](https://github.com/dshills/kern/blob/main/tools/agent-api/schema.md)
