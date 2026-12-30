"""Measure verified unsaved edits to the native compiler through kern lsp."""
import argparse
import csv
import json
import os
import signal
import statistics
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
ENTRY = ROOT / "selfhost/main.kern"
URI = ENTRY.as_uri()


def send(proc, method, params=None, request=None):
    msg = {"jsonrpc": "2.0", "method": method, "params": params or {}}
    if request is not None:
        msg["id"] = request
    data = json.dumps(msg, ensure_ascii=False).encode()
    proc.stdin.write(f"Content-Length: {len(data)}\r\n\r\n".encode() + data)
    proc.stdin.flush()


def receive(proc):
    header = proc.stdout.readline()
    if not header.startswith(b"Content-Length: ") or proc.stdout.readline() != b"\r\n":
        raise RuntimeError(f"unexpected reply header {header!r}")
    msg = json.loads(proc.stdout.read(int(header.split(b":")[1])))
    if msg.get("jsonrpc") != "2.0" or "error" in msg:
        raise RuntimeError(msg)
    return msg


def edit(proc, version, text, expected, inventory):
    # The native server finishes publishing before answering the next
    # request. Include transport, diagnostics and the outline in the time.
    doc = {"uri": URI, "version": version}
    start = time.perf_counter_ns()
    if version == 1:
        doc.update(text=text, languageId="kern")
        send(proc, "textDocument/didOpen", {"textDocument": doc})
    else:
        send(proc, "textDocument/didChange", {"textDocument": doc, "contentChanges": [{"text": text}]})
    send(proc, "textDocument/documentSymbol", {"textDocument": {"uri": URI}}, version)
    files = set()
    errors = []
    while True:
        msg = receive(proc)
        if msg.get("id") == version:
            elapsed = time.perf_counter_ns() - start
            if not any(sym["name"] == "main" for sym in msg["result"]):
                raise RuntimeError("missing main in the outline")
            break
        if msg.get("method") != "textDocument/publishDiagnostics":
            raise RuntimeError(msg)
        params = msg["params"]
        path = params["uri"]
        if path in files or (path == URI and params["version"] != version):
            raise RuntimeError(f"duplicate or stale publication for {path}")
        files.add(path)
        errors.extend((path, d["code"]) for d in params["diagnostics"])
    if URI not in files or (ROOT / "selfhost/resolve/lsp.kern").as_uri() not in files:
        raise RuntimeError("incomplete program")
    if (inventory and inventory != files) or errors != expected:
        raise RuntimeError(f"wrong program or diagnostics for version {version}: {errors}")
    inventory.update(files)
    return elapsed


def hover_sample(proc, request, text, site, signature):
    if text.count(site) != 1:
        raise RuntimeError(f"expected one declaration of {site!r}")
    prefix = text[:text.index(site)]
    column = len(prefix.rsplit("\n", 1)[-1].encode("utf-16-le")) // 2
    pos = {"line": prefix.count("\n"), "character": column}
    start = time.perf_counter_ns()
    send(proc, "textDocument/hover", {"textDocument": {"uri": URI}, "position": pos}, request)
    reply = receive(proc)
    elapsed = time.perf_counter_ns() - start
    result = reply.get("result") or {}
    body = result.get("contents", {}).get("value", "")
    if (reply.get("id") != request or signature not in body or "state: owned" not in body
            or result.get("range", {}).get("start") != pos):
        raise RuntimeError(f"incorrect ownership hover for {site!r}: {reply}")
    return elapsed, result


def completion_sample(proc, request, text, prefix="", change=None):
    site = "n := args.len()"
    if text.count(site) != 1:
        raise RuntimeError("update the completion site for selfhost/main.kern")
    before = text[:text.index(site)] + "n := args." + prefix
    column = len(before.rsplit("\n", 1)[-1].encode("utf-16-le")) // 2
    pos = {"line": before.count("\n"), "character": column}
    start = time.perf_counter_ns()
    if change is not None:
        doc = {"uri": URI, "version": request}
        send(proc, "textDocument/didChange", {"textDocument": doc, "contentChanges": [{"text": change}]})
    send(proc, "textDocument/completion", {"textDocument": {"uri": URI}, "position": pos}, request)
    reply = receive(proc)
    published = False
    while reply.get("method") == "textDocument/publishDiagnostics":
        params = reply["params"]
        if params["uri"] == URI:
            if params["version"] != request or (change == text and params["diagnostics"]):
                raise RuntimeError("stale diagnostics or unsuccessful repair")
            published = True
        reply = receive(proc)
    elapsed = time.perf_counter_ns() - start
    result = reply.get("result") or {}
    labels = [item["label"] for item in result.get("items", [])]
    if (reply.get("id") != request or published != (change is not None)
            or result.get("isIncomplete") is not False or "len" not in labels
            or ("push" not in labels and not prefix) or not all(s.startswith(prefix) for s in labels)):
        raise RuntimeError(f"incorrect completion at args.{prefix}: {reply}")
    return elapsed, result


def measure(proc, rounds, hover=False, completion=False):
    text = ENTRY.read_text()
    broken = text.replace("args := io.args()", "args := noSuchInput()", 1)
    changed = text.replace("return 2i32", "return 3i32", 1)
    if text in (broken, changed):
        raise RuntimeError("update the edit sites for selfhost/main.kern")
    send(proc, "initialize", {"capabilities": {}}, 0)
    if receive(proc).get("id") != 0:
        raise RuntimeError("initialize failed")
    files = set()
    version = 1
    opened = edit(proc, version, text, [], files)
    print(f"open {len(files)} files: {opened / 1e6:.2f} ms", file=sys.stderr)
    samples = []
    writer = csv.writer(sys.stdout, lineterminator="\n")
    metrics = ["repeat", "other_local"] if hover else ["error", "repair", "body", "restore"]
    if completion:
        metrics = ["repeat", "prefix", "unfinished_edit", "restore_edit"]
        unfinished = text.replace("n := args.len()", "n := args.", 1)
        version += 1
        first, initial = completion_sample(proc, version, text)
        print(f"first completion: {first / 1e6:.2f} ms", file=sys.stderr)
    writer.writerow(["round", *(m + "_ns" for m in metrics)])
    if hover:
        sites = [("args := io.args()", "local args: Vec[Vec[u8]]"), ("n := args.len()", "local n: usize")]
        version += 1
        first, initial = hover_sample(proc, version, text, *sites[0])
        print(f"first local hover: {first / 1e6:.2f} ms", file=sys.stderr)
    for i in range(rounds):
        row = []
        if hover:
            for index, site in enumerate(sites):
                version += 1
                elapsed, result = hover_sample(proc, version, text, *site)
                if index == 0 and result != initial:
                    raise RuntimeError("ownership changed without an edit")
                row.append(elapsed)
        elif completion:
            for prefix, change in (("", None), ("le", None), ("", unfinished), ("", text)):
                version += 1
                elapsed, result = completion_sample(proc, version, text, prefix, change)
                if not prefix and result != initial:
                    raise RuntimeError("inconsistent members after editing the selector")
                row.append(elapsed)
        else:
            for source in (broken, text, changed, text):
                version += 1
                expected = [(URI, "NAME_UNRESOLVED")] if source == broken else []
                row.append(edit(proc, version, source, expected, files))
        writer.writerow([i + 1, *row])
        samples.append(row)
    send(proc, "shutdown", request=version + 1)
    reply = receive(proc)
    if reply["id"] != version + 1 or reply["result"] is not None:
        raise RuntimeError(reply)
    send(proc, "exit")
    if proc.wait(timeout=10) or ENTRY.read_text() != text:
        raise RuntimeError("server failure or modified input")
    ms = [round(statistics.median(ns) / 1e6, 2) for ns in zip(*samples)]
    print(f"median ms ({', '.join(metrics)})", *ms, file=sys.stderr)


def timeout(signum, frame):
    raise TimeoutError("editor session timed out")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--rounds", type=int, default=7)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--completion", action="store_true", help="verify member lists with and without edits")
    mode.add_argument("--hover", action="store_true", help="measure repeated ownership queries on two locals")
    args = parser.parse_args()
    if args.rounds < 1:
        parser.error("--rounds must be positive")
    signal.signal(signal.SIGALRM, timeout)
    env = dict(os.environ, KERN_ROOT=str(ROOT), KERN_ALLOC_REPORT="0")
    with subprocess.Popen([args.compiler.resolve(), "lsp"], cwd=ROOT, env=env,
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
        signal.alarm(60 + 20 * args.rounds)
        try:
            measure(proc, args.rounds, args.hover, args.completion)
        finally:
            signal.alarm(0)
            if proc.poll() is None:
                proc.kill()


if __name__ == "__main__":
    main()
