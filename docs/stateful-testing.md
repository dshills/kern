# Stateful property tests

A stack can pass a thousand single-item tests and still return the wrong
item after two pushes. [`std/stateful`](../std/stateful.kern) generates
sequences of commands and checks a rule before the first command and
after every step. Use a simple, trusted implementation as a model.

## Find a stack bug

In an empty directory, save the following as `stack_test.kern`. This
two-slot stack has a deliberate bug. A standard `Vec` supplies the
expected length and pop result.

```kern
module m

import "std/stateful"

struct Stack {
    slots: [2]u64
    depth: usize
}

impl Stack {
    func push(edit self, x: u64) {
        self.slots[self.depth] = x
        self.depth = self.depth + 1usize
    }

    func pop(edit self) -> u64 {
        self.depth = self.depth - 1usize
        return self.slots[0usize]
    }
}

struct State {
    actual: Stack
    model: Vec[u64]
    matched: bool
}

func step(s: edit[State], op: usize, arg: u64) {
    if op == 0usize {
        if s.model.len() < 2usize {
            s.actual.push(arg)
            s.model.push(arg)
        }
    } else {
        match s.model.pop() {
            Some(x) => { s.matched = s.actual.pop() == x }
            None => {}
        }
    }
}

func valid(s: view[State]) -> bool {
    return s.matched && s.actual.depth == s.model.len()
}

//! prop: cases=20 seed=42
func test_stack() {
    empty := Stack { slots: [0u64, 0u64], depth: 0usize }
    s := State { actual: empty, model: Vec[u64].new(), matched: true }
    stateful.run(s, 16usize, "push pop", step, valid)
}
```

Run the property in the debug interpreter, saving the reduced failure.

```sh
kern test --engine=interp --opt=debug --capture --human stack_test.kern
```

The reduced failure is `stateful step 3 [push(0), push(1), pop(0)]`.
The final zero is the generated argument to `pop`, which ignores it.
The reference vector returns 1. Our stack returns 0 because it always
reads slot zero. Replay the sequence across all available configurations.

```sh
kern test --run='^m\.test_stack$' --replay=1,3,2 --human stack_test.kern
```

Change `return self.slots[0usize]` to `return self.slots[self.depth]`.
Now run `kern test --human stack_test.kern`. It checks the
[saved regression](dev.md#keeping-a-regression) and all 20 generated cases.

## Design a sequence

- Create fresh state inside each parameterless `//! prop:` function. Store
  the system under test, its model and any results the invariant needs.
- Call `stateful.run(state, max_steps, names, step, valid)`. Give it one
  or more whitespace-separated operation names. Their zero-based order
  determines the operation index passed to `step`.
- Implement `step` with an editable state, a `usize` index and a `u64`
  argument. Handle commands in every state. Here an empty pop and a
  push on a full stack do nothing. If your API specifies errors for those
  operations, compare the errors with the model instead.
- Return a boolean from `valid` on a read-only view of the state. Returning
  false attaches the command history to the assertion message. A direct
  trap in a callback reports its own trap location instead.
- For a generated starting state, create `g := prop.Gen.new()` from
  `import "std/prop"`, draw the initial values and call
  `stateful.run_with(g, state, max_steps, names, step, valid)` to continue
  from the next choice. Each plain `run` starts a fresh generator.

One command consumes one hexadecimal replay word. Zero or the end of
the tape stops the sequence. For a nonzero word `w` and `n` operations,
the index is `(w - 1) % n` and the argument is `(w - 1) / n`. Thus the
shrinker can delete a whole command without changing how the remaining
words decode. Keep the operation order stable when reusing saved cases.

The largest possible argument is `floor((2^64 - 2) / n)`. With two or
more operations, every argument is below 2^63. To exercise larger values,
map specific small arguments to boundary values in your step function.
Changing a word can also change the operation, so a shrunk trace may
retain nonzero arguments even when the failure does not depend on them.

## Explore every reachable state

When the model is small and finite, enumerate it. The [single-track
railway](../examples/property_lab/model_test.kern) gives two trains permission
to use one section of track. The faulty controller accepts a westbound train
while the eastbound one is still there.

```sh
(cd examples/property_lab && kern test --run='^lab\.test_interlock$' --human)
```

`stateful.explore(initial, states, kinds, next, valid)` checks the initial
state, then visits reachable states in breadth-first order. Use consecutive
state IDs from zero up to but excluding `states`. Action IDs run from zero
up to but excluding `kinds`. Pass pure functions. Return the current state
for disabled actions. Out-of-range states fail the test.

- `ok` means the invariant held for every reachable state in this model.
- `visited` counts states checked, including the failing state.
- On failure, `state` is the first invalid state. `actions` is a shortest
  path to it, empty for an invalid starting state. Ties follow action order.
- On success, `state` is the initial state and the path is empty.

Memory scales with the declared state count. The checker tries every action
at each valid state it visits. Unmodeled inputs and scheduling remain outside
this result. The railway example checks the failing path [0, 1] and all three
reachable states of the repaired controller.
