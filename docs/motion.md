# Playing a skeletal clip

Import `std/motion` for immutable clip data and stateless playback. Give each
actor its own clock, local pose buffers and world transform. Share the
prepared joints and clip streams across actors.

## Prepare once

Validate the skeleton first. Keep the rig ID with those joints. A
`motion.Clip` carries the expected u64 ID, joint count (1–256) and positive
finite duration in seconds. Pass the actual skeleton ID independently.

```kern
motion.validate_clip(clip, rig, len(joints), tracks, times, vectors, rotations)?
```

A track addresses one joint and one channel. Its `count` entries start at
`first_time` in the f64 seconds array and `first_value` in the channel's
array, either Vec3 translations in metres or unit xyzw quaternions. Use
`motion.translation` or `motion.rotation` and `motion.step` or
`motion.linear`. Empty and absent tracks leave the bind local unchanged.
Times increase strictly within each track, including the closed endpoints
0 and duration. Bind translations and translation keys must have finite
components in the inclusive range −1e30 to 1e30 metres, matching
`skeleton.max_translation`. Normalize rotations during preparation. Validation accepts
a squared length within 1e-9 of one.

Keep the validated streams immutable. Revalidate after edits. Sampling
rechecks binding, ranges, track uniqueness, mode, time and output capacity
before writing. It relies on the prepared key contents so a frame costs a
rest copy and one binary search per nonempty track. Track errors carry the
track index and BadKey carries the flat time index.

## Update one actor

Allocate at least `clip.joints` locals per sample. Use scratch buffers until
the entire update succeeds. The default keeps root motion in the pose.

```kern
interval := motion.advance(clock, signed_seconds, paused)?
motion.sample_into(clip, rig, joints, tracks, times, vectors, rotations,
                   interval.current, looping, false, scratch)?
```

Clamp includes the final key. Loop uses floor division, including negative
times. The first and last keys hold outside their span. Linear rotation
uses shortest-arc slerp. Exact keys retain the authored quaternion sign.

For extraction, pass true in place of false. The root keeps its bind XZ,
sampled height and sampled rotation. Compute movement from the same interval.

```kern
d := motion.root_delta(clip, rig, tracks, times, vectors, interval, looping)?
world := motion.world_delta(d, d, 0.0f64, heading)?
```

Heading is yaw in radians about +Y. Add world once to the actor position.
The difference of cycle counts multiplies the first-to-last displacement,
so a nonzero starting position cancels even across multiple wraps. Keep
the clock unwrapped. For a scrub use `motion.seek(seconds)?` instead of
advance and clear contact locks. Its equal endpoints produce zero movement,
even while paused.

## Crossfade

Advance both clocks independently. Advance the fade clock with real elapsed
seconds and the same pause flag. Evaluate `motion.fade(fade_interval, duration)?`.
Use its `pose` weight with the local blend in `std/pose`. For a masked blend
multiply that factor by the per-joint mask through the masked pose operation.
With extraction, use `motion.world_delta(delta_a, delta_b, weights.movement, heading)?`
for the two interval deltas. For a partial root mask multiply the movement
weight by the root mask too. Movement uses the fade at the interval midpoint.
A zero duration selects B immediately. Commit the pose, position and all
current clocks together only on success. Discard scratch on arithmetic errors.

## Reproduce the fixture

From the repository root run

```sh
python3 tools/skeletal-animation/convert.py tests/skeletal-animation/motion/authored.json
python3 tests/skeletal-animation/motion/run.py
```

The converter accepts the named joint and key records in
[authored.json](../tests/skeletal-animation/motion/authored.json) in runtime
axes and units. It emits compact JSON on stdout. Siblings sort by name in
breadth-first order. The ID is the first 16 hexadecimal digits of SHA-256
over the converter's canonical ordered bind JSON, including names, parents
and normalized rotations. Parse as u64 without passing through a floating
point number. Weights combine by joint, break ties by runtime index and
report discarded mass in source units before normalizing the retained four.
The tool preserves provenance and rejects unsupported channels and modes.

The runner needs Go, the self-hosted kern driver, Clang, wasm-ld and Node.
It builds a fresh Go driver to embed this checkout's standard library,
injects converted streams into the same Kern test for both targets and
checks native allocation reports and Wasm memory size. The fixture expects
a 2 m walk along −Z each second and a stationary two-second idle.
