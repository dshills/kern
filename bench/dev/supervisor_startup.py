"""Measure fresh-file startup, relaunch and isolated test execution on krg."""
import argparse
import csv
import os
from pathlib import Path
import select
import statistics
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]


def receive(pipe, expected):
    deadline = time.monotonic() + 15
    reply = bytearray()
    while len(reply) < len(expected):
        if not select.select([pipe], [], [], max(0, deadline - time.monotonic()))[0]:
            raise TimeoutError("test supervisor did not reply")
        chunk = os.read(pipe.fileno(), len(expected) - len(reply))
        if not chunk:
            break
        reply.extend(chunk)
    if reply != expected:
        raise RuntimeError(f"unexpected supervisor response {reply!r}, expected {expected!r}")


def launch(image):
    args = [str(image), "--kern-test-series", "10", "n", "", "0"]
    started = time.perf_counter_ns()
    with subprocess.Popen(args, cwd=image.parent, stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, bufsize=0) as proc:
        try:
            receive(proc.stdout, b"KTS1")
            times = [time.perf_counter_ns() - started]
            # krg case zero must pass silently. Each request runs in a fresh child.
            for _ in range(2):
                started = time.perf_counter_ns()
                proc.stdin.write(b"0\n")
                receive(proc.stdout, bytes(13))  # two empty streams and five status bytes
                times.append(time.perf_counter_ns() - started)
            proc.stdin.close()
            if proc.wait(timeout=5) or proc.stdout.read(1):
                raise RuntimeError("test supervisor failed or produced extra output")
            return times
        finally:
            if proc.poll() is None:
                proc.kill()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, required=True)
    parser.add_argument("--rounds", type=int, default=20)
    parser.add_argument("--warmups", type=int, default=4)
    args = parser.parse_args()
    if args.rounds < 1 or args.warmups < 0:
        parser.error("expected positive rounds and nonnegative warmups")

    with tempfile.TemporaryDirectory() as tmp:
        suite = Path(tmp).resolve() / "suite"
        subprocess.run([str(args.compiler.resolve()), "build", "--tests", "-o", str(suite)],
                       cwd=ROOT / "tools/krg", env=dict(os.environ, KERN_ROOT=str(ROOT)),
                       stdout=sys.stderr, check=True)
        data = suite.read_bytes()
        writer = csv.writer(sys.stdout, lineterminator="\n")
        writer.writerow(["pair", "launch", "ready_ns", "first_guest_ns", "second_guest_ns"])
        samples = {"fresh": [], "repeat": []}
        for i in range(-args.warmups, args.rounds):
            # Keep every file until the end to avoid reusing an inode.
            image = suite.with_name(f"suite-{i}")
            image.write_bytes(data)
            image.chmod(0o700)
            for name in samples:
                times = launch(image)
                if i >= 0:
                    writer.writerow([i, name, *times])
                    samples[name].append(times)
        for name, rows in samples.items():
            medians = [statistics.median(col) / 1e6 for col in zip(*rows)]
            print(f"{name} median ms  ready {medians[0]:.3f}  "
                  f"first guest {medians[1]:.3f}  second guest {medians[2]:.3f}", file=sys.stderr)


if __name__ == "__main__":
    main()
