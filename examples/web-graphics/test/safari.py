"""Run wasm32 qualification on macOS or an explicitly selected physical iPhone."""
import argparse
from base64 import b64decode
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import socket
import subprocess
from threading import Thread
import time
from urllib.error import HTTPError, URLError
from urllib.parse import urlsplit
from urllib.request import Request, urlopen

DIST = Path(__file__).resolve().parents[3] / "dist/web-graphics"
FILES = ("test.html", "box-test.html", "sculpture-test.html")
ORBITAL = "orbital/index-test.html"
METROPOLIS = "metropolis/index-test.html"


@contextmanager
def origin(remote, files):
    # Serve exactly the previously verified pages. A remote HTTPS deployment
    # must contain the same bytes before a browser session can start.
    pages = {name: (DIST / name).read_bytes() for name in files}
    if remote is not None:
        url = urlsplit(remote)
        if url.scheme != "https" or not url.hostname or url.query or url.fragment:
            raise ValueError("Expected an HTTPS directory URL")
        base = remote.rstrip("/") + "/"
        for name, data in pages.items():
            with urlopen(base + name, timeout=30) as response:
                if response.geturl() != base + name or response.read(len(data) + 1) != data:
                    raise ValueError("Wrong deployed artifact " + name)
        yield base
        return

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            path = urlsplit(self.path).path
            if path[1:] not in pages:
                self.send_error(404)
                return
            data = pages[path[1:]]
            self.send_response(200)
            self.send_header("Content-Type", "text/html")
            self.send_header("Cache-Control", "no-store")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as http:
        thread = Thread(target=http.serve_forever, daemon=True)
        thread.start()
        try:
            yield f"http://127.0.0.1:{http.server_port}/"
        finally:
            http.shutdown()
            thread.join()


def orbital(evaluate, backend):
    """Check the actual header, the controls and the first automatic burn."""
    header = evaluate("return document.querySelector('#backend').textContent")
    assert header == backend + " · wasm32", header
    evaluate("document.querySelector('#pilot').click()")
    for _ in range(100):
        result = evaluate("""
          const t = orb.host.stats.summary;
          return {pilot:t.pilot, ticks:t.ticks, z:t.z, stopped:orb.host.stats.stopped};
        """)
        if result["ticks"] > 30:
            break
        time.sleep(0.1)
    assert result["pilot"] == 1 and result["z"] < 38 and not result["stopped"], result
    return result


def metropolis(evaluate):
    """Desktop smoke only. Pause before setup and wait for each UI acknowledgment."""
    def snapshot():
        state = evaluate("""
          const {summary:s, stopped, lastBytes, memoryBytes} = metro.host.stats;
          return {...s, stopped, lastBytes, memoryBytes,
            header:document.querySelector('#backend').textContent,
            state:document.querySelector('#state').textContent};
        """)
        assert not state["stopped"] and state["cars"] == 2048 and not state["result"], state
        return state

    initial = snapshot()
    assert initial["tick"] == 0 and initial["selected"] == 166 and not initial["closed"], initial
    assert "wasm32" in initial["header"], initial
    hits = evaluate("""
      const {view} = metro.host;
      return [-36,-18,0,18,36].map(x => {
        const p = view.camera.position.clone().set(x,0,-60).project(view.camera);
        return view.pick(p.x,p.y);
      });
    """)
    # Moving cars can obscure individual rays. Require a direct hit on
    # Central's deck, paint or arch somewhere along the projected span.
    assert any((2000 <= hit["id"] <= 2002 and hit["instance"] == 165)
               or 2200 <= hit["id"] < 2300 for hit in hits), hits
    for button, tick, closed in (("action", 0, 166), ("step", 1, 166), ("action", 1, 0)):
        seq = evaluate(f"""
          const seq = metro.host.stats.summary.seq;
          document.getElementById('{button}').click();
          return seq + 1;
        """)
        for _ in range(100):
            result = snapshot()
            if result["seq"] == seq:
                break
            time.sleep(0.05)
        assert result["seq"] == seq and result["tick"] == tick and result["closed"] == closed, result
        assert result["state"] == ("Closed" if closed else "Open"), result
        assert result["memoryBytes"] == initial["memoryBytes"] and result["lastBytes"] <= 512*1024, result
        assert result["reroutes"] > 0, result
    return {"hits": hits, **result}


def run(port, base, phone, files):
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
    options = {"browserName": "Safari", "platformName": "iOS" if phone else "macOS"}
    if phone:
        options.update({"safari:useSimulator": False, "safari:deviceType": "iPhone"})
    session = request("session", {"capabilities": {"alwaysMatch": options}})
    root = "session/" + session["sessionId"]
    platform = "iphone" if phone else "mac"

    def evaluate(script):
        return request(root + "/execute/sync", {"script": script, "args": []})

    try:
        caps = session["capabilities"]
        print(platform, "Safari", caps["browserVersion"], caps["platformName"], caps.get("platformVersion"))
        if phone:
            assert caps["platformName"].lower() == "ios" and not caps.get("safari:useSimulator")
        for mode in ("auto", "webgl2", "webgpu"):
            for name in files:
                url = base + name + "?renderer=" + mode
                if name == METROPOLIS:
                    url += "&paused=1"
                request(root + "/url", {"url": url})
                for _ in range(150):
                    status = evaluate("""
                      return document.querySelector('#failure:not([hidden]) p')?.textContent ||
                        document.documentElement.dataset.ready ||
                        document.querySelector('#error')?.textContent || window.preview?.backend ||
                        (window.host?.stats.frameCount && host.stats.backend);
                    """)
                    if status:
                        break
                    time.sleep(0.1)
                if status not in (("webgpu", "webgl2") if mode == "auto" else (mode,)):
                    raise RuntimeError(f"{name} {mode}: {status}")
                if name == METROPOLIS:
                    result = metropolis(evaluate)
                elif name == ORBITAL:
                    result = orbital(evaluate, status)
                elif name == "test.html":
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
                    assert result["c"] == {**result["b"], "frames": result["b"]["frames"]+120}
                else:
                    result = evaluate("""
                      host.pause(true);
                      const {width,height}=host.renderer().domElement;
                      const c = document.createElement('canvas');
                      c.width=c.height=256;
                      const ctx=c.getContext('2d');
                      host.renderer().render(host.view.scene,host.view.camera);
                      ctx.drawImage(host.renderer().domElement,0,0,256,256);
                      const pixels=ctx.getImageData(0,0,256,256).data;
                      let visible=0,hit=0;
                      for(let i=0;i<pixels.length;i+=4) {
                        if(pixels[i+3]<128 || pixels[i+1]<60) continue;
                        visible++;
                        if(!hit && visible>50) hit=host.view.pick((i/4%256)/128-1,1-Math.floor(i/1024)/128).id;
                      }
                      return {width,height,visible,hit,pins:host.view.get(9)?.count || 0,...host.stats};
                    """)
                    assert result["visible"] > 100 and result["hit"] and not result["stopped"], result
                    assert result["pins"] == (1024 if name == "sculpture-test.html" else 0)
                image = b64decode(request(root + "/screenshot"))
                label = name[:-5].replace("/", "-")
                (DIST / f"safari-{platform}-{label}-{mode}.png").write_bytes(image)
                print(name, mode, status, result)
    finally:
        request(root, method="DELETE")


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Safari qualification requires Python assertions")
    parser = argparse.ArgumentParser(description=__doc__)
    selection = parser.add_mutually_exclusive_group()
    selection.add_argument("--iphone", metavar="HTTPS_DIRECTORY")
    selection.add_argument("--metropolis", action="store_true", help="only the desktop Metropolis smoke")
    selection.add_argument("--orbital", action="store_true", help="only the desktop Orbital smoke")
    args = parser.parse_args()
    # Keep the physical iPhone HTTPS artifact set separate from desktop coverage.
    files = FILES
    if args.orbital:
        files = (ORBITAL,)
    elif args.iphone is None:
        files = (METROPOLIS,) if args.metropolis else (*FILES, METROPOLIS)
    with origin(args.iphone, files) as base:
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        with subprocess.Popen(["/usr/bin/safaridriver", "-p", str(port)]) as driver:
            try:
                run(port, base, args.iphone is not None, files)
            finally:
                driver.terminate()
