# Your first Kern project

[Documentation](INDEX.md) · [AI coding guide](ai-coding.md) · [Examples](../examples/README.md)

Kern can compile itself. Choose one route, then use the same shell for
the rest of this walkthrough. The [starter project](#start-from-a-working-example)
works outside a checkout. The later examples use files from the repository.

| Starting point | What you need |
| --- | --- |
| [Self-hosted kit](#install-a-release) | macOS arm64 or Linux x86-64. Check and interpret the starter without Go or Clang. |
| [Self-hosted compiler from source](#build-from-source) | A [checkout](https://github.com/dshills/kern), Clang, system headers, a linker, `shasum` and either Go 1.25+ or a trusted Kern compiler. |
| [Go reference compiler](#go-reference-compiler) | A checkout and Go 1.25+ on macOS or Linux. Native builds need Clang. |

## Build from source

From the repository root, bootstrap the first Kern compiler with Go,
then let Kern rebuild itself with Go blocked.

```sh
scripts/bootstrap.sh && scripts/selfhost-rebuild.sh
export PATH="$PWD/dist/bootstrap:$PATH"
kern --version
kern check selfhost/main.kern
```

Look for `self-hosted` and a successful check of the compiler's own source.
The rebuild verifies the generated LLVM and runs the compiler tests before
installing `dist/bootstrap/kern-self`. Keep the checkout together so it
can find the standard library and runtime. If you already have a verified
native compiler, [start without Go](self-hosting.md#choose-a-starting-compiler).
If the stage 0 hash differs, [build from the pinned sources](self-hosting.md#bootstrap-from-the-pinned-sources).

### Go reference compiler

For the reference implementation, run these commands from the checkout root.

```sh
go build -o ./kern ./cmd/kern
export PATH="$PWD:$PATH"
kern --version
kern run examples/hello/hello.kern
```

Expect a Go version and `hello, kern`. This executable embeds the standard
library and runtime sources. To switch back, put the desired compiler
first on `PATH` and check `command -v kern` and `kern --version`.

## Start from a working example

Work in a directory where `hello` does not exist. Kern refuses to overwrite
it. Run `kern doctor` and choose **one** of these sequences. Both return to
the parent directory.

**Self-hosted with Clang, or the Go reference compiler**

```sh
kern new hello && (cd hello && kern check && kern dev --once && kern run)
```

**Self-hosted without Clang**

```sh
kern new hello && (cd hello && kern check && kern dev --once --engine=interp && kern run --engine=interp)
```

The self-hosted compiler uses Clang for hosted runs and development
tests by default. The Go reference CLI already interprets both commands
and rejects these extra flags.

Either route should report one passing test and print `42`. Run
`kern guide` to list offline topics or `kern guide --search allocation`
to find the cost guide.

For automation, `kern doctor --json --target=wasm32` checks for
Clang with that backend and wasm-ld. A missing requested target exits 2.
Other choices are native and wasm64. Without a target, missing optional
tools are informational. Discovery does not test linking.

## Write a program and a test

For the remaining examples, use Clang with the self-hosted compiler or
the Go reference CLI. Make a temporary project. The manifest sets the entry file
so the driver can run from the project directory without a filename.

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

The examples below use the two archive formats for `v0.4.0-rc.2`.
Look under prereleases on [GitHub Releases](https://github.com/dshills/kern/releases).
If the kit for your host is unavailable, [build from source](#build-from-source).
Use examples from the matching source tag. The older v0.3.0 predates
the self-hosted kit and `kern dev`.

### Self-hosted kit

Download the `kern-self-` archive for your host and its matching
`.tar.gz.sha256` from the trusted release page into an empty directory.
For Apple silicon, run the following there. On Linux x86-64 replace
`darwin-arm64` with `linux-amd64`.

```sh
kit=kern-self-v0.4.0-rc.2-darwin-arm64
shasum -a 256 -c "$kit.tar.gz.sha256" &&
  tar -xzf "$kit.tar.gz" &&
  export PATH="$PWD/$kit/bin:$PATH" &&
  kern --version
```

Look for `self-hosted`. Keep the entire directory together. The kit includes
the compiler source and selected examples. Try the [starter](#start-from-a-working-example)
or [rebuild from the bundled seed](../selfhost/PACKAGE.md).

### Go-built archive

The `kern-v` archives cover arm64 and amd64 on macOS and Linux. Download
the matching archive and `SHA256SUMS`. For example, on macOS arm64 use

```sh
archive=kern-v0.4.0-rc.2-darwin-arm64
awk -v name="$archive.tar.gz" '$2 == name' SHA256SUMS | shasum -a 256 -c - &&
  tar -xzf "$archive.tar.gz" &&
  export PATH="$PWD/$archive:$PATH" &&
  kern --version
```

## Contribute to the compiler

To work on the compiler itself, run `go test ./... -timeout 40m` from
the checkout. Set `KERN_REQUIRE_QEMU=1` to require bare-metal boots and
`KERN_REQUIRE_TSAN=1` to require ThreadSanitizer for annotated concurrency
fixtures. Without those flags, missing tools can cause skips. See the
[Linux](../.github/workflows/ci.yml) and [macOS](../.github/workflows/macos.yml)
workflows for full toolchain requirements.

Without Wasm tools the standard library tests can skip, and without a
compatible Node.js engine they build debug and release modules, then report
execution as skipped. Use `go test -v` or `go test -json` to see which
targets skipped execution.
Use the following command with Wasm-capable Clang, `wasm-ld` and Node.js
with Memory64 support to require execution on both widths.

```sh
KERN_REQUIRE_WASM32=1 KERN_REQUIRE_WASM64=1 go test -count=1 -v ./tests -run '^Test(Selfhost)?Wasm'
```

For cross-engine qualification, follow the [release guide](releasing.md).
