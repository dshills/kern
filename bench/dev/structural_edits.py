"""Compare two compilers on edits that add, remove or reshape declarations.

Every edit is applied and then reverted in two warm `dev --stdio`
sessions, one per compiler. Order alternates and each pair starts from the
same bytes. Replies must agree on diagnostics, selected tests, verdicts and
trap locations after dropping times and cache counts. --clean also compares
the candidate with a new session on the first measured apply and revert.
Set KERN_LLVM_WORKER and KERN_DEV_LINKER to use the warm toolchain.
Use --engine jit with --runner on Apple silicon.
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import statistics
import subprocess
import tempfile
import time

from jit_tests import KRG_ANCHOR, ROOT, normal
from realworld import require_worker_emission

LENGTH = "    m := len(needle)\n    if m == 0usize"
LOWER = "func ascii_lower(b: u8) -> u8 {\n"
MASK = "    return zero_lanes(((head ^ a)"
LETTER = "func next_letter(name: view[]u8, at: usize) -> usize {\n"
PAIR = "func pair_mask(head: u64, tail: u64, a: u64, b: u64, mask: u64) -> u64 {\n    return zero_lanes(((head ^ a) | (tail ^ b)) & mask)\n}\n"


def swap(text, *pairs):
    for old, new in pairs:
        if text.count(old) != 1:
            raise RuntimeError(f"expected one {old!r}, found {text.count(old)}")
        text = text.replace(old, new)
    return text


def unpair(text, n):
    """Delete a function in the middle of the file and expand its calls."""
    text = swap(text, (PAIR, ""))
    parts = text.split("pair_mask(")
    for i in range(1, len(parts)):
        args, rest = parts[i].split(", a, b, mask)", 1)
        head, tail = args.split("), ")
        parts[i] = f"zero_lanes((({head}) ^ a) | ({tail} ^ b)) & mask)" + rest
    return "".join(parts)


def live_field(text, n):
    """Move the regex and boundary flags used by accepts() and first()."""
    return swap(text,
                ("struct Pattern {", "struct Pattern {\n    extra: u64"),
                ("Pattern { re: re,", f"Pattern {{ extra: {n}u64, re: re,"))


# Name, project, file and edit. The number makes each round's text unique.
EDITS = {
    "stream-limit": ("stream-log", "main.kern", lambda t, n: swap(t, (
        "if line.too_long() { return None }",
        f"if line.too_long() || len(line.text()) > {n}usize {{ return None }}"))),
    "kload-add": ("kload", "kload.kern", lambda t, n: swap(t, (
        "    lo := wrapping_add(a.lo, b.lo)",
        f"    if b.hi == 0u64 && b.lo <= {n}u64 && a.lo <= 18446744073709551615u64 - {n}u64 {{\n"
        "        return U128 { hi: a.hi, lo: a.lo + b.lo }\n"
        "    }\n    lo := wrapping_add(a.lo, b.lo)"))),
    "live-field": ("krg", "pattern.kern", live_field),
    "body": ("krg", "literal.kern", lambda t, n: swap(t, (KRG_ANCHOR, f"    if u64(b) == {n}u64 {{ return 0u8 }}\n" + KRG_ANCHOR))),
    "body-2": ("krg", "literal.kern", lambda t, n: swap(t, (MASK, f"    if head == {n}00000000000007u64 {{ return 0u64 }}\n{MASK}"))),
    "fail": ("krg", "literal.kern", lambda t, n: swap(t, (KRG_ANCHOR, KRG_ANCHOR.replace("b | 32u8", f"b | truncate[u8]({n}u64 - {n}u64)")))),
    "helper": ("krg", "literal.kern", lambda t, n: swap(t, (LOWER, f"func odd_case(b: u8) -> bool {{ return u64(b) == {n}u64 }}\n\n{LOWER}    if odd_case(b) {{ return 0u8 }}\n"))),
    "delete": ("krg", "literal.kern", unpair),
    "generic": ("krg", "literal.kern", lambda t, n: swap(t, (LENGTH, f"    seen := Vec[u16].new()\n    seen.push({n % 60000}u16)\n    m := len(needle) + seen.len() - 1usize\n    if m == 0usize"))),
    "record": ("krg", "literal.kern", lambda t, n: swap(t, (KRG_ANCHOR, f"    p := Outer {{ inner: Inner {{ a: u64(b) }}, c: {n}u64 }}\n    if p.c == 0u64 {{ return 0u8 }}\n{KRG_ANCHOR}\n}}\n\nstruct Inner {{ a: u64 }}\nstruct Outer {{ inner: Inner; c: u64"))),
    "field": ("krg", "scan.kern", lambda t, n: swap(t, ("    newline: bool\n}\n", "    newline: bool\n    extra: u64\n}\n"), ("    return Page {\n", f"    return Page {{\n        extra: {n}u64,\n"))),
    "closure": ("krg", "literal.kern", lambda t, n: swap(t, (LENGTH, f"    if apply_one(|x| x + {n}usize) == 0usize {{ return None }}\n{LENGTH}")) + "\nfunc apply_one(f: closure(usize) -> usize) -> usize { return f(1usize) }\n"),
    "new-test": ("krg", "literal_test.kern", lambda t, n: swap(t, ("func test_literal_edges()", f"func test_lower_{n}() {{ expect(ascii_lower(65u8) == 97u8) }}\n\nfunc test_literal_edges()"))),
    "invalid": ("krg", "literal.kern", lambda t, n: swap(t, (LOWER, f"func odd_case(b: u8) -> bool {{ return {n}u64 }}\n\n{LOWER}"))),
    "forge-helper": ("forge", "graph_test.kern", lambda t, n: t + f"\nfunc spare_rule(n: usize) -> bool {{ return n == {n}usize }}\nfunc test_spare() {{ expect(!spare_rule(1usize)) }}\n"),
    "forge-record": ("forge", "graph_test.kern", lambda t, n: t + f"\nstruct Spare {{ a: Vec[u16]; n: u64 }}\nfunc spare() -> Spare {{ return Spare {{ a: Vec[u16].new(), n: {n}u64 }} }}\nfunc test_spare() {{ s := spare(); expect(s.a.len() == 0usize && s.n == {n}u64) }}\n"),
    # Unlike the edits to suggest.kern, change the test selected by FILTERS.
    "self-literal": ("selfhost", "main_test.kern", lambda t, n: swap(t,
        (r'module a\n$\n', rf'module m{n}\n$\n'),
        ("9:10 unexpected character", f"{9 + len(str(n))}:{10 + len(str(n))} unexpected character"))),
    "self-live": ("selfhost", "main_test.kern", lambda t, n: swap(t, (
        "func test_bad_lexeme() {\n    input := Vec[u8].new()\n",
        f"func test_bad_lexeme() {{\n    input := Vec[u8].new()\n    expect(input.len() < {n}usize)\n"))),
    "self-body": ("selfhost", "resolve/suggest.kern", lambda t, n: swap(t, (LETTER, f"{LETTER}    if at == {n}00000usize {{ return at }}\n"))),
    "self-helper": ("selfhost", "resolve/suggest.kern", lambda t, n: t + f"\nfunc spare_rule(n: usize) -> bool {{ return n == {n}usize }}\n"),
    "self-generic": ("selfhost", "resolve/suggest.kern", lambda t, n: t + f"\nstruct Spare {{ a: Vec[[3]u16]; n: u64 }}\nfunc spare() -> Spare {{ return Spare {{ a: Vec[[3]u16].new(), n: {n}u64 }} }}\n"),
}
BROKEN = {"fail", "invalid"}
PROJECTS = {"krg": ROOT / "tools/krg", "forge": ROOT / "tools/forge", "selfhost": ROOT / "selfhost",
            "stream-log": ROOT / "examples/stream-log", "kload": ROOT / "examples/kload"}
# A single test keeps the compiler's own suite from hiding the build.
FILTERS = {"selfhost": ["--run=^front.test_bad_lexeme$"]}


def verify_workers(reply, llvm, linker, project="project"):
    """A configured worker can fail and silently fall back to Clang."""
    result = reply["result"]
    objects = result.get("objects")
    if objects is None:
        if (llvm or linker) and not (reply["diagnostics"] or result.get("binary_reused")):
            raise RuntimeError("missing object counts for worker build")
        return
    if llvm:
        require_worker_emission(objects, "structural edit", project)
    if linker and not objects.get("fast_link"):
        raise RuntimeError(f"link worker fell back: {objects}")


def selection_flags(project, suite):
    if suite == "full":
        return []
    filters = FILTERS.get(project, []) if suite == "focused" else []
    return ["--affected", "--explain", *filters]


class Session:
    def __init__(self, args, compiler, project):
        env = dict(os.environ, KERN_ROOT=str(ROOT))
        self.llvm = bool(env.get("KERN_LLVM_WORKER"))
        self.project = project.name
        self.linker = args.engine == "native" and bool(env.get("KERN_DEV_LINKER"))
        if args.engine == "jit":
            env.update(KERN_DEV_JIT=str(args.runner), KERN_DEV_JIT_PREWARM="1")
        flags = selection_flags(project.name, getattr(args, "suite", "focused"))
        self.proc = subprocess.Popen([compiler, "dev", "--stdio", *flags, f"--engine={args.engine}"],
                                     cwd=project, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE)

    def test(self):
        start = time.perf_counter_ns()
        self.proc.stdin.write(b"test\n")
        self.proc.stdin.flush()
        reply = json.loads(self.proc.stdout.readline())
        elapsed = (time.perf_counter_ns() - start) / 1e6
        verify_workers(reply, self.llvm, self.linker, self.project)
        return elapsed, reply

    def close(self):
        self.proc.stdin.close()
        if self.proc.wait(timeout=20):
            raise RuntimeError("dev session failed")


def comparable(reply):
    # Reusing the executable can replace an object lookup. Still compare
    # the complete test selection, including omissions and explanations.
    result = normal(reply)
    result["result"].pop("binary_reused", None)
    return result


def cache_summary(samples):
    reused = samples.count("binary")
    counts = [s for s in samples if isinstance(s, tuple)]
    text = "n/a"
    if counts:
        hits, units = zip(*counts)
        text = f"{statistics.median(hits):g}/{statistics.median(units):g}"
    if reused:
        text = (text + " " if counts else "") + f"binary {reused}/{len(samples)}"
    return text


def verdict(reply):
    """What a clean build must agree on. A new session selects every test."""
    result = reply["result"]
    return reply["ok"], reply["diagnostics"], normal(result.get("failures", []))


def run(args, project, names):
    compilers = [args.baseline, args.compiler]
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp).resolve() / project
        shutil.copytree(PROJECTS[project], root)
        sessions = [Session(args, c, root) for c in compilers]
        counts = []
        for s in sessions:
            start = s.test()[1]
            if not start["ok"]:
                raise RuntimeError(f"{project} does not pass before any edit")
            counts.append(start["result"]["tests"]["pass"])
        if counts[0] == 0 or counts[0] != counts[1]:
            raise RuntimeError(f"{project}: inconsistent initial test counts {counts}")
        for name in names:
            _, file, change = EDITS[name]
            source = root / file
            old = source.read_text()
            times, hits = {"apply": ([], []), "revert": ([], [])}, {"apply": ([], []), "revert": ([], [])}
            totals = {}
            for i in range(args.rounds + 1):
                for phase, text in ("apply", change(old, 1000 + i)), ("revert", old):
                    source.write_text(text)
                    replies = [None, None]
                    for k in (0, 1) if i % 2 else (1, 0):
                        ms, replies[k] = sessions[k].test()
                        if i:
                            times[phase][k].append(ms)
                            result = replies[k]["result"]
                            obj = result.get("objects")
                            sample = (obj["hits"], obj["units"]) if obj else None
                            hits[phase][k].append("binary" if result.get("binary_reused") else sample)
                    if comparable(replies[0]) != comparable(replies[1]):
                        raise RuntimeError(f"{name} {phase}: replies differ\n{replies[0]}\n{replies[1]}")
                    if replies[1]["ok"] == (phase == "apply" and name in BROKEN):
                        raise RuntimeError(f"{name} {phase}: unexpected verdict\n{replies[1]}")
                    result = replies[1]["result"]
                    tests = result.get("tests", {})
                    ran = tests.get("pass", 0) + tests.get("fail", 0)
                    if name == "invalid" and phase == "apply":
                        if not replies[1]["diagnostics"] or ran:
                            raise RuntimeError(f"{name}: expected a compiler diagnostic")
                    else:
                        extra = phase == "apply" and name in ("new-test", "forge-helper", "forge-record")
                        if (ran + result.get("omitted", 0) != counts[0] + extra or tests["timeout"]
                                or tests["mismatch"] or tests["skipped"]
                                or bool(tests["fail"]) != (phase == "apply" and name == "fail")):
                            raise RuntimeError(f"{name} {phase}: unexpected test counts {result}")
                    totals[phase] = ran
                    if args.clean and i == 1:
                        fresh = Session(args, args.compiler, root)
                        cold = fresh.test()[1]
                        fresh.close()
                        if verdict(cold) != verdict(replies[1]):
                            raise RuntimeError(f"{name} {phase}: clean build differs\n{cold}\n{replies[1]}")
            for phase in times:
                ran = totals[phase]
                a, b = times[phase]
                wins = sum(y < x for x, y in zip(a, b))
                x, y = (cache_summary(h) for h in hits[phase])
                print(f"{name:13} {phase:7} {statistics.median(a):8.2f} {statistics.median(b):8.2f} ms  faster {wins:2}/{len(a)}"
                      f"  hits {x} -> {y}  tests {ran}", flush=True)
        for s in sessions:
            s.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--baseline", type=Path, required=True, help="reference compiler")
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--engine", choices=("native", "jit"), default="native")
    parser.add_argument("--suite", choices=("focused", "affected", "full"), default="focused",
                        help="focused filters selfhost to one test before selection (default), "
                             "affected selects from all tests, full executes every test")
    parser.add_argument("--runner", type=Path, default=ROOT / "dist/bootstrap/kern-jit-runner")
    parser.add_argument("--edits", nargs="+", choices=EDITS, default=list(EDITS))
    parser.add_argument("--rounds", type=int, default=8)
    parser.add_argument("--clean", action="store_true", help="also compare with a new session")
    args = parser.parse_args()
    if args.rounds < 1:
        parser.error("rounds must be positive")
    args.baseline, args.compiler, args.runner = (p.resolve() for p in (args.baseline, args.compiler, args.runner))
    print(f"engine={args.engine} suite={args.suite}", flush=True)
    for project in PROJECTS:
        names = [n for n in args.edits if EDITS[n][0] == project]
        if names:
            run(args, project, names)
