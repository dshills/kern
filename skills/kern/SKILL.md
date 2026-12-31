---
name: kern
description: Write, test and review Kern programs, kern.mod projects and compiler cost baselines. Use when editing .kern files or interpreting Kern diagnostics.
---

# Working in Kern

Use the project's compiler. Check `kern --version`, `kern version` and
`kern help` before assuming a command is available. Keep the same driver
throughout an edit. The self-hosted and Go reference optimizers can
prove different checks. Keep separate cost baselines.

For a native kit, put its `bin` on PATH and keep the directory together.
To build the self-hosted driver from a fresh checkout with Go 1.25+,
Clang, headers, a linker and shasum, run the following at the root.

```sh
scripts/bootstrap.sh && scripts/selfhost-rebuild.sh
export PATH="$PWD/dist/bootstrap:$PATH"
kern --version
```

Expect `self-hosted`. Follow the [bootstrap guide](../../docs/self-hosting.md)
if the pin differs or you have a trusted native seed. For the Go reference
driver use `go build -o ./kern ./cmd/kern` and `export PATH="$PWD:$PATH"`.
Run `kern doctor` and `kern guide start` for local help.

## First exercise

Run these commands from a parent directory where hello does not exist.
With the self-hosted compiler and no Clang, use `kern dev --once --engine=interp`
and `kern run --engine=interp` in place of their defaults below. The Go
reference driver already interprets those commands.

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
   repeated edits. With self-hosted Kern, add `--engine=interp` for tests
   without Clang. Send a newline-terminated check or test request after saving.
   Read one reply each time. Inspect ok, diagnostics, result.tests and
   result.selection.reasons. A successful process exit can hide a failed request.
3. Follow the first diagnostic. Use view for reading and edit for exclusive
   changes. Moving an owner ends its use at the old binding. Match integer
   suffixes to their types. Ask `kern explain-ownership --line=5 app.kern`
   about a specific line before adding a copy.
4. For regressions inspect `kern show-bounds-checks app.kern` and
   `kern show-allocations app.kern`. Use show-reach for transitive costs.
   A site count measures source locations. Benchmark actual runtime effects.
5. Review the diff. Run the full suite with `kern dev --once`,
   then `kern test --human` where supported. Run `kern gate --human` if a
   baseline exists. Keep baseline updates separate for review. Report failures,
   skipped checks and any new unsafe or foreign calls.

[More experiments](https://kernlang.org/docs/ai-coding/) ·
[JSON schemas](https://github.com/dshills/kern/blob/main/tools/agent-api/schema.md)
