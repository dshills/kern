"""Check a transferred native kit against the receiving machine's Clang."""

import argparse
import csv
import hashlib
import os
from pathlib import Path
import shutil
import statistics
import subprocess
import sys
import tempfile
import time

from runtime_reuse import build, runtime_entries


def digest(data):
    return hashlib.sha256(data).hexdigest()


def matches(obj, key):
    # Kern binds the payload to the recipient's cache filename, including .obj.
    return len(obj) > 64 and digest(key.encode() + obj[64:]).encode() == obj[:64]


def check(kit, source, work, rounds, expect):
    boot = kit / "dist/bootstrap"
    driver = kit / "bin/kern"
    pin = (boot / "seed.sha256").read_text().strip()
    runtime = boot / "kern-runtime-release.obj"
    original = runtime.read_bytes()

    def verify_seed():
        if not driver.samefile(boot / "kern-seed") or digest(driver.read_bytes()) != pin:
            raise ValueError("expected the original pinned compiler")

    verify_seed()
    print(subprocess.check_output([driver, "--version"], text=True).strip(), file=sys.stderr)
    print(subprocess.check_output(["clang", "--version"], text=True).splitlines()[0],
          file=sys.stderr)
    results = csv.writer(sys.stdout, lineterminator="\n")
    results.writerow(["phase", "round", "elapsed_ns", "runtime_entries"])
    expected = b"checksum=12749891652333117353"
    reference = None

    def run(phase, i, cache):
        nonlocal reference
        out = work / f"{phase}-{i}"
        elapsed = build(driver, source, "release", out, cache, expected)
        entries = runtime_entries(cache)
        results.writerow([phase, i, elapsed, entries])
        binary = digest(out.read_bytes())
        if reference is None:
            reference = binary
        elif binary != reference:
            raise ValueError(f"{phase} executable differs from first build")
        return elapsed, entries

    # Record the actual first use before running any warmup or preparation.
    shared = work / "shared"
    first, count = run("first", 0, shared)
    if count not in (0, 1):
        raise ValueError("expected at most one runtime entry")
    saved = [(p, p.stat().st_mtime_ns, p.read_bytes()) for p in shared.rglob("*.obj")]
    warm, remaining = run("repeat", 0, shared)
    if remaining != count or any(p.stat().st_mtime_ns != stamp or p.read_bytes() != data
                                 for p, stamp, data in saved):
        raise ValueError("repeat build replaced a cached runtime")

    # A missing object must trigger a write. Check the transferred envelope
    # against this independently generated key, even on a reported hit.
    runtime.unlink()
    control = work / "control"
    if run("control", 0, control)[1] != 1:
        raise ValueError("source fallback did not populate the control cache")
    key = next((control / "kern-runtime-v1").glob("*.obj")).name
    if matches(original, key) != (count == 0):
        raise ValueError("runtime entry count disagrees with recipient key")
    outcome = "hit" if count == 0 else "miss"
    if expect and outcome != expect:
        raise ValueError(f"expected a shipped runtime {expect}, observed a {outcome}")
    runtime.write_bytes(original)
    start = time.perf_counter_ns()
    subprocess.run([kit / "scripts/selfhost-rebuild.sh", "--runtime-only"],
                   check=True, stdout=sys.stderr)
    setup = time.perf_counter_ns() - start
    results.writerow(["setup", 0, setup, ""])
    verify_seed()
    refreshed = runtime.read_bytes()
    if not matches(refreshed, key):
        raise ValueError("refreshed runtime does not match recipient key")

    # Swap only the runtime in a private copy. Keeping the kit path fixed
    # leaves identical standard library paths in embedded diagnostics.
    samples = {"shipped": [], "refreshed": []}
    modes = [("shipped", original, count), ("refreshed", refreshed, 0)]
    for i in range(1, rounds + 1):
        for phase, obj, expected_count in modes:
            runtime.write_bytes(obj)
            elapsed, entries = run(phase, i, work / f"cache-{phase}-{i}")
            if entries != expected_count:
                raise ValueError(f"unexpected {phase} runtime cache activity")
            samples[phase].append(elapsed)
        modes.reverse()
    verify_seed()
    print("shipped", outcome, "first/repeat/setup ms",
          *(round(t / 1e6, 2) for t in (first, warm, setup)), file=sys.stderr)
    print("shipped/refreshed median ms",
          *(round(statistics.median(v) / 1e6, 2) for v in samples.values()), file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("kit", type=Path, help="freshly extracted, verified native kit")
    parser.add_argument("stress", type=Path, help="generated compile stress.kern")
    parser.add_argument("--rounds", type=int, default=12)
    parser.add_argument("--expect", choices=("hit", "miss"),
                        help="fail if the shipped runtime behaves differently")
    args = parser.parse_args()
    if args.rounds < 1:
        parser.error("rounds must be positive")
    for name in ("KERN_ROOT", "KERN_FRONT", "KERN_FRONT_SHA256", "KERN_NO_RUNTIME_CACHE"):
        os.environ.pop(name, None)
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp).resolve()
        os.environ["XDG_CACHE_HOME"] = str(work / "setup")
        kit = shutil.copytree(args.kit, work / "extracted kit", symlinks=True)
        check(kit, args.stress.resolve(), work, args.rounds, args.expect)


if __name__ == "__main__":
    main()
