"""Compare warm edits across the compiler's own test functions.

    python3 bench/dev/distributed_edits.py --baseline /path/to/before --compiler /path/to/after

Two dev sessions see identical bytes in a disposable selfhost copy. The
first request runs every test and is reported separately. Each warm pair
adds expect(true) to one test and restores the original bytes. The default
stride is max(1, test count // 24) in file and source order. No --run
filter is used. Set KERN_LLVM_WORKER and KERN_DEV_LINKER to require the
warm toolchain, or pass --engine jit --runner PATH on Apple silicon.
"""
import argparse
from contextlib import ExitStack
from pathlib import Path
import re
import shutil
import statistics
import tempfile

from structural_edits import ROOT, Session, comparable


def discover(root):
    """Scan the copied tree, including the materialized syntax symlink."""
    found = []
    for path in sorted(root.rglob("*_test.kern")):
        data = path.read_bytes()
        module = re.search(rb"^module (\w+)\r?$", data, re.MULTILINE)
        if not module:
            raise ValueError(f"missing module in {path}")
        for match in re.finditer(rb"^func (test_\w+)\(\) \{", data, re.MULTILINE):
            name = module[1].decode() + "." + match[1].decode()
            found.append((path.relative_to(root), match.end(), name))
    return found


def spread(tests, count):
    if not tests:
        raise ValueError("no selfhost tests found")
    if count is None:
        return tests[::max(1, len(tests) // 24)]
    if not 1 <= count <= len(tests):
        raise ValueError(f"expected 1 to {len(tests)} samples, got {count}")
    if count == 1:
        return [tests[len(tests) // 2]]
    return [tests[i * (len(tests) - 1) // (count - 1)] for i in range(count)]


def verify(reply, total, selected):
    result = reply["result"]
    if not reply["ok"] or reply["diagnostics"] or not result or "tests" not in result:
        raise RuntimeError(f"test request failed for {selected or 'full suite'}: {reply}")
    tests = result["tests"]
    ran = 1 if selected else total
    if (tests["pass"] != ran
            or any(tests[key] for key in ("fail", "timeout", "skipped", "mismatch"))
            or result.get("omitted", 0) != total - ran):
        raise RuntimeError(f"expected {ran}/{total} passing tests for {selected or 'full suite'}: {reply}")
    if selected:
        info = result["selection"]
        reasons = info.get("reasons", {})
        if (info["mode"] != "affected" or set(reasons) != {selected}
                or reasons[selected]["reason"] != "changed"):
            raise RuntimeError(f"expected only {selected} to be selected: {info}")


def pair(sessions, total, selected, reverse):
    results = [None, None]
    for i in ((1, 0) if reverse else (0, 1)):
        results[i] = sessions[i].test()
        verify(results[i][1], total, selected)
    (before, a), (after, b) = results
    if comparable(a) != comparable(b):
        raise RuntimeError(f"replies differ for {selected or 'full suite'}: {a}\n{b}")
    return before, after


def report(label, pairs):
    before, after = map(statistics.median, zip(*pairs))
    wins = sum(b < a for a, b in pairs)
    print(f"{label:8} median {before:8.2f} -> {after:8.2f} ms  faster {wins}/{len(pairs)}")


def run(args):
    with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
        root = Path(tmp).resolve() / "selfhost"
        shutil.copytree(ROOT / "selfhost", root)
        tests = discover(root)
        sample = spread(tests, args.samples)
        print(f"engine={args.engine} suite={args.suite} tests={len(tests)} "
              f"samples={len(sample)} rounds={args.rounds}", flush=True)
        sessions = []
        for compiler in (args.baseline, args.compiler):
            session = Session(args, compiler.resolve(), root)
            stack.callback(session.close)
            sessions.append(session)
        before, after = pair(sessions, len(tests), None, False)
        print(f"first request {before:.2f} -> {after:.2f} ms", flush=True)
        times = {"apply": [], "revert": []}
        for turn in range(args.rounds):
            for i, (path, at, name) in enumerate(sample):
                source = root / path
                original = source.read_bytes()
                changed = original[:at] + b" expect(true); " + original[at:]
                selected = name if args.suite == "affected" else None
                for phase, data in (("apply", changed), ("revert", original)):
                    source.write_bytes(data)
                    reverse = (i + turn + (phase == "revert")) % 2
                    before, after = pair(sessions, len(tests), selected, reverse)
                    times[phase].append((before, after))
                    if args.verbose:
                        print(f"{turn + 1} {phase} {path} {name} {before:.2f} -> {after:.2f} ms", flush=True)
        for phase, pairs in times.items():
            report(phase, pairs)
        report("combined", times["apply"] + times["revert"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--baseline", type=Path, required=True)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--engine", choices=("native", "jit"), default="native")
    parser.add_argument("--runner", type=Path, default=ROOT / "dist/bootstrap/kern-jit-runner")
    parser.add_argument("--suite", choices=("affected", "full"), default="affected")
    parser.add_argument("--samples", type=int, help="override the default stride with an exact sample count")
    parser.add_argument("--rounds", type=int, default=1)
    parser.add_argument("--verbose", action="store_true", help="print every test name and timing pair")
    args = parser.parse_args()
    args.runner = args.runner.resolve()
    if args.rounds < 1 or (args.samples is not None and args.samples < 1):
        parser.error("samples and rounds must be positive")
    run(args)
