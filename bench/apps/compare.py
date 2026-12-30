"""Compare a local Kern example, its previous source and the system tool."""
import argparse
import gzip
import hashlib
import json
import os
from pathlib import Path
import platform
import random
import shutil
import statistics
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]


def command(*args):
    return subprocess.check_output(args, cwd=ROOT).decode().strip()


def build(work, app, revision):
    compiler = work / "kern"
    command("go", "build", "-buildvcs=false", "-o", compiler, "./cmd/kern")
    source = f"examples/{app}/{app}.kern"
    older = work / f"{app}.kern"
    older.write_bytes(subprocess.check_output(["git", "show", revision + ":" + source], cwd=ROOT))
    for name, path in (("previous", older), ("current", ROOT / source)):
        command(compiler, "build", "--opt=release", "-o", work / name, path)
    return hashlib.sha256((ROOT / source).read_bytes()).hexdigest()


def log_data():
    return b"".join(
        f"event {i % 97} {'timeout' if i % 113 == 0 else 'complete'} record-{i:06d}\n".encode()
        for i in range(100_000)
    )


def sort_cases(log):
    rng = random.Random(12)
    lines = [b"%016x %d\n" % (rng.getrandbits(64), i) for i in range(100_000)]
    yield "log", log, ["input"], ["input"]
    yield "random", b"".join(lines), ["input"], ["input"]
    yield "ordered", b"".join(sorted(lines)), ["input"], ["input"]
    yield "prefix", b"".join(b"p" * 96 + line for line in lines[:25_000]), ["input"], ["input"]
    yield "spills", log, ["-m", "262144", "input"], ["input"]


def zip_cases(log):
    random_data = random.Random(413).randbytes(1 << 20)
    repeats = b"abc" * 1_000_000
    for name, data in [("log", log), ("random", random_data), ("repeats", repeats)]:
        yield name + "-inflate", gzip.compress(data, mtime=0), ["-d"], ["-dc"]
        yield name + "-compress", data, ["-c"], ["-c"]


def measure(work, tools, cases, runs):
    results = {}
    for name, data, args, system_args in cases:
        path = work / "input"
        path.write_bytes(data)
        samples = {key: [] for key in tools}
        lengths = {}
        compress = args == ["-c"]
        expected = data if compress else None
        packed = None
        keys = list(tools)
        for i in range(-2, runs):
            first = i % len(keys)
            for key in keys[first:] + keys[:first]:
                flags = system_args if key == "system" else args
                with path.open("rb") as stream:
                    start = time.perf_counter_ns()
                    p = subprocess.run([tools[key], *flags], stdin=stream, cwd=work,
                                       capture_output=True, check=True, timeout=60)
                    elapsed = time.perf_counter_ns() - start
                if p.stderr:
                    raise RuntimeError((key, name, p.stderr[:500]))
                output = gzip.decompress(p.stdout) if compress else p.stdout
                if compress and key != "system":
                    if packed is None:
                        packed = p.stdout
                    if p.stdout != packed:
                        raise RuntimeError(f"Kern archive changed on {name}")
                if expected is None:
                    expected = output
                if output != expected:
                    raise RuntimeError(f"{key} disagrees on {name}")
                lengths[key] = len(p.stdout)
                if i >= 0:
                    samples[key].append(elapsed)
        results[name] = {
            "input_bytes": len(data), "args": args, "system_args": system_args,
            "output_bytes": lengths, "sha256": hashlib.sha256(expected).hexdigest(),
            "median_ms": {k: round(statistics.median(v) / 1e6, 3) for k, v in samples.items()},
            "ns": samples,
        }
    return results


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("app", choices=["ksort", "kzip"])
    parser.add_argument("--previous", default="902e03db486d246e80e741a8599500ad66fc61ef",
                        help="trusted revision for the original example")
    parser.add_argument("--runs", type=int, default=12)
    args = parser.parse_args()
    if args.runs < 1:
        parser.error("--runs must be positive")
    os.environ.update(LC_ALL="C")
    revision = command("git", "rev-parse", "--verify", "--end-of-options", args.previous + "^{commit}")
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        digest = build(work, args.app, revision)
        system = shutil.which("sort" if args.app == "ksort" else "gzip")
        if not system:
            raise SystemExit("Missing comparison tool")
        tools = {"previous": work / "previous", "current": work / "current", "system": system}
        cases = sort_cases(log_data()) if args.app == "ksort" else zip_cases(log_data())
        report = {
            "app": args.app, "previous": revision, "current_sha256": digest,
            "host": platform.platform(), "compiler": command("git", "rev-parse", "HEAD"),
            "system": system, "runs": args.runs, "warmups": 2,
            "cases": measure(work, tools, cases, args.runs),
        }
        print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()
