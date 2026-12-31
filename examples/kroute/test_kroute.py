#!/usr/bin/env python3
"""Tests of kroute, against debug and release builds and the interpreter.

    python3 examples/kroute/test_kroute.py

Builds the compiler of this checkout with go, or uses the one that the
environment variable KERN names. Everything is built in a temporary
directory. Needs Python 3.8 and, for the native builds, clang.
"""
import os
import pathlib
import random
import subprocess
import tempfile
import time
import unittest

HERE = pathlib.Path(__file__).resolve().parent
ROOT = HERE.parent.parent
SOURCE = HERE / "kroute.kern"
LAST = 10**9
PROGRAMS = {}
_tmp = None


def setUpModule():
    global _tmp
    _tmp = tempfile.TemporaryDirectory(prefix="kroute-test-")
    tmp = pathlib.Path(_tmp.name)
    kern = os.environ.get("KERN")
    if kern:
        kern = str(pathlib.Path(kern).resolve())
    else:
        kern = str(tmp / "kern")
        subprocess.run(["go", "build", "-o", kern, "./cmd/kern"], cwd=ROOT, check=True)
    for opt in ("debug", "release"):
        out = tmp / ("kroute-" + opt)
        subprocess.run([kern, "build", "--opt=" + opt, "-o", str(out), str(SOURCE)],
                       cwd=tmp, check=True, stdout=subprocess.DEVNULL)
        PROGRAMS[opt] = [str(out)]
    PROGRAMS["interpreter"] = [kern, "run", str(SOURCE)]


def tearDownModule():
    _tmp.cleanup()


def run(name, data, args=()):
    if isinstance(data, str):
        data = data.encode("ascii")
    return subprocess.run(PROGRAMS[name] + list(args), input=data,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120)


def oracle(services, queries):
    """The answers by rounds: early[s] after round k is the earliest
    arrival at s with at most k legs. Nothing is ordered by time, which is
    what makes it a check of the program's own method."""
    out = []
    for a, b, start in queries:
        if a == b:
            out.append("%d 0" % start)
            continue
        early, best, k = {a: start}, None, 0
        while True:
            k += 1
            after = dict(early)
            for f, t, dep, arr in services:
                if early.get(f, LAST + 1) <= dep and arr < after.get(t, LAST + 1):
                    after[t] = arr
            if after == early:
                break
            early = after
            if b in early and (best is None or early[b] < best[0]):
                best = (early[b], k)
        out.append("%d %d" % best if best else "NONE")
    return "".join(line + "\n" for line in out)


def text(services, queries, end="\n"):
    lines = ["T %s %s %d %d" % s for s in services] + ["Q %s %s %d" % q for q in queries]
    return end.join(lines) + end


ANSWERS = {
    "direct": ("T A B 5 10\nQ A B 0\n", "10 1\n"),
    "no services": ("Q A B 0\nQ A A 7\n", "NONE\n7 0\n"),
    "exact connection": ("T A B 5 10\nT B C 10 20\nQ A C 5\n", "20 2\n"),
    "missed by one": ("T A B 5 11\nT B C 10 20\nQ A C 5\n", "NONE\n"),
    "left already": ("T A B 5 10\nQ A B 6\nQ A B 5\n", "NONE\n10 1\n"),
    "directed": ("T A B 5 10\nQ B A 0\n", "NONE\n"),
    "earliest beats fewest": ("T A C 0 20\nT A B 0 5\nT B C 5 19\nQ A C 0\n", "19 2\n"),
    "fewest breaks a tie": ("T A B 0 5\nT B C 5 20\nT A C 1 20\nQ A C 0\n", "20 1\n"),
    # B is reached at 4 with two legs and at 6 with one, which is the better
    # place to be for the service at 6, and too late for the one at 5
    "later with fewer legs": ("T A X 0 2\nT X B 2 4\nT A B 0 6\nT B C 6 9\nT B D 5 9\n"
                              "Q A C 0\nQ A D 0\nQ A B 0\n", "9 2\n9 3\n4 2\n"),
    "arbitrary order": ("T C D 30 40\nT B C 20 30\nT A B 10 20\nQ A D 10\n", "40 3\n"),
    "duplicate services": ("T A B 1 2\nT A B 1 2\nT B C 2 3\nT B C 2 3\nQ A C 0\n", "3 2\n"),
    "service to itself": ("T A A 1 5\nT A B 5 6\nQ A B 0\nQ A A 3\n", "6 1\n3 0\n"),
    "cycle": ("T A B 1 2\nT B A 2 3\nT A C 3 4\nQ A C 0\nQ B C 0\n", "4 1\n4 2\n"),
    "unknown stations": ("T A B 1 2\nQ A Z 0\nQ Z B 0\nQ Z Y 0\nQ Z Z 9\n", "NONE\nNONE\nNONE\n9 0\n"),
    "case matters": ("T a B 1 2\nQ A B 0\nQ a B 0\n", "NONE\n2 1\n"),
    "limits of time": ("T A B 0 1000000000\nQ A B 0\nQ A A 1000000000\nQ B A 1000000000\n",
                       "1000000000 1\n1000000000 0\nNONE\n"),
    "longest names": ("T %s %s 1 2\nQ %s %s 0\n" % (("a" * 32, "a" * 31 + "_") * 2), "2 1\n"),
    "names like records": ("T T Q 1 2\nQ T Q 0\n", "2 1\n"),
    "names of digits": ("T 1 01 1 2\nQ 1 01 0\nQ 1 1 0\n", "2 1\n0 0\n"),
    "leading zeros": ("T A B 01 %s2\nQ A B 000\n" % ("0" * 40), "2 1\n"),
    "crlf": ("T A B 1 2\r\n\r\nQ A B 0\r\n", "2 1\n"),
    "no final newline": ("T A B 1 2\nQ A B 0", "2 1\n"),
    "carriage return at the end": ("T A B 1 2\r\nQ A B 0\r", "2 1\n"),
    "blank lines and spacing": ("\n \t \n  T\tA  B 1 \t 2  \n\n\v\f\nQ A B 0\n\n", "2 1\n"),
}

ERRORS = {
    "empty": "",
    "blank": "\n \r\n\t\n",
    "no query": "T A B 1 2\n",
    "service after query": "Q A B 0\nT A B 1 2\n",
    "error after good queries": "T A B 1 2\nQ A B 0\nQ A B x\n",
    "unknown record": "X A B 1\nQ A B 0\n",
    "lower case record": "q A B 0\n",
    "joined record": "TA B 1 2\nQ A B 0\n",
    "service too short": "T A B 1\nQ A B 0\n",
    "service too long": "T A B 1 2 3\nQ A B 0\n",
    "query too short": "Q A B\n",
    "query too long": "Q A B 0 0\n",
    "record alone": "Q\n",
    "equal times": "T A B 2 2\nQ A B 0\n",
    "backwards": "T A B 3 2\nQ A B 0\n",
    "depart too late": "T A B 1000000001 1000000002\nQ A B 0\n",
    "arrive too late": "T A B 1 1000000001\nQ A B 0\n",
    "start too late": "Q A B 1000000001\n",
    "start too late, same station": "Q A A 1000000001\n",
    "wraps 64 bits": "Q A B 18446744073709551616\n",
    "huge": "Q A B " + "9" * 500 + "\n",
    "negative": "Q A B -1\n",
    "plus": "Q A B +1\n",
    "fraction": "Q A B 1.0\n",
    "hexadecimal": "Q A B 0x1\n",
    "underscore in number": "Q A B 1_0\n",
    "name too long": "Q %s B 0\n" % ("a" * 33),
    "bad name in service": "T A B-C 1 2\nQ A B 0\n",
    "bad name from": "Q A. B 0\n",
    "bad name to": "Q A B@ 0\n",
    "neighbours of the letters": "Q A [ 0\n",
    "nul": b"Q A B 0\0\n",
    "nul in a name": b"Q A\0 B 0\n",
    "not ascii": "Q Å B 0\n".encode("utf-8"),
    "no-break space": b"Q A B\xa00\n",
    "byte order mark": b"\xef\xbb\xbfQ A B 0\n",
}


class Kroute(unittest.TestCase):
    def answers(self, name, data, want):
        r = run(name, data)
        self.assertEqual((r.returncode, r.stdout.decode(), r.stderr), (0, want, b""))

    def test_answers(self):
        for name in PROGRAMS:
            for case, (data, want) in ANSWERS.items():
                with self.subTest(program=name, case=case):
                    self.answers(name, data, want)

    def test_errors(self):
        for name in PROGRAMS:
            for case, data in ERRORS.items():
                with self.subTest(program=name, case=case):
                    r = run(name, data)
                    # 1 exactly: a trap or a signal is not a diagnosis
                    self.assertEqual((r.returncode, r.stdout), (1, b""))
                    self.assertRegex(r.stderr, rb"\Akroute: (line \d+: [^\n]+|the input ends without a query)\n\Z")

    def test_error_line(self):
        for name in PROGRAMS:
            r = run(name, "\r\nT A B 1 2\n\nT A B 2 1\nQ A B 0\n")
            self.assertEqual(r.stderr, b"kroute: line 4: a service arrives later than it departs\n")

    def test_arguments(self):
        for name in ("debug", "release"):
            r = run(name, "Q A B 0\n", ["file"])
            self.assertEqual((r.returncode, r.stdout), (2, b""))

    def test_unwritable_output(self):
        for name in ("debug", "release"):
            with open(os.devnull, "rb") as out:  # open for reading only
                r = subprocess.run(PROGRAMS[name], input=b"Q A B 0\n", stdout=out,
                                   stderr=subprocess.PIPE, timeout=60)
            self.assertEqual((r.returncode, r.stderr),
                             (1, b"kroute: standard input or output failed\n"))

    def test_random(self):
        """Small dense timetables, where ties and exact connections abound."""
        rng = random.Random(20261231)
        for i in range(400):
            names = ["S%d" % n for n in range(rng.randint(2, 9))]
            horizon = rng.choice([6, 12, 40])
            services = []
            for _ in range(rng.randint(0, 45)):
                dep = rng.randint(0, horizon - 1)
                services.append((rng.choice(names), rng.choice(names), dep,
                                 rng.randint(dep + 1, min(horizon, dep + 5))))
            queries = [(rng.choice(names), rng.choice(names + ["Z"]), rng.randint(0, horizon))
                       for _ in range(12)]
            data = text(services, queries, rng.choice(["\n", "\r\n"]))
            want = oracle(services, queries)
            for name in PROGRAMS if i % 10 == 0 else ("debug", "release"):
                with self.subTest(program=name, i=i):
                    self.answers(name, data, want)

    def test_large(self):
        """The stated size, twice over in services, against the oracle."""
        rng = random.Random(7)
        names = ["station_%04d" % n for n in range(1000)]
        services = []
        for _ in range(20000):
            dep = rng.randint(0, 5000)
            services.append((rng.choice(names), rng.choice(names), dep, dep + rng.randint(1, 300)))
        queries = [(rng.choice(names), rng.choice(names), rng.randint(0, 4500)) for _ in range(100)]
        data, want = text(services, queries), oracle(services, queries)
        self.assertIn("NONE", want)
        for name in ("debug", "release"):
            with self.subTest(program=name):
                began = time.monotonic()
                self.answers(name, data, want)
                self.assertLess(time.monotonic() - began, 20)

    def test_long_chain(self):
        """10,000 legs, given backwards, at one-minute connections."""
        n = 10000
        services = [("c%d" % i, "c%d" % (i + 1), i, i + 1) for i in reversed(range(n))]
        data = text(services, [("c0", "c%d" % n, 0)] * 100)
        for name in ("debug", "release"):
            with self.subTest(program=name):
                self.answers(name, data, "%d %d\n" % (n, n) * 100)


if __name__ == "__main__":
    unittest.main()
