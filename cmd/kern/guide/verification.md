# Control time and explore a finite model

    kern test --clock-ns=0 --human

Each interpreter test and property trial starts with a fresh virtual
clock. A sleep advances it immediately. Clock reads alone never move
it forward. I/O and test timeouts still use real time. Prefer a
std/time FakeClock for a component with an explicit Clock dependency.

For a finite system use std/stateful.explore(initial, states, actions,
next, valid). Supply dense integer IDs and pure callbacks. Inspect ok,
visited and actions. A failing model gives a shortest counterexample.
An empty failure path means the starting state already breaks the rule.
For open-ended inputs use stateful.run with a property test instead.
