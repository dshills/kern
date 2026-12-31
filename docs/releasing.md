# Releasing kern

A release is a `v*` tag on a commit of `main` that CI has passed. Pushing
the tag runs `.github/workflows/release.yml`, which checks the tag and the
changelog, builds the archives reproducibly and publishes them. The contract
is `specs/release-v0.1/SPEC.md`.

## Before pushing

Enable the [pre-push hook](../.githooks/pre-push) once per clone from the
repository root. If you already use a custom hooks directory, call
`.githooks/pre-push` from your existing hook and pass it Git's ref list
on standard input instead of replacing your configuration.

```sh
git config --local core.hooksPath .githooks
```

The hook runs `TestHostedOnlyInventory` in a temporary snapshot of each
distinct commit being pushed as a branch or tag tip. It skips deletions
and leaves the checkout untouched. Adding an example or fixture can
change the corpus count even when the runtime requirements stay the same.
To refresh a stale report, run this on the affected branch with the
intended changes present, then review and commit the [report](reports/freestanding-availability.md).

```sh
go test ./compiler/analysis -run '^TestHostedOnlyInventory$' -update-hosted-inventory
git diff -- docs/reports/freestanding-availability.md
```

## Versions

Tags are `v` followed by a Semantic Versioning 2.0.0 version without build
metadata: `v0.1.0`, `v0.2.0-rc.1`. A tag with a `-` suffix is published as
a pre-release. What a version promises is in the README's "Versioning and
stability" section.

A binary reports its version with `kern version` (JSON) or
`kern --version`:
- a release archive's binary reports its tag, linked by `scripts/release.sh`;
- `go install github.com/dshills/kern/cmd/kern@v0.1.0` reports `v0.1.0`;
- `go build` in a checkout reports the tag on a tagged commit and a Go
  pseudo-version otherwise. The commit carries `-dirty` when the checkout has
  any change, untracked files included (Go's `vcs.modified`), so a local
  build in a tree with a stray file says `-dirty` even when the tracked
  files are clean.

## Local native release rehearsal

Use a trusted Kern-built compiler to prepare a versioned archive on each
host. The build uses the committed sources at `HEAD`. Staged, unstaged
and untracked changes are excluded. The default seed is the local
`dist/bootstrap/kern-self`. To use another seed, set `KERN_FRONT` to its
path and `KERN_FRONT_SHA256` to its independently recorded digest.

Versioned native macOS kits require full Xcode. Packaging selects
`/usr/bin/clang` and the unversioned `MacOSX.sdk` inside the selected
Xcode, overriding a Homebrew Clang or inherited `SDKROOT` for this build.
Set `DEVELOPER_DIR` to the desired Xcode's `Contents/Developer` to select
a specific installation. If only Command Line Tools are selected, the
script looks for `/Applications/Xcode.app`. It leaves the system selection
unchanged and checks that the relocated kit reuses its bundled runtime.
See the [SDK transfer measurements](reports/selfhost-compile.md#kits-on-independently-provisioned-machines).

```bash
scripts/release.sh --selfhost v0.0.0-local.1 "dist/native trial"
cd "dist/native trial"
shasum -a 256 -c SHA256SUMS
cat REVISION
tar -xzf kern-self-*.tar.gz
./kern-self-*/bin/kern --version
```

The destination must be new. Omitting it selects
`dist/native/<version>/<system>-<machine>/`. Run on each host at the
same revision and compare the full commit IDs in `REVISION`. The archive
includes the compiler, sources, license, changelog and
[kit instructions](../selfhost/PACKAGE.md). The release script keeps the
archive that passed the relocation, compiler rebuild, byte-for-byte
repack and failed-update recovery checks with Go blocked. It leaves
the checkout's compiler and previous archives in place.

This is a local rehearsal. It creates no tag and publishes nothing.
The four-platform publication workflow still uses the Go driver and
requires the changelog and CI checks below. Native qualification covers
only the host on which the checks ran.

## Wasm64 qualification

For a release advertising Wasm64, run [the qualification suite](../scripts/test-wasm64.sh)
on Linux and macOS arm64 at the candidate revision. See the
[Linux job](../.github/workflows/ci.yml) for tool versions. Check that
`clang --print-targets` includes `wasm64` and that `llvm-nm` and `wasm-ld`
are on `PATH` separately from the bare-metal linker `ld.lld`. Set
`CHROME_BIN` and `PYTHON` if needed to select Chrome and a Python
interpreter with the Wasmtime package.

```bash
scripts/test-wasm64.sh
```

For a Kern-built compiler, run the same probes, external project, native
and interpreted oracles, and three engines with the extracted kit. Set
`KERN_FRONT` to its executable, or leave it unset to test
`dist/bootstrap/kern-self`.

```sh
KERN_FRONT=/path/to/kit/bin/kern scripts/test-wasm64.sh --selfhost
```

The self-hosted mode blocks Go on PATH and checks the Wasm rejection
fixtures and their valid counterparts using the Kern fixture runner.
It requires all four combinations of target width and optimization level
for each source. The default invocation also runs Go-driven tests,
including standard library suites that use the self-hosted compiler.
The `--selfhost` mode omits those suites. To run them with an extracted
compiler and Go installed, use the following command from the checkout.
It tests the checkout's standard library because the harness sets `KERN_ROOT`.

```sh
KERN_FRONT=/path/to/kit/bin/kern KERN_REQUIRE_WASM32=1 KERN_REQUIRE_WASM64=1 \
  go test -count=1 -v ./tests -run '^Test(Selfhost)?Wasm'
```

Record the tool versions, compiler revision, debug and release module
sizes and hashes, engine results and any failures in the
[qualification report](reports/wasm64.md). For each build, compare the
same module bytes across Node, headless Chrome and Wasmtime.
A skipped case leaves that configuration
unqualified. Keep the native bootstrap and QEMU checks in the release gate.

The distributed Go compiler embeds its Wasm support code. Clang, LLD,
host code and engines are separate dependencies. Smoke-test the extracted
compiler outside the checkout with only the following `math.kern` source.

```kern
module math
extern "C" func twice(x: i32) -> i32 { return x * 2i32 }
```

```bash
kern check --target=wasm64 math.kern
kern build --target=wasm64 -o math.wasm math.kern
```

A successful build writes `math.wasm` silently. Confirm that a Memory64
host gets 42 from `twice(21)`. Repeat with the self-hosted kit using
its bundled Wasm support source. See the [Wasm64 report](reports/wasm64.md)
for the engines tested with both compilers.

## Web graphics qualification

Keep wasm32 browser support experimental until the
[release matrix](../specs/web-graphics/PLAN.md#p7--qualification-and-handoff)
is complete. Check both LLVM targets and run the Wasm library suite above.
Use the same release artifact hashes across browsers. Verify the backend
actually selected in auto mode, forced WebGL 2 and forced WebGPU on capable
hardware. Record unavailable backends and skips separately. A desktop
Safari result cannot qualify physical iOS Safari.

Use [the graphics script](../scripts/test-web-graphics.sh) after installing
the pinned dependencies in the [report](reports/web-graphics.md#reproduce).
To build the pages and modules with the native kit in a private checkout,
run the following after installing the dependencies. The command writes
fresh artifacts under `dist`. It rejects `--reuse` because prebuilt pages
could come from a different compiler.

```sh
KERN_FRONT=/path/to/kit/bin/kern scripts/test-web-graphics.sh --selfhost --ci
```

The Linux job runs `--ci`. It saves the tested pages, Wasm modules, inventories
and `artifacts.json` as the `web-graphics` artifact. Download that artifact
under `dist/` at the same revision and pass `--reuse` on the Mac. The script
verifies the revision, dependency lock, hashes and embedded Wasm before use.

For the manual [CI workflow](../.github/workflows/ci.yml), choose main and
the `desktop` or `full` Apple job. Use a physical arm64 Mac runner with an
interactive login, LLVM, LLD, QEMU, golangci-lint, Chrome and Safari. The
desktop job opens loopback pages in Safari. The full job uses
`scripts/test-web-graphics.sh --require-all --reuse`. Configure Safari Remote
Automation on the Mac and attached iPhone for this job. Set the repository
variable `KERN_IOS_URL` to a trusted HTTPS directory serving the exact
`test.html`, `box-test.html` and `sculpture-test.html` files from the same
build. The driver checks bytes before selecting a physical iPhone with
[Safari WebDriver](https://webkit.org/blog/9395/webdriver-is-coming-to-safari-in-ios-13/).
The workflow does not deploy these files. A missing URL fails the full job.

For a Chrome command-line shutdown failure on macOS, set
`KERN_WASM_PLAYWRIGHT=1` for `scripts/test-wasm64.sh` after the graphics
npm install. This drives the selected Chrome binary through Playwright
and requires the same two page results in both optimization modes.

Record the OS, browser, device, toolchain, artifact hashes, commands,
rendering evidence and outstanding checks in the
[web graphics report](reports/web-graphics.md). Keep the compiler and
native regression gates in place for both target widths.

## Steps

The release workflow checks Linux CI. The separate
[macOS workflow](../.github/workflows/macos.yml) runs nightly at 08:37 UTC
and on tags matching `v*-rc*`, such as `v0.2.0-rc.1`. That tag starts
macOS testing and publication independently. To check a candidate before
tagging, run `gh workflow run macos.yml --ref main` and verify the commit
and result in Actions.

1. Move the `## [Unreleased]` entries into a new `## [vX.Y.Z] - YYYY-MM-DD`
   section of `CHANGELOG.md`, and add its link reference at the end. List
   any change to `spec/rules.lock` and any machine-API version added or
   dropped.
2. Check the section and the build:

   ```bash
   scripts/release-check.sh vX.Y.Z /tmp/notes.md
   ```

   ```bash
   scripts/check-reproducible.sh vX.Y.Z
   ```

   `scripts/release.sh vX.Y.Z` builds the archives into `dist/` (it needs
   GNU tar: `brew install gnu-tar` on macOS).
3. Commit, and push `main`.
4. Wait for the `ci` workflow to pass on that commit. The release workflow
   refuses a commit without a successful `ci` run on a push, so pushing the
   tag together with `main` fails. A run that failed for a reason outside
   the commit (a runner that could not reach its package mirror, say: the
   install step fails and no test runs) is made good by running its
   failed jobs again, which keeps the run and its commit:

   ```bash
   gh run rerun RUN_ID --failed
   ```

   A failed test is not such a reason: fix it in a new commit, which is
   then the release commit.
5. Tag the release commit and push the tag. Name the commit when `main`
   has moved past it while CI ran, since the tag otherwise lands on `HEAD`:

   ```bash
   git tag -a vX.Y.Z -m "kern vX.Y.Z" COMMIT
   ```

   ```bash
   git push origin vX.Y.Z
   ```

6. When the `release` workflow finishes, check the release page: four
   archives and `SHA256SUMS`, and the notes from the changelog. Download one
   archive, check it with `shasum -a 256 -c SHA256SUMS --ignore-missing`,
   and run `kern --version`.

## When the workflow fails

A failure before the "Create the draft release" step creates nothing: fix
the cause, delete and re-push the tag if the fix needs a new commit, or
re-run the workflow.

A failure in "Create the draft release" or "Publish the release" leaves the
remote state uncertain. Look at it with `gh release view vX.Y.Z`:

| What exists | What to do |
|---|---|
| no release | re-run the workflow |
| a draft | `gh release delete vX.Y.Z`, then re-run the workflow |
| a public release with four archives and `SHA256SUMS` | nothing |
| a public release missing any asset | `gh release delete vX.Y.Z` (the tag stays), then re-run the workflow |

Assets are never uploaded by hand: every archive and `SHA256SUMS` come from
one run of the workflow.
