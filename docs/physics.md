# Springs, fracture and pieces

Try the [Physics Lab](../examples/physics-lab/README.md) to break a ring or split a supported panel. Three modules provide the calculations.

- `std/dynamics` advances velocity with `kick` and position with `drift`.
- `std/fracture` computes axial spring forces and decides which links break.
- `std/graph` labels the connected pieces with `components_into`.

Your program owns the masses, supports,
external loads, damping, collisions and time step. All three work hosted,
freestanding and in Wasm, and the functions here allocate nothing.

Each example below is a complete program. Save it and use `kern run FILE`.
A Wasm library needs an `extern "C"` export in place of `main`.

## One spring

A 1 kg mass is tied to a fixed anchor by a 100 N/m spring, starts 0.1 m past
rest and moves without gravity. Each step is velocity Verlet: half a kick, a
drift, new forces, half a kick.

```kern
module spring
import "std/dynamics"
import "std/fracture"
import "std/geometry"

func acceleration(link: fracture.Link, anchor: geometry.Vec3, p: geometry.Vec3, mass: f64) -> Result[geometry.Vec3, fracture.Error] {
    s := fracture.stretch(0usize, link, anchor, p)?
    // axial_force acts on the anchor; the moving end feels its negative.
    f := fracture.axial_force(s.delta, s.length, s.extension, link.stiffness)
    return Ok(f.scale(-1.0f64 / mass))
}

func simulate() -> Result[geometry.Vec3, fracture.Error] {
    links := [fracture.Link { a: 0usize, b: 1usize, rest: 1.0f64, stiffness: 100.0f64, limit: 0.25f64 }]
    fracture.validate(2usize, links)?
    anchor := geometry.vec3(0.0f64, 0.0f64, 0.0f64)
    mass := 1.0f64
    h := 0.001f64
    var p: geometry.Vec3 = geometry.vec3(1.1f64, 0.0f64, 0.0f64)
    var v: geometry.Vec3 = geometry.vec3(0.0f64, 0.0f64, 0.0f64)
    var a: geometry.Vec3 = acceleration(links[0usize], anchor, p, mass)?
    for tick in 0usize..1000usize {
        v = dynamics.kick(v, a, 0.5f64 * h)
        p = dynamics.drift(p, v, h)
        a = acceleration(links[0usize], anchor, p, mass)?
        v = dynamics.kick(v, a, 0.5f64 * h)
    }
    return Ok(p)
}

func main() -> i32 {
    match simulate() {
        Err(e) => return 1i32
        Ok(p) => {
            // Exact: 1 + 0.1 * cos(10), because sqrt(k / m) is 10 rad/s.
            error := p.x - 0.9160928470923547f64
            if error > 0.00001f64 || error < -0.00001f64 { return 2i32 }
            print_str("spring ok")
            println()
            return 0i32
        }
    }
}
```

`stretch` measures a link and `axial_force` gives the force on end `a`. End
`b` feels the negative. `stretch` does not check the link's constants, so
call `validate` once first.

## Many links, with damage

`damage_into` and `forces_into` process whole slices. Choose the breaks from
the new positions, then compute forces from the links that survive.

```kern
module chain
import "std/fracture"
import "std/geometry"

// Returns how many links broke. force holds the loads of the survivors.
func update(p: view[]geometry.Vec3, links: view[]fracture.Link, broken: edit[]bool, candidate: edit[]bool, force: edit[]geometry.Vec3) -> Result[usize, fracture.Error] {
    count := fracture.damage_into(p, links, broken, candidate)?
    fracture.forces_into(p, links, candidate[0usize:len(links)], force)?
    // Both passes succeeded, so publish the new flags.
    for i in 0usize..len(links) { broken[i] = candidate[i] }
    return Ok(count)
}

func main() -> i32 {
    p := [geometry.vec3(0.0f64, 0.0f64, 0.0f64), geometry.vec3(1.25f64, 0.0f64, 0.0f64), geometry.vec3(2.75f64, 0.0f64, 0.0f64)]
    links := [fracture.Link { a: 0usize, b: 1usize, rest: 1.0f64, stiffness: 8.0f64, limit: 0.25f64 }, fracture.Link { a: 1usize, b: 2usize, rest: 1.0f64, stiffness: 8.0f64, limit: 0.25f64 }]
    var broken: [2]bool = zero()
    var candidate: [2]bool = zero()
    var force: [3]geometry.Vec3 = zero()
    match update(p, links, broken, candidate, force) {
        Err(e) => return 1i32
        Ok(count) => {
            // Link 0 is exactly at its limit and survives. Link 1 breaks.
            if count != 1usize || broken[0usize] || !broken[1usize] { return 2i32 }
            if force[0usize].x != 2.0f64 || force[1usize].x != -2.0f64 || force[2usize].x != 0.0f64 { return 3i32 }
            print_str("chain ok")
            println()
            return 0i32
        }
    }
}
```

A link breaks when its extension is strictly greater than `limit * rest`.
Equality survives, and compression never breaks a link. Every decision in a
pass uses the same positions, so link order does not affect which links
break. A link marked broken in `before` stays broken.

For energy accounting, `elastic_energy(extension, stiffness)` at the breaking
position is the stored energy that leaves the model with the link.

## Label the pieces

`components_into` takes edge endpoints, so compact the surviving links first.
Each point's label is the smallest point index in its piece.

```kern
module pieces
import "std/fracture"
import "std/graph"

union LabelError { Short(required: usize); Graph(graph.ComponentErr) }

// a and b are scratch for the endpoints of the surviving links.
func label(nodes: usize, links: view[]fracture.Link, broken: view[]bool, a: edit[]usize, b: edit[]usize, labels: edit[]usize, parent: edit[]usize, size: edit[]usize) -> Result[usize, LabelError] {
    required := len(links)
    if len(broken) < required || len(a) < required || len(b) < required { return Err(Short(required)) }
    var live: usize = 0usize
    for i in 0usize..required {
        if broken[i] { continue }
        a[live] = links[i].a
        b[live] = links[i].b
        live = live + 1usize
    }
    match graph.components_into(nodes, a[0usize:live], b[0usize:live], labels, parent, size) {
        Ok(count) => return Ok(count)
        Err(e) => return Err(Graph(e))
    }
}

func bond(a: usize, b: usize) -> fracture.Link {
    return fracture.Link { a: a, b: b, rest: 1.0f64, stiffness: 8.0f64, limit: 0.25f64 }
}

func main() -> i32 {
    // 0 - 1 - 2 - 3, with the middle link broken.
    links := [bond(0usize, 1usize), bond(1usize, 2usize), bond(2usize, 3usize)]
    broken := [false, true, false]
    var a: [3]usize = zero()
    var b: [3]usize = zero()
    var labels: [4]usize = zero()
    var parent: [4]usize = zero()
    var size: [4]usize = zero()
    match label(4usize, links, broken, a, b, labels, parent, size) {
        Err(e) => return 1i32
        Ok(count) => {
            if count != 2usize || labels != [0usize, 0usize, 2usize, 2usize] { return 2i32 }
            print_str("pieces ok")
            println()
            return 0i32
        }
    }
}
```

Labels stay valid until the links change, so relabel only when `damage_into`
returns a nonzero count. Add up mass by label to find the size of each piece,
or mark the labels of fixed points to find pieces that have come loose.

## Storage

The required capacities depend on the number of points `n` and links `m`.

| Slice | Length |
|---|---|
| `broken`, `before` | exactly `m` |
| `after` | at least `m` |
| `force` | at least `n` |
| `labels`, `parent`, `size` | at least `n` |
| edge endpoints `a` and `b` | equal to each other |

Entries past the required length are left alone. Outputs need no clearing.
`forces_into` overwrites its first `n` entries and does not accumulate. Add
gravity and other loads afterward. It includes the forces on supports, which
your integrator must hold in place.

## Errors

These functions return errors and leave recovery to you. `id`, `link` and
`at` are zero-based indexes.

| `fracture.Error` | Meaning | Output |
|---|---|---|
| `BadShape`, `ShortOutput` | A slice has the wrong length | untouched |
| `BadEndpoint` | An end is out of range, or both ends are the same point | untouched |
| `BadParameter` | `rest` or `stiffness` is not finite and positive, `limit` is not finite and nonnegative, or `limit * rest` overflows | untouched |
| `Nonfinite(Position, id)` | A position is NaN or infinite | untouched |
| `Nonfinite` with `LinkLength`, `LinkForce` or `NodeForce` | Arithmetic overflowed | may be partly written |
| `Coincident(link)` | A live link has zero length and so no direction | may be partly written |

Write to a candidate slice and publish it only after `Ok`, as the chain
example does with its flags. Its `force` slice may be partly written on error.
To keep the old forces as well, give them a second buffer. Broken links must
still pass validation, but their ends may coincide.

`components_into` checks everything before it writes. On `ComponentErr` all
three of its output slices are untouched.

`kick` and `drift` never fail. They follow IEEE-754, so a bad input gives a
NaN or infinite result. The next `fracture` pass reports a bad position, but
nothing checks velocity for you.

## Units and limits

Use SI throughout: metres, seconds, kilograms, newtons, N/m and joules.
`limit` is a dimensionless strain, so 0.25 means 25% past rest length.

- **Time step.** Velocity Verlet on a single spring is stable only for
  `h < 2 / sqrt(k / m)`. That is 0.2 s in the first example, and accuracy
  needs a much smaller step. Stiffer links, lighter points and more links
  per point all lower the limit. Halve the step and compare results.
- **Breaks are sampled.** Only the positions you pass are tested. A peak
  between steps is missed, and the recorded extension can overshoot the limit.
- **Breaks can cascade.** One `damage_into` call is one pass. Load moves to
  the neighbours through later steps.
- **Links are axial.** They resist stretching and compression, but not
  bending or twisting. There is no damping, plasticity or contact.
- **Results depend on the mesh.** `stiffness` and `limit` belong to each
  link and are not material constants. Recalibrate them when you change the
  link layout or spacing. This model is not a structural safety analysis.
