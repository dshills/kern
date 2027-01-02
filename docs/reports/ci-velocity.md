# Measuring the Kern edit loop

For everyday work, run `scripts/setup-dev.sh` once on a supported host.
From the project directory use `kern-dev --affected --explain` for a
persistent self-hosted test session. It runs the full project first and
explains which tests it selects on subsequent edits. See the
[edit loop](../dev.md) for limits and fallback behavior. For a change to
one compiler fixture, select it directly, for example
`go test ./tests -run '^TestFixtures$/^run$/^animation_curves[.]kern$' -count=1`.

## Starting point

In [main run 127](https://github.com/dshills/kern/actions/runs/53200059187)
the Linux arm64 job took 34m27s, including 33m04s in the Go test step.
On x86-64 those times were 33m13s and 31m45s. The x86-64 tests package
took 1,761s, while compiler/interp took 496s. Packages can overlap.
The Wasm and sanitizer jobs ran concurrently in 8m54s and 2m35s.

The Linux workflow now schedules five jobs per architecture. One runs
all Go packages except the top-level tests package, plus lint, CLI and
Forge checks. The other four discover the tests package on that runner
and divide it into TestFixtures, TestSelfhost*, and two alphabetical
groups for the remainder. Examples and fuzz seeds participate. Each job
checks its actual top-level runs against discovery. No changed-file
filter controls CI. A skipped test still counts as started and appears
as skipped in the report.

Run any group locally with `python3 scripts/ci-tests.py selfhost` (or
`packages`, `fixtures`, `integration-a`, `integration-b`). Match the
[workflow](../../.github/workflows/ci.yml) toolchain and required features
for CI parity. To time a narrower test, capture `go test -json -count=1`
output and feed it to `python3 scripts/test-timings.py`. Preserve the Go
exit code when piping. Parent times include subtests. Parallel elapsed
times cannot be added to estimate wall time.

## What to recheck

Compare time from push to the last required result, including runner
queues, and total billed runner minutes. Extra jobs repeat setup and
compilation. Check the slowest tests on both architectures before changing
the partition. A faster individual test does not establish a faster CI run.

On the Linux workstation, a piped core pattern launched Apport even with
a zero core limit. Expected traps often took about three seconds per
process. The workflow changes a piped pattern only on ephemeral GitHub
runners for the native job. Local runs retain the host crash policy.
All signal, exit status and diagnostic comparisons still run.

## Time an idea and its rollback

With the [self-hosted JIT launcher](../dev.md#set-up-a-fast-development-session)
on Apple silicon, run this from the repository root.

```sh
python3 bench/dev/physics_edits.py dist/bootstrap/kern-dev-jit --rounds 5
```

The benchmark doubles the panel stiffness in disposable copies of Physics
Lab, then restores it. The edit should fail the model and detachment
checks. Restoration must pass. A separate warm session runs the full suite
after every edit. The benchmark checks that failure names and total test
counts agree. It times the source write through receipt of the JSON reply,
excluding rendering and CI. The sessions run sequentially, so small timing
differences may reflect load or cache state.
