# Your first Kern project

[Documentation](INDEX.md) · [AI coding guide](ai-coding.md) · [Examples](../examples/README.md)

Start with the reference compiler. This walkthrough runs on macOS or Linux
with Go 1.25 or newer. You can write, check, interpret and test your first
program before installing Clang.

## Build from source

From the [repository](https://github.com/dshills/kern) root, run the
following in a shell. Keep using that shell for the examples.

```sh
go build -o ./kern ./cmd/kern
export PATH="$PWD:$PATH"
kern --version
kern run examples/hello/hello.kern
```

Expect `hello, kern`. The executable embeds the standard library and
runtime sources. If a command seems to be missing, check `command -v kern`
and `kern help`. A tagged binary or a native kit can expose a different CLI.

## Start from a working example

With the current reference driver on your PATH, choose a new directory.
The parent must exist. Kern refuses to overwrite an existing directory.

```sh
kern doctor
kern new hello
cd hello
kern check
kern dev --once
kern run
kern guide --search allocation
```

The test passes and the program prints 42. Run `kern guide` to list offline
topics. For automation, `kern doctor --json --target=wasm32` checks for
Clang with that backend and wasm-ld. A missing requested target exits 2.
Other choices are native and wasm64. Without a target, missing optional
tools are informational. Discovery does not test linking.

## Write a program and a test

Make a temporary project. The manifest sets the entry file so the driver
can run from the project directory without a filename.

```sh
project=$(mktemp -d)
printf '%s\n' '{"entry":"app.kern","output":"samples"}' > "$project/kern.mod"
cat > "$project/app.kern" <<'KERN'
module samples

budget { allocations 0 }
func total(xs: view[]u64) -> u64 {
    sum := 0u64
    for x in xs { sum = sum + x }
    return sum
}

func main() -> i32 {
    readings := [7u64, 11u64, 24u64]
    print_u64(total(readings))
    println()
    return 0i32
}
KERN
cat > "$project/app_test.kern" <<'KERN'
module samples

func test_total() {
    readings := [7u64, 11u64, 24u64]
    expect(total(readings) == 42u64)
}
KERN
(cd "$project" && kern check && kern run && kern dev --once)
```

You should see `42` and one passing test. A few details do real work here.

- `view[]u64` lets `total` read the sequence for this call. No vector or
  heap copy is necessary. `0u64` gives the running sum its unsigned 64-bit type.
- Ordinary integer addition traps on overflow in debug and release.
  Use `checked_add` to handle overflow explicitly.
- The [budget](cost-gate.md#how-it-differs-from-a-budget) rejects allocation
  sites in `total`. To include callees, use a [gate](../examples/gate/README.md).
- Tests live in `*_test.kern` files and start with `test_`. The test can
  call the module's private functions.

Run `(cd "$project" && kern dev)` to watch saves. Change the expected answer
to 43, save, then restore 42. Press Ctrl-C to stop. For a coding agent,
[drive the same loop over stdin](ai-coding.md).

## Build and compare

Install Clang for native builds. On Linux use glibc 2.34 or newer.

```sh
(cd "$project" && kern test --human && kern build --opt=release && ./samples)
```

By default `kern test` checks each test in debug and release in both the
interpreter and native builds. The executable prints `42`. On repeated
hosted builds, `--cache=DIR` can reuse LLVM objects. Use a private directory
you trust. Kern still checks the program and links the executable. The
[cache](reports/llvm-codegen.md) grows until you clear it.

## Follow an owner through a block

Back at the checkout root, run the [job queue](../examples/selfhost_memory/main.kern).

```sh
kern run examples/selfhost_memory/main.kern
kern explain-ownership --line=17 examples/selfhost_memory/main.kern
```

```text
running 1
done 1
draining
done 2
done 3
```

Why does job 1 finish before the queue drains?

```kern
with jobs := queue.at() {
    first := replace(jobs[0], Job { id: 3u64 })
    print_str("running ")
    print_u64(first.id)
    println()
}
```

The `with` block temporarily lends access to the boxed array. `replace`
puts job 3 into slot zero and transfers job 1 to `first`. At the closing
brace, Kern destroys `first`. Later `drop(queue)` destroys the remaining
jobs in reverse slot order. The [ownership report](ownership.md) for line
17 describes the owned local. The printed trace shows what ran.

In safe code, use `view` to read, `edit` to modify and `own` to take ownership.
You can't keep a temporary access in a struct. For long-lived relationships,
see the [B-tree's checked pool handles](../examples/btree/) and the
[expression tree's arena](../examples/arena_ast/).

## Add a module

Open the [stack project](../examples/testing/). Its
[entry file](../examples/testing/app.kern) imports `"stack"`, which lives
in the [stack directory](../examples/testing/stack/). Kern finds the project
root by looking for the nearest ancestor `kern.mod`, falling back to the
working directory. An empty manifest is enough to mark a root. Flags
override manifest settings.

```sh
(cd examples/testing && kern run && kern test --human)
```

The app prints `12`. Two of the four tests deliberately trigger traps.
Read [the tests](../examples/testing/stack/stack_test.kern) to see how
they distinguish an empty stack from a full one.

## Explore the command line

Use `kern help` for the command list and `kern dev --help` for session
options. These commands work from the checkout root.

| Goal | Command |
| --- | --- |
| Preview formatted source | `kern format --human examples/hello/hello.kern` |
| Check a library without a main function | `kern check examples/packet_parser/parser.kern` |
| Inspect field offsets | `kern show-layout examples/vector/vector.kern` |
| Read the compiler's intermediate representation | `kern emit-ir examples/selfhost_ir/main.kern` |
| See the target assembly with Clang | `kern emit-asm examples/selfhost_ir/main.kern` |
| Start LLDB with the `kern-own` command | `kern debug examples/hello/hello.kern` |

Add `-w` to `format` to write the changes. For editor integration, see
[language server setup](editors.md) and the [agent query guide](ai-coding.md#choose-the-question-that-matters).

## Install a release

For a tagged version, use Go or download a matching macOS or Linux archive
for arm64 or amd64 from [Releases](https://github.com/dshills/kern/releases).
Use the examples from the same tag. The [changelog](../CHANGELOG.md) lists
features added since v0.3.0.

```sh
go install github.com/dshills/kern/cmd/kern@v0.3.0
```

For the archive route, download `SHA256SUMS` alongside the archive.
This example checks v0.3.0 on Apple silicon before unpacking.

```sh
grep '  kern-v0\.3\.0-darwin-arm64\.tar\.gz$' SHA256SUMS | shasum -a 256 -c - &&
  tar -xzf kern-v0.3.0-darwin-arm64.tar.gz &&
  export PATH="$PWD/kern-v0.3.0-darwin-arm64:$PATH" &&
  kern --version
```

To work on the compiler itself, run `go test ./... -timeout 20m` from
the checkout. Freestanding tests can skip without QEMU. See the
[Linux](../.github/workflows/ci.yml) and [macOS](../.github/workflows/macos.yml)
workflows for full toolchain requirements.
