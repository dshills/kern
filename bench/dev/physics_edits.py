"""Replay a Physics Lab edit and rollback in a disposable project.

Pass a self-hosted kern-dev-jit or kern-dev launcher. Only the first session
uses affected selection. Compare every verdict with a separate full session.
"""
import argparse
import json
from pathlib import Path
import shutil
import statistics
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
SOURCE = ROOT / "examples/physics-lab/src"
ORIGINAL = "const panel_stiffness: f64 = 10000.0f64"
DOUBLED = "const panel_stiffness: f64 = 20000.0f64"


def replay(launcher, path, rounds, affected):
    shutil.copytree(SOURCE, path)
    model = path / "models.kern"
    source = model.read_text()
    if source.count(ORIGINAL) != 1:
        raise ValueError("Physics Lab panel stiffness fixture changed")
    args = [launcher.resolve(), "--stdio"]
    if affected:
        args.extend(["--affected", "--explain"])
    rows = []
    start = time.perf_counter()
    with subprocess.Popen(args, cwd=path, text=True, stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE) as process:
        for step in range(2 * rounds + 1):
            if step:
                start = time.perf_counter()
                model.write_text(source.replace(ORIGINAL, DOUBLED)
                                 if step % 2 else source)
            process.stdin.write("test\n")
            process.stdin.flush()
            line = process.stdout.readline()
            elapsed = (time.perf_counter() - start) * 1000
            reply = json.loads(line)
            result = reply["result"]
            tests = result["tests"]
            failed = sorted(f["name"] for f in result.get("failures", []))
            omitted = result.get("omitted", 0)
            if (reply["diagnostics"] or tests["mismatch"] or tests["timeout"]
                    or tests["skipped"] or tests["fail"] != len(failed)
                    or reply["ok"] != (step % 2 == 0) or bool(failed) != bool(step % 2)
                    or bool(omitted) != bool(affected and step)):
                raise ValueError(reply)
            rows.append((tests["pass"] + tests["fail"] + omitted, failed, omitted, elapsed))
        process.stdin.close()
        if process.wait():
            raise RuntimeError("Kern dev session failed")
    return rows


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("launcher", type=Path)
    parser.add_argument("--rounds", type=int, default=3)
    args = parser.parse_args()
    if args.rounds < 1:
        parser.error("rounds must be positive")
    with tempfile.TemporaryDirectory() as folder:
        selected = replay(args.launcher, Path(folder) / "selected", args.rounds, True)
        full = replay(args.launcher, Path(folder) / "full", args.rounds, False)
    for a, b in zip(selected, full):
        if a[:2] != b[:2] or a[0] != full[0][0]:
            raise ValueError(f"affected and full results disagree: {a}, {b}")
    print("Failures on doubled stiffness:", ", ".join(selected[1][1]))
    for label, rows in [("affected", selected), ("full", full)]:
        print(f"{label}: startup {rows[0][3]:.1f} ms, {rows[0][0]} tests")
        for name, samples in [("edit", rows[1::2]), ("rollback", rows[2::2])]:
            median = statistics.median(r[3] for r in samples)
            print(f"  {name}: median {median:.1f} ms, {samples[0][2]} omitted")


if __name__ == "__main__":
    main()
