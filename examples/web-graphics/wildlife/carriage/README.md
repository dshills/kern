# Walk, stop and idle clips

`carriage` plays three `std/motion` clips on the neck, head, ears and tail
of the deer. The [gait](../gait/README.md) generates the rest of the body.

```kern
var clips: carriage.Clips = zero()
carriage.Prepare(clips)  // once when binding the rig
carriage.Apply(clips, plan, joints, walking, seconds, locals)?
```

`walking` is the pose that `gait.PoseInto` wrote for the same plan and time.
The result is that pose with the clips added. The prepared keys are read-only. A seek,
a pause and playing backwards need nothing extra. An `Error` leaves the
destination unchanged.

## Why these joints

The hooves depend on the root, the withers and the legs. The forelegs hang
from the withers and the hind legs from the root. A clip on any of those
joints would move a planted hoof or compete with the leg solver. Joints 3, 4,
6, 7 and 8 (neck, head, ears and tail) carry no leg. The gait leaves the
first four at their bind rotation for this purpose, and sways the tail a
little, to which the clips add.

`Apply` copies the other 24 joints bit for bit. Root motion stays with the
gait: the clips have no translation tracks.

## Clips

| Clip | Length | Motion |
| --- | --- | --- |
| Walk | 1 stride, loops | Neck low, two nods and one tail swing per stride, ears loose |
| Stop | 1.8 s, once | Neck dips as the trunk brakes, rises after the last landing and settles. Ears prick. |
| Idle | 4 s, loops | Slow breath in the neck, a drifting gaze, and a twitch of ears and tail in the last second |

Each has five rotation tracks. The keys are degrees in `keys()`. `build`
draws a smooth curve through them without overshoot and samples it into
linear quaternion keys.

## Clocks and fades

The walk clip runs on strides, so a nod keeps its place among the footfalls
at any `Period`. The stop clip starts as the trunk begins to slow, and its
speed puts the last landing 0.9 s into the clip. The idle clip runs on seconds.

| Fade | Starts | Lasts |
| --- | --- | --- |
| Idle to walk | First hoof lifts | `plan.settling()`, 0.8 of a stride |
| Walk to stop | `plan.settling()` before the last landing | 0.35 s of the stop clip |
| Stop to idle | 1.3 s into the stop clip | 0.5 s of the stop clip |

Weights are `motion.fade` with an eased ramp. Each clip is blended over the
ones before it, so the pose stays continuous if a rest is too short to settle.

The [listening gesture](../attention/attention.kern) is a separate masked
layer on the result. The stop clip returns the ears to rest as the gesture
begins, because both turns together would lift an ear root out of the skull.

## Checks

```sh
node --test tests/skeletal-animation/carriage/carriage.test.mjs
node tests/skeletal-animation/attachments/check.mjs
```

The first compares every fade with a separate calculation, checks speed
through each transition, and finds the clips in both the CPU and PAL1 builds.
The second poses the skin with the clips and the gesture and looks for gaps.
