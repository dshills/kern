"""Compare two compilers on warm checks after different kinds of edits.

Both sessions stay open on separate copies of a project and receive the
same edits. Diagnostics must match each other on every request.
"""
import argparse
import csv
import json
import os
from pathlib import Path
import shutil
import statistics
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
PROJECTS = {
    "krg": ("tools/krg", "scan.kern", "func "),
    "forge": ("tools/forge", "execute.kern", "func "),
    "kcache": ("examples/kcache", "kcache.kern", "func "),
    "selfhost": ("selfhost", "resolve/dev.kern", "func run_dev("),
}


# Existing sibling files in the same module, in both declaration orders.
SIBLINGS = {"krg": "events.kern", "forge": "graph.kern", "selfhost": "resolve/walk.kern"}


def edits(source, marker):
    at = source.index("\n" + marker) + 1
    body = source.index("{\n", at) + 2
    insert = lambda pos, text: source[:pos] + text + source[pos:]

    def helper(i, result="n + 1usize"):
        declaration = f"func probe_{i}(n: usize) -> usize {{ return {result} }}\n\n"
        call = f"    probe := probe_{i}({i}usize)\n"
        return source[:at] + declaration + source[at:body] + call + source[body:]

    return {
        "helper": (True, helper),
        "comment": (True, lambda i: insert(at, f"// Note {i}.\n")),
        "syntax": (False, lambda i: insert(body, f"    probe := := {i}usize\n")),
        "body": (True, lambda i: insert(body, f"    probe := {i}usize\n")),
        "local_type": (True, lambda i: insert(body, f"    var probe: [{i}]u8 = zero()\n")),
        "function": (True, lambda i: insert(at, f"func probe_{i}() {{}}\n\n")),
    }


class Session:
    def __init__(self, compiler, project, filename, directory):
        self.root = shutil.copytree(ROOT / project, directory)
        self.path = self.root / filename
        args = [] if (self.root / "kern.mod").exists() else [filename]
        self.proc = subprocess.Popen([compiler, "dev", "--stdio", *args], cwd=self.root,
                                     env=dict(os.environ, KERN_ROOT=str(ROOT)),
                                     stdin=subprocess.PIPE, stdout=subprocess.PIPE)

    def check(self, source, sibling=None):
        if sibling:
            source, declaration_file = source
            (self.root / sibling).write_text(declaration_file)
        self.path.write_text(source)
        start = time.perf_counter_ns()
        self.proc.stdin.write(b"check\n")
        self.proc.stdin.flush()
        line = self.proc.stdout.readline()
        elapsed = time.perf_counter_ns() - start
        reply = json.loads(line)
        return elapsed, reply["ok"], reply["diagnostics"]

    def close(self):
        self.proc.stdin.close()
        if self.proc.wait(timeout=10) != 0:
            raise SystemExit("dev session failed")


def helper_sequence(sessions, original, marker, rounds, writer, name, sibling):
    """Measure subsequent edits too, so deferring work isn't a free win."""
    if sibling:
        target = (sessions[0].root / sibling).read_text()
        body = original.index("{\n", original.index("\n" + marker)) + 2

        def add(i, result="n + 1usize"):
            call = f"    arg := {i}usize\n    probe := probe_{i}(arg, arg)\n"
            decl = f"\nfunc probe_{i}[T](x: view[T], n: usize) -> usize {{ return {result} }}\n"
            return original[:body] + call + original[body:], target + decl

        undo = original, target
    else:
        add = edits(original, marker)["helper"][1]
        undo = original
    samples = {}
    for i in range(-2, rounds):
        added = add(i + 100)
        modified = add(i + 100, "n + 2usize")
        broken = add(i + 100, "false")
        total = [0, 0]
        for step, source in (("extract", added), ("repeat", added), ("modify", modified),
                             ("error", broken), ("repair", modified), ("undo", undo)):
            pair = [0, 0]
            replies = [None, None]
            for index in ((0, 1) if i % 2 else (1, 0)):
                pair[index], *replies[index] = sessions[index].check(source, sibling)
                total[index] += pair[index]
            if replies[0] != replies[1] or replies[0][0] != (step != "error"):
                raise SystemExit(f"{name} {step}: unexpected replies {replies}")
            if i >= 0:
                samples.setdefault(step, []).append(pair)
                writer.writerow([name, step, i, *pair])
        if i >= 0:
            samples.setdefault("sequence", []).append(total)
            writer.writerow([name, "sequence", i, *total])
    for step, pairs in samples.items():
        before, after = (statistics.median(x) / 1e6 for x in zip(*pairs))
        wins = sum(b < a for a, b in pairs)
        print(f"{name:9} {step:9} {before:7.3f} -> {after:7.3f} ms, {wins}/{rounds} faster", file=sys.stderr)


def measure(compilers, rounds, writer, name, sequence=False, sibling=None):
    project, filename, marker = PROJECTS[name]
    with tempfile.TemporaryDirectory() as tmp:
        sessions = [Session(c, project, filename, Path(tmp) / str(i)) for i, c in enumerate(compilers)]
        original = sessions[0].path.read_text()
        for session in sessions:
            if not session.check(original)[1]:
                raise SystemExit(f"{name}: initial check failed")
        if sequence or sibling:
            helper_sequence(sessions, original, marker, rounds, writer, name, sibling)
        else:
            independent_edits(sessions, original, marker, rounds, writer, name)
        for session in sessions:
            session.close()


def independent_edits(sessions, original, marker, rounds, writer, name):
    for kind, (valid, edit) in edits(original, marker).items():
        samples = []
        for i in range(-2, rounds):
            pair = [0, 0]
            replies = [None, None]
            for source, ok in ((edit(i + 100), valid), (original, True)):
                for index in ((0, 1) if i % 2 else (1, 0)):
                    elapsed, *replies[index] = sessions[index].check(source)
                    if source != original:
                        pair[index] = elapsed
                if replies[0] != replies[1] or replies[0][0] != ok:
                    raise SystemExit(f"{name} {kind}: unexpected replies {replies}")
            if i >= 0:
                samples.append(pair)
                writer.writerow([name, kind, i, *pair])
        before, after = (statistics.median(x) / 1e6 for x in zip(*samples))
        wins = sum(b < a for a, b in samples)
        print(f"{name:9} {kind:9} {before:7.3f} -> {after:7.3f} ms, {wins}/{rounds} faster", file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--before", type=Path, required=True)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--projects", nargs="+", choices=PROJECTS)
    parser.add_argument("--rounds", type=int, default=30)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--split-helper", action="store_true",
                      help="run the sequence with a generic helper in an existing sibling file")
    mode.add_argument("--helper-sequence", action="store_true",
                      help="measure extraction, repeat, modification, error, repair and undo")
    args = parser.parse_args()
    if args.rounds < 1:
        parser.error("--rounds must be positive")
    projects = args.projects or (SIBLINGS if args.split_helper else PROJECTS)
    if args.split_helper and any(name not in SIBLINGS for name in projects):
        parser.error("--split-helper requires a multi-file project")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["project", "edit", "round", "before_ns", "after_ns"])
    for name in projects:
        measure([args.before.resolve(), args.compiler.resolve()], args.rounds, writer, name,
                args.helper_sequence, SIBLINGS[name] if args.split_helper else None)


if __name__ == "__main__":
    main()
