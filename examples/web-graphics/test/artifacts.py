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
WEB = ROOT / "examples/web-graphics"
MANIFEST = DIST / "web-graphics/artifacts.json"
sys.path.insert(0, str(ROOT / "tests/wasm64"))
from wasmtime_host import compile_module, engine


def metropolis(read, runtime, revision, wide):
    """Verify the nested release and test pages before including their hashes."""
    prefix = "web-graphics/metropolis/"
    suffix = "64" if wide else ""
    module = f"metropolis{suffix}.wasm"
    cull = f"metropolis-cull{suffix}.wasm"
    manifest = json.loads(read(prefix + f"manifest{suffix}.json"))
    package = json.loads((WEB / "package.json").read_text())
    license_text = (WEB / "node_modules/three/LICENSE").read_bytes()
    compile_module(runtime, DIST / prefix / module,
                   "scene_version scene_state_bytes scene_output_bytes scene_step", wide)
    compile_module(runtime, DIST / prefix / cull,
                   "cull_state_bytes cull_prepare cull_query cull_bounds cull_planes", wide)
    artifacts = {}

    def record(name):
        data = read(prefix + name)
        artifacts[name] = {"bytes": len(data), "sha256": sha256(data).hexdigest()}
        return data

    encoded = b64encode(record(module))
    encoded_cull = b64encode(record(cull))
    for test in (False, True):
        name = f"index{suffix}{'-test' if test else ''}.html"
        page = record(name)
        if encoded not in page or encoded_cull not in page or license_text not in page:
            raise ValueError("Missing embedded Metropolis module or license in " + name)
        if (b"window.metro=" in page) != test or (not test and b"fixedDelta" in page):
            raise ValueError("Incorrect Metropolis test hooks in " + name)
        if not test and len(page) > 5 * 1024 * 1024:
            raise ValueError("Oversized Metropolis page " + name)
    expected = {"revision": revision, "target": "wasm64" if wide else "wasm32",
                "scenario": "river-v1", "seed": 42, "artifacts": artifacts,
                "dependencies": package["dependencies"], "esbuild": package["devDependencies"]["esbuild"],
                "licenses": {"three": "MIT (included in HTML)"}}
    if manifest != expected:
        raise ValueError("Wrong Metropolis inventory for " + module)


def inventory(revision):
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
        metropolis(read, runtime, revision, wide)
    return {"revision": revision,
            "lock": sha256((WEB / "package-lock.json").read_bytes()).hexdigest(),
            "files": files}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--verify", action="store_true")
    parser.add_argument("--same-revision", action="store_true")
    args = parser.parse_args()
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    if args.verify:
        expected = json.loads(MANIFEST.read_text())
        if expected["revision"] != revision:
            if args.same_revision:
                sys.exit("Artifact revision differs from the checked-out commit")
            print("HEAD changed since build. Verifying original manifest", expected["revision"])
            revision = expected["revision"]
    result = inventory(revision)
    if args.verify:
        if expected != result:
            sys.exit("Artifact hashes or dependency lock changed")
    else:
        MANIFEST.write_text(json.dumps(result, sort_keys=True, indent=2) + "\n")
    print("Verified", len(result["files"]), "files", result["revision"], "manifest SHA-256", sha256(MANIFEST.read_bytes()).hexdigest())
