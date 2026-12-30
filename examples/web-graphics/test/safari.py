"""Verify the wasm32 example on the installed Safari with Remote Automation enabled."""
from base64 import b64decode
import json
from pathlib import Path
import socket
import subprocess
import time
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen

DIST = Path(__file__).resolve().parents[3] / "dist/web-graphics"


def run(port):
    def request(route, body=None, method=None):
        data = None if body is None else json.dumps(body).encode()
        req = Request(f"http://127.0.0.1:{port}/{route}", data=data, method=method,
                      headers={"Content-Type": "application/json"})
        try:
            with urlopen(req, timeout=30) as response:
                return json.load(response)["value"]
        except HTTPError as error:
            raise RuntimeError(error.read().decode()) from error

    for _ in range(50):
        try:
            request("status")
            break
        except URLError:
            time.sleep(0.1)
    session = request("session", {"capabilities": {"alwaysMatch": {"browserName": "Safari"}}})
    root = "session/" + session["sessionId"]
    print("Safari", session["capabilities"]["browserVersion"])

    def evaluate(script):
        return request(root + "/execute/sync", {"script": script, "args": []})

    try:
        for mode in ("webgpu", "webgl2"):
            request(root + "/url", {"url": (DIST / "test.html").as_uri() + "?renderer=" + mode})
            for _ in range(100):
                status = evaluate("return window.preview?.backend || document.querySelector('#error').textContent")
                if status:
                    break
                time.sleep(0.1)
            if status != mode:
                raise RuntimeError(f"{mode}: {status}")
            result = evaluate("""
              const a = preview.stats();
              document.querySelector('[data-q="5"]').click();
              preview.draw();
              const b = preview.stats();
              preview.orbit();
              const c = preview.stats();
              const hit = Array.from({length:19},(_,i)=>preview.pick((i-9)/10,0)).some(Boolean);
              return {a,b,c,hit,miss:!preview.pick(-.99,.99)};
            """)
            assert result["hit"] and result["miss"], result
            assert result["b"]["meshCalls"] == result["a"]["meshCalls"] + 1
            assert result["c"] == {**result["b"], "frames":result["b"]["frames"]+120}
            image = b64decode(request(root + "/screenshot"))
            (DIST / f"safari-{mode}.png").write_bytes(image)
            print(mode, result)
    finally:
        request(root, method="DELETE")


if __name__ == "__main__":
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    with subprocess.Popen(["/usr/bin/safaridriver", "-p", str(port)]) as driver:
        try:
            run(port)
        finally:
            driver.terminate()
