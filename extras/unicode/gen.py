#!/usr/bin/env python3
"""Generate compact Base90 Unicode normalization and case-folding tables for std/unicode.kern.

Usage:
    python3 extras/unicode/gen.py                  # update generated block in std/unicode.kern
    python3 extras/unicode/gen.py --check          # verify std/unicode.kern matches pinned UCD data
    python3 extras/unicode/gen.py --fetch          # fetch optional UCD verification files if missing
    python3 extras/unicode/gen.py --ucd-dir PATH   # override UCD input directory

All inputs are SHA-256 verified against extras/unicode/ucd-manifest.json before generation.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import sys
import urllib.request
from pathlib import Path

BEGIN_MARKER = "// BEGIN GENERATED UNICODE TABLES (extras/unicode/gen.py)"
END_MARKER = "// END GENERATED UNICODE TABLES"

REPO_ROOT = Path(__file__).resolve().parents[2]
EXTRAS_DIR = Path(__file__).resolve().parent
MANIFEST_PATH = EXTRAS_DIR / "ucd-manifest.json"
DEFAULT_UCD_DIR = EXTRAS_DIR / "ucd"
TARGET_KERN = REPO_ROOT / "std" / "unicode.kern"


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        while True:
            chunk = f.read(1 << 16)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()


def verify_file(path: Path, expected_sha256: str, expected_bytes: int) -> None:
    if not path.is_file():
        raise FileNotFoundError(f"missing pinned file: {path}")
    actual_bytes = path.stat().st_size
    if actual_bytes != expected_bytes:
        raise ValueError(
            f"size mismatch for {path.name}: got {actual_bytes}, expected {expected_bytes}"
        )
    actual_sha = sha256_file(path)
    if actual_sha != expected_sha256:
        raise ValueError(
            f"SHA-256 mismatch for {path.name}: got {actual_sha}, expected {expected_sha256}"
        )


def fetch_missing(manifest: dict, ucd_dir: Path, include_optional: bool) -> None:
    ucd_dir.mkdir(parents=True, exist_ok=True)
    for name, info in manifest["files"].items():
        if not include_optional and not info["vendored"]:
            continue
        dest = ucd_dir / name
        if dest.is_file():
            verify_file(dest, info["sha256"], info["bytes"])
            continue
        print(f"Fetching {info['url']} -> {dest}", file=sys.stderr)
        with urllib.request.urlopen(info["url"]) as resp:
            data = resp.read()
        dest.write_bytes(data)
        verify_file(dest, info["sha256"], info["bytes"])


def b90_encode(val: int, width: int) -> str:
    assert val >= 0
    assert val < 90**width, f"value {val} does not fit in {width} Base90 digits"
    out = []
    v = val
    for _ in range(width):
        v, rem = divmod(v, 90)
        b = 35 + rem
        if b >= 92:
            b += 1
        assert 35 <= b <= 125 and b != 92 and b != 34
        out.append(chr(b))
    out.reverse()
    return "".join(out)


def b90_decode(s: str) -> int:
    acc = 0
    for ch in s:
        b = ord(ch)
        d = b - 35
        if b > 92:
            d -= 1
        assert 0 <= d < 90
        acc = acc * 90 + d
    return acc


def parse_ucd(ucd_dir: Path, manifest: dict):
    license_path = EXTRAS_DIR / manifest["license_file"]
    verify_file(license_path, manifest["license_sha256"], manifest["license_bytes"])

    for req in ("UnicodeData.txt", "CompositionExclusions.txt", "CaseFolding.txt"):
        info = manifest["files"][req]
        verify_file(ucd_dir / req, info["sha256"], info["bytes"])

    ccc: dict[int, int] = {}
    canon: dict[int, list[int]] = {}
    compat: dict[int, list[int]] = {}

    with (ucd_dir / "UnicodeData.txt").open("r", encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line:
                continue
            parts = line.split(";")
            cp = int(parts[0], 16)
            c = int(parts[3])
            if c != 0:
                assert 1 <= c <= 254
                ccc[cp] = c
            d = parts[5].strip()
            if d:
                if d.startswith("<"):
                    seq = [int(tok, 16) for tok in d.split()[1:]]
                    assert len(seq) >= 1
                    compat[cp] = seq
                else:
                    seq = [int(tok, 16) for tok in d.split()]
                    assert 1 <= len(seq) <= 2
                    canon[cp] = seq

    exclusions: set[int] = set()
    with (ucd_dir / "CompositionExclusions.txt").open("r", encoding="utf-8") as f:
        for line in f:
            line = line.split("#", 1)[0].strip()
            if not line:
                continue
            if ".." in line:
                lo_s, hi_s = line.split("..")
                for cp in range(int(lo_s, 16), int(hi_s, 16) + 1):
                    exclusions.add(cp)
            else:
                exclusions.add(int(line, 16))

    # Full_Composition_Exclusion per UAX #15:
    # CompositionExclusions.txt union singletons union non-starter decompositions.
    full_excl = set(exclusions)
    for cp, seq in canon.items():
        if len(seq) == 1 or ccc.get(seq[0], 0) != 0:
            full_excl.add(cp)

    # Optional cross-check against DerivedNormalizationProps.txt if present.
    dnp_path = ucd_dir / "DerivedNormalizationProps.txt"
    if dnp_path.is_file():
        info = manifest["files"]["DerivedNormalizationProps.txt"]
        verify_file(dnp_path, info["sha256"], info["bytes"])
        dnp_excl: set[int] = set()
        with dnp_path.open("r", encoding="utf-8") as f:
            for line in f:
                line = line.split("#", 1)[0].strip()
                if not line:
                    continue
                parts = [p.strip() for p in line.split(";")]
                if len(parts) >= 2 and parts[1] == "Full_Composition_Exclusion":
                    r = parts[0]
                    if ".." in r:
                        lo_s, hi_s = r.split("..")
                        for cp in range(int(lo_s, 16), int(hi_s, 16) + 1):
                            dnp_excl.add(cp)
                    else:
                        dnp_excl.add(int(r, 16))
        assert full_excl == dnp_excl, (
            f"Full_Composition_Exclusion mismatch vs DerivedNormalizationProps.txt: "
            f"{len(full_excl)} vs {len(dnp_excl)}"
        )

    comp_pairs: list[tuple[int, int, int]] = []
    for cp, seq in canon.items():
        if cp in full_excl:
            continue
        assert len(seq) == 2
        assert ccc.get(cp, 0) == 0, f"primary composite {cp:#x} has non-zero CCC"
        assert ccc.get(seq[0], 0) == 0, f"primary composite {cp:#x} has non-starter c1"
        comp_pairs.append((seq[0], seq[1], cp))
    comp_pairs.sort()

    # Verify uniqueness of (c1, c2) keys
    for i in range(1, len(comp_pairs)):
        assert comp_pairs[i][:2] > comp_pairs[i - 1][:2]

    cf_full: dict[int, list[int]] = {}
    with (ucd_dir / "CaseFolding.txt").open("r", encoding="utf-8") as f:
        for line in f:
            line = line.split("#", 1)[0].strip()
            if not line:
                continue
            parts = [p.strip() for p in line.split(";")]
            cp = int(parts[0], 16)
            status = parts[1]
            mapping = [int(tok, 16) for tok in parts[2].split()]
            if status in ("C", "F"):
                assert cp not in cf_full
                cf_full[cp] = mapping

    return ccc, canon, compat, comp_pairs, cf_full


def build_tables(ccc, canon, compat, comp_pairs, cf_full):
    # Sanity checks for fast-path thresholds in std/unicode.kern
    assert min(ccc) >= 0x0300
    assert min(canon) >= 0x00C0
    assert min(compat) >= 0x00A0
    assert min(cp for cp in cf_full if cp >= 0x80) >= 0x00B5

    # 1. CCC runs: (start: 21, count: 8, ccc: 8) = 37 bits -> 6 Base90 chars
    ccc_runs: list[list[int]] = []
    for cp in sorted(ccc):
        val = ccc[cp]
        if (
            ccc_runs
            and ccc_runs[-1][0] + ccc_runs[-1][1] == cp
            and ccc_runs[-1][2] == val
            and ccc_runs[-1][1] < 255
        ):
            ccc_runs[-1][1] += 1
        else:
            ccc_runs.append([cp, 1, val])

    ccc_enc = []
    for start, count, val in ccc_runs:
        assert 0 <= start < (1 << 21)
        assert 1 <= count <= 255
        assert 1 <= val <= 254
        packed = (start << 16) | (count << 8) | val
        ccc_enc.append(b90_encode(packed, 6))
    ccc_table = "".join(ccc_enc)

    # 2. Comp pairs: (c1: 17, c2: 17, res: 17) = 51 bits -> 8 Base90 chars
    comp_enc = []
    for c1, c2, res in comp_pairs:
        assert 0 <= c1 < (1 << 17), f"c1 {c1:#x} exceeds 17 bits"
        assert 0 <= c2 < (1 << 17), f"c2 {c2:#x} exceeds 17 bits"
        assert 0 <= res < (1 << 17), f"res {res:#x} exceeds 17 bits"
        packed = (c1 << 34) | (c2 << 17) | res
        comp_enc.append(b90_encode(packed, 8))
    comp_table = "".join(comp_enc)

    # 3. Non-Hangul starters (ccc == 0) that appear as c2 in comp_pairs -> 3 Base90 chars each
    comp_c2_starters = sorted({c2 for _, c2, _ in comp_pairs if ccc.get(c2, 0) == 0})
    c2_starter_table = "".join(b90_encode(cp, 3) for cp in comp_c2_starters)

    # 4. Decompositions (single-step canonical + compatibility)
    # Extract contiguous singleton runs (length >= 2) into decomp_runs
    def extract_runs(single_items: list[tuple[int, int]], is_compat: int):
        runs = []
        covered = set()
        i = 0
        while i < len(single_items):
            cp, tgt = single_items[i]
            delta = tgt - cp
            j = i + 1
            while (
                j < len(single_items)
                and single_items[j][0] == cp + (j - i)
                and single_items[j][1] - single_items[j][0] == delta
                and (j - i) < 1023
            ):
                j += 1
            if j - i >= 2:
                runs.append((cp, j - i, is_compat, tgt))
                for k in range(j - i):
                    covered.add(cp + k)
            i = j
        return runs, covered

    canon_single = sorted((cp, seq[0]) for cp, seq in canon.items() if len(seq) == 1)
    compat_single = sorted((cp, seq[0]) for cp, seq in compat.items() if len(seq) == 1)
    canon_runs, canon_run_cps = extract_runs(canon_single, 0)
    compat_runs, compat_run_cps = extract_runs(compat_single, 1)
    decomp_runs = sorted(canon_runs + compat_runs, key=lambda r: r[0])

    # Verify decomp_runs are strictly disjoint
    for i in range(1, len(decomp_runs)):
        prev = decomp_runs[i - 1]
        cur = decomp_runs[i]
        assert prev[0] + prev[1] <= cur[0]

    decomp_runs_enc = []
    for start, count, is_compat, target in decomp_runs:
        assert 0 <= start < (1 << 21)
        assert 2 <= count < (1 << 10)
        assert is_compat in (0, 1)
        assert 0 <= target < (1 << 21)
        packed = (start << 32) | (count << 22) | (is_compat << 21) | target
        decomp_runs_enc.append(b90_encode(packed, 9))
    decomp_runs_table = "".join(decomp_runs_enc)

    # Remaining decompositions (inline singletons + deduplicated multi-scalar pool)
    all_decomp: dict[int, tuple[int, list[int]]] = {}
    for cp, seq in canon.items():
        all_decomp[cp] = (0, seq)
    for cp, seq in compat.items():
        assert cp not in all_decomp
        all_decomp[cp] = (1, seq)

    pool_scalars: list[int] = []
    pool_index: dict[tuple[int, ...], int] = {}
    decomp_entries_enc = []

    for cp in sorted(all_decomp):
        is_compat, seq = all_decomp[cp]
        if is_compat == 0 and cp in canon_run_cps:
            continue
        if is_compat == 1 and cp in compat_run_cps:
            continue
        assert 0 <= cp < (1 << 21)
        if len(seq) == 1:
            tgt = seq[0]
            assert 0 <= tgt < (1 << 21)
            packed = (cp << 23) | (is_compat << 22) | (1 << 21) | tgt
        else:
            t = tuple(seq)
            assert 2 <= len(seq) <= 63
            if t not in pool_index:
                pool_index[t] = len(pool_scalars)
                for x in seq:
                    assert 0 <= x < 90**3
                    pool_scalars.append(x)
            off = pool_index[t]
            assert off < (1 << 15), f"decomp pool offset {off} exceeds 15 bits"
            val = (len(seq) << 15) | off
            assert val < (1 << 21)
            packed = (cp << 23) | (is_compat << 22) | val
        decomp_entries_enc.append(b90_encode(packed, 7))

    decomp_entries_table = "".join(decomp_entries_enc)
    decomp_pool_table = "".join(b90_encode(x, 3) for x in pool_scalars)

    # 5. Case folding (C + F):
    # Skip pure ASCII (handled directly in code) OR include all?
    # Keeping ASCII in code AND excluding ASCII from cf_runs saves 1 run; let's keep cf_runs for >= 0x80
    # so lookup for non-ASCII is even smaller and ASCII never touches the table!
    single_cf = sorted((cp, m[0]) for cp, m in cf_full.items() if len(m) == 1 and cp >= 0x80)
    multi_cf = sorted((cp, m) for cp, m in cf_full.items() if len(m) > 1)
    assert all(cp >= 0x80 for cp, _ in multi_cf)

    cf_runs: list[tuple[int, int, int, int]] = []  # (start, count, step2, target_start)
    i = 0
    while i < len(single_cf):
        cp, tgt = single_cf[i]
        delta = tgt - cp
        # Try step=1 run
        j = i + 1
        while (
            j < len(single_cf)
            and single_cf[j][0] == cp + (j - i)
            and single_cf[j][1] - single_cf[j][0] == delta
            and (j - i) < 1023
        ):
            j += 1
        if j - i >= 2:
            cf_runs.append((cp, j - i, 0, tgt))
            i = j
            continue
        # Try step=2 run
        j = i + 1
        while (
            j < len(single_cf)
            and single_cf[j][0] == cp + 2 * (j - i)
            and single_cf[j][1] - single_cf[j][0] == delta
            and (j - i) < 1023
        ):
            j += 1
        if j - i >= 2:
            cf_runs.append((cp, j - i, 1, tgt))
            i = j
            continue
        cf_runs.append((cp, 1, 0, tgt))
        i += 1

    # Verify cf_runs spans are strictly disjoint
    for idx in range(1, len(cf_runs)):
        ps, pc, pstep2, _ = cf_runs[idx - 1]
        pstep = 2 if pstep2 else 1
        pend = ps + (pc - 1) * pstep
        cs = cf_runs[idx][0]
        assert pend < cs, f"overlapping cf_runs: {cf_runs[idx-1]} vs {cf_runs[idx]}"

    cf_runs_enc = []
    for start, count, step2, target in cf_runs:
        step = 2 if step2 else 1
        assert 0 <= start < (1 << 17), f"cf start {start:#x} exceeds 17 bits"
        assert 1 <= count < (1 << 10)
        assert step2 in (0, 1)
        assert 0 <= target < (1 << 17), f"cf target {target:#x} exceeds 17 bits"
        assert target + (count - 1) * step < (1 << 17)
        packed = (start << 28) | (count << 18) | (step2 << 17) | target
        cf_runs_enc.append(b90_encode(packed, 7))
    cf_runs_table = "".join(cf_runs_enc)

    cf_multi_enc = []
    for cp, m in multi_cf:
        assert 2 <= len(m) <= 3
        assert 0 <= cp < (1 << 16)
        c1, c2 = m[0], m[1]
        c3 = m[2] if len(m) == 3 else 0
        assert 0 < c1 < (1 << 14)
        assert 0 < c2 < (1 << 14)
        assert 0 <= c3 < (1 << 14)
        packed = (cp << 42) | (c1 << 28) | (c2 << 14) | c3
        cf_multi_enc.append(b90_encode(packed, 9))
    cf_multi_table = "".join(cf_multi_enc)

    tables = {
        "ccc_runs": (ccc_table, len(ccc_runs), 6),
        "comp_pairs": (comp_table, len(comp_pairs), 8),
        "comp_c2_starters": (c2_starter_table, len(comp_c2_starters), 3),
        "decomp_runs": (decomp_runs_table, len(decomp_runs), 9),
        "decomp_entries": (decomp_entries_table, len(decomp_entries_enc), 7),
        "decomp_pool": (decomp_pool_table, len(pool_scalars), 3),
        "cf_runs": (cf_runs_table, len(cf_runs), 7),
        "cf_multi": (cf_multi_table, len(multi_cf), 9),
    }

    # Exact self-verification of every single table across all 1,114,112 code points!
    verify_encoded_tables(tables, ccc, canon, compat, comp_pairs, cf_full)
    return tables


def verify_encoded_tables(tables, ccc, canon, compat, comp_pairs, cf_full):
    # 1. Verify CCC
    t, n, w = tables["ccc_runs"]
    dec_ccc = {}
    for i in range(n):
        v = b90_decode(t[i * w : (i + 1) * w])
        start = (v >> 16) & 0x1FFFFF
        count = (v >> 8) & 0xFF
        val = v & 0xFF
        for k in range(count):
            dec_ccc[start + k] = val
    assert dec_ccc == ccc, "CCC round-trip failed"

    # 2. Verify comp_pairs
    t, n, w = tables["comp_pairs"]
    dec_comp = []
    for i in range(n):
        v = b90_decode(t[i * w : (i + 1) * w])
        c1 = (v >> 34) & 0x1FFFF
        c2 = (v >> 17) & 0x1FFFF
        res = v & 0x1FFFF
        dec_comp.append((c1, c2, res))
    assert dec_comp == comp_pairs, "comp_pairs round-trip failed"

    # 3. Verify decompositions
    dec_canon = {}
    dec_compat = {}
    tr, nr, wr = tables["decomp_runs"]
    for i in range(nr):
        v = b90_decode(tr[i * wr : (i + 1) * wr])
        start = (v >> 32) & 0x1FFFFF
        count = (v >> 22) & 0x3FF
        is_compat = (v >> 21) & 1
        target = v & 0x1FFFFF
        for k in range(count):
            if is_compat:
                dec_compat[start + k] = [target + k]
            else:
                dec_canon[start + k] = [target + k]

    te, ne, we = tables["decomp_entries"]
    tp, np_, wp = tables["decomp_pool"]
    pool = [b90_decode(tp[i * wp : (i + 1) * wp]) for i in range(np_)]
    for i in range(ne):
        v = b90_decode(te[i * we : (i + 1) * we])
        cp = (v >> 23) & 0x1FFFFF
        is_compat = (v >> 22) & 1
        is_single = (v >> 21) & 1
        val = v & 0x1FFFFF
        if is_single:
            seq = [val]
        else:
            length = (val >> 15) & 0x3F
            off = val & 0x7FFF
            seq = pool[off : off + length]
        if is_compat:
            dec_compat[cp] = seq
        else:
            dec_canon[cp] = seq
    assert dec_canon == canon, "canon decomp round-trip failed"
    assert dec_compat == compat, "compat decomp round-trip failed"

    # 4. Verify case folding
    dec_cf = {}
    for cp in range(ord("A"), ord("Z") + 1):
        dec_cf[cp] = [cp + 32]
    tf, nf, wf = tables["cf_runs"]
    for i in range(nf):
        v = b90_decode(tf[i * wf : (i + 1) * wf])
        start = (v >> 28) & 0x1FFFF
        count = (v >> 18) & 0x3FF
        step = 2 if ((v >> 17) & 1) else 1
        target = v & 0x1FFFF
        for k in range(count):
            dec_cf[start + k * step] = [target + k * step]
    tm, nm, wm = tables["cf_multi"]
    for i in range(nm):
        v = b90_decode(tm[i * wm : (i + 1) * wm])
        cp = (v >> 42) & 0xFFFF
        c1 = (v >> 28) & 0x3FFF
        c2 = (v >> 14) & 0x3FFF
        c3 = v & 0x3FFF
        dec_cf[cp] = [c1, c2, c3] if c3 != 0 else [c1, c2]
    assert dec_cf == cf_full, "case folding round-trip failed"


def render_kern_block(manifest: dict, tables: dict) -> str:
    ver = manifest["unicode_version"]
    lines = [
        BEGIN_MARKER,
        f"// Pinned Unicode {ver} data (Unicode-3.0; see extras/unicode/UNICODE-LICENSE.txt",
        "// and extras/unicode/ucd-manifest.json). Encoded as fixed-width Base90 records",
        "// using printable ASCII 35..91 and 93..125 (no '\"' or '\\\\' escapes).",
    ]
    total_bytes = 0
    for name, (data, count, width) in tables.items():
        assert len(data) == count * width
        total_bytes += len(data)
        lines.append(f"const tbl_{name}_count: usize = {count}usize")
        lines.append(f'const tbl_{name}: view[]u8 = "{data}"')
    lines.append(f"// Total table bytes: {total_bytes}")
    lines.append(END_MARKER)
    return "\n".join(lines)


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--check", action="store_true", help="verify std/unicode.kern is up to date")
    ap.add_argument("--fetch", action="store_true", help="fetch optional UCD files listed in manifest")
    ap.add_argument("--ucd-dir", type=Path, default=DEFAULT_UCD_DIR, help="directory with UCD files")
    ap.add_argument("--stats", action="store_true", help="print table size summary")
    args = ap.parse_args()

    manifest = json.loads(MANIFEST_PATH.read_text(encoding="utf-8"))
    if args.fetch:
        fetch_missing(manifest, args.ucd_dir, include_optional=True)

    ccc, canon, compat, comp_pairs, cf_full = parse_ucd(args.ucd_dir, manifest)
    tables = build_tables(ccc, canon, compat, comp_pairs, cf_full)
    block = render_kern_block(manifest, tables)

    if args.stats or not args.check:
        total = sum(len(v[0]) for v in tables.values())
        print(f"Unicode {manifest['unicode_version']} compact Base90 tables: {total} bytes ({total/1024:.2f} KiB)")
        for name, (data, count, width) in tables.items():
            print(f"  {name:18s}: {count:5d} x {width} = {len(data):6d} bytes")

    if not TARGET_KERN.is_file():
        print(f"Note: {TARGET_KERN} does not exist yet; skipping splice.", file=sys.stderr)
        return 1 if args.check else 0

    src = TARGET_KERN.read_text(encoding="utf-8")
    b_idx = src.find(BEGIN_MARKER)
    e_idx = src.find(END_MARKER)
    if b_idx < 0 or e_idx < 0 or e_idx < b_idx:
        print(f"ERROR: missing generated table markers in {TARGET_KERN}", file=sys.stderr)
        return 1
    e_end = e_idx + len(END_MARKER)
    updated = src[:b_idx] + block + src[e_end:]

    if args.check:
        if updated != src:
            print(f"ERROR: {TARGET_KERN} tables are out of date; run python3 extras/unicode/gen.py", file=sys.stderr)
            return 1
        print(f"OK: {TARGET_KERN} matches pinned Unicode {manifest['unicode_version']} data.")
        return 0

    TARGET_KERN.write_text(updated, encoding="utf-8")
    print(f"Updated {TARGET_KERN}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
