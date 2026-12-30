"""Compare release krg with ripgrep on a fixed source tree and generated logs."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import statistics
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
CASES = [
    ("log-output", ["-j1", "-n", "-H", "timeout", "log"]),
    ("sparse", ["-j1", "-c", "timeout", "large"]),
    ("absent", ["-j1", "-c", "unknown", "large"]),
    ("dense", ["-j1", "-c", "complete", "large"]),
    ("ignore-case", ["-j1", "-ic", "TIMEOUT", "large"]),
    ("sparse-regex", ["-j1", "-c", r"timeout record-[0-9]{6}", "large"]),
    ("dense-regex", ["-j1", "-c", r"^[a-z]+ [0-9]+ (timeout|complete) record-[0-9]+$", "log"]),
    ("list", ["-j8", "--files", "."]),
    ("literal-1", ["-j1", "-n", "-F", "-g", "*.kern", "io.", "."]),
    ("literal-8", ["-j8", "-n", "-F", "-g", "*.kern", "io.", "."]),
    ("regex-1", ["-j1", "-n", "-g", "*.kern", r"func (run|parse|check)\(", "."]),
    ("regex-8", ["-j8", "-n", "-g", "*.kern", r"func (run|parse|check)\(", "."]),
]


def run(*args, cwd=ROOT):
    return subprocess.check_output(args, cwd=cwd, text=True).strip()


def archive_tree(tree, rev):
    tree.mkdir()
    with tempfile.TemporaryFile() as archive:
        subprocess.run(["git", "archive", rev], cwd=ROOT, stdout=archive, check=True)
        archive.seek(0)
        subprocess.run(["tar", "-xf", "-"], cwd=tree, stdin=archive, check=True)


def build(source, work, name):
    kern = work / (name + "-compiler")
    run("go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern", cwd=source)
    run(kern, "build", "--opt=release", "-o", work / name, cwd=source / "tools/krg")


def prepare(work, rev, local):
    # Keep the search corpus fixed even when building a new version locally.
    tree = work / "tree"
    archive_tree(tree, rev)
    build(ROOT if local else tree, work, "krg")
    (tree / ".git").mkdir()  # repository boundary for ignore-file discovery
    # Same first 100,000 rows as bench/apps/run.py.
    with (work / "large").open("wb") as large, (work / "log").open("wb") as log:
        for i in range(1_600_000):
            state = "timeout" if i % 113 == 0 else "complete"
            line = f"event {i % 97} {state} record-{i:06d}\n".encode()
            large.write(line)
            if i < 100_000:
                log.write(line)
    return tree


def sample(tool, args, cwd, env):
    start = time.perf_counter_ns()
    proc = subprocess.run([tool, *args], cwd=cwd, env=env, stdin=subprocess.DEVNULL,
                          capture_output=True, timeout=60)
    elapsed = time.perf_counter_ns() - start
    if proc.stderr or proc.returncode not in (0, 1):
        raise RuntimeError((tool, args, proc.returncode, proc.stderr[:500]))
    output = proc.stdout
    if args[-1] == ".":
        # Directory order is unspecified. Compare whole LF records with multiplicity.
        output = b"\n".join(sorted(output.split(b"\n")))
    return elapsed, (proc.returncode, output)


def measure(work, runs, rev, local, baseline=None):
    rg = shutil.which("rg")
    if not rg:
        raise SystemExit("Install ripgrep on PATH first")
    rev = run("git", "rev-parse", "--verify", "--end-of-options", rev + "^{commit}")
    tree = prepare(work, rev, local)
    env = dict(os.environ, LC_ALL="C", HOME=str(work), XDG_CONFIG_HOME=str(work))
    env.pop("RIPGREP_CONFIG_PATH", None)
    tools = {"krg": work / "krg", "rg": Path(rg).resolve()}
    if baseline:
        baseline = run("git", "rev-parse", "--verify", "--end-of-options", baseline + "^{commit}")
        archive_tree(work / "source", baseline)
        build(work / "source", work, "previous")
        tools["previous"] = work / "previous"
    report = {
        "base": rev,
        "host": [platform.system(), platform.release(), platform.machine()],
        "tools": {k: run(v, "--version").splitlines()[0] for k, v in tools.items()},
        "clang": run("clang", "--version").splitlines()[0],
        "go": run("go", "version"),
        "input_bytes": {name: (work / name).stat().st_size for name in ("log", "large")},
        "runs": runs, "warmups": 2, "cases": {},
    }
    if baseline:
        report["baseline"] = baseline
    if local:
        app = ROOT / "tools/krg"
        inputs = [app / "kern.mod", *sorted(app.glob("*.kern")), ROOT / "selfhost/stage0.sha256"]
        report["local_inputs"] = {str(p.relative_to(ROOT)): hashlib.sha256(p.read_bytes()).hexdigest()
                                  for p in inputs}
    if platform.system() == "Darwin":
        report["cpu"] = run("sysctl", "-n", "machdep.cpu.brand_string")
    expected = {}
    # Rotate the starting tool and interleave workloads across rounds.
    keys = list(tools)
    for r in range(-report["warmups"], runs):
        for i, (name, args) in enumerate(CASES):
            cwd = tree if args[-1] == "." else work
            case = report["cases"].setdefault(name, {"args": args, "ns": {k: [] for k in keys}})
            first = (r + i) % len(keys)
            for key in keys[first:] + keys[:first]:
                elapsed, result = sample(tools[key], args, cwd, env)
                if result != expected.setdefault(name, result):
                    raise RuntimeError(f"{key} output or status mismatch for {name} in round {r}")
                if r >= 0:
                    case["ns"][key].append(elapsed)
    for name, case in report["cases"].items():
        code, data = expected[name]
        if code != (1 if name == "absent" else 0):
            raise RuntimeError(f"Unexpected exit status for {name}: {code}")
        case["status"] = code
        case["sha256"] = hashlib.sha256(data).hexdigest()
        case["results"] = int(data or b"0") if case["args"][-1] == "large" or name == "dense-regex" else data.count(b"\n")
        med = {k: statistics.median(v) for k, v in case["ns"].items()}
        case["median_ms"] = {k: round(v / 1e6, 3) for k, v in med.items()}
        case["krg_over_rg"] = round(med["krg"] / med["rg"], 3)
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--runs", type=int, default=20)
    parser.add_argument("--rev", default="HEAD", help="trusted Kern commit to build and search")
    parser.add_argument("--local", action="store_true",
                        help="build from the working tree, search the archive selected by --rev")
    parser.add_argument("--baseline", help="also build and time this trusted Kern commit")
    args = parser.parse_args()
    if args.runs < 1:
        parser.error("--runs must be positive")
    with tempfile.TemporaryDirectory() as tmp:
        print(json.dumps(measure(Path(tmp), args.runs, args.rev, args.local, args.baseline), indent=2))
