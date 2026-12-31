"""Check gzip compatibility, repeat boundaries, member isolation and bad input."""
import argparse
import gzip
from pathlib import Path
import random
import struct
import subprocess
import zlib


def run(tool, mode, data, valid=True):
    p = subprocess.run([tool, mode], input=data, capture_output=True, timeout=15)
    if valid:
        if p.returncode or p.stderr:
            raise AssertionError((mode, len(data), p.stderr[:150]))
    elif p.returncode != 1 or p.stdout or not p.stderr.startswith(b"kzip:"):
        raise AssertionError(("bad stream", mode, p.returncode, p.stderr[:150]))
    return p.stdout


def check(tool, old):
    rng = random.Random(413)
    inputs = [b"", b"z", bytes(range(256)) * 513, rng.randbytes(135_000)]
    inputs += [bytes(range(n)) * 1025 for n in range(1, 18)]
    inputs += [rng.randbytes(n) + b"abracadabra" * 4096 for n in (511, 32767, 32768, 65535)]
    # The last fast match consumes both input and output slack. The next
    # match needs more space than remains in the first 512-byte buffer.
    prefix = random.Random(245)
    inputs.append(bytes(prefix.randrange(66, 143) for _ in range(240)) + b"A" * 309 + b"BCDE")
    members = []
    for data in inputs:
        packed = run(tool, "-c", data)
        if gzip.decompress(packed) != data or run(tool, "-d", packed) != data:
            raise AssertionError(("round trip", len(data)))
        if old and packed != run(old, "-c", data):
            raise AssertionError(("compressed bytes changed", len(data)))
        for level, strategy in [(0, 0), (6, zlib.Z_FIXED), (9, 0)]:
            enc = zlib.compressobj(level, wbits=31, strategy=strategy)
            stream = enc.compress(data) + enc.flush()
            if run(tool, "-d", stream) != data:
                raise AssertionError(("external stream", len(data), level))
        members.append(stream)
    joined = b"".join(members)
    if run(tool, "-d", joined) != b"".join(inputs) or run(tool, "-t", joined):
        raise AssertionError("concatenated members")

    # Code blocks separated by stored sync markers, with shared history.
    enc = zlib.compressobj(wbits=31)
    data = b"0123456789" * 200
    stream = b"".join(enc.compress(data) + enc.flush(zlib.Z_SYNC_FLUSH) for _ in range(40))
    if run(tool, "-d", stream + enc.flush()) != data * 40:
        raise AssertionError("mixed block stream")

    # Raw DEFLATE using an external dictionary cannot borrow the previous
    # gzip member as history, even when the data and checksum would agree.
    enc = zlib.compressobj(wbits=-15, zdict=data)
    raw = enc.compress(data) + enc.flush()
    illegal = gzip.compress(data) + gzip.compress(b"")[:10] + raw
    run(tool, "-t", illegal + struct.pack("<II", zlib.crc32(data), len(data)), False)
    sample = gzip.compress(b"hello, world!" * 365)
    for i in range(len(sample)):
        run(tool, "-d", sample[:i], False)
    for i in range(1, 9):
        damaged = bytearray(sample)
        damaged[-i] ^= 1
        run(tool, "-t", damaged, False)
    print(tool, "passed gzip round trips, external DEFLATE, concatenation and corruption checks")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("programs", nargs="+", type=Path)
    parser.add_argument("--old", type=Path, help="also compare exact compressed bytes")
    args = parser.parse_args()
    for binary in args.programs:
        check(binary.resolve(), args.old.resolve() if args.old else None)
