"""Run from anywhere with Python 3, Go, kern, Node and wasm-ld on PATH."""
import copy
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
os.environ["KERN_ROOT"] = str(ROOT)
os.chdir(ROOT)


def run(*args):
    subprocess.run(args, check=True)


def converter_checks():
    # Exercise the same named-joint remapping with unsorted source records.
    sys.dont_write_bytecode = True
    sys.path.insert(0, str(ROOT / "tools/skeletal-animation"))
    from convert import convert
    src = json.loads((HERE / "authored.json").read_text())
    original = convert(src)
    for target in ("bind", "key"):
        fixture = copy.deepcopy(src)
        vector = (fixture["joints"][0]["translation"] if target == "bind" else
                  fixture["clips"]["walk"]["tracks"][0]["keys"][0][1])
        vector[:] = [-1e30, 0, 1e30]
        convert(fixture)
        for outside in (-1.01e30, 1.01e30):
            vector[1] = outside
            try:
                convert(fixture)
            except ValueError as exc:
                assert "translation outside skeleton range" in str(exc)
            else:
                raise AssertionError(target)

    src["joints"].reverse()
    src["clips"]["walk"]["tracks"].reverse()
    assert convert(src) == original
    src["joints"][0]["translation"][0] += 1
    assert convert(src)["rig"] != original["rig"]
    for name in ["a", "b", "c"]:
        src["joints"].append(dict(src["joints"][1], name=name))
    src["weights"] = [[[j["name"], 0.2] for j in src["joints"]]]
    row = convert(src)["weights"][0]
    assert row == dict(indices=[0, 1, 2, 3], weights=[0.25] * 4, discarded=0.2)
    for field, bad in [("channel", "scale"), ("mode", "cubic"), ("joint", "unknown")]:
        invalid = copy.deepcopy(src)
        invalid["clips"]["walk"]["tracks"][0][field] = bad
        try:
            convert(invalid)
        except (ValueError, KeyError):
            continue
        raise AssertionError(field)


def fixture():
    data = json.loads(subprocess.check_output([
        sys.executable, ROOT / "tools/skeletal-animation/convert.py", HERE / "authored.json"]))
    assert data["weights"][0]["indices"] == [0, 1, 0, 0]
    assert data["weights"][0]["weights"] == [0.5, 0.5, 0, 0]
    lines = [f"rig := {int(data['rig'], 16)}u64"]

    def array(name, kind, values):
        lines.append(f"var {name}: [{len(values)}]{kind} = [{', '.join(values)}]")

    def vec(v):
        return "geometry.vec3(" + ", ".join(f"{x}f64" for x in v) + ")"

    def quat(q):
        return "linalg.quat(" + ", ".join(f"{x}f64" for x in q) + ")"

    array("joints", "skeleton.Joint", [
        "skeleton.Joint { parent: %di32, bind: skeleton.Local { translation: %s, rotation: %s } }"
        % (j["parent"], vec(j["translation"]), quat(j["rotation"])) for j in data["joints"]])
    for c in data["clips"]:
        lines.append("%s := motion.Clip { rig: %du64, joints: %dusize, duration: %sf64 }"
                     % (c["name"], int(c["rig"], 16), c["joints"], c["duration"]))
        walk = c["name"] == "walk"
        array("tracks" if walk else "still", "motion.Track", [
            "motion.Track { " + ", ".join(f"{k}: {v}" + ("u8" if k in ("mode", "channel") else "usize")
                                          for k, v in t.items()) + " }" for t in c["tracks"]])
        array("times" if walk else "key", "f64", [f"{x}f64" for x in c["times"]])
        array("rotations" if walk else "constant", "linalg.Quat", list(map(quat, c["rotations"])))
        if walk:
            array("vectors", "geometry.Vec3", list(map(vec, c["vectors"])))
    return (HERE / "play.kern.in").read_text().replace("// INPUT", "\n    ".join(lines))


converter_checks()
with tempfile.TemporaryDirectory(dir=HERE) as tmp:
    out = Path(tmp)
    ref = out / "reference"
    run("go", "build", "-o", ref, "./cmd/kern")
    code = fixture()
    for driver in [ref, "kern"]:
        for wasm in [False, True]:
            print(driver, "wasm32" if wasm else "native", flush=True)
            source = out / "main.kern"
            source.write_text(code + ('extern "C" func check_motion() -> i32 { return run() }\n'
                                      if wasm else "func main() -> i32 { return run() }\n"))
            binary = out / ("test.wasm" if wasm else "test")
            run(driver, "build", *(["--target=wasm32"] if wasm else []), "-o", binary, source)
            if wasm:
                run("node", "-e", """
                const mod = new WebAssembly.Module(require('fs').readFileSync(process.argv[1]))
                const e = new WebAssembly.Instance(mod, {env:{kern_trap(code){throw Error(code)}}}).exports
                const size = e.memory.buffer.byteLength
                for (let i = 0; i < 80; i++) {
                    const result = e.check_motion()
                    if (result) throw Error('case ' + result)
                }
                if (size !== e.memory.buffer.byteLength) throw Error('memory grew')
                """, binary)
            else:
                result = subprocess.run([binary], check=True, capture_output=True,
                                        env=dict(os.environ, KERN_ALLOC_REPORT="1"))
                assert json.loads(result.stderr)["alloc"]["total"] == 0
