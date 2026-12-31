# rolling-peak

Finds the maximum of every sliding window over a stream with a monotonic
`Deque` from `std/deque`.

The deque holds only the samples that can still be a peak, in arrival order and
never rising in value. The front is the current peak. Each new value takes three
steps:

- **Expire.** Drop the front if it has left the window.
- **Trim.** Pop smaller values off the back, since the new one outlasts them.
  An equal value stays, so the earliest of equal peaks wins.
- **Report.** Once the window is full, its peak is the front.

`with_capacity(width)` prepares all the slots in O(width) time. The deque
never grows. Each sample can expire or be trimmed only once, so processing
n values takes O(n) time after setup and O(width) storage.

`Deque` has no peek. To look at an end, the program pops the sample and pushes
it back to the same end if it stays. That takes constant time and never
allocates, because the pop has just freed a slot.

There is one peak per full window. A series shorter than the window, an empty
series and a width of 0 all give none.

`check_all` compares each step with a plain scan of the window. It covers every
series of up to five values from 0 to 2, at every width from 0 to one past the
length. A mismatch makes the program exit with status 1.

## Run

From the repository root, with `kern` on `PATH`:

```sh
kern run examples/rolling-peak/main.kern
mkdir -p dist
kern build --opt=release -o dist/rolling-peak examples/rolling-peak/main.kern
dist/rolling-peak
```

## Expected output

The first series is 5, 3, 5, 1, 2, 0, 2, 4. The others are its prefixes.

```text
width 3 over 8
window 0..2 peak=5 at #0
window 1..3 peak=5 at #2
window 2..4 peak=5 at #2
window 3..5 peak=2 at #4
window 4..6 peak=2 at #4
window 5..7 peak=4 at #7
width 1 over 3
window 0..0 peak=5 at #0
window 1..1 peak=3 at #1
window 2..2 peak=5 at #2
width 3 over 2
width 3 over 0
reference agrees on 2369 cases
```
