"""Check a release ksort against a byte-order oracle and exercise external runs."""
import itertools
from pathlib import Path
import random
import subprocess
import sys
import tempfile


def check(tool, root):
    def run(*args, data=b"", success=True):
        p = subprocess.run([tool, *args], input=data, capture_output=True, cwd=root, timeout=20)
        if (p.returncode == 0) != success or (success and p.stderr):
            raise AssertionError((args, p.returncode, p.stderr[:200]))
        return p.stdout

    def expect(lines, flags, budget, final=True):
        rows = list(lines)
        data = b"\n".join(rows) + (b"\n" if final else b"")
        if "-u" in flags:
            rows = set(rows)
        result = sorted(rows, reverse="-r" in flags)
        actual = run("-m", str(budget), *flags, data=data)
        if actual != b"".join(line + b"\n" for line in result):
            raise AssertionError((flags, budget, actual[:100]))

    rng = random.Random(47)
    rows = [rng.randbytes(rng.randrange(48)).replace(b"\n", b"x").replace(b"\r", b"y")
            for _ in range(1800)]
    rows += [b"", b"\x00", b"\xff", b"abc", b"abc\0", b"abc\0\0"] * 60
    for reverse, unique, budget in itertools.product((False, True), (False, True), (4096, 1 << 20)):
        flags = (["-r"] if reverse else []) + (["-u"] if unique else [])
        expect(rows, flags, budget)
    # Skewed partitions reach the depth fallback. Exact prefixes sort before NUL.
    skew = [b"a" * i + b"\0" for i in range(200, 0, -1)]
    expect(skew, [], 1 << 20, final=False)
    expect([b"x" * 71000 + bytes([i]) for i in range(90, 40, -1)], [], 1 << 23)
    cr = b"z" * 65535
    if run("-u", data=cr + b"\r\na\r\na\nlast\r") != b"a\nlast\r\n" + cr + b"\n":
        raise AssertionError("CRLF boundary or unterminated line")
    target = root / "data"
    target.write_bytes(b"10 ten\n2 two\n-1 neg\n")
    run("-n", "-o", "data", "data")
    ordered = b"-1 neg\n2 two\n10 ten\n"
    if target.read_bytes() != ordered:
        raise AssertionError("numeric in-place sort")
    # Numeric edge cases: i64 bounds, saturation, leading whitespace/zeros, ties, reverse, unique, spills.
    def num_key(line):
        s = line.lstrip(b" \t")
        neg = s.startswith(b"-")
        if neg:
            s = s[1:]
        d = 0
        while d < len(s) and 48 <= s[d] <= 57:
            d += 1
        v = -int(s[:d]) if (neg and d) else (int(s[:d]) if d else 0)
        return (max(-(1 << 63), min((1 << 63) - 1, v)), line)

    num_rows = [
        b"", b"   ", b"\t-0", b"0", b"0000000000000000000007 a", b"7 b", b"7 a",
        b"-9223372036854775808 min", b"-9223372036854775809 under", b"-99999999999999999999999 under2",
        b"9223372036854775807 max", b"9223372036854775808 over", b"99999999999999999999999 over2",
        b"9223372036854775806 maxm1", b"-9223372036854775807 minp1",
        b"abc", b"-abc", b"10", b"2", b"-10", b"-2", b"\t 42 x", b"42 y",
    ] * 15
    num_rows += [f"{rng.randint(-500000, 500000)} row-{i}".encode() for i in range(600)]
    rng.shuffle(num_rows)
    num_data = b"\n".join(num_rows) + b"\n"
    for reverse, unique, budget in itertools.product((False, True), (False, True), (4096, 1 << 20)):
        flags = ["-n"] + (["-r"] if reverse else []) + (["-u"] if unique else [])
        cand = set(num_rows) if unique else list(num_rows)
        want = b"".join(line + b"\n" for line in sorted(cand, key=num_key, reverse=reverse))
        got = run("-m", str(budget), *flags, data=num_data)
        if got != want:
            raise AssertionError(("numeric", flags, budget, got[:120]))
    run("-m", "128", "-o", "data", data=b"X" * 200, success=False)
    if target.read_bytes() != ordered:
        raise AssertionError("failed sort changed destination")


if __name__ == "__main__":
    for binary in sys.argv[1:]:
        with tempfile.TemporaryDirectory() as tmp:
            check(Path(binary).resolve(), Path(tmp))
            print(binary, "passed byte order, spills, memory limits and line boundary checks")
