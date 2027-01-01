"""Build the target Kern revision in scratch and time closest-point queries."""
import argparse
import hashlib
import json
from pathlib import Path
import platform
from statistics import median
import subprocess
import tempfile
import time

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
SIZES = [(16, 512), (64, 256), (256, 64)]


def compile_native(work, revision):
    archive = work / "src.tar"
    subprocess.run(["git", "archive", "-o", archive, revision, "cmd", "compiler",
                    "runtime", "std", "go.mod", "go.sum"], cwd=ROOT, check=True)
    subprocess.run(["tar", "xf", archive], cwd=work, check=True)
    source = work / "closest.kern"
    source.write_bytes((HERE / source.name).read_bytes())
    kern = work / "kern"
    binary = work / "closest"
    subprocess.run(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"],
                   cwd=work, check=True)
    subprocess.run([kern, "build", "--opt=release", "-o", binary, source],
                   cwd=work, check=True)
    return binary


def parse(output, n, count, rounds):
    lines = iter(output.splitlines())
    case = dict(triangles=2*n*n, queries=count, build_ns=[], near=[], far=[])

    def record(prefix, length):
        fields = next(lines, "").split()
        if fields[:len(prefix)] != prefix or len(fields) != len(prefix) + length:
            raise ValueError(f"expected {prefix}, got {fields}")
        times = list(map(int, fields[len(prefix):]))
        if any(t <= 0 for t in times):
            raise ValueError("nonpositive duration")
        return times

    for i in range(rounds):
        case["build_ns"].extend(record(["build", str(i)], 1))
    winner = 2*(n//2 - 1)*(n + 1)
    record(["verified", str(case["triangles"]), str(winner)], 0)
    case["tie_triangle"] = winner
    for kind in ("near", "far"):
        for i in range(rounds):
            scan, tree = record([kind, str(i)], 2)
            first = "tree" if (i % 2 == 0) == (kind == "far") else "scan"
            case[kind].append([first, scan, tree])
    record(["done"], 0)
    if list(lines):
        raise ValueError("extra records")
    return case


def table(report):
    print("| Triangles | Build ms | Points | Scan µs | BVH µs | Scan/BVH |")
    print("| ---: | ---: | :--- | ---: | ---: | ---: |")
    for case in report["cases"]:
        build = median(case["build_ns"]) / 1e6
        for kind in ("near", "far"):
            pairs = case[kind]
            scan, tree = (median(p[i] for p in pairs) / case["queries"] / 1000
                          for i in (1, 2))
            ratio = median(s / t for _, s, t in pairs)
            print(f"| {case['triangles']:,} | {build:.3f} | {kind} | "
                  f"{scan:.3f} | {tree:.3f} | {ratio:.1f}× |")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--show", type=Path)
    parser.add_argument("-o", type=Path)
    args = parser.parse_args()
    if args.show:
        table(json.loads(args.show.read_text()))
        return
    sizes, rounds = ([(8, 32), (16, 32)], 2) if args.smoke else (SIZES, 6)
    cpu = platform.processor()
    if platform.system() == "Darwin":
        cpu = subprocess.check_output(["sysctl", "-n", "machdep.cpu.brand_string"], text=True).strip()
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    report = dict(revision=revision, platform=platform.platform(), cpu=cpu,
                  source_sha256=hashlib.sha256((HERE / "closest.kern").read_bytes()).hexdigest(),
                  cases=[])
    with tempfile.TemporaryDirectory() as directory:
        work = Path(directory)
        binary = compile_native(work, revision)
        for n, count in sizes:
            command = [binary, *map(str, (n, count, rounds, time.CLOCK_THREAD_CPUTIME_ID))]
            output = subprocess.check_output(command, cwd=work, text=True)
            report["cases"].append(parse(output, n, count, rounds))
    table(report)
    if args.o:
        args.o.write_text(json.dumps(report, indent=2) + "\n")


if __name__ == "__main__":
    main()
