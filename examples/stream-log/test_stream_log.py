#!/usr/bin/env python3
"""Tests of stream-log's command line and JSON output, against debug and
release builds and the interpreter.

    python3 examples/stream-log/test_stream_log.py

Builds the compiler of this checkout with go, or uses the one that the
environment variable KERN names. Everything is built in a temporary
directory. Needs Python 3.8 and, for the native builds, clang.
"""
import ipaddress
import json
import os
import pathlib
import random
import subprocess
import sys
import tempfile
import threading
import time
import unittest

HERE = pathlib.Path(__file__).resolve().parent
ROOT = HERE.parent.parent
SOURCE = HERE / "main.kern"
USAGE = b"usage: stream-log [-l|--level debug|info|warn|error] [CIDR]\n"
PROGRAMS = {}
_tmp = None


def setUpModule():
    global _tmp
    _tmp = tempfile.TemporaryDirectory(prefix="stream-log-test-")
    tmp = pathlib.Path(_tmp.name)
    kern = os.environ.get("KERN")
    if kern:
        kern = str(pathlib.Path(kern).resolve())
    else:
        kern = str(tmp / "kern")
        subprocess.run(["go", "build", "-o", kern, "./cmd/kern"], cwd=ROOT, check=True)
    for opt in ("debug", "release"):
        binary = tmp / ("stream-log-" + opt)
        subprocess.run([kern, "build", "--opt=" + opt, "-o", str(binary), str(SOURCE)],
                       cwd=tmp, check=True, stdout=subprocess.DEVNULL)
        PROGRAMS[opt] = [str(binary)]
    PROGRAMS["interpreter"] = [kern, "run", str(SOURCE), "--"]


def tearDownModule():
    _tmp.cleanup()


def run(name, args, data=b""):
    return subprocess.run(PROGRAMS[name] + list(args), input=data,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120)


def record(level, msg, **fields):
    return {"level": level, "msg": msg, "fields": fields}


def summary(prefix, matched, skipped, invalid):
    return record("info", "summary", prefix=prefix, matched=matched, skipped=skipped, invalid=invalid)


class StreamLog(unittest.TestCase):
    def records(self, args, data, want):
        """Every program gives exactly these records, one per line."""
        for name in PROGRAMS:
            with self.subTest(program=name, args=args):
                r = run(name, args, data)
                self.assertEqual((r.returncode, r.stderr), (0, b""))
                self.assertTrue(r.stdout == b"" or r.stdout.endswith(b"\n"))
                got = [json.loads(line) for line in r.stdout.decode("utf-8").split("\n")[:-1]]
                self.assertEqual(got, want)

    def test_levels(self):
        data = b"10.1.2.3\n192.0.2.1\nnope\n"
        debug = [
            record("info", "match", line=1, ip="10.1.2.3", family="ipv4", prefix="10.0.0.0/8"),
            record("debug", "skip", line=2, ip="192.0.2.1", family="ipv4", prefix="10.0.0.0/8"),
            record("warn", "invalid", line=3, reason="not_an_address", input="nope"),
            summary("10.0.0.0/8", 1, 1, 1),
        ]
        info = [r for r in debug if r["level"] != "debug"]
        cidr = "10.9.9.9/8"  # host bits are cleared
        self.records([cidr], data, info)
        self.records(["--level", "debug", cidr], data, debug)
        self.records([cidr, "--level=info"], data, info)
        self.records([], data, info)  # the default prefix and level
        self.records(["-l", "debug"], data, debug)
        self.records(["-lwarn", cidr], data, [debug[2]])
        self.records(["-l", "error", "--", cidr], data, [])
        self.records(["-l", "error", "-l", "debug", cidr], data, debug)

    def test_families(self):
        self.records(["-l", "debug", "2001:DB8::/32"], b"2001:0db8:0:0::1\n10.0.0.1\n::ffff:10.0.0.1\n", [
            record("info", "match", line=1, ip="2001:db8::1", family="ipv6", prefix="2001:db8::/32"),
            record("debug", "skip", line=2, ip="10.0.0.1", family="ipv4", prefix="2001:db8::/32"),
            record("debug", "skip", line=3, ip="::ffff:10.0.0.1", family="ipv6", prefix="2001:db8::/32"),
            summary("2001:db8::/32", 1, 2, 0),
        ])
        # an IPv4-mapped address is IPv6, so no IPv4 prefix has it
        self.records(["0.0.0.0/0"], b"::ffff:10.0.0.1\n", [summary("0.0.0.0/0", 0, 1, 0)])

    def test_lines(self):
        self.records(["::/0"], b"", [summary("::/0", 0, 0, 0)])
        self.records(["::/0"], b"\n \t\r\n\n", [summary("::/0", 0, 0, 0)])
        # blank lines are numbered, and the last line needs no terminator
        self.records(["::/0"], b"\n \t::1 \r\n\n::2", [
            record("info", "match", line=2, ip="::1", family="ipv6", prefix="::/0"),
            record("info", "match", line=4, ip="::2", family="ipv6", prefix="::/0"),
            summary("::/0", 2, 0, 0),
        ])

    def test_invalid_input(self):
        def text(s):
            return s.encode("utf-8"), {"reason": "not_an_address", "input": s}

        def described(raw, reason):
            return raw, {"reason": reason, "bytes": len(raw)}

        cases = [
            text("10.0.0"), text("10.0.0.256"), text("10.0.0.1/8"), text("10.0.0.1 10.0.0.2"),
            text('{"level":"error"}'), text("back\\slash\ttab"), text("nul\0esc\x1b[31m"),
            text("caf\u00e9 \u2028 \U0001f600"),
            text("x" * 128), described(b"x" * 129, "too_long"),
            text("\x01" * 128),  # every byte escaped: the longest record
            text("\u00e9" * 64), described("\u00e9".encode() * 65, "too_long"),
            described(b"\xff\xfe", "not_utf8"), described(b"10.0.0.1\x80", "not_utf8"),
            described(b"\xff" * 128, "not_utf8"), described(b"\xff" * 129, "too_long"),
            described(b"9" * 100000, "too_long"),  # longer than the read buffer
        ]
        data = b"\n".join(raw for raw, _ in cases) + b"\n10.0.0.1\n"
        want = [record("warn", "invalid", line=i + 1, **fields) for i, (_, fields) in enumerate(cases)]
        want.append(record("info", "match", line=len(cases) + 1, ip="10.0.0.1", family="ipv4", prefix="10.0.0.0/8"))
        want.append(summary("10.0.0.0/8", 1, 0, len(cases)))
        self.records(["10.0.0.0/8"], data, want)

    def test_whitespace_around_and_inside_long_lines(self):
        pad = b" \t\r" * 10000  # longer than what is kept of a line, and than a read
        fields = [
            {"reason": "not_an_address", "input": "a b"},
            {"reason": "not_an_address", "input": "a" + " " * 126 + "b"},
            {"reason": "too_long", "bytes": 129},
            {"reason": "too_long", "bytes": len(pad) + 2},
            {"reason": "not_utf8", "bytes": 2},
            {"reason": "too_long", "bytes": 100000},
        ]
        lines = [b"a b", b"a" + b" " * 126 + b"b", b"a" + b" " * 127 + b"b", b"a" + pad + b"b",
                 b"\xff\xfe", b"9" * 100000]
        data, want = b"", []
        for i, (line, f) in enumerate(zip(lines, fields)):
            # each is followed by a blank line and by an address
            data += pad + line + pad + b"\r\n" + pad + b"\n" + pad + b"::1" + pad + b"\n"
            want.append(record("warn", "invalid", line=3 * i + 1, **f))
            want.append(record("info", "match", line=3 * i + 3, ip="::1", family="ipv6", prefix="::/0"))
        want.append(record("info", "match", line=3 * len(lines) + 1, ip="::2", family="ipv6", prefix="::/0"))
        want.append(summary("::/0", len(lines) + 1, 0, len(lines)))
        self.records(["::/0"], data + pad + b"::2" + pad, want)

    def test_memory_is_bounded(self):
        """Lines of 64 MiB leave the peak resident size under 16 MiB."""
        size, limit = 64 << 20, 16 << 20
        with tempfile.TemporaryFile() as f:
            # Keep the test driver's memory bounded too.
            def repeat(byte):
                block = byte * (64 << 10)
                for _ in range(size // len(block)):
                    f.write(block)

            repeat(b"x")
            f.write(b"\n")
            repeat(b" ")
            f.write(b"::1")
            repeat(b" ")
            f.write(b"\nx")
            repeat(b" ")
            f.write(b"y\n::2")
            for name in ("debug", "release"):
                with self.subTest(program=name), tempfile.TemporaryFile() as out:
                    f.seek(0)
                    p = subprocess.Popen(PROGRAMS[name] + ["::/0"], stdin=f, stdout=out)
                    deadline = time.monotonic() + 120
                    while True:
                        pid, status, usage = os.wait4(p.pid, os.WNOHANG)
                        if pid:
                            p.returncode = os.waitstatus_to_exitcode(status) if sys.version_info >= (3, 9) else status
                            break
                        if time.monotonic() >= deadline:
                            p.kill()
                            p.wait()
                            self.fail("stream-log did not finish within 120 seconds")
                        time.sleep(0.01)
                    self.assertEqual(p.returncode, 0)
                    out.seek(0)
                    self.assertEqual([json.loads(line) for line in out], [
                        record("warn", "invalid", line=1, reason="too_long", bytes=size),
                        record("info", "match", line=2, ip="::1", family="ipv6", prefix="::/0"),
                        record("warn", "invalid", line=3, reason="too_long", bytes=size + 2),
                        record("info", "match", line=4, ip="::2", family="ipv6", prefix="::/0"),
                        summary("::/0", 2, 0, 2),
                    ])
                    # macOS counts in bytes, Linux in KiB
                    peak = usage.ru_maxrss * (1 if sys.platform == "darwin" else 1024)
                    self.assertLess(peak, limit)

    def test_against_ipaddress(self):
        """Random addresses near random prefixes, judged by Python."""
        rng = random.Random(20261231)
        for bits, make in ((32, ipaddress.IPv4Address), (128, ipaddress.IPv6Address)):
            for _ in range(8):
                base, length = rng.getrandbits(bits), rng.randint(0, bits)
                net = ipaddress.ip_network((base, length), strict=False)
                ips = [make(base ^ (1 << rng.randrange(bits))) for _ in range(60)]
                want, matched = [], 0
                for i, ip in enumerate(ips):
                    inside = ip in net
                    matched += inside
                    want.append((i + 1, "match" if inside else "skip", int(ip)))
                data = "".join("%s\n" % ip.exploded for ip in ips).encode()
                for name in PROGRAMS:
                    with self.subTest(program=name, net=str(net)):
                        r = run(name, ["-l", "debug", "%s/%d" % (make(base), length)], data)
                        self.assertEqual((r.returncode, r.stderr), (0, b""))
                        got = [json.loads(line) for line in r.stdout.splitlines()]
                        end = got.pop()["fields"]
                        self.assertEqual([(g["fields"]["line"], g["msg"], int(make(g["fields"]["ip"])))
                                          for g in got], want)
                        self.assertEqual((end["matched"], end["skipped"], end["invalid"]),
                                         (matched, len(ips) - matched, 0))

    def test_help(self):
        for name in PROGRAMS:
            for args in (["-h"], ["--help"], ["10.0.0.0/8", "--help", "--bogus"]):
                with self.subTest(program=name, args=args):
                    r = run(name, args)
                    self.assertEqual((r.returncode, r.stdout, r.stderr), (0, USAGE, b""))

    def test_usage_errors(self):
        cases = [
            (["--bogus", "::/0"], "unknown option: bogus"),
            (["-x"], "unknown option: x"),
            (["::/0", "--level"], "option needs a value: level"),
            (["--help=yes"], "option takes no value: help"),
            (["--level=loud", "::/0"], "level is not debug, info, warn or error: loud"),
            (["-l", "INFO", "::/0"], "level is not debug, info, warn or error: INFO"),
            (["10.0.0.1"], "not a CIDR prefix: 10.0.0.1"),
            (["10.0.0.0/33"], "not a CIDR prefix: 10.0.0.0/33"),
            ([""], "not a CIDR prefix: "),
            (["::/0", "10.0.0.0/8"], "unexpected argument: 10.0.0.0/8"),
        ]
        for name in PROGRAMS:
            for args, message in cases:
                with self.subTest(program=name, args=args):
                    r = run(name, args, b"::1\n")
                    self.assertEqual((r.returncode, r.stdout, r.stderr),
                                     (2, b"", b"stream-log: " + message.encode() + b"\n" + USAGE))

    def test_unusable_streams(self):
        for name in ("debug", "release"):
            for args in (["::/0"], ["--help"]):
                with self.subTest(program=name, args=args), open(os.devnull, "rb") as unwritable:
                    r = subprocess.run(PROGRAMS[name] + args, input=b"::1\n", stdout=unwritable,
                                       stderr=subprocess.PIPE, timeout=60)
                    self.assertEqual((r.returncode, r.stderr), (1, b"stream-log: cannot write standard output\n"))
            with self.subTest(program=name), open(os.devnull, "wb") as unreadable:
                r = subprocess.run(PROGRAMS[name] + ["::/0"], stdin=unreadable, stdout=subprocess.PIPE,
                                   stderr=subprocess.PIPE, timeout=60)
                self.assertEqual((r.returncode, r.stdout, r.stderr),
                                 (1, b"", b"stream-log: cannot read standard input\n"))

    def test_streaming(self):
        """A record arrives while the input is still open."""
        for name in ("debug", "release"):
            with self.subTest(program=name), subprocess.Popen(
                    PROGRAMS[name] + ["::/0"], stdin=subprocess.PIPE, stdout=subprocess.PIPE) as p:
                watchdog = threading.Timer(60, p.kill)
                watchdog.start()
                try:
                    p.stdin.write(b"::1\n")
                    p.stdin.flush()
                    self.assertEqual(json.loads(p.stdout.readline())["fields"]["ip"], "::1")
                    p.stdin.close()
                    self.assertEqual(json.loads(p.stdout.readline())["msg"], "summary")
                    self.assertEqual(p.wait(), 0)
                finally:
                    p.kill()  # nothing to do once it has ended
                    watchdog.cancel()


if __name__ == "__main__":
    unittest.main()
