# Deer gait

`gait` walks a 29-joint deer along −Z, stops it and walks it on. Each
planted hoof stays at one world position, flat on the ground. Give it a
time in seconds and it returns the whole pose. There is no state, so
pausing, seeking and playing backwards need nothing extra.

```kern
module deer
import "gait"
import "std/skeleton"

// Up a 20% slope for 4 strides, rest 3 seconds, 4 strides more.
func deer(joints: view[]skeleton.Joint, seconds: f64, locals: edit[]skeleton.Local) -> Result[gait.Moment, gait.Error] {
    walk := gait.Walk(gait.Ramp(0.2f64), 7u64, 4u32, 3.0f64, 4u32)
    return gait.PoseInto(walk, joints, seconds, locals)
}
```

Keep this directory beside the importing project's `kern.mod`. Then

1. call `PoseInto` with the bind joints and room for 29 locals
2. rotate joints 3 to 7 as you like
3. call `skeleton.globals_into` and draw at the translation `Actor`.

`Actor` is a world position on the ground and needs no rotation: body
pitch and height are in the root joint. Joints 3 to 7 (neck, head, muzzle
and ears) are always at their bind transforms. Turning them cannot
disturb a hoof. Every other joint belongs to the gait.

## Plan

| Function | Ground |
| --- | --- |
| `Flat()` | Level |
| `Ramp(grade)` | An endless plane through the origin that rises `grade` metres per metre forward |
| `Hill(grade, start, run)` | Level until `start` metres forward, then climbs `grade * run` metres round smooth 1.2 m corners |

Grades run from −0.3 to 0.3. Draw the same surface with
`ground.height(z)` and `ground.normal(z)`.

`Walk(ground, seed, first, rest, second)` returns a `Plan`. Its fields may
be changed: `Start`, `Period` (seconds per stride, 1.1 on the flat) and
`Stride` (metres per stride, 0.9 on the flat, less on a slope). Bouts have
at least 2 strides, and a `Second` of 0 leaves out the second. A bout of n
strides lasts `(n + 0.08) * Period` seconds and covers
`(n - 0.72) * Stride` metres. `plan.stops()`, `plan.resumes()`,
`plan.ends()` and `plan.distance(t)` give the schedule, and
`plan.settling()` the seconds taken to reach full speed or to stop. Before and after
it the deer stands and breathes.

The seed moves each print by up to 10 mm along and 6 mm across, and varies
lift, breath and tail. The same arguments give the same pose.

## Result

`Moment` has `Actor`, `Distance`, `Phase` (strides into the bout),
`Activity` (0 standing to 1 walking, to fade a look or a head nod) and
four `Hooves`: fore left, fore right, hind left, hind right. Left is −X.
A `Hoof` has its tip `Joint`, `Planted`, the world `Target` and ground
`Normal`. `Reached` is false when the leg cannot get there. `Residual` is
then the distance it misses by, which is separate from slip.

On an `Error` the destination is unchanged. `BadJoint(j)` names a joint
with the wrong parent, a rotated bind or a leg bone of no length. The
required tree is `gait.Parents`.

## Motion

It is a lateral-sequence walk: hind left, fore left, hind right, fore
right, at 0, 0.2, 0.5 and 0.7 of a stride. Each hoof is in the air for 0.38
of a stride, and at least two are always down. On the flat a hind hoof
lands within 35 mm of the print of the fore hoof on its side.

The gait drives the cannon bone and foot of a hind leg, and `std/ik`
solves thigh and shank for the hock. In a fore leg it drives the upper arm
and foot, and solves forearm and cannon for the fetlock. The foot is the
pastern and hoof, turned as one at the fetlock: skin it to that joint or
to the tip, with the same result. It lies flat on the ground from landing
to lift. To keep the fore legs short of full stretch, a walking trunk is
60 mm lower than a standing one.
Both ends of the trunk rise over their supporting leg twice a stride.

Limits: the path is straight, the ground varies along z only, and a
print on a sharp step is not supported. Hooves reach on this rig at every
allowed grade. Another rig should check `Reached`.

Run `node --test tests/skeletal-animation/gait/gait.test.mjs` from the
repository root. It measures hooves by forward kinematics on native and
wasm32. `hoof/hoof.test.mjs` and `attachment/attachment.test.mjs` beside it
measure the skin.
