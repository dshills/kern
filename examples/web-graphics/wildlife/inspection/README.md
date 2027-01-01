# Pose inspection

`inspection` draws three optional overlays on the walking deer:

| Layer | Shows |
| --- | --- |
| `Skeleton` | A thin bone from every joint to its child, widest at the parent |
| `Contacts` | A ring on the ground below the target of each hoof: green when planted, amber in the air, red when the leg cannot reach |
| `Grid` | The 1 m grid of [clearing](../clearing/clearing.kern), 3 mm above the slope |

Everything is off in a `Panel` of zeros, and `Update` then writes nothing.
The module needs no capability and allocates nothing.

## Inspect the scene

Build the [pose inspector](../README.md#inspect-a-pose). The inspector
passes the globals and gait moment from the same call to `rig.Pose` to
`Update`. The camera follows the actor in world space. Scrubbing and
layer changes use the same control, so a paused pose can be inspected
without advancing the clock.

Scene v1 draws opaque meshes. The [inspector](../inspect/main.kern)
parks the skin group while the skeleton is visible, then restores its
world translation when switching back. The regular wildlife build does
not import this module.

## Interface

| Name | Purpose |
| --- | --- |
| `Panel` | `Show` and `Offset` are yours. Keep it in the scene state |
| `Layers` | `Skeleton`, `Contacts`, `Grid` |
| `Update(s, panel, ground, joints, globals, moment)` | Draw or hide the layers for one pose |
| `Parked()`, `Resting()` | Transforms that hide a node and bring it back |
| `FirstId`, `LastId` | Scene IDs 1900 to 1921 belong to this module and `clearing.Grid` |

`globals` are in model space, as `skeleton.globals_into` returns them.
`Update` adds `moment.Actor`. Do not also call `clearing.Grid`.

`Update` returns `scene.Error.Application` for a skeleton that is not the
29 joints of the gait, for a hoof without a normal, and for a grid on
ground that is not a plane from z = 6 to −18. A hill can still have bones
and rings. The grid keeps the slope it had when it was first shown. Each
layer checks only what it reads. An error ends the scene session, like
any other failed scene command.

A layer is created when first shown. The protocol never accepts a removed
ID again, so hiding a layer shrinks it and puts it below the ground. In
each frame the bones then take 1,812 bytes and the rings 368. The grid, and
any hidden layer, take none.

A ring marks where the gait wants the toe, not measured contact. A gap
between the last bone and its ring is the error of the leg. The heel can
still lift early inside a green ring.

## Test

```sh
node --test tests/skeletal-animation/inspection/inspection.test.mjs
```

It compares every overlay with the pose on wasm32 and, with Node 26,
wasm64. Set `KERN` to test another driver.
