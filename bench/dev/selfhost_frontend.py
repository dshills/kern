"""Compare two Kern compilers on identical sources without linking or running Clang."""
import argparse
import csv
import os
from pathlib import Path
import statistics
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
WORKLOADS = {
    "self": ["check", "--human", "selfhost/main.kern"],
    "emit": ["emit-llvm", "--std", "std", "--release", "--trim-paths", "selfhost/main.kern"],
    "tiny": ["check", "--human", "examples/selfhost_ir/main.kern"],
}


def measure(compilers, rounds, writer, name, args):
    env = dict(os.environ, KERN_ROOT=str(ROOT))
    # Compare outputs once before timing. Avoid timing our own pipe reads
    # or retaining a copy of the compiler's LLVM on every repetition.
    before, after = [subprocess.check_output([c, *args], cwd=ROOT, env=env) for c in compilers]
    if before != after or (name == "emit" and not after):
        raise SystemExit(f"{name}: output mismatch or missing LLVM")
    samples = [[], []]
    commands = [[c, *args] for c in compilers]
    for i in range(1, rounds + 1):
        for index in ((1, 0) if i % 2 else (0, 1)):
            start = time.perf_counter_ns()
            subprocess.run(commands[index], cwd=ROOT, env=env, stdout=subprocess.DEVNULL, check=True)
            samples[index].append(time.perf_counter_ns() - start)
        writer.writerow([name, i, samples[0][-1], samples[1][-1]])
    a, b = [statistics.median(x) / 1e6 for x in samples]
    print(f"{name} median {a:.2f} ms -> {b:.2f} ms ({(b/a-1)*100:+.1f}%)", file=sys.stderr)


def signatures(compilers, rounds, writer, count):
    """Scale the number of unrelated bounds while keeping each signature small."""
    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp) / "main.kern"
        for name, element in (("generic", "T"), ("concrete", "usize")):
            path.write_text("module bench\nfunc main() {}\n" + "".join(
                f"func f{i}[T: Copy](x: view[Vec[{element}]]) -> usize {{ return x.len() }}\n"
                for i in range(count)
            ))
            measure(compilers, rounds, writer, f"signatures-{name}-{count}",
                    ["check", "--human", str(path)])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--before", type=Path, required=True)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--rounds", type=int, default=15)
    parser.add_argument("--signatures", type=int, default=0, metavar="N",
                        help="also check generated modules with N generic functions")
    args = parser.parse_args()
    if args.rounds < 1:
        parser.error("--rounds must be positive")
    if args.signatures < 0:
        parser.error("--signatures must be nonnegative")
    compilers = [args.before.resolve(), args.compiler.resolve()]
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["workload", "round", "before_ns", "after_ns"])
    for name, command in WORKLOADS.items():
        measure(compilers, args.rounds, writer, name, command)
    if args.signatures:
        signatures(compilers, args.rounds, writer, args.signatures)


if __name__ == "__main__":
    main()
