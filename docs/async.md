# Asynchronous I/O and tasks (`std/async`)

[Documentation](INDEX.md) · [Source](../std/async.kern) · [Example](../examples/async/async.kern)

`std/async` runs many tasks on one thread. A task that would have to wait,
for a socket, a time, another task or a wake, lets the others run. It is
kern code over `net.Poller` and `std/time`: no syntax of its own, no
`unsafe` block, no new runtime entry. It is for hosted programs.

```sh
kern run examples/async/async.kern
```

## A task is a value, and a step moves it on

Kern has no `async fn`, and an access cannot be kept across a suspension
([rule 5.2.2](ownership.md)). So a task is written as what it is, a state
machine: its state is a value of a type you choose, and a *step* is a call
that moves it on a little and returns what it wants next.

```kern
module demo
import "std/async"
import "std/io"
import "std/net"
import "std/time"

union Task { Tick(left: u32); Echo(net.UnixStream) }

func step(t: edit[Task], cx: edit[async.Context[Task]], ticks: edit[u32]) -> async.Step {
    match t {
        Tick(left) => {
            if left == 0u32 { return async.Step.Done }
            left = left - 1u32
            ticks = ticks + 1u32
            cx.wake_after(time.millis(10u64))
            return async.Step.Wait
        }
        Echo(s) => {
            var buf: [64]u8 = zero()
            match cx.read(s, buf) {
                Ok(r) => {
                    match r {
                        Some(n) => { return async.Step.Done } // n bytes came; 0 is the end
                        None => { return async.Step.Wait }    // and cx.read has asked for more
                    }
                }
                Err(e) => { return async.Step.Done }
            }
        }
    }
}

func run() -> Result[u32, io.IoErr] {
    ev := async.Loop[Task].new()?
    id := ev.spawn(Tick(3u32))
    var ticks: u32 = 0u32
    outcome := ev.run(|t, cx| step(t, cx, ticks))?
    return Ok(ticks)
}
```

- **The loop owns the tasks.** One loop has one task type, so a program
  with several kinds of task makes them variants of a union.
- **Tasks share what the closure captures.** The closure is lent to `run`
  and only one step runs at a time, so a captured `edit` needs no lock.
- **A step must not block.** `cx.read`, `cx.write`, `cx.accept` and
  `cx.accept_unix` never do. They return `None` when they would have to
  wait, having asked the loop for a step when that changes.

| A step returns | and the task |
| --- | --- |
| `Done` | is destroyed, and its sockets closed |
| `Yield` | is stepped again in the next turn; what it asked for in this step is forgotten |
| `Wait` | is stepped again when something it asked for in this step happens, or when it is woken or cancelled |

`Wait` with nothing asked for is allowed: only `wake`, `cancel` or `abort`
ends it.

## What a step can wait for

| Call | Asks for a step when |
| --- | --- |
| `cx.read(s, buf)`, `cx.write(s, data)` | they returned `None`, and `s` has bytes or room |
| `cx.accept(l)`, `cx.accept_unix(l)` | they returned `None`, and a connection has come |
| `cx.wait_for(s, readable, writable)` | any `net.Source` is ready, such as a `UdpSocket` or a `signal.Signals` |
| `cx.wake_after(d)`, `cx.wake_at(deadline)` | the time has come, never sooner |
| `cx.wait_done(id)` | task `id` has finished or been aborted; `false` if it has already |

They add up: reading and a timer together are a read with a time limit. A
task has one timer, and the earliest time of a step counts. Every wait
ends with the next step, so a step asks again for what it still wants. To
keep one limit over several steps, hold a `cx.after(d)` in the task and
test it with `cx.expired`; the example does this for its idle limit.

`cx.woke_by()` says whether a socket, the timer or a `wake` was the cause.
Treat it as a hint and try the operation: a wake may find nothing to do.

`cx.write` may take only part of the data. Keep the position in the task
and offer the rest in the next step, as `serve` in the example does.

Other sockets follow the same pattern with the `_timeout` calls of
`std/net` and a duration of zero, then `cx.wait_for` after a `None`.
Implement `async.Stream` to use a type of your own with `read` and `write`.

## Order and fairness

The loop works in turns.

1. It looks once for what has happened, and waits only if no task is ready.
2. Tasks join the queue: timers first, by time and then by which was set
   first; then sockets, the task that has waited longest first.
3. Each task that is in the queue now is stepped once, first in first out.

A task that yields, or that a step spawns, wakes or cancels, is stepped in
the *next* turn. The one exception is a task that was ready in this turn
and is still to be stepped: that step serves for the wake or cancel. So:

- no task is stepped twice while another that was ready waits;
- a task that always yields holds up neither timers nor sockets;
- a wake is never lost: a step follows it, one for all the wakes before it.

Which sockets one look reports (at most 64) is the system's choice. All
else is fixed by the order in which things happened. There is no
preemption: a step that computes for a second stops every task for a
second. Do a bounded piece of work and return `Yield`.

## Ending tasks

| | The task | It is destroyed |
| --- | --- | --- |
| `Done` | ends itself | when its step returns |
| `cancel(id)` | is stepped once more, by the next turn, with `cx.cancelled()` true, whatever it waited for | when it returns `Done` |
| `abort(id)` | is not stepped again | when the running step returns; at once from outside a run |
| the loop's end | is not stepped again | with the loop |

Cancelling is a request. A cancelled task may still wait, to send a last
message for instance, and one that never looks at `cx.cancelled()` goes on.
Use `abort` for a task that must go. In each case the task's watches and
timer end first, then its destructors run, once. `cx.cancel_others()` and
`Loop.cancel_all()` ask every task.

A `TaskId` is never used again within its loop, so one may be kept: for a
task that is gone, `wake`, `cancel`, `abort` and `alive` return `false`.

`run` returns `Ok` with one of these, or the system's error for the wait
itself. The tasks that are left are kept in every case, and `run` may be
called again.

| Outcome | Meaning |
| --- | --- |
| `Finished` | no task is left |
| `Stopped` | a step called `cx.stop()` |
| `Stalled` | tasks are left, and none waits for a socket or a time, so nothing can ever wake them: a deadlock among tasks |

`turn(d, step)` is one turn that waits at most `d`, for a program that has
a main loop already.

## Other threads and calls that block

A loop may be moved to another thread, if its tasks may, but is used by
one at a time. To wake it from elsewhere, give a task one end of a
`net.UnixStream.pair()` and write a byte to the other. The same pair turns
a blocking call into something a task can wait for: run the call on a
thread, send the answer through a `sync.Channel`, then write the byte.
[async_threads.kern](../tests/concurrency/async_threads.kern) does both.

## Testing

`Loop.simulated(start)` has a clock of its own. It stands still while
tasks run and jumps to the next timer when nothing else is ready, so a
test of an hour's timeout takes no time and always goes the same way. The
clock takes no notice of data on its way from another thread or process.
It is separate from `time.clock` and from `kern test --clock-ns`, which a
loop that watches sockets should not be run under: that clock stands still
while the loop waits.

## Limitations

- **Tasks are state machines written by hand.** There is no `await`, and a
  local does not survive a step. Without language support for suspension
  this is the price, and it makes what a task keeps visible.
- **Connecting blocks.** `net.TcpStream.connect` has no form a loop can
  wait for, and `connect_timeout` gives the attempt up when its time is
  over. Connect before the loop runs, or on a thread. So do name lookups,
  files, standard input, child processes and `thread` joins.
- **One thread.** Work is not spread over processors. Run a loop on each
  thread if you need more.
- **One task for each socket.** A second task that asks for a socket
  another waits for gets an error of kind `AlreadyExists`. Two directions
  of one connection belong in one task.
- **Closing a socket wakes nobody.** If a task closes a socket, kept in
  shared state, that another waits for, it must also wake that task.
- **Each wait costs two system calls,** to set the watch and to end it.
  That keeps a reused descriptor from waking the wrong task. A busy turn
  makes one more, to look.
- **Growing traps `oom`,** as `Vec.push` does. There is no `try_spawn`.
- **Timers are as exact as the system's.** On Linux a wait that also
  watches sockets is rounded up to a whole millisecond.
- A `TaskId` used with another loop may name one of its tasks.

## Tests

| File | What it pins |
| --- | --- |
| [async_tasks](../tests/run/async_tasks.kern) | order of steps, yield, spawn, wake, `wait_done`, cancel and abort in every state, stop, stall, one destruction each |
| [async_timers](../tests/run/async_timers.kern) | order of timers, ties, limits, random timers against a plain list, never early |
| [async_io](../tests/run/async_io.kern) | TCP echo, more ready sockets than one look reports, back-pressure, closing, conflicts, reused descriptors |
| [async_threads](../tests/concurrency/async_threads.kern) | a loop on its own thread, and a blocking call handed to one |
| [async_signal](../tests/concurrency/async_signal.kern) | waiting for a signal |
