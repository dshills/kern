#!/usr/bin/env python3
"""Independent conformance verifier for std/unicode.kern.

Compiles a temporary Kern driver importing `std/unicode`, then verifies:
  1. All 1,112,064 Unicode scalar values (0x0000..0x10FFFF excluding surrogates)
     against Python's unicodedata (must match pinned Unicode 17.0.0) and
     str.casefold(): combining_class, NFC, NFD, NFKC, NFKD, is_nfc/nfd/nfkc/nfkd,
     and default full casefold.
  2. 100% of official Unicode 17.0.0 NormalizationTest.txt (all 5 columns and
     all UAX #15 conformance equations, plus is_* predicates).
  3. Curated edge cases & 2,000 randomized multi-scalar sequences (Hangul L/V/T,
     combining mark blocking, non-starter decompositions 0x0F73/0xFF9E, Indic
     two-part vowels, long combining runs > 32 marks for in-place merge sort,
     equal_casefold, equal_canonical_casefold).
  4. Explicit invalid UTF-8 handling across every malformed class (exact
     Err(Malformed { at }) byte offset, dst untouched on *_into, and
     normalize_lossy / casefold_lossy vs Python's Unicode §3.9 U+FFFD decoding).

Usage:
    python3 extras/unicode/verify_conformance.py [--ucd-dir PATH] [--fetch]
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import random
import struct
import subprocess
import sys
import tempfile
import time
import unicodedata
import urllib.request
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
EXTRAS_DIR = Path(__file__).resolve().parent
MANIFEST_PATH = EXTRAS_DIR / "ucd-manifest.json"
DEFAULT_UCD_DIR = EXTRAS_DIR / "ucd"

KERN_DRIVER = r'''module conform

import "std/io"
import "std/str"
import "std/unicode"
import "std/utf8"

func push_u32_le(dst: edit[Vec[u8]], v: u32) {
    dst.push(truncate[u8](v & 255u32))
    dst.push(truncate[u8]((v >> 8u32) & 255u32))
    dst.push(truncate[u8]((v >> 16u32) & 255u32))
    dst.push(truncate[u8]((v >> 24u32) & 255u32))
}

func push_str_resp(dst: edit[Vec[u8]], r: own Result[str.String, utf8.Malformed]) {
    match r {
        Ok(s) => {
            dst.push(0u8)
            push_u32_le(dst, truncate[u32](s.len()))
            dst.extend(s.as_view())
        }
        Err(e) => {
            dst.push(1u8)
            push_u32_le(dst, truncate[u32](e.at))
        }
    }
}

func push_raw_str(dst: edit[Vec[u8]], s: view[]u8) {
    dst.push(0u8)
    push_u32_le(dst, truncate[u32](len(s)))
    dst.extend(s)
}

func push_bool_resp(dst: edit[Vec[u8]], r: Result[bool, utf8.Malformed]) {
    match r {
        Ok(b) => {
            dst.push(0u8)
            if b { push_u32_le(dst, 1u32) } else { push_u32_le(dst, 0u32) }
        }
        Err(e) => {
            dst.push(1u8)
            push_u32_le(dst, truncate[u32](e.at))
        }
    }
}

func sweep_all_scalars(dst: edit[Vec[u8]]) {
    // For each scalar 0..=0x10FFFF (excluding 0xD800..=0xDFFF):
    // Always write 1 byte: bit 0..3 = is_nfc/nfd/nfkc/nfkd, bit 4 = has_change,
    // bit 5 = ccc != 0. If bit 5 set, write 1 byte ccc.
    // If bit 4 set (any of nfc/nfd/nfkc/nfkd/casefold differs from input),
    // write 5 length-prefixed UTF-8 strings: nfc, nfd, nfkc, nfkd, casefold.
    var sbuf: [4]u8 = zero()
    var cp: u32 = 0u32
    while cp <= 1114111u32 {
        if cp == 55296u32 {
            cp = 57344u32
            continue
        }
        slen := unicode.encode_scalar(cp, sbuf[0usize:4usize])
        ccc := unicode.combining_class(cp)
        var flags: u8 = 0u8
        with sv := sbuf[0usize:slen] {
            match unicode.is_nfc(sv) { Ok(b) => { if b { flags = flags | 1u8 } }; Err(e) => trap() }
            match unicode.is_nfd(sv) { Ok(b) => { if b { flags = flags | 2u8 } }; Err(e) => trap() }
            match unicode.is_nfkc(sv) { Ok(b) => { if b { flags = flags | 4u8 } }; Err(e) => trap() }
            match unicode.is_nfkd(sv) { Ok(b) => { if b { flags = flags | 8u8 } }; Err(e) => trap() }
            if ccc != 0u8 { flags = flags | 32u8 }

            rnfc := str.String.new()
            match unicode.nfc(sv) { Ok(v) => rnfc = v; Err(e) => trap() }
            rnfd := str.String.new()
            match unicode.nfd(sv) { Ok(v) => rnfd = v; Err(e) => trap() }
            rnfkc := str.String.new()
            match unicode.nfkc(sv) { Ok(v) => rnfkc = v; Err(e) => trap() }
            rnfkd := str.String.new()
            match unicode.nfkd(sv) { Ok(v) => rnfkd = v; Err(e) => trap() }
            rcf := str.String.new()
            match unicode.casefold(sv) { Ok(v) => rcf = v; Err(e) => trap() }

            changed := !str.equal(rnfc.as_view(), sv) ||
                !str.equal(rnfd.as_view(), sv) ||
                !str.equal(rnfkc.as_view(), sv) ||
                !str.equal(rnfkd.as_view(), sv) ||
                !str.equal(rcf.as_view(), sv)
            if changed { flags = flags | 16u8 }
            dst.push(flags)
            if ccc != 0u8 { dst.push(ccc) }
            if changed {
                dst.push(truncate[u8](rnfc.len())); dst.extend(rnfc.as_view())
                dst.push(truncate[u8](rnfd.len())); dst.extend(rnfd.as_view())
                dst.push(truncate[u8](rnfkc.len())); dst.extend(rnfkc.as_view())
                dst.push(truncate[u8](rnfkd.len())); dst.extend(rnfkd.as_view())
                dst.push(truncate[u8](rcf.len())); dst.extend(rcf.as_view())
            }
        }
        cp = cp + 1u32
    }
}

func main() -> i32 {
    inp := Vec[u8].new()
    match io.read_from(0i32) {
        Ok(v) => inp = v
        Err(e) => return 2i32
    }
    res := Vec[u8].new()
    with data := inp.as_view() {
        n := len(data)
        var pos: usize = 0usize
        while pos < n {
            op := data[pos]
            pos = pos + 1usize
            if op == 8u8 {
                sweep_all_scalars(res)
                continue
            }
            if pos + 4usize > n { return 3i32 }
            slen := usize(load_le[u32](data, pos))
            pos = pos + 4usize
            if pos + slen > n { return 4i32 }
            s_lo := pos
            s_hi := pos + slen
            pos = s_hi

            if op == 9u8 || op == 10u8 {
                if pos + 4usize > n { return 5i32 }
                slen2 := usize(load_le[u32](data, pos))
                pos = pos + 4usize
                if pos + slen2 > n { return 6i32 }
                s2_lo := pos
                s2_hi := pos + slen2
                pos = s2_hi
                if op == 9u8 {
                    push_bool_resp(res, unicode.equal_casefold(data[s_lo:s_hi], data[s2_lo:s2_hi]))
                } else {
                    push_bool_resp(res, unicode.equal_canonical_casefold(data[s_lo:s_hi], data[s2_lo:s2_hi]))
                }
                continue
            }

            with s := data[s_lo:s_hi] {
                if op == 0u8 {
                    push_str_resp(res, unicode.nfc(s))
                } else if op == 1u8 {
                    push_str_resp(res, unicode.nfd(s))
                } else if op == 2u8 {
                    push_str_resp(res, unicode.nfkc(s))
                } else if op == 3u8 {
                    push_str_resp(res, unicode.nfkd(s))
                } else if op == 4u8 {
                    push_str_resp(res, unicode.casefold(s))
                } else if op == 5u8 {
                    push_str_resp(res, unicode.nfc(s))
                    push_str_resp(res, unicode.nfd(s))
                    push_str_resp(res, unicode.nfkc(s))
                    push_str_resp(res, unicode.nfkd(s))
                    var bits: u32 = 0u32
                    match unicode.is_nfc(s) { Ok(b) => { if b { bits = bits | 1u32 } }; Err(e) => trap() }
                    match unicode.is_nfd(s) { Ok(b) => { if b { bits = bits | 2u32 } }; Err(e) => trap() }
                    match unicode.is_nfkc(s) { Ok(b) => { if b { bits = bits | 4u32 } }; Err(e) => trap() }
                    match unicode.is_nfkd(s) { Ok(b) => { if b { bits = bits | 8u32 } }; Err(e) => trap() }
                    push_u32_le(res, bits)
                } else if op == 6u8 {
                    r := unicode.normalize_lossy(s, unicode.Form.NFC)
                    push_raw_str(res, r.as_view())
                } else if op == 7u8 {
                    r := unicode.casefold_lossy(s)
                    push_raw_str(res, r.as_view())
                } else if op == 11u8 {
                    dst := str.String.from("KEEP:")
                    match unicode.normalize_into(s, unicode.Form.NFC, dst) {
                        Ok(u) => {
                            res.push(0u8)
                            push_u32_le(res, truncate[u32](dst.len()))
                            res.extend(dst.as_view())
                        }
                        Err(e) => {
                            expect(dst.equals("KEEP:"))
                            res.push(1u8)
                            push_u32_le(res, truncate[u32](e.at))
                        }
                    }
                } else {
                    return 7i32
                }
            }
        }
    }
    match io.write_all(1i32, res.as_view()) {
        Ok(u) => return 0i32
        Err(e) => return 8i32
    }
}
'''


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        while chunk := f.read(1 << 16):
            h.update(chunk)
    return h.hexdigest()


def ensure_norm_test(ucd_dir: Path, manifest: dict, fetch: bool) -> Path:
    info = manifest["files"]["NormalizationTest.txt"]
    path = ucd_dir / "NormalizationTest.txt"
    if not path.is_file():
        if not fetch:
            raise FileNotFoundError(
                f"missing {path}; pass --ucd-dir PATH or --fetch to download and verify"
            )
        ucd_dir.mkdir(parents=True, exist_ok=True)
        print(f"Fetching {info['url']} -> {path}")
        with urllib.request.urlopen(info["url"]) as resp:
            path.write_bytes(resp.read())
    assert path.stat().st_size == info["bytes"], "NormalizationTest.txt size mismatch"
    assert sha256_file(path) == info["sha256"], "NormalizationTest.txt SHA-256 mismatch"
    return path


def run_driver(bin_path: Path, payload: bytes) -> bytes:
    proc = subprocess.run(
        [str(bin_path)],
        input=payload,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(
            f"driver exited {proc.returncode}: stderr={proc.stderr.decode('utf-8', 'replace')}"
        )
    return proc.stdout


def parse_str_resp(buf: bytes, pos: int) -> tuple[bool, bytes | int, int]:
    status = buf[pos]
    pos += 1
    val = struct.unpack_from("<I", buf, pos)[0]
    pos += 4
    if status == 0:
        return True, buf[pos : pos + val], pos + val
    return False, val, pos


def verify_all_scalars(bin_path: Path) -> None:
    t0 = time.perf_counter()
    assert unicodedata.unidata_version == "17.0.0", (
        f"Python unicodedata is {unicodedata.unidata_version}, expected 17.0.0"
    )
    out = run_driver(bin_path, bytes([8]))
    t_kern = time.perf_counter() - t0
    pos = 0
    checked = 0
    changed_count = 0
    for cp in range(0x110000):
        if 0xD800 <= cp <= 0xDFFF:
            continue
        flags = out[pos]
        pos += 1
        got_ccc = 0
        if flags & 32:
            got_ccc = out[pos]
            pos += 1
        ch = chr(cp)
        raw = ch.encode("utf-8")
        want_ccc = unicodedata.combining(ch)
        if got_ccc != want_ccc:
            raise AssertionError(f"U+{cp:04X}: ccc got {got_ccc}, want {want_ccc}")

        want_nfc = unicodedata.normalize("NFC", ch).encode("utf-8")
        want_nfd = unicodedata.normalize("NFD", ch).encode("utf-8")
        want_nfkc = unicodedata.normalize("NFKC", ch).encode("utf-8")
        want_nfkd = unicodedata.normalize("NFKD", ch).encode("utf-8")
        want_cf = ch.casefold().encode("utf-8")

        if flags & 16:
            changed_count += 1
            vals = []
            for _ in range(5):
                ln = out[pos]
                pos += 1
                vals.append(out[pos : pos + ln])
                pos += ln
            got_nfc, got_nfd, got_nfkc, got_nfkd, got_cf = vals
        else:
            got_nfc = got_nfd = got_nfkc = got_nfkd = got_cf = raw

        if got_nfc != want_nfc:
            raise AssertionError(f"U+{cp:04X}: NFC got {got_nfc!r}, want {want_nfc!r}")
        if got_nfd != want_nfd:
            raise AssertionError(f"U+{cp:04X}: NFD got {got_nfd!r}, want {want_nfd!r}")
        if got_nfkc != want_nfkc:
            raise AssertionError(f"U+{cp:04X}: NFKC got {got_nfkc!r}, want {want_nfkc!r}")
        if got_nfkd != want_nfkd:
            raise AssertionError(f"U+{cp:04X}: NFKD got {got_nfkd!r}, want {want_nfkd!r}")
        if got_cf != want_cf:
            raise AssertionError(f"U+{cp:04X}: casefold got {got_cf!r}, want {want_cf!r}")

        if bool(flags & 1) != (raw == want_nfc):
            raise AssertionError(f"U+{cp:04X}: is_nfc mismatch")
        if bool(flags & 2) != (raw == want_nfd):
            raise AssertionError(f"U+{cp:04X}: is_nfd mismatch")
        if bool(flags & 4) != (raw == want_nfkc):
            raise AssertionError(f"U+{cp:04X}: is_nfkc mismatch")
        if bool(flags & 8) != (raw == want_nfkd):
            raise AssertionError(f"U+{cp:04X}: is_nfkd mismatch")
        checked += 1

    assert pos == len(out), f"trailing bytes in scalar sweep: {pos} != {len(out)}"
    print(
        f"[PASS] All {checked:,} Unicode 17.0.0 scalars (CCC + NFC/NFD/NFKC/NFKD + is_* + casefold): "
        f"{changed_count:,} non-identity, Kern sweep {t_kern:.2f}s"
    )


def verify_normalization_test(bin_path: Path, norm_test_path: Path) -> None:
    t0 = time.perf_counter()
    rows = []
    with norm_test_path.open("r", encoding="utf-8") as f:
        for lineno, line in enumerate(f, 1):
            s = line.split("#", 1)[0].strip()
            if not s or s.startswith("@"):
                continue
            cols = [c.strip() for c in s.split(";")[:5]]
            assert len(cols) == 5, f"bad line {lineno}: {line!r}"
            bcols = [
                "".join(chr(int(tok, 16)) for tok in col.split()).encode("utf-8")
                for col in cols
            ]
            rows.append((lineno, bcols))

    req = bytearray()
    for _, bcols in rows:
        for b in bcols:
            req.append(5)
            req.extend(struct.pack("<I", len(b)))
            req.extend(b)

    out = run_driver(bin_path, bytes(req))
    t_kern = time.perf_counter() - t0
    pos = 0
    for lineno, bcols in rows:
        c1, c2, c3, c4, c5 = bcols
        results = []
        for col_idx, b in enumerate(bcols):
            ok1, r_nfc, pos = parse_str_resp(out, pos)
            ok2, r_nfd, pos = parse_str_resp(out, pos)
            ok3, r_nfkc, pos = parse_str_resp(out, pos)
            ok4, r_nfkd, pos = parse_str_resp(out, pos)
            bits = struct.unpack_from("<I", out, pos)[0]
            pos += 4
            assert ok1 and ok2 and ok3 and ok4, f"line {lineno} col {col_idx+1}: unexpected UTF-8 err"
            assert bool(bits & 1) == (b == r_nfc), f"line {lineno} col {col_idx+1}: is_nfc"
            assert bool(bits & 2) == (b == r_nfd), f"line {lineno} col {col_idx+1}: is_nfd"
            assert bool(bits & 4) == (b == r_nfkc), f"line {lineno} col {col_idx+1}: is_nfkc"
            assert bool(bits & 8) == (b == r_nfkd), f"line {lineno} col {col_idx+1}: is_nfkd"
            results.append((r_nfc, r_nfd, r_nfkc, r_nfkd))

        # UAX #15 NormalizationTest.txt conformance invariants:
        #   NFC:  c2 == toNFC(c1) == toNFC(c2) == toNFC(c3)
        #         c4 == toNFC(c4) == toNFC(c5)
        #   NFD:  c3 == toNFD(c1) == toNFD(c2) == toNFD(c3)
        #         c5 == toNFD(c4) == toNFD(c5)
        #   NFKC: c4 == toNFKC(c1) == toNFKC(c2) == toNFKC(c3) == toNFKC(c4) == toNFKC(c5)
        #   NFKD: c5 == toNFKD(c1) == toNFKD(c2) == toNFKD(c3) == toNFKD(c4) == toNFKD(c5)
        for i in (0, 1, 2):
            assert results[i][0] == c2, f"line {lineno}: toNFC(c{i+1}) != c2"
            assert results[i][1] == c3, f"line {lineno}: toNFD(c{i+1}) != c3"
        for i in (3, 4):
            assert results[i][0] == c4, f"line {lineno}: toNFC(c{i+1}) != c4"
            assert results[i][1] == c5, f"line {lineno}: toNFD(c{i+1}) != c5"
        for i in range(5):
            assert results[i][2] == c4, f"line {lineno}: toNFKC(c{i+1}) != c4"
            assert results[i][3] == c5, f"line {lineno}: toNFKD(c{i+1}) != c5"

    assert pos == len(out), f"trailing bytes in NormalizationTest: {pos} != {len(out)}"
    print(
        f"[PASS] Official Unicode 17.0.0 NormalizationTest.txt: {len(rows):,} vectors "
        f"({len(rows)*5*4:,} normalizations + {len(rows)*5*4:,} is_* checks) in {t_kern:.2f}s"
    )


def verify_adversarial_and_random(bin_path: Path) -> None:
    rng = random.Random(20261231)
    # Pool of interesting scalars across Unicode
    pool = [
        0x0041, 0x0061, 0x0065, 0x00DF, 0x00C5, 0x00E9, 0x00A0, 0x00A8,
        0x00B5, 0x0130, 0x0131, 0x017F, 0x0300, 0x0301, 0x0302, 0x0308,
        0x031B, 0x0323, 0x0327, 0x0344, 0x0345, 0x03A3, 0x03C2, 0x03C3,
        0x093C, 0x09BE, 0x09C7, 0x09CB, 0x0F71, 0x0F72, 0x0F73, 0x0F74,
        0x0F75, 0x0F81, 0x1100, 0x1101, 0x1161, 0x1162, 0x11A8, 0x11C2,
        0x1E9E, 0x1F80, 0x1FB0, 0x1FBE, 0x2126, 0x212B, 0x326E, 0xAC00,
        0xAC01, 0xD7A3, 0xFB00, 0xFB03, 0xFDFA, 0xFF9E, 0xFF9F, 0x1D15E,
        0x1D400, 0x1E900, 0x1E922, 0x1E944, 0x2F800,
    ]
    cases: list[str] = [
        "",
        "pure ASCII 0123456789 ABCxyz!@#",
        # Long combining runs (>32 marks) to exercise in-place stable merge sort
        "a" + "".join(chr(c) for c in ([0x0301, 0x0323, 0x031B, 0x0327, 0x0300, 0x0308] * 12)),
        "A" + "".join(chr(0x0300 + (i % 40)) for i in range(120, 0, -1)),
        # Hangul edge cases
        "\u1100\u1161\u11A8",
        "\u1100\u0301\u1161\u11A8",
        "\uAC00\u11A8",
        "\uAC00\u0301\u11A8",
        "\uAC01\u11A8",
        "\u326E\u11A8",
        # Non-starter decompositions & Indic two-part vowels
        "a\u0323\u0F73\u0301",
        "\uFF76\uFF9E\u0301",
        "\u09C7\u09BE",
        "\u09C7\u0301\u09BE",
        # Sharp S, Greek sigma, ligatures, Cherokee, Adlam
        "STRA\u00DFE \u1E9E \uFB03 \u03A3\u03C3\u03C2 \u13A0 \U0001E900",
    ]
    for _ in range(2000):
        ln = rng.randint(1, 24)
        cases.append("".join(chr(rng.choice(pool)) for _ in range(ln)))

    req = bytearray()
    for s in cases:
        b = s.encode("utf-8")
        req.append(5)
        req.extend(struct.pack("<I", len(b)))
        req.extend(b)
        req.append(4)
        req.extend(struct.pack("<I", len(b)))
        req.extend(b)

    out = run_driver(bin_path, bytes(req))
    pos = 0
    for idx, s in enumerate(cases):
        b = s.encode("utf-8")
        ok1, r_nfc, pos = parse_str_resp(out, pos)
        ok2, r_nfd, pos = parse_str_resp(out, pos)
        ok3, r_nfkc, pos = parse_str_resp(out, pos)
        ok4, r_nfkd, pos = parse_str_resp(out, pos)
        bits = struct.unpack_from("<I", out, pos)[0]
        pos += 4
        ok5, r_cf, pos = parse_str_resp(out, pos)
        assert ok1 and ok2 and ok3 and ok4 and ok5
        w_nfc = unicodedata.normalize("NFC", s).encode("utf-8")
        w_nfd = unicodedata.normalize("NFD", s).encode("utf-8")
        w_nfkc = unicodedata.normalize("NFKC", s).encode("utf-8")
        w_nfkd = unicodedata.normalize("NFKD", s).encode("utf-8")
        w_cf = s.casefold().encode("utf-8")
        assert r_nfc == w_nfc, f"case {idx}: NFC mismatch"
        assert r_nfd == w_nfd, f"case {idx}: NFD mismatch"
        assert r_nfkc == w_nfkc, f"case {idx}: NFKC mismatch"
        assert r_nfkd == w_nfkd, f"case {idx}: NFKD mismatch"
        assert r_cf == w_cf, f"case {idx}: casefold mismatch"
        assert bool(bits & 1) == (b == w_nfc)
        assert bool(bits & 2) == (b == w_nfd)
        assert bool(bits & 4) == (b == w_nfkc)
        assert bool(bits & 8) == (b == w_nfkd)
    assert pos == len(out)

    # Also test equal_casefold and equal_canonical_casefold
    pairs = [
        ("Straße", "STRASSE", True, True),
        ("ﬃ", "FFI", True, True),
        ("e\u0301", "\u00C9", False, True),
        ("\u212B", "\u00E5", True, True),
        ("\u00C5", "A\u030A", False, True),
        ("\u0390", "\u03B9\u0308\u0301", True, True),
        ("abc", "abcd", False, False),
    ]
    req2 = bytearray()
    for a, b, _, _ in pairs:
        ba, bb = a.encode("utf-8"), b.encode("utf-8")
        for op in (9, 10):
            req2.append(op)
            req2.extend(struct.pack("<I", len(ba)))
            req2.extend(ba)
            req2.extend(struct.pack("<I", len(bb)))
            req2.extend(bb)
    out2 = run_driver(bin_path, bytes(req2))
    pos = 0
    for a, b, w_cf, w_ccf in pairs:
        for want in (w_cf, w_ccf):
            st = out2[pos]; pos += 1
            val = struct.unpack_from("<I", out2, pos)[0]; pos += 4
            assert st == 0 and bool(val) == want, f"pair ({a!r}, {b!r}): got {val}, want {want}"
    assert pos == len(out2)
    print(f"[PASS] {len(cases):,} curated + randomized multi-scalar sequences and caseless equality pairs")


def verify_invalid_utf8(bin_path: Path) -> None:
    bad_cases: list[tuple[bytes, int]] = [
        (b"\x80", 0),                              # stray continuation
        (b"abc\xbfdef", 3),                        # stray continuation after ASCII
        (b"\xc0\xaf", 0),                          # overlong 2-byte
        (b"\xc1\xbf", 0),                          # overlong 2-byte
        (b"\xe0\x80\xaf", 0),                      # overlong 3-byte
        (b"\xe0\x9f\xbf", 0),                      # overlong 3-byte boundary
        (b"\xed\xa0\x80", 0),                      # UTF-16 surrogate U+D800
        (b"\xed\xbf\xbf", 0),                      # UTF-16 surrogate U+DFFF
        (b"\xf0\x80\x80\xaf", 0),                  # overlong 4-byte
        (b"\xf4\x90\x80\x80", 0),                  # > U+10FFFF
        (b"\xf5\x80\x80\x80", 0),                  # illegal 4-byte lead
        (b"\xff", 0),                              # 0xFF
        (b"hello\xc3", 5),                         # truncated 2-byte at EOF
        (b"hello\xe2\x82", 5),                     # truncated 3-byte at EOF
        (b"hello\xf0\x9f\x98", 5),                 # truncated 4-byte at EOF
        (b"hello\xe2\x82!", 5),                    # truncated 3-byte mid-string
        (b"hello\xf0\x9f\x98!", 5),                # truncated 4-byte mid-string
        (b"\xc3\xa9\x80\xc3\xa9", 2),              # valid 2-byte + stray + valid 2-byte
        (b"0123456789abcdef\xed\xa0\x80", 16),     # after SWAR 8-byte chunks
    ]
    req = bytearray()
    for raw, _ in bad_cases:
        for op in (0, 1, 2, 3, 4, 11, 6, 7):
            req.append(op)
            req.extend(struct.pack("<I", len(raw)))
            req.extend(raw)

    out = run_driver(bin_path, bytes(req))
    pos = 0
    for raw, want_at in bad_cases:
        for op in (0, 1, 2, 3, 4, 11):
            ok, val, pos = parse_str_resp(out, pos)
            assert not ok and val == want_at, (
                f"op={op} raw={raw!r}: got ok={ok} val={val}, want Err({want_at})"
            )
        # Lossy NFC and lossy casefold must match Python's U+FFFD maximal-subpart decoding!
        decoded = raw.decode("utf-8", "replace")
        want_lossy_nfc = unicodedata.normalize("NFC", decoded).encode("utf-8")
        want_lossy_cf = decoded.casefold().encode("utf-8")
        ok6, got_lossy_nfc, pos = parse_str_resp(out, pos)
        ok7, got_lossy_cf, pos = parse_str_resp(out, pos)
        assert ok6 and got_lossy_nfc == want_lossy_nfc, (
            f"lossy NFC mismatch for {raw!r}: got {got_lossy_nfc!r}, want {want_lossy_nfc!r}"
        )
        assert ok7 and got_lossy_cf == want_lossy_cf, (
            f"lossy casefold mismatch for {raw!r}: got {got_lossy_cf!r}, want {want_lossy_cf!r}"
        )
    assert pos == len(out)
    print(f"[PASS] {len(bad_cases)} invalid UTF-8 cases (exact error offset, untouched dst, lossy U+FFFD)")


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--ucd-dir", type=Path, default=DEFAULT_UCD_DIR)
    ap.add_argument("--fetch", action="store_true")
    args = ap.parse_args()

    manifest = json.loads(MANIFEST_PATH.read_text(encoding="utf-8"))
    norm_test_path = ensure_norm_test(args.ucd_dir, manifest, args.fetch)

    with tempfile.TemporaryDirectory(prefix="kern-unicode-conform-") as tmp:
        tmp_dir = Path(tmp)
        src_path = tmp_dir / "conform.kern"
        bin_path = tmp_dir / "conform"
        src_path.write_text(KERN_DRIVER, encoding="utf-8")

        t0 = time.perf_counter()
        subprocess.run(
            ["go", "run", "./cmd/kern", "build", "--opt=release", "-o", str(bin_path), str(src_path)],
            cwd=REPO_ROOT,
            check=True,
        )
        t_build = time.perf_counter() - t0
        print(f"Built native release conformance driver in {t_build:.2f}s ({bin_path.stat().st_size:,} bytes)")

        verify_all_scalars(bin_path)
        verify_normalization_test(bin_path, norm_test_path)
        verify_adversarial_and_random(bin_path)
        verify_invalid_utf8(bin_path)

    print("ALL CONFORMANCE CHECKS PASSED!")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
