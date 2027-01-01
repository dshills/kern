"""Opt-in desktop Safari smoke for the shared wasm32 Wildlife viewer."""
import argparse
from base64 import b64decode
import json
from pathlib import Path
import runpy
import socket
import subprocess
import time
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen

ROOT = Path(__file__).resolve().parents[3]
# Reuse the loopback server and its exact-file allowlist without running
# the generic scene checks (Wildlife has its own replay and pause protocol).
shared = runpy.run_path(str(ROOT / "examples/web-graphics/test/safari.py"))
PAGE = "wildlife/scene-test.html"
MODES = ("auto", "webgl2", "webgpu")


def wildlife(evaluate, mode):
    def wait(condition=None):
        deadline = time.monotonic() + 20
        while True:
            state = evaluate("""
              const s = window.host?.stats;
              return {error: document.querySelector('#error')?.textContent,
                stopped: s?.stopped, backend: s?.backend, frame: s?.frameCount,
                updates: s?.geometryUpdates, z: window.host?.view.get(1)?.position.z,
                header: document.querySelector('#status')?.textContent,
                play: document.querySelector('#play')?.textContent,
                selection: document.querySelector('#selection')?.textContent};
            """)
            assert not state.get("error") and not state.get("stopped"), state
            if condition is None or condition(state):
                return state
            if time.monotonic() >= deadline:
                raise TimeoutError(f"{mode}: {state}")
            time.sleep(0.1)

    initial = wait(lambda s: s.get("frame"))
    backend = initial["backend"]
    assert backend in (MODES[1:] if mode == "auto" else (mode,)), initial
    assert backend.upper() in initial["header"] and "wasm32" in initial["header"], initial
    context = evaluate("""
      const canvas = document.querySelector('#stage canvas');
      return canvas.getContext(host.stats.backend)?.constructor.name;
    """)
    assert context == {"webgpu": "GPUCanvasContext", "webgl2": "WebGL2RenderingContext"}[backend], context

    toggle = "document.querySelector('#play').click()"
    if initial["play"] == "Play":  # Reduced motion starts paused.
        evaluate(toggle)
    walking = wait(lambda s: s["z"] < -0.6 and s["updates"] > initial["updates"])
    evaluate(toggle)
    paused = wait(lambda s: s["play"] == "Play" and s["frame"] > walking["frame"])
    time.sleep(0.3)
    still = wait()
    assert (still["z"], still["updates"]) == (paused["z"], paused["updates"]), still

    # Same canvas location as tests/web-graphics/wildlife.browser.mjs.
    evaluate("""
      const canvas = document.querySelector('#stage canvas');
      const r = canvas.getBoundingClientRect();
      for (const type of ['pointerdown','pointerup']) {
        canvas.dispatchEvent(new PointerEvent(type, {isPrimary:true, pointerId:1,
          button:0, clientX:r.left+r.width*.5, clientY:r.top+r.height*.45}));
      }
    """)
    replay = wait(lambda s: s["z"] == 0)
    assert replay["play"] == "Play" and replay["selection"] in [f"Node {i}" for i in range(30, 35)], replay
    evaluate(toggle)
    resumed = wait(lambda s: s["z"] < 0)
    assert resumed["backend"] == backend and resumed["play"] == "Pause", resumed
    print(mode, initial["header"], "paused z", paused["z"], "replayed", replay["selection"])


def run(port, base, modes):
    def request(route, body=None, method=None):
        data = None if body is None else json.dumps(body).encode()
        req = Request(f"http://127.0.0.1:{port}/{route}", data=data, method=method,
                      headers={"Content-Type": "application/json"})
        try:
            with urlopen(req, timeout=60) as response:
                return json.load(response)["value"]
        except HTTPError as error:
            raise RuntimeError(error.read().decode()) from error

    for _ in range(50):
        try:
            request("status")
            break
        except URLError:
            time.sleep(0.1)
    else:
        raise RuntimeError("safaridriver did not start")
    options = {"browserName": "Safari", "platformName": "macOS"}
    session = request("session", {"capabilities": {"alwaysMatch": options}})
    root = "session/" + session["sessionId"]

    def evaluate(script):
        return request(root + "/execute/sync", {"script": script, "args": []})

    try:
        caps = session["capabilities"]
        print("Safari", caps["browserVersion"], caps["platformName"], caps.get("platformVersion"))
        for mode in modes:
            request(root + "/url", {"url": base + PAGE + "?renderer=" + mode})
            wildlife(evaluate, mode)
            image = b64decode(request(root + "/screenshot"))
            (shared["DIST"] / f"safari-mac-wildlife-{mode}.png").write_bytes(image)
    finally:
        request(root, method="DELETE")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mode", choices=MODES, action="append", help="repeatable, default all three")
    args = parser.parse_args()
    if not __debug__:
        parser.error("Safari checks require Python assertions")
    with shared["origin"](None, (PAGE,)) as base:
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        with subprocess.Popen(["/usr/bin/safaridriver", "-p", str(port)]) as driver:
            try:
                run(port, base, args.mode or MODES)
            finally:
                driver.terminate()
