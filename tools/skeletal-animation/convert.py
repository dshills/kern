"""Convert the small named, metre/second, +Y-up fixture format to flat JSON."""
import hashlib
import json
import math
import sys
from pathlib import Path


def require(condition, message):
    if not condition:
        raise ValueError(message)


def number(x):
    require(type(x) in (int, float) and math.isfinite(x), f"invalid number {x}")
    return float(x)


def value(channel, raw):
    require(isinstance(raw, list) and len(raw) == 3 + channel, "wrong component count")
    v = list(map(number, raw))
    if channel:
        scale = max(map(abs, v))
        require(scale > 0, "zero quaternion")
        v = [x / scale for x in v]
        length = math.hypot(*v)
        v = [x / length for x in v]
    else:
        # Match std/skeleton.max_translation for bind locals and motion keys.
        require(all(abs(x) <= 1e30 for x in v), "translation outside skeleton range")
    return v


def canonical(data):
    return json.dumps(data, sort_keys=True, separators=(",", ":"), allow_nan=False)


def convert(source):
    joints = source["joints"]
    require(1 <= len(joints) <= 256, "expected 1..256 joints")
    require(sum(j["parent"] is None for j in joints) == 1, "expected one root")
    pending = {j["name"]: j for j in joints}
    require(len(pending) == len(joints) and all(isinstance(n, str) and n for n in pending),
            "missing or duplicate joint name")
    order, bind = {}, []
    while pending:
        ready = sorted(n for n, j in pending.items() if j["parent"] is None or j["parent"] in order)
        require(ready, "cycle or unknown parent")
        for name in ready:
            j = pending.pop(name)
            require(set(j) == {"name", "parent", "translation", "rotation"}, "unsupported bind fields")
            order[name] = len(order)
            bind.append(dict(name=name, parent=order.get(j["parent"], -1),
                             translation=value(0, j["translation"]), rotation=value(1, j["rotation"])))
    rig = hashlib.sha256(canonical(bind).encode()).hexdigest()[:16]
    weights = []
    for row in source["weights"]:
        merged = {}
        for name, raw in row:
            w = number(raw)
            require(w >= 0, "negative weight")
            index = order[name]
            merged[index] = merged.get(index, 0.0) + w
        ranked = sorted(merged.items(), key=lambda pair: (-pair[1], pair[0]))
        kept = ranked[:4]
        total = sum(w for _, w in kept)
        require(0 < total and math.isfinite(total), "invalid weight total")
        kept += [(0, 0)] * (4 - len(kept))
        weights.append(dict(indices=[i if w else 0 for i, w in kept],
                            weights=[w / total for _, w in kept],
                            discarded=sum(w for _, w in ranked[4:])))
    clips = []
    for name, clip in sorted(source["clips"].items()):
        duration = number(clip["duration"])
        require(duration > 0, "nonpositive duration")
        times, tracks, vectors, rotations = [], [], [], []
        seen = set()
        for track in sorted(clip["tracks"], key=lambda t: (order[t["joint"]], t["channel"])):
            joint = order[track["joint"]]
            channel = track["channel"]
            require(channel in ("translation", "rotation"), f"unsupported channel {channel}")
            require(track["mode"] in ("step", "linear"), "unsupported interpolation")
            require((joint, channel) not in seen, "duplicate track")
            seen.add((joint, channel))
            kind = int(channel == "rotation")
            values = rotations if kind else vectors
            tracks.append(dict(joint=joint, channel=kind, mode=int(track["mode"] == "linear"),
                               first_time=len(times), first_value=len(values), count=len(track["keys"])))
            last = -1
            for t, raw in track["keys"]:
                t = number(t)
                require(last < t and 0 <= t <= duration, f"invalid key time {t} in {name}")
                times.append(t)
                values.append(value(kind, raw))
                last = t
        clips.append(dict(name=name, rig=rig, joints=len(bind), duration=duration,
                          tracks=tracks, times=times, vectors=vectors, rotations=rotations))
    return dict(provenance=source["provenance"], rig=rig, joints=bind, weights=weights, clips=clips)


if __name__ == "__main__":
    try:
        print(canonical(convert(json.loads(Path(sys.argv[1]).read_text()))))
    except (KeyError, TypeError, ValueError, OverflowError, OSError, IndexError) as exc:
        sys.exit(f"fixture conversion failed: {exc}")
