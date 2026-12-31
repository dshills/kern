"""Exercise a built krg as a subprocess, with optional rg differential checks."""
import argparse
import base64
import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import tempfile


def run(binary, root, args, data=b""):
    env = os.environ.copy()
    env.pop("RIPGREP_CONFIG_PATH", None)
    env["HOME"] = str(root)
    env["XDG_CONFIG_HOME"] = str(root)
    proc = subprocess.run([binary, *args], input=data, stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE, cwd=root, env=env, timeout=12)
    return proc.returncode, proc.stdout, proc.stderr


def fixture(root):
    for name in (".git/info", "src/sub", "ignored", ".hidden", "obj", "other"):
        (root / name).mkdir(parents=True)
    for name in ("src/main.go", "src/a.c", "src/sub/test1.go", "src/sub/test2.c",
                 "ignored/skip.go", "obj/skip", "other/debug.tmp", "keep.tmp", "other/x.log",
                 ".hidden/a.go", "-name", "src/sub/about.md", "local.txt", "x.py"):
        (root / name).write_text("match\n")
    (root / ".gitignore").write_text("ignored/\n*.log\n*.tmp\n!keep.tmp\n/obj/\n")
    (root / ".git/info/exclude").write_text("local.txt\n")
    (root / "src/.ignore").write_text("sub/test*.c\n")
    (root / "src/sub/.rgignore").write_text("!test2.c\n")
    (root / "bin").write_bytes(b"xx\x00match\nmatch\n")
    (root / "empty").touch()
    (root / "sample").write_bytes(b"first\nhit one hit\nhit\n\nword\nsix\nseven\nhit\nfinal")
    (root / "copy").write_bytes((root / "sample").read_bytes())
    (root / "patterns").write_text("first\nsix\n")
    (root / "alias").symlink_to("src", target_is_directory=True)


def check(binary, root):
    def expect(cmd, output, code=0, data=b""):
        got, stdout, stderr = run(binary, root, shlex.split(cmd), data)
        assert (got, stdout) == (code, output), (cmd, got, stdout[:200], stderr[:200])
        if code != 2:
            assert not stderr, (cmd, stderr[:200])

    expect("-n hit sample", b"2:hit one hit\n3:hit\n8:hit\n")
    expect("-o --column hit sample", b"2:1:hit\n2:9:hit\n3:1:hit\n8:1:hit\n")
    expect("-C1 -n hit sample", b"1-first\n2:hit one hit\n3:hit\n4-\n--\n7-seven\n8:hit\n9-final\n")
    expect("-m1 -n -A2 hit sample", b"2:hit one hit\n3:hit\n4-\n")
    expect("-e first -e final sample", b"first\nfinal\n")
    expect("-f patterns sample", b"first\nsix\n")
    expect("-f - sample", b"first\nsix\n", data=b"first\r\nsix")
    expect("-ix hit sample", b"hit\nhit\n")
    expect("-o -c hit sample", b"4\n")
    expect("-v -c hit sample", b"6\n")
    expect("--files-without-match hit sample empty", b"empty\n")
    expect("--sort path --files -t go", b"src/main.go\nsrc/sub/test1.go\n")
    expect("--sort path --files -g 'src/**/test?.{c,go}'", b"src/sub/test1.go\nsrc/sub/test2.c\n")
    expect("--sort path --files -g '*.tmp'", b"keep.tmp\nother/debug.tmp\n")
    expect("--sort path --files -g '*.log' -0", b"other/x.log\0")
    expect("-F -- '-x'", b"a-x\n", data=b"a-x\nz\n")
    expect("-n '^x' -", b"2:x\r\n", data=b"y\r\nx\r\n")
    expect("-in -o '([a-z]+)=(\\d+)' -r '$2:$1'", b"1:20:A\n1:40:B\n", data=b"A=20 B=40")
    expect("-r '$1:$2' '(hit) (one)' sample", b"hit:one hit\n")
    code, stdout, err = run(binary, root, ["-q", "match", "missing", "src/main.go"])
    assert code == 0 and not stdout and b"missing" in err
    expect("-q hit empty", b"", 1)
    expect("--no-messages hit missing sample", b"sample:hit one hit\nsample:hit\nsample:hit\n", 2)
    expect("match ignored/skip.go", b"match\n")
    expect("-a match bin", b"xx\x00match\nmatch\n")
    expect("-n --column -o match", b"1:65535:match\n2:80001:match\n",
           data=b"x"*65534 + b"match\n" + b"y"*80000 + b"match")
    expect("--count-matches '^|$'", b"5\n", data=b"alpha\n\nbeta\n")
    # Force both a partial literal across the first block and a block of misses.
    sparse = b"skip\n" * 13106 + b"xxneedle\n" + b"skip\n" * 40000 + b"needle"
    expect("-n needle", b"13107:xxneedle\n53108:needle\n", data=sparse)
    expect("-n 'needle[0-9]+'", b"13107:xxneedle42\n53108:needle42\n",
           data=sparse.replace(b"needle", b"needle42"))
    for pattern in ("-i NEEDle", "-S needle", "'(?i)NEEDLE'", "-i 'need[l]e$'"):
        expect(f"-n {pattern}", b"13107:xxneedle\n53108:needle\n", data=sparse)
    expect("-n -S NEEDLE", b"", 1, data=sparse)
    for pattern in ("alpha|beta", "bet(a)?", "be(t|ef)", "z*beta", "^(bet)a$", "bet[a-z]"):
        expect(f"-n '{pattern}'", b"501:beta\n", data=b"none\n" * 500 + b"beta\n")
    expect("needle", b"needle\n" * 12000, data=b"needle\n" * 12000)
    for bad in ("", "'(' sample", "'[z-a]' sample", "-g '[' hit .", "-e", "--bogus", "-j9999 a", "-m-1 a", "-t unknown a"):
        code, _, err = run(binary, root, shlex.split(bad))
        assert code == 2 and b"krg:" in err, (bad, code, err)

    data = b"skip\nbefore\nhit\xff hit\nlast"
    code, stdout, stderr = run(binary, root, ["--json", "-C1", "hit"], data)
    assert code == 0 and not stderr
    events = [json.loads(line) for line in stdout.splitlines()]
    assert [e["type"] for e in events] == ["begin", "context", "match", "context", "end", "summary"]
    m = events[2]["data"]
    assert m["absolute_offset"] == 12 and m["line_number"] == 3
    assert base64.b64decode(m["lines"]["bytes"]) == b"hit\xff hit\n"
    assert [(s["start"], s["end"]) for s in m["submatches"]] == [(0, 3), (5, 8)]
    stats = events[-1]["data"]["stats"]
    assert stats["matches"] == 2 and stats["bytes_searched"] == len(data)
    assert events[3]["data"]["lines"] == {"text": "last"}

    late = root / "late"
    late.mkdir()
    (late / "binary").write_bytes(b"hit\n" * 16384 + b"\0hit\n")
    code, stdout, stderr = run(binary, root, ["--json", "hit", "late"])
    assert code == 0 and not stderr
    end, summary = [json.loads(line) for line in stdout.splitlines()[-2:]]
    assert end["type"] == "end" and end["data"]["binary_offset"] == 65536
    assert summary["type"] == "summary" and summary["data"]["stats"]["matches"] == 16384
    shutil.rmtree(late)

    (root / "alias-loop").symlink_to(".", target_is_directory=True)
    code, _, err = run(binary, root, ["-L", "--files"])
    assert code == 2 and b"loop" in err
    (root / "alias-loop").unlink()
    # More than the job queue can hold. Compare whole lines across workers.
    many = root / "many"
    many.mkdir()
    try:
        for i in range(150):
            (many / str(i)).write_text("match " + str(i) + "\nno\nmatch\n")
        serial = run(binary, root, ["-j1", "-n", "match", "many"])
        parallel = run(binary, root, ["-j8", "-n", "match", "many"])
        assert serial[0] == parallel[0] == 0 and not serial[2] and not parallel[2]
        assert len(serial[1].splitlines()) == 300
        assert sorted(serial[1].splitlines()) == sorted(parallel[1].splitlines())
    finally:
        shutil.rmtree(many)
    check_options(binary, root)
    check_walk(binary, root)
    print("Passed native CLI, JSON, traversal and worker checks")


def check_options(binary, root):
    def refused(args, message):
        got = run(binary, root, args)
        assert got == (2, b"", f"krg: {message}\n".encode()), (args, got)

    def hits(args, output, data=b""):
        got = run(binary, root, args, data)
        assert got == (0, output, b""), (args, got)

    # A diagnostic quotes the whole argument, not just the option's name.
    for arg in ("--bogus", "---", "-z", "-nz", "-n-", "-n=", "-nz=x", "-n\u00e9", "--Files", "--file-"):
        refused([arg, "hit"], "unknown option: " + arg)
    for arg in ("--bogus=x", "--bogus=", "--=x", "--=", "---=x", "--count=1", "--count=", "--help=x"):
        refused([arg, "hit"], "unexpected value for " + arg)
    for arg in ("-e", "-ne", "--regexp", "-m", "--max-count", "--color", "-uuj"):
        refused([arg], "missing value for " + arg)
    refused(["-m", "", "hit"], "expected a nonnegative integer, got ")
    refused(["--max-count=", "hit"], "expected a nonnegative integer, got ")
    refused(["-m=1", "hit"], "expected a nonnegative integer, got =1")
    refused(["-j257", "hit"], "value too large: 257")
    refused(["-e", "--bogus", "-t", "--"], "unknown file type: --")

    # Options take effect in order, so the first problem or exit wins.
    refused(["-m", "x", "--bogus"], "expected a nonnegative integer, got x")
    refused(["--bogus", "-m", "x"], "unknown option: --bogus")
    refused(["-tnope", "--help"], "unknown file type: nope")
    hits(["-nV", "--bogus"], b"krg 0.1 (Kern)\n")
    hits(["--version", "-e"], b"krg 0.1 (Kern)\n")
    got = run(binary, root, ["-Vz"])
    assert got == (0, b"krg 0.1 (Kern)\n", b""), got

    # Clusters, attached and detached values, and values that look like options.
    for args in (["-nm1"], ["-nm", "1"], ["-n", "--max-count=1"], ["-n", "--max-count", "1"]):
        hits([*args, "hit", "sample"], b"2:hit one hit\n")
        hits(["hit", *args, "sample"], b"2:hit one hit\n")
        hits(["hit", "sample", *args], b"2:hit one hit\n")
    hits(["-ce", "-n", "-"], b"1\n", b"a-n\nb\n")
    hits(["-F", "-e=x"], b"a=x\n", b"a=x\nx\n")
    hits(["-F", "--regexp=a=b"], b"a=b\n", b"a=b\na\n")
    hits(["-Fe", "--", "-"], b"x--\n", b"x--\ny\n")
    hits(["-c", "--regexp="], b"2\n", b"a\nb\n")
    hits(["-c", ""], b"2\n", b"a\nb\n")
    hits(["-r", "", "-o", "hit", "sample"], b"\n\n\n\n")
    # After "--" everything is positional, including another "--".
    hits(["-F", "--", "--", "-"], b"x--\n", b"x--\ny\n")
    hits(["match", "--", "-name"], b"match\n")
    print("Passed option parsing and diagnostic checks")


def check_walk(binary, root):
    # More sibling directories than queue slots. Each directory has distinct
    # rules and an inherited anchored rule that must survive handoff.
    tree = root / "branches"
    tree.mkdir()
    try:
        (tree / ".ignore").write_text("*/sub/skip.txt\n")
        expected = []
        for i in range(96):
            branch = tree / str(i)
            sub = branch / "sub"
            sub.mkdir(parents=True)
            (branch / ".rgignore").write_text(f"/sub/{i % 2}.txt\n")
            for name in ("skip", "0", "1"):
                (sub / f"{name}.txt").write_text("match\n")
            expected.append(f"branches/{i}/sub/{1 - i % 2}.txt".encode())
        for n in (1, 2, 8):
            code, out, err = run(binary, root, [f"-j{n}", "--files", "-0", "branches"])
            assert code == 0 and not err and out.endswith(b"\0")
            assert sorted(out[:-1].split(b"\0")) == sorted(expected)
            code, out, err = run(binary, root, [f"-j{n}", "match", "branches"])
            assert code == 0 and not err
            assert sorted(out.splitlines()) == sorted(p + b":match" for p in expected)
        ordered = run(binary, root, ["--sort", "path", "-j8", "--files", "branches"])
        assert ordered == run(binary, root, ["-j1", "--files", "branches"])
        assert run(binary, root, ["-j8", "--files", "-d2", "branches"]) == (1, b"", b"")

        # Aliases are independent visits. Only a link back up the active
        # ancestry is a loop, even after transferring work to another thread.
        (tree / "alias").symlink_to("0", target_is_directory=True)
        code, out, err = run(binary, root, ["-j8", "-L", "--files", "branches"])
        assert code == 0 and not err
        assert sorted(out.splitlines()) == sorted(expected + [b"branches/alias/sub/1.txt"])
        (tree / "1/sub/loop").symlink_to("../..", target_is_directory=True)
        code, out, err = run(binary, root, ["-j8", "-L", "--files", "branches"])
        assert code == 2 and b"symlink loop" in err
        assert sorted(out.splitlines()) == sorted(expected + [b"branches/alias/sub/1.txt"])
    finally:
        shutil.rmtree(tree)


def compare(binary, root):
    rg = shutil.which("rg")
    if not rg:
        raise SystemExit("Install ripgrep to use --compare")
    cases = [
        "--files", "--files .", "--files src", "--files --hidden", "--files -u",
        "--files -t go", "--files -T c", "--files -g '*.go'", "--files -g 'src/**/*.go'",
        "--files -g '!src/**'", "--files -g '*.{c,go}'", "--files -g '!src'",
        "--files -g '.*'", "--files -g 'src/*'", "--files -g '*.log'", "--files -g 'ignored/k'",
        "--files -d1 .", "--files -g '*.tmp'", "--files -g '!**/sub/*'", "--files -g '*.md'",
        "--files -g '/src/*' .", "--files -g '*.go' -g '!main.go'", "--files -g '!*.go' -t go",
        "--files empty", "--files --hidden ignored", "--files -g '*.go' -t c", "--files -L",
        "-c hit sample copy", "-o hit sample", "-n -m1 -C2 hit sample", "-cn hit sample",
        "-H --heading -n hit sample copy", "-n -C1 hit sample copy", "-l match bin", "match bin",
        "-cl hit sample", "-c match bin", "-m0 hit sample", "--files-without-match hit empty sample",
        "-n -o -B1 hit sample", "-v -C1 hit sample", "-n --column -o hit sample", "-i '^H' sample",
        "-n -v --column hit sample", "-n -w hit sample", "-n --heading hit sample",
        "-H -n --null hit sample", "-n -o 'a*' sample", "-on '^' sample", "--count-matches 'a*' sample",
        "-w hit sample", "-x hit sample", "-o '\\w+' sample", "-n -o '\\bhit\\b' sample",
        "--count-matches 'a|$' sample", "-l hit .", "--files-without-match hit .", "-c hit .",
        "--count-matches '^|$' sample", "-c '^' sample", "-i -F hi sample", "-n hit sample copy",
        "-r '$2/$1' '(hit) (one)' sample", "-e hit -e final sample", "-f patterns sample",
        "-S HIT sample", "-S hit sample", "--no-heading -n -C1 match src", "-0l match .",
    ]
    for cmd in cases:
        args = ["--sort", "path", *shlex.split(cmd)]
        want = run(rg, root, args)
        result = run(binary, root, args)
        assert result[:2] == want[:2], (cmd, result, want)
    print(f"Matched rg output and status for {len(cases)} cases")


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Run without -O to enable assertions")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("krg", type=Path)
    parser.add_argument("--compare", action="store_true")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="krg-test-") as tmp:
        root = Path(tmp)
        fixture(root)
        check(args.krg.resolve(), root)
        if args.compare:
            compare(args.krg.resolve(), root)
