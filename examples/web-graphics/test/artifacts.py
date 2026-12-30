"""Validate and identify exactly the inputs that are handed to the browser jobs."""
import argparse
from base64 import b64encode
from hashlib import sha256
from importlib.metadata import version
import json
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[3]
DIST = ROOT / "dist"
MANIFEST = DIST / "web-graphics/artifacts.json"
sys.path.insert(0, str(ROOT / "tests/wasm64"))
from wasmtime_host import compile_module, engine


def inventory():
    if not __debug__ or version("wasmtime") != "51.0.0":
        raise RuntimeError("Use Python with assertions enabled and wasmtime==51.0.0")
    files = {}

    def read(name):
        data = (DIST / name).read_bytes()
        files[name] = sha256(data).hexdigest()
        return data

    for wide in (False, True):
        runtime = engine(wide)
        suffix = "64" if wide else ""
        for name in ("box", "sculpture", "knot"):
            stem = "web-graphics/" + name + suffix
            if name == "knot":
                path = "wasm/webgl/" + ("knot.wasm" if wide else "knot32.wasm")
                exports = "mesh_bytes knot_mesh"
                pages = ["web-graphics/" + prefix + suffix for prefix in ("test", "index")]
                if wide:
                    pages.append("wasm/webgl/index")
            else:
                path = stem + ".wasm"
                exports = "scene_version scene_state_bytes scene_output_bytes scene_step"
                pages = [stem, stem + "-test"]
            compile_module(runtime, DIST / path, exports, wide)
            encoded = b64encode(read(path))
            if name != "knot":
                info = json.loads(read(stem + ".json"))
                if info["sha256"] != files[path] or info["target"] != ("wasm64" if wide else "wasm32"):
                    raise ValueError("Wrong scene inventory for " + name)
            for page in pages:
                html = read(page + ".html")
                if encoded not in html:
                    raise ValueError("Wrong embedded Wasm in " + page)
                if "test" not in page and any(k in html for k in (b"fixedDelta", b"extraMeshWrites", b"benchmarkKnot")):
                    raise ValueError("Benchmark code in " + page)
    return {"revision": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip(),
            "lock": sha256((ROOT / "examples/web-graphics/package-lock.json").read_bytes()).hexdigest(),
            "files": files}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--verify", action="store_true")
    parser.add_argument("--same-revision", action="store_true")
    args = parser.parse_args()
    result = inventory()
    if args.verify:
        expected = json.loads(MANIFEST.read_text())
        if expected["revision"] != result["revision"]:
            if args.same_revision:
                sys.exit("Artifact revision differs from the checked-out commit")
            print("HEAD changed since build. Verifying original manifest", expected["revision"])
            result["revision"] = expected["revision"]
        if expected != result:
            sys.exit("Artifact hashes or dependency lock changed")
    else:
        MANIFEST.write_text(json.dumps(result, sort_keys=True, indent=2) + "\n")
    print("Verified", len(result["files"]), "files", result["revision"], "manifest SHA-256", sha256(MANIFEST.read_bytes()).hexdigest())
