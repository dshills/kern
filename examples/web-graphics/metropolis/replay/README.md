# Replaying river-v1

Run from the repository root with a Kern compiler on PATH, Clang and a
Memory64-capable Node. Set `KERN` to override the compiler for the test.

```sh
(cd examples/web-graphics/metropolis && kern build --target="$(clang -dumpmachine)" --opt=release -o /tmp/metro-replay replay/main.kern)
/tmp/metro-replay 42 3600
/tmp/metro-replay 42 3600 600 166 1800 0
node tests/web-graphics/metropolis/traffic.mjs
```

The native CLI accepts an unsigned 32-bit seed, a run length in ticks (up
to 864,000), then ordered pairs of boundary tick and road ID. Zero reopens
the current closure. Commands must precede the final sample. At 10 ticks
per second, the second run closes Central after one minute and reopens it
after three minutes. The output is JSON Lines. Samples precede commands
at each boundary and include every 300th tick, all command ticks and the
final tick. Multiple commands on the same tick execute in argument order.
Invalid input or a rejected command exits with status 2.

The [fixture](../../../../tests/web-graphics/metropolis/traffic.json)
contains both native traces. The [comparison](../../../../tests/web-graphics/metropolis/traffic.mjs)
runs the Kern unit suite and checks debug and release native, wasm32 and
wasm64 against the fixture and each other. It also covers seeds 0 and
4294967295, simultaneous commands and 20 closure cycles over 18,000
ticks in release mode. On each tick the replayers independently verify
car conservation, unique ownership, spacing, downhill turns, signal
eligibility, reserved outlet capacity and the prohibition on new grants
to closed lanes. They check pose bounds and headings every 30 ticks.

## What changed

| Measurement, seed 42 | Control | Close Central at 600, reopen at 1800 |
|---|---:|---:|
| Central exits by tick 600 | 10 | 10 |
| Immediate changes of planned exit at closure | 0 | 14 |
| Vehicles on or committed to Central at tick 900 | 4 | 0 |
| North exits from boundary 900 to 1800 | 19 | 20 |
| South exits from boundary 900 to 1800 | 17 | 21 |
| Central exits from boundary 900 to 1800 | 16 | 0 |
| Central exits from boundary 1800 to 3600 | 36 | 30 |
| Completed trips by 3600 | 1,248 | 1,250 |

The alternate crossings carried five additional cars in the comparison
window. Three Central occupants drained after the closure. The citywide
reroute counter also includes congestion-driven changes, so its difference
between runs cannot isolate the effect of closing the bridge. The command's
`changedExits` measures that immediate effect directly.

## Generator and update order

- Junctions number 1–192 in row-major order across 16 columns. At each
  junction number the east link then south link, skipping missing edges
  and skipping the east link from column 7 except on rows 2, 5 and 9.
  Road IDs start at 1. For road r, lane 2r−1 goes east or south and
  lane 2r returns. West hubs are junctions 19, 39, 66, 102, 131, 166.
  East hubs are 30, 42, 79, 107, 142, 171.
- The independent traffic stream begins at `seed XOR 1919514161`.
  Each draw sets `s = (1664525 × s + 1013904223) mod 2^32` and yields
  the upper 24 bits. The first draw modulo 694 gives a starting offset.
  For IDs i from 0 through 2047 assign lane `1 + (offset + i) mod 694`,
  then position `85000 + draw() mod 15000 − 34000 × floor(i / 694)`
  mm from the lane start. The initial speed is 400 mm/tick. Lane starts
  and stop lines are 9 m from the junction, offset 3 m to the right.
- Draw a destination relative to the lane's far junction. Switch banks
  if `draw() mod 100 < 8`, then index that bank's hubs by `draw() mod 6`.
  If it is the current junction, advance one index cyclically. This mix
  leaves room for diversion on the other spans. On entering the final
  approach to a hub, draw the onward destination. Credit the previous
  trip once on departure from that lane.
- After boundary commands, advance the tick. Add 37 × column + 71 × row
  to the tick modulo 300 for each signal. The phases are north–south
  green, amber, clearance then east–west green, amber, clearance, lasting
  120, 20 and 10 ticks respectively for each direction.
- Every ten ticks update each lane penalty to
  `floor((3 × previous + 16 × queued) / 4)`. A queued car has been
  stationary for at least ten consecutive ticks. Lane cost is 100 plus
  penalty. Rebuild all reverse shortest paths on this sample and on a
  topology change. Prefer the lowest outgoing lane ID on ties. Keep a
  viable downhill exit unless the new one saves at least 20. Update
  plans in car ID order, excluding committed turns.
- Expire exits and trips from 600 ticks earlier. Each green junction
  offers one 16-tick reservation to the longest-waiting eligible head,
  breaking ties by lane ID. Each lane has only one head and a single
  originating junction. Keep 6 m center spacing for 4.5 m cars. On lanes
  cap speed at 1,500 mm/tick, acceleration at 40 and braking at 80
  mm/tick². Move relative to leaders' starting positions, then commit
  transfers in junction ID order. Count a road exit on admission to the
  junction. `stalled` counts ticks since the last completed trip.

## Fingerprint

The field order is implemented in [digest.kern](../traffic/digest.kern).
Each logical value is a little-endian unsigned 64-bit word, zero-extended
as needed, with false/true represented by 0/1. Mix whole words numerically
without reading struct storage. Start at 14695981039346656037, then for
each word w set `h = ((h XOR w) × 1099511628211) mod 2^64`. JSON stores
the result as a decimal string to preserve all bits.

1. Seed, tick, traffic stream state, closure, fleet size, queued,
   reroutes, stalled, recent trips and total trips.
2. For each junction in ID order, signal phase and reserved vehicle
   ID plus one (zero if empty).
3. For each directed lane, occupancy, penalty and car IDs front to back.
4. For each of the 2,048 car slots, lane, longitudinal position, speed,
   zero-based hub index, arriving flag, planned exit, wait, stationary
   ticks and crossing progress.
5. For each hub then junction, cost and next lane. For each road, recent
   and lifetime exits.
6. For each of 600 physical ring slots, trip count then eleven words
   of lane exit bits. A completed tick t writes slot (t−1) modulo 600.
   Lane l uses bit l modulo 64 in word floor(l / 64).

Only initialization and completed ticks update the cached fingerprint.
An immediate closure changes the live counters and plans while preserving
the pre-command fingerprint until the next tick.
